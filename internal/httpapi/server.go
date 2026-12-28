// Package httpapi wires HTTP routes, middleware and transport concerns around
// the framework-independent service layer.
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/logger"
	"github.com/qingyu-org/Share/internal/security"
	"github.com/qingyu-org/Share/internal/service"
	"github.com/qingyu-org/Share/internal/storage"
)

type Server struct {
	App        *service.App
	BaseDir    string
	ConsoleDir string
	ThemesDir  string
	Router     chi.Router

	refreshMu   sync.Mutex
	lastRefresh time.Time
}

func NewServer(app *service.App, baseDir string) *Server {
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		absBase = baseDir
	}
	s := &Server{
		App:        app,
		BaseDir:    absBase,
		ConsoleDir: filepath.Join(absBase, "console"),
		ThemesDir:  filepath.Join(absBase, "themes"),
	}
	s.Router = s.buildRouter()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Router.ServeHTTP(w, r)
}

type handlerFunc func(http.ResponseWriter, *http.Request) error

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(p []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(p)
	s.bytes += n
	return n, err
}

func (s *Server) buildRouter() chi.Router {
	r := chi.NewRouter()
	r.Use(stripTrailingSlashMiddleware)
	r.Use(s.recoverMiddleware)
	r.Use(s.commonMiddleware)
	r.Use(s.setupGateMiddleware)
	r.Use(s.ipBlacklistMiddleware)
	r.Use(s.csrfMiddleware)

	r.NotFound(s.notFound)
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"detail": "Method Not Allowed"})
	})

	s.registerPages(r)
	s.registerShare(r)
	s.registerChunk(r)
	s.registerPresign(r, "/presign")
	s.registerPresign(r, "/api/presign")
	s.registerAuth(r)
	s.registerUser(r)
	s.registerAdmin(r)
	r.Post("/mcp", s.wrap(s.handleMCP))
	return r
}

func stripTrailingSlashMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) > 1 && strings.HasSuffix(r.URL.Path, "/") {
			r.URL.Path = strings.TrimRight(r.URL.Path, "/")
			if r.URL.Path == "" {
				r.URL.Path = "/"
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.Errorf("请求处理异常 %s %s: %v", r.Method, r.URL.Path, rec)
				writeJSON(w, http.StatusInternalServerError, map[string]any{"detail": "Internal Server Error"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) commonMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		applyCORSHeaders(rec.Header(), r)
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			rec.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			rec.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, Origin, X-Requested-With")
			rec.Header().Set("Access-Control-Max-Age", "600")
			rec.WriteHeader(http.StatusNoContent)
			return
		}
		start := time.Now()
		nonce := ""
		csp := ""
		if r.URL.Path == "/console" || r.URL.Path == "/console/" {
			nonce = newCSPNonce()
			snapshot := s.App.Cfg.All()
			r = r.WithContext(context.WithValue(r.Context(), cspNonceKey{}, nonce))
			r = r.WithContext(context.WithValue(r.Context(), configSnapshotKey{}, snapshot))
			csp = s.consoleCSP(nonce, snapshot, isSafeConsoleRequest(r))
		}
		applySecurityHeaders(rec.Header(), r, csp)
		defer func() {
			if logger.AccessLogEnabled() {
				status := rec.status
				if status == 0 {
					status = http.StatusOK
				}
				logger.Infof(`%s "%s %s HTTP/%s" %d`, s.clientIP(r), r.Method, r.URL.RequestURI(), r.Proto, status)
				_ = start
			}
		}()
		next.ServeHTTP(rec, r)
	})
}

func applyCORSHeaders(h http.Header, r *http.Request) {
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, Origin, X-Requested-With")
	h.Set("Access-Control-Expose-Headers", "Content-Disposition, Content-Length, MCP-Protocol-Version")
}

type cspNonceKey struct{}

type configSnapshotKey struct{}

func isSafeConsoleRequest(r *http.Request) bool {
	value := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("safe")))
	return value == "1" || value == "true" || value == "yes"
}

// requestConfig returns the per-request settings snapshot captured alongside
// the CSP decision, so HTML and headers are generated from one consistent view.
func (s *Server) requestConfig(r *http.Request) map[string]any {
	if cfg, ok := r.Context().Value(configSnapshotKey{}).(map[string]any); ok {
		return cfg
	}
	return s.App.Cfg.All()
}

func newCSPNonce() string {
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

func urlOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func addUnique(list []string, values ...string) []string {
	seen := map[string]bool{}
	for _, item := range list {
		seen[item] = true
	}
	for _, value := range values {
		if value != "" && !seen[value] {
			seen[value] = true
			list = append(list, value)
		}
	}
	return list
}

func (s *Server) consoleCSP(nonce string, cfg map[string]any, safeMode bool) string {
	script := []string{"'self'"}
	if nonce != "" {
		script = append(script, "'nonce-"+nonce+"'")
	}
	connect := []string{"'self'"}
	frame := []string{"'self'", "blob:"}
	style := []string{"'self'", "'unsafe-inline'"}
	font := []string{"'self'", "data:"}
	if !safeMode && strings.TrimSpace(cfgString(cfg, "custom_css")) != "" {
		// Custom CSS may import remote stylesheets or load webfonts. Scripts and
		// connections stay same-origin; only style/font sources are relaxed.
		style = addUnique(style, "https:")
		font = addUnique(font, "https:")
	}
	captchaEnabled := config.BoolValue(cfg["captcha_enabled"])
	provider := strings.ToLower(strings.TrimSpace(cfgString(cfg, "captcha_provider")))
	if provider != service.CaptchaProviderGeetest {
		provider = service.CaptchaProviderCap
	}
	configured := false
	if provider == service.CaptchaProviderCap {
		configured = strings.TrimSpace(cfgString(cfg, "cap_api_endpoint")) != "" && strings.TrimSpace(cfgString(cfg, "cap_secret")) != ""
	} else {
		configured = strings.TrimSpace(cfgString(cfg, "geetest_captcha_id")) != "" && strings.TrimSpace(cfgString(cfg, "geetest_captcha_key")) != ""
	}
	if captchaEnabled && configured {
		if provider == service.CaptchaProviderCap {
			script = addUnique(script, "'wasm-unsafe-eval'")
			widgetScript := strings.TrimSpace(cfgString(cfg, "cap_widget_script"))
			if widgetScript == "" {
				widgetScript = "https://cdn.jsdelivr.net/npm/cap-widget@0.1.69"
			}
			endpoint := strings.TrimSpace(cfgString(cfg, "cap_api_endpoint"))
			if endpoint != "" && !strings.HasSuffix(endpoint, "/") {
				endpoint += "/"
			}
			wasmURL := strings.TrimSpace(cfgString(cfg, "cap_wasm_url"))
			if wasmURL == "" {
				wasmURL = config.DefaultCapWasmURL
			}
			hashwxURL := strings.TrimSpace(cfgString(cfg, "cap_hashwx_url"))
			if hashwxURL == "" {
				hashwxURL = config.DefaultCapHashwxURL
			}
			if origin := urlOrigin(widgetScript); origin != "" {
				script = addUnique(script, origin)
				connect = addUnique(connect, origin)
			}
			if origin := urlOrigin(endpoint); origin != "" {
				connect = addUnique(connect, origin)
			}
			if origin := urlOrigin(wasmURL); origin != "" {
				connect = addUnique(connect, origin)
			}
			if origin := urlOrigin(hashwxURL); origin != "" {
				connect = addUnique(connect, origin)
			}
			if wasmURL == "" || hashwxURL == "" {
				script = addUnique(script, "https://cdn.jsdelivr.net")
				connect = addUnique(connect, "https://cdn.jsdelivr.net")
			}
		} else {
			script = addUnique(script, "https://*.geetest.com")
			connect = addUnique(connect, "https://*.geetest.com")
			frame = addUnique(frame, "https://*.geetest.com")
		}
	}
	return fmt.Sprintf("default-src 'self'; script-src %s; worker-src 'self' blob:; style-src %s; img-src 'self' data: blob: https:; font-src %s; connect-src %s; frame-src %s; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
		strings.Join(script, " "), strings.Join(style, " "), strings.Join(font, " "), strings.Join(connect, " "), strings.Join(frame, " "))
}

func applySecurityHeaders(h http.Header, r *http.Request, csp string) {
	if h.Get("X-Content-Type-Options") == "" {
		h.Set("X-Content-Type-Options", "nosniff")
	}
	if h.Get("Referrer-Policy") == "" {
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	}
	if h.Get("Permissions-Policy") == "" {
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	}
	path := r.URL.Path
	if path == "/console" || strings.HasPrefix(path, "/console/") {
		if h.Get("Content-Security-Policy") == "" && csp != "" {
			h.Set("Content-Security-Policy", csp)
		}
		if h.Get("X-Frame-Options") == "" {
			h.Set("X-Frame-Options", "DENY")
		}
	} else if h.Get("X-Frame-Options") == "" {
		h.Set("X-Frame-Options", "SAMEORIGIN")
	}
}

func isSetupPath(p string) bool {
	return strings.TrimRight(p, "/") == "/setup"
}

// isSetupStaticAsset lets the setup page load console assets (favicon, icon)
// before initialization while still showing the setup page for console/index
// HTML navigations.
func isSetupStaticAsset(p string) bool {
	clean := strings.TrimRight(p, "/")
	if clean == "/console" {
		return false
	}
	return strings.HasPrefix(clean, "/console/") || strings.HasPrefix(clean, "/assets/")
}

func wantsHTMLResponse(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	accept := r.Header.Get("Accept")
	return accept == "" || strings.Contains(accept, "text/html") || strings.Contains(accept, "*/*")
}

func (s *Server) refreshSettings() {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	if time.Since(s.lastRefresh) < 2*time.Second {
		return
	}
	if err := s.App.RefreshSettings(context.Background(), false); err != nil {
		logger.Warnf("刷新配置失败: %v", err)
	}
	s.lastRefresh = time.Now()
}

func (s *Server) setupGateMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.refreshSettings()
		path := strings.TrimRight(r.URL.Path, "/")
		if path == "" {
			path = "/"
		}
		if !s.App.IsRuntimeInitialized() && !isSetupPath(r.URL.Path) && path != "/health" && !isSetupStaticAsset(r.URL.Path) {
			if wantsHTMLResponse(r) {
				html, err := s.App.SetupPageHTML("", nil)
				if err == nil {
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					w.Header().Set("Cache-Control", "no-store")
					w.WriteHeader(http.StatusOK)
					_, _ = io.WriteString(w, html)
					return
				}
			}
			writeJSON(w, http.StatusPreconditionRequired, map[string]any{
				"code": 428, "message": "系统未初始化，请先完成初始化", "msg": "系统未初始化，请先完成初始化",
				"detail": map[string]any{"setup": "/setup"},
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

var unsafeMethods = map[string]bool{http.MethodPost: true, http.MethodPut: true, http.MethodPatch: true, http.MethodDelete: true}

func (s *Server) ipBlacklistMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			next.ServeHTTP(w, r)
			return
		}
		ip := s.clientIP(r)
		entry, err := s.App.CheckIPBlacklisted(ip)
		if err != nil || entry == nil {
			next.ServeHTTP(w, r)
			return
		}
		detail := "您的 IP 已被限制访问"
		if entry.ExpiresAt != nil {
			remaining := int64(time.Until(*entry.ExpiresAt).Seconds())
			if remaining < 0 {
				remaining = 0
			}
			w.Header().Set("Retry-After", strconv.FormatInt(remaining, 10))
			detail = "您的 IP 已被暂时限制访问，请稍后再试"
		}
		writeJSON(w, http.StatusForbidden, map[string]any{
			"code": 403, "message": "IP 已被限制访问", "detail": detail,
		})
	})
}

func (s *Server) csrfMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unsafeMethods[r.Method] && r.Header.Get("Authorization") == "" {
			if _, err := r.Cookie(service.SessionCookie); err == nil {
				secFetch := r.Header.Get("Sec-Fetch-Site")
				if secFetch == "same-origin" {
					next.ServeHTTP(w, r)
					return
				}
				if secFetch == "cross-site" {
					writeJSON(w, http.StatusForbidden, map[string]any{"detail": "跨站请求被拒绝"})
					return
				}
				if origin := r.Header.Get("Origin"); origin != "" {
					allowed := map[string]bool{}
					if host := r.Host; host != "" {
						allowed[host] = true
					}
					if fh := r.Header.Get("X-Forwarded-Host"); fh != "" {
						allowed[strings.TrimSpace(strings.Split(fh, ",")[0])] = true
					}
					if configured := strings.TrimSpace(s.App.Cfg.String("public_url")); configured != "" {
						if u, err := url.Parse(configured); err == nil {
							allowed[u.Host] = true
						}
					}
					originHost := ""
					if u, err := url.Parse(origin); err == nil {
						originHost = u.Host
					}
					if !allowed[originHost] {
						writeJSON(w, http.StatusForbidden, map[string]any{"detail": "跨站请求被拒绝"})
						return
					}
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ---- helpers ---------------------------------------------------------------

func (s *Server) wrap(h handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			s.renderError(w, r, err)
		}
	}
}

func (s *Server) renderError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apperr.Error
	if errors.As(err, &ae) {
		writeJSON(w, ae.Status, map[string]any{"detail": ae.Detail})
		return
	}
	if errors.Is(err, context.Canceled) {
		return
	}
	logger.Errorf("请求错误 %s %s: %v", r.Method, r.URL.Path, err)
	writeJSON(w, http.StatusInternalServerError, map[string]any{"detail": "Internal Server Error"})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

func ok(w http.ResponseWriter, detail any) error {
	writeJSON(w, http.StatusOK, map[string]any{"code": 200, "message": "ok", "detail": detail})
	return nil
}

func okCode(w http.ResponseWriter, code int, detail any) error {
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "message": "ok", "detail": detail})
	return nil
}

func (s *Server) route(r chi.Router, method, path string, h handlerFunc) {
	r.Method(method, path, s.wrap(h))
	if strings.HasSuffix(path, "/") && path != "/" {
		r.Method(method, strings.TrimSuffix(path, "/"), s.wrap(h))
	}
}

func (s *Server) headersMap(r *http.Request) map[string]string {
	out := make(map[string]string, 16)
	for k, vals := range r.Header {
		if len(vals) > 0 {
			out[k] = vals[0]
		}
	}
	if _, ok := out["Host"]; !ok && r.Host != "" {
		out["Host"] = r.Host
	}
	return out
}

func (s *Server) clientIP(r *http.Request) string {
	trusted := s.App.Cfg.Strings("trusted_proxies")
	return security.GetClientIP(r.RemoteAddr, s.headersMap(r), trusted, os.Getenv("FORWARDED_ALLOW_IPS"))
}

func (s *Server) requestMeta(r *http.Request) (ip, region, ua string) {
	ip = s.clientIP(r)
	region = s.App.LookupRegion(ip)
	ua = r.Header.Get("User-Agent")
	return
}

func (s *Server) recordIPFailure(r *http.Request, kind, detail string) {
	s.App.RecordIPFailure(s.clientIP(r), kind, detail)
}

func (s *Server) checkLimit(r *http.Request, name string) (string, error) {
	ip := s.clientIP(r)
	if !s.App.Limiter(name).Check(ip) {
		if s.App.CaptchaEnabled() {
			return ip, apperr.New(423, apperr.DetailMap(
				"CAPTCHA_REQUIRED",
				"操作过于频繁，请完成一次人机验证后继续",
				map[string]any{"provider": s.App.CaptchaProvider(), "scope": name},
			))
		}
		return ip, apperr.New(423, "请求次数过多，请稍后再试")
	}
	return ip, nil
}

func (s *Server) hitLimit(r *http.Request, name string) (string, error) {
	ip, err := s.checkLimit(r, name)
	if err != nil {
		return ip, err
	}
	s.App.Limiter(name).Add(ip)
	return ip, nil
}

func tokenFromRequest(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if len(auth) >= 7 && strings.EqualFold(auth[:7], "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	if c, err := r.Cookie(service.SessionCookie); err == nil {
		return c.Value
	}
	return ""
}

func bearerToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if len(auth) >= 7 && strings.EqualFold(auth[:7], "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return ""
}

func (s *Server) resolveActor(r *http.Request) (*service.Actor, error) {
	ip, region, _ := s.requestMeta(r)
	return s.App.ResolveActor(tokenFromRequest(r), ip, region)
}

func (s *Server) requiredActor(r *http.Request) (*service.Actor, error) {
	ip, region, _ := s.requestMeta(r)
	return s.App.RequiredActor(tokenFromRequest(r), ip, region, r.URL.Path)
}

func (s *Server) shareActor(r *http.Request) (*service.Actor, error) {
	ip, region, _ := s.requestMeta(r)
	return s.App.ShareRequiredLogin(tokenFromRequest(r), ip, region)
}

func (s *Server) downloadActor(r *http.Request) (*service.Actor, error) {
	ip, region, _ := s.requestMeta(r)
	return s.App.DownloadActor(tokenFromRequest(r), ip, region)
}

func (s *Server) adminActor(r *http.Request) (*service.Actor, error) {
	actor, err := s.resolveActor(r)
	if err != nil {
		return nil, err
	}
	if actor == nil || !actor.IsAdmin {
		return nil, apperr.Unauthorized("未授权或授权校验失败")
	}
	if actor.PasswordSetupRequired() {
		return nil, service.PasswordSetupError()
	}
	return actor, nil
}

func requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	forwarded := r.Header.Get("X-Forwarded-Proto")
	if forwarded != "" {
		return strings.TrimSpace(strings.Split(forwarded, ",")[0]) == "https"
	}
	return false
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, maxAge int) {
	if maxAge < 1 {
		maxAge = 1
	}
	//nolint:gosec // Secure is derived from the request scheme; HttpOnly and SameSite are set.
	http.SetCookie(w, &http.Cookie{
		Name: service.SessionCookie, Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: requestIsHTTPS(r),
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	//nolint:gosec // Secure is derived from the request scheme; HttpOnly and SameSite are set.
	http.SetCookie(w, &http.Cookie{
		Name: service.SessionCookie, Value: "", Path: "/", MaxAge: -1, Expires: time.Unix(0, 0),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: requestIsHTTPS(r),
	})
}

func setOAuthStateCookie(w http.ResponseWriter, r *http.Request, state string) {
	//nolint:gosec // Secure is derived from the request scheme; HttpOnly and SameSite are set.
	http.SetCookie(w, &http.Cookie{
		Name: service.OAuthStateCookie, Value: state, Path: "/auth/oauth", MaxAge: 900,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: requestIsHTTPS(r),
	})
}

func clearOAuthStateCookie(w http.ResponseWriter) {
	//nolint:gosec // Secure is derived from the request scheme; HttpOnly and SameSite are set.
	http.SetCookie(w, &http.Cookie{
		Name: service.OAuthStateCookie, Value: "", Path: "/auth/oauth", MaxAge: -1, Expires: time.Unix(0, 0),
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

func decodeJSONBody(r *http.Request, out any) error {
	body := io.LimitReader(r.Body, 8*1024*1024)
	dec := json.NewDecoder(body)
	if err := dec.Decode(out); err != nil {
		return apperr.BadRequest("请求体格式错误")
	}
	return nil
}

func decodeBodyMap(r *http.Request) (map[string]any, error) {
	data := map[string]any{}
	if err := decodeJSONBody(r, &data); err != nil {
		return nil, err
	}
	if data == nil {
		data = map[string]any{}
	}
	return data, nil
}

func parseBodyModel(r *http.Request) (map[string]any, error) {
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/x-www-form-urlencoded") {
		if err := r.ParseForm(); err != nil {
			return nil, apperr.BadRequest("请求体格式错误")
		}
		out := map[string]any{}
		for k, vals := range r.PostForm {
			if len(vals) > 0 {
				out[k] = vals[len(vals)-1]
			}
		}
		return out, nil
	}
	if strings.Contains(ct, "multipart/form-data") {
		// File parts spill to disk at 1 MiB; the total body is capped below.
		r.Body = http.MaxBytesReader(nil, r.Body, (1<<20)+multipartOverheadAllowance)
		//nolint:gosec // File parts spill to disk at 1 MiB; r.Body is capped by MaxBytesReader above.
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
			return nil, multipartParseError(err)
		}
		out := map[string]any{}
		if r.MultipartForm != nil {
			defer func() { _ = r.MultipartForm.RemoveAll() }()
			for k, vals := range r.MultipartForm.Value {
				if len(vals) > 0 {
					out[k] = vals[len(vals)-1]
				}
			}
		}
		return out, nil
	}
	return decodeBodyMap(r)
}

func validationError(loc, msg, typ string) error {
	return apperr.New(422, []map[string]any{{"loc": []string{"body", loc}, "msg": msg, "type": typ}})
}

func requireString(data map[string]any, key string) (string, error) {
	v, ok := data[key]
	if !ok || v == nil {
		return "", validationError(key, "Field required", "missing")
	}
	switch t := v.(type) {
	case string:
		return t, nil
	default:
		return fmt.Sprint(t), nil
	}
}

func requireInt64(data map[string]any, key string) (int64, error) {
	v, ok := data[key]
	if !ok || v == nil {
		return 0, validationError(key, "Field required", "missing")
	}
	switch t := v.(type) {
	case float64:
		if t != float64(int64(t)) {
			return 0, validationError(key, "Input should be a valid integer", "int_parsing")
		}
		return int64(t), nil
	case int:
		return int64(t), nil
	case int64:
		return t, nil
	case json.Number:
		n, err := t.Int64()
		if err != nil {
			return 0, validationError(key, "Input should be a valid integer", "int_parsing")
		}
		return n, nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		if err != nil {
			return 0, validationError(key, "Input should be a valid integer", "int_parsing")
		}
		return n, nil
	default:
		return 0, validationError(key, "Input should be a valid integer", "int_parsing")
	}
}

func optionalInt64(data map[string]any, key string) (int64, bool, error) {
	v, ok := data[key]
	if !ok || v == nil {
		return 0, false, nil
	}
	n, err := requireInt64(map[string]any{key: v}, key)
	return n, err == nil, err
}

func stringField(data map[string]any, key, def string) string {
	if v, ok := data[key]; ok && v != nil {
		return fmt.Sprint(v)
	}
	return def
}

const multipartOverheadAllowance int64 = 1 << 20

func multipartBodyLimit(contentLimit int64) int64 {
	if contentLimit < 0 {
		contentLimit = 0
	}
	return contentLimit + multipartOverheadAllowance
}

func multipartParseError(err error) error {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return apperr.New(http.StatusRequestEntityTooLarge, "上传内容超过大小限制")
	}
	return apperr.BadRequest("请求体格式错误")
}

// parseMultipartForm enforces a total request-body cap (including bodies
// without Content-Length) before multipart file parts can consume disk.
func (s *Server) parseMultipartForm(w http.ResponseWriter, r *http.Request, maxMemory, maxBody int64) (*multipart.Form, error) {
	ct := r.Header.Get("Content-Type")
	if !strings.Contains(strings.ToLower(ct), "multipart/form-data") {
		return nil, apperr.New(422, []map[string]any{{"loc": []string{"body", "file"}, "msg": "Field required", "type": "missing"}})
	}
	if maxBody >= 0 {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	}
	//nolint:gosec // maxMemory bounds in-memory fields; maxBody bounds total bytes and callers defer form.RemoveAll().
	if err := r.ParseMultipartForm(maxMemory); err != nil {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
		return nil, multipartParseError(err)
	}
	return r.MultipartForm, nil
}

func formFile(form *multipart.Form, key string) (multipart.File, *multipart.FileHeader, error) {
	if form == nil || len(form.File[key]) == 0 {
		return nil, nil, apperr.New(422, []map[string]any{{"loc": []string{"body", key}, "msg": "Field required", "type": "missing"}})
	}
	fh := form.File[key][0]
	f, err := fh.Open()
	if err != nil {
		return nil, nil, apperr.BadRequest("请求体格式错误")
	}
	return f, fh, nil
}

func formString(form *multipart.Form, key, def string) string {
	if form == nil {
		return def
	}
	if vals := form.Value[key]; len(vals) > 0 {
		return vals[len(vals)-1]
	}
	return def
}

// serveDownload writes a Storage Download to the response, honoring ranges for
// local files via http.ServeContent.
func closeDownload(dl *storage.Download) {
	if dl != nil && dl.File != nil {
		_ = dl.File.Close()
		dl.File = nil
	}
}

func serveDownload(w http.ResponseWriter, r *http.Request, dl *storage.Download) error {
	if dl == nil {
		return apperr.Internal("下载数据缺失")
	}
	defer closeDownload(dl)
	for k, v := range dl.Headers {
		if strings.EqualFold(k, "Content-Length") {
			continue
		}
		w.Header().Set(k, v)
	}
	mediaType := dl.MediaType
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", mediaType)
	if dl.File != nil {
		st, err := dl.File.Stat()
		if err != nil || !st.Mode().IsRegular() {
			return apperr.NotFound("文件已过期删除")
		}
		http.ServeContent(w, r, dl.Filename, st.ModTime(), dl.File)
		return nil
	}
	if dl.Path != "" {
		//nolint:gosec // dl.Path is produced by the storage layer after path containment checks.
		f, err := os.Open(dl.Path)
		if err != nil {
			return apperr.NotFound("文件已过期删除")
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return apperr.NotFound("文件已过期删除")
		}
		http.ServeContent(w, r, dl.Filename, st.ModTime(), f)
		return nil
	}
	if dl.Content != nil {
		if _, ok := dl.Headers["Content-Length"]; !ok {
			w.Header().Set("Content-Length", strconv.Itoa(len(dl.Content)))
		}
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			//nolint:gosec // dl.Content is stored file data served with the upload content type.
			_, _ = w.Write(dl.Content)
		}
		return nil
	}
	if dl.Stream != nil {
		rc, err := dl.Stream()
		if err != nil {
			return err
		}
		defer rc.Close()
		if cl, ok := dl.Headers["Content-Length"]; ok {
			w.Header().Set("Content-Length", cl)
		}
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = io.Copy(w, rc)
		}
		return nil
	}
	return apperr.Internal("下载数据缺失")
}

func attachmentHeaders(filename string, size *int64) map[string]string {
	return storage.BuildAttachmentHeaders(filename, size)
}

func writeTextAttachment(w http.ResponseWriter, r *http.Request, text, filename string) error {
	size := int64(len([]byte(text)))
	for k, v := range attachmentHeaders(filename, &size) {
		w.Header().Set(k, v)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, text)
	}
	return nil
}
