package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/security"
	"github.com/qingyu-org/Share/internal/service"
)

const (
	mcpProtocolVersion = "2025-03-26"
	maxMCPBodyBytes    = 64 * 1024 * 1024
)

func jsonrpcError(id any, code int, message string) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}}
}

func jsonrpcResult(id any, result any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
}

func (s *Server) validateMCPOrigin(r *http.Request) error {
	if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
		return apperr.Forbidden("跨站请求已拒绝")
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return nil
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return apperr.Forbidden("跨站请求已拒绝")
	}
	if !strings.EqualFold(u.Host, r.Host) {
		return apperr.Forbidden("跨站请求已拒绝")
	}
	return nil
}

func (s *Server) readMCPBody(r *http.Request) ([]byte, error) {
	limit := s.App.Cfg.Int64("upload_size")
	maxSize := int64(maxMCPBodyBytes)
	computed := int64(float64(limit)*4/3) + 256*1024
	if computed < 1024*1024 {
		computed = 1024 * 1024
	}
	if computed < maxSize {
		maxSize = computed
	}
	if configured := s.App.Cfg.Int64("mcp_max_body_size"); configured > 0 && configured < maxSize {
		maxSize = configured
	}
	if cl := r.Header.Get("Content-Length"); cl != "" {
		n, err := strconv.ParseInt(strings.TrimSpace(cl), 10, 64)
		if err != nil {
			return nil, apperr.BadRequest("Content-Length 无效")
		}
		if n > maxSize {
			return nil, apperr.New(413, "MCP 请求体过大")
		}
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxSize {
		return nil, apperr.New(413, "MCP 请求体过大")
	}
	return body, nil
}

func (s *Server) mcpToolDefinitions() []map[string]any {
	defaultValue := s.App.Cfg.DefaultExpireValue()
	defaultStyle := s.App.Cfg.DefaultExpireStyle()
	styles := s.App.Cfg.EffectiveExpireStyles()
	return []map[string]any{
		{
			"name":        "share_text",
			"description": "将文本快速上传到 FileCodeBox 并创建分享链接。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"text":         map[string]any{"type": "string", "description": "要分享的文本"},
					"expire_value": map[string]any{"type": "integer", "minimum": 1, "default": defaultValue},
					"expire_style": map[string]any{"type": "string", "enum": styles, "default": defaultStyle},
				},
				"required": []string{"text"},
			},
		},
		{
			"name":        "share_file",
			"description": "将 Base64 编码的文件上传到 FileCodeBox 并创建分享链接。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"filename":       map[string]any{"type": "string", "description": "文件名"},
					"content_base64": map[string]any{"type": "string", "description": "文件内容的标准 Base64 编码"},
					"content_type":   map[string]any{"type": "string", "default": "application/octet-stream"},
					"expire_value":   map[string]any{"type": "integer", "minimum": 1, "default": defaultValue},
					"expire_style":   map[string]any{"type": "string", "enum": styles, "default": defaultStyle},
				},
				"required": []string{"filename", "content_base64"},
			},
		},
	}
}

func (s *Server) mcpBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); proto != "" {
		scheme = proto
	}
	host := r.Host
	if fh := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); fh != "" {
		host = fh
	}
	return strings.TrimRight(scheme+"://"+host, "/")
}

func (s *Server) mcpShareResult(r *http.Request, code, name string) map[string]any {
	shareURL := s.mcpBaseURL(r) + "/#/?code=" + url.QueryEscape(code)
	mdName := html.EscapeString(name)
	mdName = strings.ReplaceAll(mdName, "[", "\\[")
	mdName = strings.ReplaceAll(mdName, "]", "\\]")
	return map[string]any{
		"code": code, "name": name, "url": shareURL, "markdown": "[" + mdName + "](" + shareURL + ")",
	}
}

type mcpToolFailure struct {
	authStatus int
	authDetail string
	lookup     bool
	message    string
}

func (f *mcpToolFailure) Error() string { return f.message }

func toolValueError(msg string) error { return &mcpToolFailure{message: msg} }

func isStrictBase64(s string) bool {
	if len(s)%4 != 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' {
			continue
		}
		if c == '=' && i >= len(s)-2 {
			continue
		}
		return false
	}
	return true
}

func argInt(arguments map[string]any, key string, def int64) (int64, error) {
	v, ok := arguments[key]
	if !ok || v == nil {
		return def, nil
	}
	switch t := v.(type) {
	case float64:
		if t != float64(int64(t)) {
			return 0, toolValueError("invalid literal for int()")
		}
		return int64(t), nil
	case int:
		return int64(t), nil
	case int64:
		return t, nil
	case json.Number:
		n, err := t.Int64()
		if err != nil {
			f, ferr := t.Float64()
			if ferr != nil || f != float64(int64(f)) {
				return 0, toolValueError("invalid literal for int()")
			}
			return int64(f), nil
		}
		return n, nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		if err != nil {
			return 0, toolValueError("invalid literal for int()")
		}
		return n, nil
	case bool:
		if t {
			return 1, nil
		}
		return 0, nil
	default:
		return 0, toolValueError("int() argument must be a string or a number")
	}
}

func argString(arguments map[string]any, key, def string) (string, error) {
	v, ok := arguments[key]
	if !ok || v == nil {
		return def, nil
	}
	if s, ok := v.(string); ok {
		return s, nil
	}
	return "", toolValueError("argument must be a string")
}

func (s *Server) callMCPTool(r *http.Request, toolName string, arguments map[string]any) (map[string]any, error) {
	ip, region, ua := s.requestMeta(r)
	actor, err := s.resolveActor(r, false)
	if err != nil {
		var ae *apperr.Error
		if errors.As(err, &ae) {
			return nil, &mcpToolFailure{authStatus: ae.Status, authDetail: oauthErrorText(err), message: oauthErrorText(err)}
		}
		return nil, err
	}
	if s.App.Cfg.Bool("mcp_require_token") || !s.App.Cfg.Bool("open_upload") {
		if actor == nil || !actor.IsAdmin {
			return nil, &mcpToolFailure{authStatus: 401, authDetail: "未授权或授权校验失败", message: "未授权或授权校验失败"}
		}
	}
	if actor != nil && actor.PasswordSetupRequired() {
		msg := "请先设置登录密码后再使用其他功能"
		return nil, &mcpToolFailure{authStatus: 403, authDetail: msg, message: msg}
	}
	if actor == nil {
		actor = s.App.GuestActor(ip, region)
	}
	if _, lerr := s.checkLimit(r, "upload"); lerr != nil {
		return nil, lerr
	}
	switch toolName {
	case "share_text":
		raw, ok := arguments["text"]
		if !ok {
			return nil, toolValueError("text 必须是字符串")
		}
		text, ok := raw.(string)
		if !ok {
			return nil, toolValueError("text 必须是字符串")
		}
		textSize := int64(len([]byte(text)))
		limit := s.App.Cfg.Int64("upload_size")
		if textSize > limit {
			return nil, toolValueError(fmt.Sprintf("内容超过限制，最大为 %.2f MB", float64(limit)/(1024*1024)))
		}
		expireValue, err := argInt(arguments, "expire_value", s.App.Cfg.DefaultExpireValue())
		if err != nil {
			return nil, err
		}
		expireStyle, err := argString(arguments, "expire_style", s.App.Cfg.DefaultExpireStyle())
		if err != nil {
			return nil, err
		}
		if expireValue < 1 {
			return nil, toolValueError("expire_value 必须大于 0")
		}
		if err := s.App.ValidateExpireStyle(expireStyle); err != nil {
			return nil, err
		}
		res, err := s.App.EnforceUploadQuota(actor, textSize, true)
		if err != nil {
			return nil, err
		}
		code, err := s.App.CreateTextShare(text, expireValue, expireStyle, s.App.ActorOwnerID(actor), s.App.UploadStorageLimit(actor))
		if err != nil {
			s.App.ReleaseUploadQuota(res)
			return nil, err
		}
		s.App.RecordUpload(actor, code, "Text", textSize, "text", res, ip, region, ua)
		s.App.Limiter("upload").Add(ip)
		return s.mcpShareResult(r, code, "Text"), nil
	case "share_file":
		rawFilename, ok := arguments["filename"]
		filename, isStr := rawFilename.(string)
		if !ok || !isStr || strings.TrimSpace(filename) == "" {
			return nil, toolValueError("filename 不能为空")
		}
		rawContent, ok := arguments["content_base64"]
		encoded, isStr := rawContent.(string)
		if !ok || !isStr {
			return nil, toolValueError("content_base64 必须是字符串")
		}
		if !isStrictBase64(encoded) {
			return nil, toolValueError("content_base64 不是有效的标准 Base64")
		}
		content, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, toolValueError("content_base64 不是有效的标准 Base64")
		}
		contentType := "application/octet-stream"
		if v, ok := arguments["content_type"]; ok && v != nil {
			contentType = fmt.Sprint(v)
		}
		base := filename
		if idx := strings.LastIndex(base, "/"); idx >= 0 {
			base = base[idx+1:]
		}
		if idx := strings.LastIndex(base, "\\"); idx >= 0 {
			base = base[idx+1:]
		}
		safeName := security.SanitizeFilename(base)
		if err := s.App.ValidateFileType(safeName, contentType); err != nil {
			return nil, err
		}
		limit := s.App.Cfg.Int64("upload_size")
		if int64(len(content)) > limit {
			return nil, apperr.New(403, fmt.Sprintf("大小超过限制,最大为%.2f MB", float64(limit)/(1024*1024)))
		}
		headerLen := len(content)
		if headerLen > 64 {
			headerLen = 64
		}
		header := append([]byte(nil), content[:headerLen]...)
		if err := s.App.ValidateFileMagic(safeName, contentType, header); err != nil {
			return nil, err
		}
		expireValue, err := argInt(arguments, "expire_value", s.App.Cfg.DefaultExpireValue())
		if err != nil {
			return nil, err
		}
		expireStyle, err := argString(arguments, "expire_style", s.App.Cfg.DefaultExpireStyle())
		if err != nil {
			return nil, err
		}
		if expireValue < 1 {
			return nil, toolValueError("expire_value 必须大于 0")
		}
		if err := s.App.ValidateExpireStyle(expireStyle); err != nil {
			return nil, err
		}
		size := int64(len(content))
		res, err := s.App.EnforceUploadQuota(actor, size, true)
		if err != nil {
			return nil, err
		}
		share, err := s.App.CreateFileShare(service.UploadInput{
			Reader: bytes.NewReader(content), Name: safeName, Size: size, ContentType: contentType, Header: header,
		}, expireValue, expireStyle, s.App.ActorOwnerID(actor), s.App.UploadStorageLimit(actor))
		if err != nil {
			s.App.ReleaseUploadQuota(res)
			return nil, err
		}
		s.App.RecordUpload(actor, share["code"], share["name"], size, "file", res, ip, region, ua)
		s.App.Limiter("upload").Add(ip)
		return s.mcpShareResult(r, share["code"], share["name"]), nil
	default:
		return nil, &mcpToolFailure{lookup: true, message: "未知工具：" + toolName}
	}
}

func marshalNoEscape(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(buf.String(), "\n")
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) error {
	if err := s.validateMCPOrigin(r); err != nil {
		return err
	}
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if mediaType != "application/json" {
		return apperr.New(415, "MCP 请求必须使用 application/json")
	}
	body, err := s.readMCPBody(r)
	if err != nil {
		return err
	}
	var message any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if derr := dec.Decode(&message); derr != nil {
		writeJSON(w, http.StatusBadRequest, jsonrpcError(nil, -32700, "Parse error"))
		return nil
	}
	msgMap, ok := message.(map[string]any)
	if !ok {
		writeJSON(w, http.StatusBadRequest, jsonrpcError(nil, -32600, "Invalid Request"))
		return nil
	}
	requestID := msgMap["id"]
	if jsonrpc, _ := msgMap["jsonrpc"].(string); jsonrpc != "2.0" {
		writeJSON(w, http.StatusBadRequest, jsonrpcError(requestID, -32600, "Invalid Request"))
		return nil
	}
	method, methodOK := msgMap["method"].(string)
	if !methodOK {
		writeJSON(w, http.StatusBadRequest, jsonrpcError(requestID, -32600, "Invalid Request"))
		return nil
	}
	if requestID == nil && strings.HasPrefix(method, "notifications/") {
		w.WriteHeader(http.StatusAccepted)
		return nil
	}
	var result any
	switch method {
	case "initialize":
		result = map[string]any{
			"protocolVersion": mcpProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "filecodebox", "version": "1.0.0"},
		}
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = map[string]any{"tools": s.mcpToolDefinitions()}
	case "tools/call":
		params, pok := msgMap["params"].(map[string]any)
		if !pok {
			writeJSON(w, http.StatusOK, jsonrpcError(requestID, -32602, "Invalid params"))
			return nil
		}
		toolName, nok := params["name"].(string)
		if !nok {
			writeJSON(w, http.StatusOK, jsonrpcError(requestID, -32602, "Invalid params"))
			return nil
		}
		arguments := map[string]any{}
		if rawArgs, exists := params["arguments"]; exists && rawArgs != nil {
			am, aok := rawArgs.(map[string]any)
			if !aok {
				writeJSON(w, http.StatusOK, jsonrpcError(requestID, -32602, "Invalid params"))
				return nil
			}
			arguments = am
		}
		toolValue, terr := s.callMCPTool(r, toolName, arguments)
		if terr != nil {
			var mf *mcpToolFailure
			if errors.As(terr, &mf) {
				if mf.authStatus != 0 {
					code := -32003
					if mf.authStatus == 401 {
						code = -32001
					}
					writeJSON(w, mf.authStatus, jsonrpcError(requestID, code, mf.authDetail))
					return nil
				}
				if mf.lookup {
					writeJSON(w, http.StatusOK, jsonrpcError(requestID, -32602, mf.message))
					return nil
				}
				result = map[string]any{
					"content": []map[string]any{{"type": "text", "text": mf.message}}, "isError": true,
				}
				break
			}
			var ae *apperr.Error
			if errors.As(terr, &ae) {
				msg := oauthErrorText(terr)
				result = map[string]any{
					"content": []map[string]any{{"type": "text", "text": msg}}, "isError": true,
				}
				break
			}
			writeJSON(w, http.StatusInternalServerError, jsonrpcError(requestID, -32003, "Internal error"))
			return nil
		}
		result = map[string]any{
			"content":           []map[string]any{{"type": "text", "text": marshalNoEscape(toolValue)}},
			"structuredContent": toolValue,
		}
	default:
		writeJSON(w, http.StatusOK, jsonrpcError(requestID, -32601, "Method not found"))
		return nil
	}
	w.Header().Set("MCP-Protocol-Version", mcpProtocolVersion)
	writeJSON(w, http.StatusOK, jsonrpcResult(requestID, result))
	return nil
}
