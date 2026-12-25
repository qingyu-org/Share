package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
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
	r.Get("/site/custom.css", s.wrap(s.handleCustomCSS))
	r.Get("/site/custom.js", s.wrap(s.handleCustomJS))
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
	cfg := s.requestConfig(r)
	custom := siteCustomizationFromConfig(cfg)
	if isSafeConsoleRequest(r) {
		// Recovery mode: skip custom code so a broken CSS/JS rule can be removed.
		custom.CSS = ""
		custom.JS = ""
	}
	var headTags strings.Builder
	if nonce, _ := r.Context().Value(cspNonceKey{}).(string); nonce != "" {
		themeBoot := `(function(){try{var m=localStorage.getItem('colorMode')||'system';var d=m==='dark'||(m!=='light'&&window.matchMedia&&window.matchMedia('(prefers-color-scheme: dark)').matches);document.documentElement.classList.toggle('dark',d);document.documentElement.classList.toggle('light',!d);}catch(e){}})();`
		fmt.Fprintf(&headTags, "  <script nonce=\"%s\">%swindow.CAP_SCRIPT_NONCE=%q;window.CAP_CSS_NONCE=%q;</script>\n",
			nonce, themeBoot, nonce, nonce)
	}
	if strings.TrimSpace(custom.CSS) != "" {
		fmt.Fprintf(&headTags, "  <link rel=\"stylesheet\" href=\"/site/custom.css?v=%s\" data-custom-css>\n", custom.CSSVersion)
	}
	if headTags.Len() > 0 {
		content = injectBeforeClosingTag(content, "head", headTags.String())
	}
	if strings.TrimSpace(custom.JS) != "" {
		content = injectBeforeClosingTag(content, "body", fmt.Sprintf("  <script src=\"/site/custom.js?v=%s\" defer></script>\n", custom.JSVersion))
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

var gonganCodeRe = regexp.MustCompile(`\d{6,}`)

var bodyOpenTagRe = regexp.MustCompile(`(?i)<body(\s[^>]*)?>`)

func customAssetVersion(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:8])
}

type siteCustomization struct {
	CSS        string
	JS         string
	CSSVersion string
	JSVersion  string
	FooterHTML string
}

func cfgString(cfg map[string]any, key string) string {
	if cfg == nil {
		return ""
	}
	value, ok := cfg[key]
	if !ok || value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return fmt.Sprint(value)
}

func siteCustomizationFromConfig(cfg map[string]any) siteCustomization {
	css := cfgString(cfg, "custom_css")
	js := cfgString(cfg, "custom_js")
	return siteCustomization{
		CSS: css, JS: js,
		CSSVersion: customAssetVersion(css), JSVersion: customAssetVersion(js),
		FooterHTML: siteFooterHTMLFromConfig(cfg),
	}
}

func isSafeExternalURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.Hostname() != ""
}

// lastIndexFoldASCII finds needle case-insensitively using ASCII-only folding
// on the original bytes. It avoids Unicode lowercasing changing byte offsets.
func lastIndexFoldASCII(content, needle string) int {
	if len(needle) == 0 {
		return len(content)
	}
	if len(content) < len(needle) {
		return -1
	}
	for i := len(content) - len(needle); i >= 0; i-- {
		match := true
		for j := 0; j < len(needle); j++ {
			c := content[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			n := needle[j]
			if n >= 'A' && n <= 'Z' {
				n += 'a' - 'A'
			}
			if c != n {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func injectBeforeClosingTag(content, tag, injection string) string {
	if injection == "" {
		return content
	}
	idx := lastIndexFoldASCII(content, "</"+strings.ToLower(tag)+">")
	if idx < 0 {
		return content
	}
	return content[:idx] + injection + content[idx:]
}

func addBodyClass(content, class string) string {
	loc := bodyOpenTagRe.FindStringIndex(content)
	if loc == nil {
		return content
	}
	tag := content[loc[0]:loc[1]]
	classRe := regexp.MustCompile(`(?i)\bclass\s*=\s*"([^"]*)"`)
	if m := classRe.FindStringSubmatchIndex(tag); m != nil {
		existing := tag[m[2]:m[3]]
		if existing == "" {
			tag = tag[:m[2]] + class + tag[m[3]:]
		} else if !strings.Contains(" "+existing+" ", " "+class+" ") {
			tag = tag[:m[2]] + existing + " " + class + tag[m[3]:]
		}
	} else {
		tag = strings.TrimSuffix(tag, ">") + ` class="` + class + `">`
	}
	return content[:loc[0]] + tag + content[loc[1]:]
}

// siteFooterHTMLFromConfig renders the public footer links from one settings
// snapshot. Each entry is omitted when empty; the footer disappears when all
// four settings are unset.
func siteFooterHTMLFromConfig(cfg map[string]any) string {
	links := make([]string, 0, 4)
	addLink := func(href, label string) {
		links = append(links, `<a href="`+html.EscapeString(href)+`" target="_blank" rel="noopener noreferrer">`+html.EscapeString(label)+`</a>`)
	}
	if icp := strings.TrimSpace(cfgString(cfg, "icp_number")); icp != "" {
		addLink("https://beian.miit.gov.cn/", icp)
	}
	if gongan := strings.TrimSpace(cfgString(cfg, "gongan_number")); gongan != "" {
		href := "https://beian.mps.gov.cn/"
		if code := gonganCodeRe.FindString(gongan); code != "" {
			href = "https://beian.mps.gov.cn/#/query/webSearch?code=" + code
		}
		addLink(href, gongan)
	}
	if homepage := strings.TrimSpace(cfgString(cfg, "personal_homepage_url")); homepage != "" && isSafeExternalURL(homepage) {
		addLink(homepage, "个人主页")
	}
	if blog := strings.TrimSpace(cfgString(cfg, "personal_blog_url")); blog != "" && isSafeExternalURL(blog) {
		addLink(blog, "个人博客")
	}
	if len(links) == 0 {
		return ""
	}
	return `<footer id="site-footer" class="site-footer" aria-label="站点页脚"><nav class="site-footer-links" aria-label="页脚链接">` + strings.Join(links, "") + `</nav></footer>`
}

func (s *Server) serveCustomAsset(w http.ResponseWriter, r *http.Request, content, contentType string) error {
	version := customAssetVersion(content)
	requested := strings.TrimSpace(r.URL.Query().Get("v"))
	empty := strings.TrimSpace(content) == ""
	if requested != "" {
		if empty || requested != version {
			// Never serve a different body under an old version URL; the page
			// can reload and pick up the current version link instead.
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			return nil
		}
	}
	if empty {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(http.StatusOK)
		return nil
	}
	etag := `"` + version + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Type", contentType)
	if requested == version {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if inm := strings.TrimSpace(r.Header.Get("If-None-Match")); inm != "" && (inm == "*" || strings.Contains(inm, etag)) {
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(content)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, content)
	}
	return nil
}

func (s *Server) handleCustomCSS(w http.ResponseWriter, r *http.Request) error {
	cfg := s.App.Cfg.All()
	return s.serveCustomAsset(w, r, cfgString(cfg, "custom_css"), "text/css; charset=utf-8")
}

func (s *Server) handleCustomJS(w http.ResponseWriter, r *http.Request) error {
	cfg := s.App.Cfg.All()
	return s.serveCustomAsset(w, r, cfgString(cfg, "custom_js"), "application/javascript; charset=utf-8")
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
	cfg := s.App.Cfg.All()
	custom := siteCustomizationFromConfig(cfg)
	replacements := map[string]string{
		"{{title}}":       html.EscapeString(cfgString(cfg, "name")),
		"{{description}}": html.EscapeString(cfgString(cfg, "description")),
		"{{keywords}}":    html.EscapeString(cfgString(cfg, "keywords")),
		"{{opacity}}":     html.EscapeString(cfgString(cfg, "opacity")),
		"{{background}}":  html.EscapeString(cfgString(cfg, "background")),
	}
	for old, newVal := range replacements {
		content = strings.ReplaceAll(content, old, newVal)
	}
	if strings.TrimSpace(custom.CSS) != "" {
		content = injectBeforeClosingTag(content, "head", fmt.Sprintf("  <link rel=\"stylesheet\" href=\"/site/custom.css?v=%s\" data-custom-css>\n", custom.CSSVersion))
	}
	if custom.FooterHTML != "" {
		content = addBodyClass(content, "has-site-footer")
		content = injectBeforeClosingTag(content, "body", "  "+custom.FooterHTML+"\n")
	}
	if strings.TrimSpace(custom.JS) != "" {
		content = injectBeforeClosingTag(content, "body", fmt.Sprintf("  <script src=\"/site/custom.js?v=%s\" defer></script>\n", custom.JSVersion))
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
	return ok(w, s.App.PublicConfigPayload())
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
