package httpapi_test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func writeCustomSiteFixtures(t *testing.T, env *testEnv) {
	t.Helper()
	consoleDir := filepath.Join(env.base, "console")
	if err := os.MkdirAll(consoleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	consoleHTML := `<!doctype html><html><head><title>控制台</title><link rel="stylesheet" href="/console/app.css"></head><body><div id="app"></div><script src="/console/captcha.js" defer></script><script src="/console/app.js" defer></script></body></html>`
	if err := os.WriteFile(filepath.Join(consoleDir, "index.html"), []byte(consoleHTML), 0o644); err != nil {
		t.Fatal(err)
	}
	themeDir := filepath.Join(env.base, "themes", "2024")
	if err := os.MkdirAll(filepath.Join(themeDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	themeHTML := `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>{{title}}</title><link rel="stylesheet" href="/assets/app.css"><link rel="stylesheet" href="/console/paper-theme.css"><script src="/assets/app.js"></script></head><body><div id="app"></div></body></html>`
	if err := os.WriteFile(filepath.Join(themeDir, "index.html"), []byte(themeHTML), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

var (
	customCSSHrefRe = regexp.MustCompile(`href="(/site/custom\.css\?v=[0-9a-f]+)"`)
	customJSSrcRe   = regexp.MustCompile(`src="(/site/custom\.js\?v=[0-9a-f]+)"`)
)

func cspDirective(csp, name string) string {
	for _, part := range strings.Split(csp, ";") {
		fields := strings.Fields(part)
		if len(fields) > 0 && fields[0] == name {
			return strings.Join(fields[1:], " ")
		}
	}
	return ""
}

func assertNoRemoteDirectives(t *testing.T, csp string) {
	t.Helper()
	for _, name := range []string{"style-src", "font-src", "script-src", "connect-src"} {
		if value := cspDirective(csp, name); strings.Contains(value, "https:") {
			t.Fatalf("CSP %s unexpectedly allows remote sources: %q (full: %s)", name, value, csp)
		}
	}
}

func TestCustomAssetsFooterAndCaching(t *testing.T) {
	env := newEnv(t)
	env.setup()
	writeCustomSiteFixtures(t, env)
	adminAuth := map[string]string{"Authorization": "Bearer " + env.loginAdmin()}

	// Without custom settings, pages carry no custom assets, footer, or relaxed CSP.
	baseConsole := env.req(http.MethodGet, "/console/", nil, nil)
	_ = readBody(t, baseConsole)
	assertNoRemoteDirectives(t, baseConsole.Header.Get("Content-Security-Policy"))
	baseHome := env.req(http.MethodGet, "/", nil, nil)
	baseHTML := readBody(t, baseHome)
	for _, unwanted := range []string{"site-footer", "data-custom-css", "/site/custom.js", "has-site-footer"} {
		if strings.Contains(baseHTML, unwanted) {
			t.Fatalf("unconfigured home page unexpectedly contains %q", unwanted)
		}
	}

	css := ":root { --custom-css-applied: 1; }\nbody { --custom-css-applied: 1; }"
	js := "window.__customJsLoaded = (window.__customJsLoaded || 0) + 1;"
	saveResp, saveOut := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"icp_number":            "鄂ICP备2026000000号-1",
		"gongan_number":         "鄂公网安备42000000000000号",
		"personal_homepage_url": "https://example.com/home",
		"personal_blog_url":     "https://blog.example.com",
		"custom_css":            css,
		"custom_js":             js,
	}, adminAuth)
	if saveResp.StatusCode != 200 {
		t.Fatalf("save custom settings: %d %v", saveResp.StatusCode, saveOut)
	}

	homeResp := env.req(http.MethodGet, "/", nil, nil)
	home := readBody(t, homeResp)
	if !strings.Contains(home, `<body class="has-site-footer">`) {
		t.Fatalf("home body missing footer class:\n%s", home)
	}
	for _, want := range []string{
		`href="https://beian.miit.gov.cn/"`,
		`鄂ICP备2026000000号-1`,
		`href="https://beian.mps.gov.cn/#/query/webSearch?code=42000000000000"`,
		`鄂公网安备42000000000000号`,
		`href="https://example.com/home"`,
		`个人主页`,
		`href="https://blog.example.com"`,
		`个人博客`,
		`target="_blank" rel="noopener noreferrer"`,
	} {
		if !strings.Contains(home, want) {
			t.Fatalf("home footer missing %q:\n%s", want, home)
		}
	}
	if strings.Index(home, "/site/custom.css") > strings.Index(home, "</head>") {
		t.Fatalf("custom CSS link must be inside head:\n%s", home)
	}
	if strings.Index(home, "/site/custom.css") > strings.Index(home, "paper-theme.css") {
		// Link comes after theme styles so overrides win.
	} else {
		t.Fatalf("custom CSS link should follow theme styles:\n%s", home)
	}
	cssHref := customCSSHrefRe.FindStringSubmatch(home)
	jsSrc := customJSSrcRe.FindStringSubmatch(home)
	if cssHref == nil || jsSrc == nil {
		t.Fatalf("custom asset links missing in home HTML:\n%s", home)
	}
	if strings.Index(home, "site-footer") > strings.Index(home, "/site/custom.js") {
		t.Fatalf("custom JS should load after footer markup:\n%s", home)
	}

	// Versioned custom CSS/JS are immutable and support ETag revalidation.
	for _, tc := range []struct {
		path        string
		contentType string
		content     string
	}{
		{cssHref[1], "text/css; charset=utf-8", css},
		{jsSrc[1], "application/javascript; charset=utf-8", js},
	} {
		resp := env.req(http.MethodGet, tc.path, nil, nil)
		body := readBody(t, resp)
		if resp.StatusCode != 200 || body != tc.content {
			t.Fatalf("GET %s = %d %q", tc.path, resp.StatusCode, body)
		}
		if got := resp.Header.Get("Content-Type"); got != tc.contentType {
			t.Fatalf("GET %s content-type = %q, want %q", tc.path, got, tc.contentType)
		}
		if got := resp.Header.Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
			t.Fatalf("GET %s cache-control = %q", tc.path, got)
		}
		etag := resp.Header.Get("ETag")
		if etag == "" {
			t.Fatalf("GET %s missing ETag", tc.path)
		}
		notMod := env.req(http.MethodGet, tc.path, nil, map[string]string{"If-None-Match": etag})
		notMod.Body.Close()
		if notMod.StatusCode != http.StatusNotModified {
			t.Fatalf("GET %s conditional status = %d, want 304", tc.path, notMod.StatusCode)
		}
		unversioned := env.req(http.MethodGet, strings.Split(tc.path, "?")[0], nil, nil)
		_ = readBody(t, unversioned)
		if got := unversioned.Header.Get("Cache-Control"); got != "no-cache" {
			t.Fatalf("unversioned custom asset cache-control = %q, want no-cache", got)
		}
		stale := env.req(http.MethodGet, strings.Split(tc.path, "?")[0]+"?v=deadbeefdeadbeef", nil, nil)
		staleBody := readBody(t, stale)
		if stale.StatusCode != http.StatusNotFound || staleBody != "" || stale.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("stale version %s = %d %q %q, want 404 empty no-store", tc.path, stale.StatusCode, staleBody, stale.Header.Get("Cache-Control"))
		}
	}

	// Console receives the same early CSS link and deferred JS after its own scripts,
	// and its CSP relaxes style/font/script/connect only while custom code is set.
	conResp := env.req(http.MethodGet, "/console/", nil, nil)
	con := readBody(t, conResp)
	if !strings.Contains(con, cssHref[1]) || !strings.Contains(con, jsSrc[1]) {
		t.Fatalf("console HTML missing custom asset links:\n%s", con)
	}
	if strings.Index(con, jsSrc[1]) < strings.Index(con, "/console/app.js") {
		t.Fatalf("console custom JS must load after app.js:\n%s", con)
	}
	csp := conResp.Header.Get("Content-Security-Policy")
	if style := cspDirective(csp, "style-src"); !strings.Contains(style, "https:") {
		t.Fatalf("console CSP style-src should allow remote CSS with custom CSS: %q", csp)
	}
	if font := cspDirective(csp, "font-src"); !strings.Contains(font, "https:") {
		t.Fatalf("console CSP font-src should allow remote fonts with custom CSS: %q", csp)
	}
	for _, name := range []string{"script-src", "connect-src"} {
		if value := cspDirective(csp, name); strings.Contains(value, "https:") {
			t.Fatalf("console CSP %s must stay same-origin even with custom JS: %q (full: %s)", name, value, csp)
		}
	}

	// Recovery mode skips custom CSS/JS and keeps the strict CSP so a broken
	// stylesheet cannot lock administrators out of clearing it.
	safeResp := env.req(http.MethodGet, "/console/?safe=1", nil, nil)
	safeHTML := readBody(t, safeResp)
	for _, unwanted := range []string{"data-custom-css", "/site/custom.js"} {
		if strings.Contains(safeHTML, unwanted) {
			t.Fatalf("safe console HTML must skip %q:\n%s", unwanted, safeHTML)
		}
	}
	assertNoRemoteDirectives(t, safeResp.Header.Get("Content-Security-Policy"))

	// Public config exposes footer data but not custom code bodies.
	_, cfgOut := env.jsonReq(http.MethodGet, "/api/v1/config", nil, nil)
	pub := cfgOut["detail"].(map[string]any)["config"].(map[string]any)
	footer, _ := pub["footer"].(map[string]any)
	if footer == nil || footer["icp_number"] != "鄂ICP备2026000000号-1" || footer["personal_blog_url"] != "https://blog.example.com" {
		t.Fatalf("public footer config = %v", pub["footer"])
	}
	if _, leaked := pub["custom_css"]; leaked {
		t.Fatalf("public config must not expose custom_css: %v", pub)
	}

	// Changing content produces a new version; the old version URL must not
	// silently serve the new body.
	changedCSS := css + "\n/* changed */"
	changeResp, _ := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{"custom_css": changedCSS}, adminAuth)
	if changeResp.StatusCode != 200 {
		t.Fatalf("change custom CSS status = %d", changeResp.StatusCode)
	}
	homeChanged := readBody(t, env.req(http.MethodGet, "/", nil, nil))
	newHref := customCSSHrefRe.FindStringSubmatch(homeChanged)
	if newHref == nil || newHref[1] == cssHref[1] {
		t.Fatalf("custom CSS version did not change: old=%s html=%s", cssHref[1], homeChanged)
	}
	oldVersion := env.req(http.MethodGet, cssHref[1], nil, nil)
	oldBody := readBody(t, oldVersion)
	if oldVersion.StatusCode != http.StatusNotFound || oldBody != "" || oldVersion.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("old custom CSS version = %d %q %q, want 404 empty no-store", oldVersion.StatusCode, oldBody, oldVersion.Header.Get("Cache-Control"))
	}
	newVersion := env.req(http.MethodGet, newHref[1], nil, nil)
	if body := readBody(t, newVersion); newVersion.StatusCode != 200 || body != changedCSS {
		t.Fatalf("new custom CSS version = %d %q", newVersion.StatusCode, body)
	}

	// Clearing every setting hides the footer and custom asset links again.
	clearResp, _ := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"icp_number": "", "gongan_number": "", "personal_homepage_url": "", "personal_blog_url": "",
		"custom_css": "", "custom_js": "",
	}, adminAuth)
	if clearResp.StatusCode != 200 {
		t.Fatalf("clear custom settings status = %d", clearResp.StatusCode)
	}
	cleared := readBody(t, env.req(http.MethodGet, "/", nil, nil))
	for _, unwanted := range []string{"site-footer", "has-site-footer", "data-custom-css", "/site/custom.js"} {
		if strings.Contains(cleared, unwanted) {
			t.Fatalf("cleared home page unexpectedly contains %q:\n%s", unwanted, cleared)
		}
	}
	staleCleared := env.req(http.MethodGet, newHref[1], nil, nil)
	staleClearedBody := readBody(t, staleCleared)
	if staleCleared.StatusCode != http.StatusNotFound || staleClearedBody != "" || staleCleared.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("cleared versioned custom CSS = %d %q %q", staleCleared.StatusCode, staleClearedBody, staleCleared.Header.Get("Cache-Control"))
	}
	emptyCSS := env.req(http.MethodGet, "/site/custom.css", nil, nil)
	emptyBody := readBody(t, emptyCSS)
	if emptyCSS.StatusCode != 200 || emptyBody != "" || emptyCSS.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unversioned cleared custom CSS = %d %q %q", emptyCSS.StatusCode, emptyBody, emptyCSS.Header.Get("Cache-Control"))
	}
}

func TestCustomSettingsValidationAndEscaping(t *testing.T) {
	env := newEnv(t)
	env.setup()
	writeCustomSiteFixtures(t, env)
	adminAuth := map[string]string{"Authorization": "Bearer " + env.loginAdmin()}

	reject := []map[string]any{
		{"personal_homepage_url": "javascript:alert(1)"},
		{"personal_homepage_url": "example.com/no-scheme"},
		{"personal_homepage_url": "https://:443"},
		{"personal_blog_url": "https://:443/path"},
		{"personal_blog_url": "ftp://example.com/blog"},
		{"custom_css": strings.Repeat("a", 256*1024+1)},
		{"custom_js": strings.Repeat("b", 256*1024+1)},
		{"icp_number": strings.Repeat("备", 121)},
		{"gongan_number": strings.Repeat("安", 121)},
	}
	for _, payload := range reject {
		resp, _ := env.jsonReq(http.MethodPatch, "/admin/config/update", payload, adminAuth)
		if resp.StatusCode != 400 {
			t.Fatalf("payload %v status = %d, want 400", payload, resp.StatusCode)
		}
	}

	// Labels are collapsed and escaped in rendered footer HTML.
	resp, _ := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"icp_number":    "  鄂ICP备 <2026>   0001号  ",
		"gongan_number": "  鄂公网安备 12345678901234 号  ",
	}, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("save escaped labels: %d", resp.StatusCode)
	}
	home := readBody(t, env.req(http.MethodGet, "/", nil, nil))
	if strings.Contains(home, "<2026>") || !strings.Contains(home, "鄂ICP备 &lt;2026&gt; 0001号") {
		t.Fatalf("ICP label was not escaped/collapsed:\n%s", home)
	}
	if !strings.Contains(home, `code=12345678901234`) || !strings.Contains(home, "鄂公网安备 12345678901234 号") {
		t.Fatalf("gongan label/code rendering incorrect:\n%s", home)
	}
	// A gongan label without digits still links to the official site.
	resp, _ = env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{"gongan_number": "公网安备号"}, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("save gongan without digits: %d", resp.StatusCode)
	}
	home = readBody(t, env.req(http.MethodGet, "/", nil, nil))
	if !strings.Contains(home, `href="https://beian.mps.gov.cn/"`) {
		t.Fatalf("gongan fallback link missing:\n%s", home)
	}
}

func TestInjectionHandlesUnicodeCaseFolding(t *testing.T) {
	env := newEnv(t)
	env.setup()
	writeCustomSiteFixtures(t, env)
	adminAuth := map[string]string{"Authorization": "Bearer " + env.loginAdmin()}
	resp, _ := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"name":       "Site KKKK",
		"custom_css": "body { --unicode-safe: 1; }",
	}, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("save unicode title/custom CSS status = %d", resp.StatusCode)
	}
	home := readBody(t, env.req(http.MethodGet, "/", nil, nil))
	if !strings.Contains(home, `<script src="/assets/app.js"></script>`) {
		t.Fatalf("theme script tag was corrupted by injection:\n%s", home)
	}
	cssIdx := strings.Index(home, `data-custom-css`)
	headEnd := strings.Index(home, "</head>")
	scriptIdx := strings.Index(home, `<script src="/assets/app.js"></script>`)
	if cssIdx < 0 || headEnd < 0 || cssIdx > headEnd || scriptIdx < 0 || scriptIdx > headEnd {
		t.Fatalf("custom CSS link/script placement corrupted:\n%s", home)
	}
	if !strings.Contains(home, "<title>Site KKKK</title>") {
		t.Fatalf("unicode title was not preserved:\n%s", home)
	}
}

func TestSetupPagesUseSystemFonts(t *testing.T) {
	env := newEnv(t)
	page, err := env.app.SetupPageHTML("", nil)
	if err != nil {
		t.Fatal(err)
	}
	success := env.app.SetupSuccessHTML("")
	for name, content := range map[string]string{"setup": page, "success": success} {
		for _, unwanted := range []string{"LXGW WenKai", "Noto Sans SC", "Noto Serif SC"} {
			if strings.Contains(content, unwanted) {
				t.Fatalf("%s page still references non-system font %q", name, unwanted)
			}
		}
	}
}
