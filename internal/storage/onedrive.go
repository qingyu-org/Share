package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/security"
)

type OneDrive struct {
	domain   string
	clientID string
	username string
	password string
	rootPath string
	proxy    bool
	client   *http.Client
	proxyURL func(string) string

	mu          sync.Mutex
	accessToken string
	tokenExpiry time.Time
}

func NewOneDrive(settings *config.Settings, proxyURL func(string) string) *OneDrive {
	return &OneDrive{
		domain:   settings.String("onedrive_domain"),
		clientID: settings.String("onedrive_client_id"),
		username: settings.String("onedrive_username"),
		password: settings.String("onedrive_password"),
		rootPath: strings.Trim(settings.String("onedrive_root_path"), "/"),
		proxy:    settings.Bool("onedrive_proxy"),
		client:   &http.Client{Timeout: 180 * time.Second},
		proxyURL: proxyURL,
	}
}

func (o *OneDrive) token(ctx context.Context) (string, error) {
	o.mu.Lock()
	if o.accessToken != "" && time.Now().Before(o.tokenExpiry.Add(-30*time.Second)) {
		t := o.accessToken
		o.mu.Unlock()
		return t, nil
	}
	o.mu.Unlock()
	authority := "https://login.microsoftonline.com/" + o.domain + "/oauth2/v2.0/token"
	form := url.Values{}
	form.Set("client_id", o.clientID)
	form.Set("grant_type", "password")
	form.Set("username", o.username)
	form.Set("password", o.password)
	form.Set("scope", "https://graph.microsoft.com/.default")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, authority, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := o.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("OneDrive 获取令牌失败: HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.AccessToken == "" {
		return "", fmt.Errorf("OneDrive 令牌响应无效")
	}
	if parsed.ExpiresIn <= 0 {
		parsed.ExpiresIn = 3600
	}
	o.mu.Lock()
	o.accessToken = parsed.AccessToken
	o.tokenExpiry = time.Now().Add(time.Duration(parsed.ExpiresIn) * time.Second)
	o.mu.Unlock()
	return parsed.AccessToken, nil
}

func (o *OneDrive) fullPath(rel string) string {
	rel = strings.Trim(strings.ReplaceAll(rel, "\\", "/"), "/")
	if o.rootPath == "" {
		return rel
	}
	if rel == "" {
		return o.rootPath
	}
	return o.rootPath + "/" + rel
}

func (o *OneDrive) itemPath(rel string) string {
	full := o.fullPath(rel)
	if full == "" {
		return "/me/drive/root"
	}
	return "/me/drive/root:/" + strings.TrimLeft(full, "/") + ":"
}

func (o *OneDrive) do(ctx context.Context, method, apiURL string, body io.Reader, contentType string) (*http.Response, error) {
	tok, err := o.token(ctx)
	if err != nil {
		return nil, apperr.Unavailable("OneDrive 验证失败: " + err.Error())
	}
	req, err := http.NewRequestWithContext(ctx, method, apiURL, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, apperr.Unavailable("OneDrive 连接异常: " + err.Error())
	}
	if resp.StatusCode == 401 {
		_ = resp.Body.Close()
		o.mu.Lock()
		o.accessToken = ""
		o.mu.Unlock()
		tok, err = o.token(ctx)
		if err != nil {
			return nil, apperr.Unavailable("OneDrive 验证失败: " + err.Error())
		}
		if body != nil {
			if seeker, ok := body.(io.Seeker); ok {
				_, _ = seeker.Seek(0, io.SeekStart)
			}
		}
		req, err = http.NewRequestWithContext(ctx, method, apiURL, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		return o.client.Do(req)
	}
	return resp, nil
}

func graphBase() string { return "https://graph.microsoft.com/v1.0" }

func (o *OneDrive) ensureDir(ctx context.Context, dirRel string) error {
	dir := strings.Trim(strings.ReplaceAll(dirRel, "\\", "/"), "/")
	if dir == "" {
		return nil
	}
	full := o.fullPath(dir)
	parts := strings.Split(full, "/")
	current := ""
	for _, part := range parts {
		if part == "" {
			continue
		}
		var endpoint string
		if current == "" {
			endpoint = graphBase() + "/me/drive/root/children"
		} else {
			endpoint = graphBase() + "/me/drive/root:/" + current + ":/children"
		}
		payload, _ := json.Marshal(map[string]any{
			"name":                              part,
			"folder":                            map[string]any{},
			"@microsoft.graph.conflictBehavior": "fail",
		})
		resp, err := o.do(ctx, http.MethodPost, endpoint, bytes.NewReader(payload), "application/json")
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 && resp.StatusCode != 201 && resp.StatusCode != 409 {
			return apperr.New(resp.StatusCode, fmt.Sprintf("OneDrive 创建目录失败: HTTP %d", resp.StatusCode))
		}
		if current == "" {
			current = part
		} else {
			current += "/" + part
		}
	}
	return nil
}

func (o *OneDrive) uploadFile(ctx context.Context, r io.Reader, relPath, contentType string) error {
	relPath = strings.ReplaceAll(relPath, "\\", "/")
	dir := parentDir(relPath)
	name := security.SanitizeFilename(baseName(relPath))
	// itemPath applies rootPath once; keep relPath relative to the root here.
	key := strings.TrimLeft(strings.TrimSuffix(dir+"/"+name, "/"), "/")
	if err := o.ensureDir(ctx, dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "fcb-onedrive-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	size, err := io.Copy(tmp, readerWithContext(ctx, r))
	if err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if size == 0 {
		f, err := os.Open(tmpName)
		if err != nil {
			return err
		}
		defer f.Close()
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		resp, err := o.do(ctx, http.MethodPut, graphBase()+o.itemPath(key)+"/content", f, contentType)
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return apperr.New(resp.StatusCode, fmt.Sprintf("OneDrive 上传失败: HTTP %d", resp.StatusCode))
		}
		return nil
	}
	sessionPayload := []byte(`{"item":{"@microsoft.graph.conflictBehavior":"replace"}}`)
	resp, err := o.do(ctx, http.MethodPost, graphBase()+o.itemPath(key)+"/createUploadSession", bytes.NewReader(sessionPayload), "application/json")
	if err != nil {
		return err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return apperr.New(resp.StatusCode, fmt.Sprintf("OneDrive 创建上传会话失败: HTTP %d %s", resp.StatusCode, truncateString(string(body), 200)))
	}
	var session struct {
		UploadURL string `json:"uploadUrl"`
	}
	if err := json.Unmarshal(body, &session); err != nil || session.UploadURL == "" {
		return fmt.Errorf("OneDrive 上传会话响应无效")
	}
	f, err := os.Open(tmpName)
	if err != nil {
		return err
	}
	defer f.Close()
	const chunkSize = 4 * 1024 * 1024
	buf := make([]byte, chunkSize)
	var offset int64
	for offset < size {
		n, rerr := f.Read(buf)
		if n == 0 {
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				return rerr
			}
			continue
		}
		end := offset + int64(n) - 1
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, session.UploadURL, bytes.NewReader(buf[:n]))
		if err != nil {
			return err
		}
		req.ContentLength = int64(n)
		req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, end, size))
		uresp, err := o.client.Do(req)
		if err != nil {
			return apperr.Unavailable("OneDrive 上传异常: " + err.Error())
		}
		ubody, _ := io.ReadAll(io.LimitReader(uresp.Body, 1<<20))
		_ = uresp.Body.Close()
		if uresp.StatusCode != 200 && uresp.StatusCode != 201 && uresp.StatusCode != 202 {
			return apperr.New(uresp.StatusCode, fmt.Sprintf("OneDrive 分片上传失败: HTTP %d %s", uresp.StatusCode, truncateString(string(ubody), 200)))
		}
		offset += int64(n)
	}
	return nil
}

func (o *OneDrive) SaveFile(ctx context.Context, r io.Reader, savePath, contentType string) error {
	return o.uploadFile(ctx, r, savePath, contentType)
}

func (o *OneDrive) DeleteFile(ctx context.Context, ref FileRef) error {
	resp, err := o.do(ctx, http.MethodDelete, graphBase()+o.itemPath(ref.Key()), nil, "")
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode == 404 {
		return apperr.NotFound("文件已过期删除")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return apperr.New(resp.StatusCode, fmt.Sprintf("OneDrive 删除失败: HTTP %d", resp.StatusCode))
	}
	return nil
}

var sharePointRe = regexp.MustCompile(`https://([^/]+)\.sharepoint\.com`)
var personalRe = regexp.MustCompile(`personal/([^/]+)/`)

func convertShareLink(link string) string {
	p1 := sharePointRe.FindStringSubmatch(link)
	p2 := personalRe.FindStringSubmatch(link)
	if len(p1) < 2 || len(p2) < 2 {
		return link
	}
	rest := strings.TrimPrefix(link, "https://"+p1[1]+".sharepoint.com/personal/"+p2[1]+"/")
	return fmt.Sprintf("https://%s.sharepoint.com/personal/%s/_layouts/52/download.aspx?share=%s", p1[1], p2[1], rest)
}

func (o *OneDrive) createLink(ctx context.Context, key string) (string, error) {
	payload := []byte(`{"type":"view","scope":"anonymous"}`)
	resp, err := o.do(ctx, http.MethodPost, graphBase()+o.itemPath(key)+"/createLink", bytes.NewReader(payload), "application/json")
	if err != nil {
		return "", err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if resp.StatusCode == 404 {
		return "", apperr.NotFound("文件已过期删除")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", apperr.New(resp.StatusCode, fmt.Sprintf("OneDrive 获取链接失败: HTTP %d", resp.StatusCode))
	}
	var parsed struct {
		Link struct {
			WebURL string `json:"webUrl"`
		} `json:"link"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.Link.WebURL == "" {
		return "", fmt.Errorf("OneDrive 链接响应无效")
	}
	return convertShareLink(parsed.Link.WebURL), nil
}

func (o *OneDrive) GetFileURL(ctx context.Context, ref FileRef) (string, error) {
	if o.proxy {
		return o.proxyURL(ref.Code), nil
	}
	return o.createLink(ctx, ref.Key())
}

func (o *OneDrive) GetFileResponse(ctx context.Context, ref FileRef) (*Download, error) {
	key := ref.Key()
	filename := ref.Prefix + ref.Suffix
	link, err := o.createLink(ctx, key)
	if err != nil {
		var ae *apperr.Error
		if errors.As(err, &ae) && ae.Status == 404 {
			return nil, apperr.NotFound("文件已过期删除")
		}
		return nil, apperr.Unavailable("服务代理下载异常，请稍后再试")
	}
	var contentLength *int64
	if hresp, err := o.client.Head(link); err == nil {
		if hresp.StatusCode == 200 {
			if cl := hresp.Header.Get("Content-Length"); cl != "" {
				if n, err := strconv.ParseInt(cl, 10, 64); err == nil {
					contentLength = &n
				}
			}
		}
		_ = hresp.Body.Close()
	}
	headers := BuildAttachmentHeaders(filename, contentLength)
	stream := func() (io.ReadCloser, error) {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, link, nil)
		if err != nil {
			return nil, err
		}
		gresp, err := o.client.Do(req)
		if err != nil {
			return nil, apperr.Unavailable("服务代理下载异常，请稍后再试")
		}
		if gresp.StatusCode != 200 {
			_ = gresp.Body.Close()
			return nil, apperr.New(gresp.StatusCode, fmt.Sprintf("从OneDrive获取文件失败: %d", gresp.StatusCode))
		}
		return gresp.Body, nil
	}
	return &Download{Filename: filename, Headers: headers, MediaType: "application/octet-stream", Stream: stream}, nil
}

func (o *OneDrive) SaveChunk(ctx context.Context, uploadID string, index int, data []byte, hash, savePath string) error {
	key := chunkPath(savePath, uploadID, index)
	return o.uploadFile(ctx, bytes.NewReader(data), key, "application/octet-stream")
}

func (o *OneDrive) SaveChunkStream(ctx context.Context, uploadID string, index int, r io.Reader, size int64, hash, savePath string) error {
	key := chunkPath(savePath, uploadID, index)
	return o.uploadFile(ctx, io.LimitReader(r, size), key, "application/octet-stream")
}

func (o *OneDrive) downloadBytes(ctx context.Context, key string) ([]byte, error) {
	resp, err := o.do(ctx, http.MethodGet, graphBase()+o.itemPath(key)+"/content", nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

func (o *OneDrive) MergeChunks(ctx context.Context, uploadID string, total int, chunkSize int64, savePath string, records map[int]ChunkRecord) (string, string, error) {
	tmp, err := os.CreateTemp("", "fcb-onedrive-merge-*")
	if err != nil {
		return "", "", err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	whole := sha256.New()
	for i := 0; i < total; i++ {
		rec, ok := records[i]
		if !ok {
			return "", "", fmt.Errorf("分片%d记录不存在", i)
		}
		data, err := o.downloadBytes(ctx, chunkPath(savePath, uploadID, i))
		if err != nil {
			return "", "", fmt.Errorf("分片%d文件不存在: %w", i, err)
		}
		if err := VerifyChunk(i, rec, data, whole); err != nil {
			return "", "", err
		}
		if _, err := tmp.Write(data); err != nil {
			return "", "", err
		}
	}
	if err := tmp.Close(); err != nil {
		return "", "", err
	}
	f, err := os.Open(tmpName)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	if err := o.uploadFile(ctx, f, savePath, "application/octet-stream"); err != nil {
		return "", "", err
	}
	return savePath, hex.EncodeToString(whole.Sum(nil)), nil
}

func (o *OneDrive) CleanChunks(ctx context.Context, uploadID, savePath string) error {
	key := chunkDir(savePath, uploadID)
	resp, err := o.do(ctx, http.MethodDelete, graphBase()+o.itemPath(key), nil, "")
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 200 || resp.StatusCode == 204 {
		return nil
	}
	return apperr.New(resp.StatusCode, fmt.Sprintf("OneDrive 清理分片失败: HTTP %d", resp.StatusCode))
}

func (o *OneDrive) metadata(ctx context.Context, key string) (int64, bool, error) {
	resp, err := o.do(ctx, http.MethodGet, graphBase()+o.itemPath(key), nil, "")
	if err != nil {
		return 0, false, err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if resp.StatusCode == 404 {
		return 0, false, nil
	}
	if resp.StatusCode != 200 {
		return 0, false, apperr.New(resp.StatusCode, fmt.Sprintf("OneDrive 查询失败: HTTP %d", resp.StatusCode))
	}
	var parsed struct {
		Size int64 `json:"size"`
	}
	_ = json.Unmarshal(body, &parsed)
	return parsed.Size, true, nil
}

func (o *OneDrive) FileExists(ctx context.Context, savePath string) (bool, error) {
	_, exists, err := o.metadata(ctx, savePath)
	return exists, err
}

func (o *OneDrive) GetFileSize(ctx context.Context, savePath string) (*int64, error) {
	size, exists, err := o.metadata(ctx, savePath)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, nil
	}
	return &size, nil
}

func (o *OneDrive) GeneratePresignedUploadURL(ctx context.Context, savePath string, expiresIn int) (string, error) {
	return "", nil
}
