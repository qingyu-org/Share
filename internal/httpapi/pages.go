package httpapi

import (
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/service"
)

var hashedAssetRe = regexp.MustCompile(`(?i)-[A-Za-z0-9_-]{8,}\.(?:js|mjs|css|map|woff2?|ttf|otf|eot|svg|png|jpe?g|gif|webp|avif|ico)$`)

func assetCacheControl(assetPath string) string {
	if hashedAssetRe.MatchString(assetPath) {
		return "public, max-age=31536000, immutable"
	}
	return "public, max-age=86400"
}

func (s *Server) registerPages(r chi.Router) {
	r.Get("/console", s.wrap(s.handleConsoleIndex))
	r.Get("/console/", s.wrap(s.handleConsoleIndex))
	r.Get("/console/*", s.wrap(s.handleConsoleAsset))

	s.route(r, http.MethodGet, "/setup", s.handleSetupPage)
	s.route(r, http.MethodPost, "/setup", s.handleSetupSubmit)

	r.Get("/assets/*", s.wrap(s.handleThemeAsset))
	r.Get("/", s.wrap(s.handleIndex))
	r.Post("/", s.wrap(s.handleLegacyConfig))
	r.Get("/robots.txt", s.wrap(s.handleRobots))
	r.Get("/api/v1/config", s.wrap(s.handlePublicConfig))
	r.Get("/health", s.wrap(s.handleHealth))
}

func (s *Server) handleConsoleIndex(w http.ResponseWriter, r *http.Request) error {
	indexFile := filepath.Join(s.ConsoleDir, "index.html")
	raw, err := os.ReadFile(indexFile)
	if err != nil {
		return apperr.NotFound("控制台资源不存在")
	}
	content := string(raw)
	if nonce, _ := r.Context().Value(cspNonceKey{}).(string); nonce != "" {
		themeBoot := `(function(){try{var m=localStorage.getItem('colorMode')||'system';var d=m==='dark'||(m!=='light'&&window.matchMedia&&window.matchMedia('(prefers-color-scheme: dark)').matches);document.documentElement.classList.toggle('dark',d);document.documentElement.classList.toggle('light',!d);}catch(e){}})();`
		injection := fmt.Sprintf(
			"  <script nonce=\"%s\">%swindow.CAP_SCRIPT_NONCE=%q;window.CAP_CSS_NONCE=%q;</script>\n",
			nonce, themeBoot, nonce, nonce,
		)
		if idx := strings.Index(strings.ToLower(content), "</head>"); idx >= 0 {
			content = content[:idx] + injection + content[idx:]
		}
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		//nolint:gosec // content is the static console HTML plus a generated CSP nonce.
		_, _ = io.WriteString(w, content)
	}
	return nil
}

func safeJoinUnder(root, rel string) (string, bool) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	cleaned := filepath.FromSlash(strings.ReplaceAll(rel, "\\", "/"))
	if filepath.IsAbs(cleaned) {
		return "", false
	}
	candidate := filepath.Join(absRoot, cleaned)
	abs, err := filepath.Abs(candidate)
	if err != nil {
		return "", false
	}
	if abs != absRoot && !strings.HasPrefix(abs, absRoot+string(os.PathSeparator)) {
		return "", false
	}
	return abs, true
}

func (s *Server) handleConsoleAsset(w http.ResponseWriter, r *http.Request) error {
	rel := chi.URLParam(r, "*")
	abs, ok := safeJoinUnder(s.ConsoleDir, rel)
	if !ok {
		return apperr.NotFound("资源不存在")
	}
	st, err := os.Stat(abs)
	if err != nil || !st.Mode().IsRegular() {
		return apperr.NotFound("资源不存在")
	}
	w.Header().Set("Cache-Control", "no-cache")
	//nolint:gosec // abs is contained under the theme root by resolveThemeFile.
	http.ServeFile(w, r, abs)
	return nil
}

func (s *Server) themeRoot() string {
	baseDir, err := filepath.Abs(s.BaseDir)
	if err != nil {
		baseDir = s.BaseDir
	}
	themesRoot, err := filepath.Abs(s.ThemesDir)
	if err != nil {
		themesRoot = s.ThemesDir
	}
	fallback, _ := safeJoinUnder(baseDir, filepath.Join("themes", "2024"))
	selected := s.App.Cfg.String("themes_select")
	candidate, ok := safeJoinUnder(baseDir, selected)
	if !ok {
		return fallback
	}
	absThemes, err := filepath.Abs(themesRoot)
	if err != nil {
		absThemes = themesRoot
	}
	if candidate != absThemes && !strings.HasPrefix(candidate, absThemes+string(os.PathSeparator)) {
		return fallback
	}
	if st, err := os.Stat(candidate); err != nil || !st.IsDir() {
		return fallback
	}
	return candidate
}

func (s *Server) resolveThemeFile(parts ...string) (string, error) {
	root := s.themeRoot()
	rel := filepath.Join(parts...)
	abs, ok := safeJoinUnder(root, rel)
	if !ok {
		return "", apperr.NotFound("资源不存在")
	}
	st, err := os.Stat(abs)
	if err != nil || !st.Mode().IsRegular() {
		return "", apperr.NotFound("资源不存在")
	}
	return abs, nil
}

func (s *Server) handleThemeAsset(w http.ResponseWriter, r *http.Request) error {
	rel := chi.URLParam(r, "*")
	abs, err := s.resolveThemeFile("assets", rel)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", assetCacheControl(rel))
	//nolint:gosec // abs is contained under the theme root by resolveThemeFile.
	http.ServeFile(w, r, abs)
	return nil
}

func (s *Server) renderIndexHTML() (string, error) {
	path, err := s.resolveThemeFile("index.html")
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", apperr.NotFound("资源不存在")
	}
	content := string(raw)
	replacements := map[string]string{
		"{{title}}":       html.EscapeString(s.App.Cfg.String("name")),
		"{{description}}": html.EscapeString(s.App.Cfg.String("description")),
		"{{keywords}}":    html.EscapeString(s.App.Cfg.String("keywords")),
		"{{opacity}}":     html.EscapeString(s.App.Cfg.String("opacity")),
		"{{background}}":  html.EscapeString(s.App.Cfg.String("background")),
	}
	for old, newVal := range replacements {
		content = strings.ReplaceAll(content, old, newVal)
	}
	return content, nil
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) error {
	content, err := s.renderIndexHTML()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, content)
	}
	return nil
}

func (s *Server) handleLegacyConfig(w http.ResponseWriter, r *http.Request) error {
	return ok(w, s.App.Cfg.PublicConfig())
}

func (s *Server) handlePublicConfig(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{
		"config": s.App.Cfg.PublicConfig(),
		"meta":   s.App.Cfg.PublicMeta(s.App.Version),
	})
}

func (s *Server) handleRobots(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, s.App.Cfg.String("robots_text"))
	return nil
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{
		"status":      "ok",
		"version":     s.App.Version,
		"initialized": s.App.IsRuntimeInitialized(),
		"storage":     s.App.Cfg.String("file_storage"),
		"theme":       s.App.Cfg.String("themes_select"),
	})
}

func (s *Server) writeSetupHTML(w http.ResponseWriter, status int, content string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	//nolint:gosec // content is the server-generated setup HTML page.
	_, _ = io.WriteString(w, content)
}

func (s *Server) handleSetupPage(w http.ResponseWriter, r *http.Request) error {
	if s.App.IsRuntimeInitialized() {
		w.Header().Set("Location", "/")
		w.WriteHeader(http.StatusSeeOther)
		return nil
	}
	htmlText, err := s.App.SetupPageHTML("", nil)
	if err != nil {
		return err
	}
	s.writeSetupHTML(w, http.StatusOK, htmlText)
	return nil
}

func (s *Server) handleSetupSubmit(w http.ResponseWriter, r *http.Request) error {
	if s.App.IsRuntimeInitialized() {
		w.Header().Set("Location", "/")
		w.WriteHeader(http.StatusSeeOther)
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2*1024*1024))
	if err != nil {
		return apperr.BadRequest("请求体格式错误")
	}
	data, err := service.ReadSetupPayload(r.Header.Get("Content-Type"), body)
	if err != nil {
		return apperr.BadRequest("请求体格式错误")
	}
	if err := s.App.SubmitSetup(r.Context(), data); err != nil {
		var ae *apperr.Error
		if asAppErr(err, &ae) && ae.Status == http.StatusBadRequest {
			msg := ""
			if str, ok := ae.Detail.(string); ok {
				msg = str
			}
			htmlText, herr := s.App.SetupPageHTML(msg, data)
			if herr != nil {
				return herr
			}
			s.writeSetupHTML(w, http.StatusBadRequest, htmlText)
			return nil
		}
		return err
	}
	if strings.Contains(strings.ToLower(r.Header.Get("Accept")), "application/json") {
		return ok(w, map[string]any{"ok": true, "admin": "/#/admin"})
	}
	s.writeSetupHTML(w, http.StatusOK, s.App.SetupSuccessHTML(""))
	return nil
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.Contains(r.Header.Get("Accept"), "text/html") {
		if content, err := s.renderIndexHTML(); err == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, content)
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"code": 404, "message": "Not Found", "detail": "资源不存在"})
}

func asAppErr(err error, target **apperr.Error) bool {
	return errors.As(err, target)
}

var _ = config.DefaultConfig
