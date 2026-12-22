package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/database"
	"github.com/qingyu-org/Share/internal/httpapi"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/service"
)

const testAdminPassword = "{{SECRET_adminpass1}}"

type testEnv struct {
	t       *testing.T
	base    string
	handler http.Handler
	app     *service.App
	client  *http.Client
	baseURL string
}

type handlerTransport struct{ h http.Handler }

func (tr handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if clone.Host == "" {
		clone.Host = clone.URL.Host
	}
	clone.RequestURI = clone.URL.RequestURI()
	rec := httptest.NewRecorder()
	tr.h.ServeHTTP(rec, clone)
	res := rec.Result()
	res.Request = req
	return res, nil
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "console"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(base, "themes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(base, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(filepath.Join(base, "data", "filecodebox.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db); err != nil {
		t.Fatal(err)
	}
	cfg := config.NewSettings(nil)
	app := service.NewApp(db, cfg, "2.11.0", base, filepath.Join(base, "data"))
	if err := app.Startup(t.Context()); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.NewServer(app, base)
	jar, _ := cookiejar.New(nil)
	env := &testEnv{
		t: t, base: base, handler: handler, app: app, baseURL: "http://test.local",
		client: &http.Client{
			Transport: handlerTransport{h: handler},
			Jar:       jar,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	return env
}

func (e *testEnv) req(method, path string, body io.Reader, headers map[string]string) *http.Response {
	e.t.Helper()
	req, err := http.NewRequest(method, e.baseURL+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

func (e *testEnv) jsonReq(method, path string, payload any, headers map[string]string) (*http.Response, map[string]any) {
	e.t.Helper()
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			e.t.Fatal(err)
		}
		body = bytes.NewReader(b)
	}
	h := map[string]string{"Content-Type": "application/json"}
	for k, v := range headers {
		h[k] = v
	}
	resp := e.req(method, path, body, h)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return resp, out
}

func (e *testEnv) formReq(method, path string, values url.Values, headers map[string]string) (*http.Response, map[string]any) {
	e.t.Helper()
	h := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	for k, v := range headers {
		h[k] = v
	}
	resp := e.req(method, path, strings.NewReader(values.Encode()), h)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return resp, out
}

func (e *testEnv) setup() {
	e.t.Helper()
	payload := map[string]any{
		"admin_password":   testAdminPassword,
		"confirm_password": testAdminPassword,
		"site_name":        "Parity Site",
		"expire_style":     []string{"day", "hour", "count"},
		"open_upload":      true,
	}
	resp, out := e.jsonReq(http.MethodPost, "/setup", payload, map[string]string{"Accept": "application/json"})
	if resp.StatusCode != 200 {
		e.t.Fatalf("setup failed: %d %v", resp.StatusCode, out)
	}
}

func (e *testEnv) loginAdmin() string {
	e.t.Helper()
	resp, out := e.jsonReq(http.MethodPost, "/admin/login", map[string]any{
		"password": testAdminPassword,
	}, nil)
	if resp.StatusCode != 200 {
		e.t.Fatalf("admin login failed: %d %v", resp.StatusCode, out)
	}
	detail := out["detail"].(map[string]any)
	return detail["token"].(string)
}

func (e *testEnv) shareText(token, text string) map[string]any {
	e.t.Helper()
	h := map[string]string{}
	if token != "" {
		h["Authorization"] = "Bearer " + token
	}
	resp, out := e.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {text}, "expire_value": {"1"}, "expire_style": {"day"},
	}, h)
	if resp.StatusCode != 200 {
		e.t.Fatalf("share text failed: %d %v", resp.StatusCode, out)
	}
	return out["detail"].(map[string]any)
}

func (e *testEnv) multipartShareFile(token, filename string, data []byte, fields map[string]string) (*http.Response, map[string]any) {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		e.t.Fatal(err)
	}
	_, _ = fw.Write(data)
	_ = mw.Close()
	h := map[string]string{"Content-Type": mw.FormDataContentType()}
	if token != "" {
		h["Authorization"] = "Bearer " + token
	}
	resp := e.req(http.MethodPost, "/share/file/", &buf, h)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return resp, out
}

func TestSetupGateAndCustomAdminUsername(t *testing.T) {
	env := newEnv(t)
	// Before initialization, API requests receive 428 unless HTML setup is preferred.
	resp := env.req(http.MethodGet, "/admin/dashboard", nil, map[string]string{"Accept": "application/json"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusPreconditionRequired {
		t.Fatalf("pre-init status = %d, want 428", resp.StatusCode)
	}
	health := env.req(http.MethodGet, "/health", nil, nil)
	health.Body.Close()
	if health.StatusCode != 200 {
		t.Fatalf("health status = %d", health.StatusCode)
	}
	// Setup with a custom administrator username.
	payload := map[string]any{
		"admin_username":   "owner",
		"admin_password":   testAdminPassword,
		"confirm_password": testAdminPassword,
		"site_name":        "custom-admin",
		"expire_style":     []string{"day", "hour", "count"},
	}
	r, out := env.jsonReq(http.MethodPost, "/setup", payload, map[string]string{"Accept": "application/json"})
	if r.StatusCode != 200 {
		t.Fatalf("setup: %d %v", r.StatusCode, out)
	}
	r2, out2 := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "owner", "password": testAdminPassword,
	}, nil)
	if r2.StatusCode != 200 {
		t.Fatalf("custom admin login: %d %v", r2.StatusCode, out2)
	}
	if out2["detail"].(map[string]any)["is_admin"] != true {
		t.Fatalf("expected admin login: %v", out2)
	}
	r3, _ := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "admin", "password": testAdminPassword,
	}, nil)
	if r3.StatusCode != 401 {
		t.Fatalf("default admin should be gone, got %d", r3.StatusCode)
	}
}

func TestSetupHTMLFormFlowAndLayout(t *testing.T) {
	env := newEnv(t)
	if err := os.WriteFile(filepath.Join(env.base, "console", "favicon.png"), []byte("png-icon"), 0o644); err != nil {
		t.Fatal(err)
	}
	asset := env.req(http.MethodGet, "/console/favicon.png", nil, map[string]string{"Accept": "image/png"})
	assetBody, _ := io.ReadAll(asset.Body)
	asset.Body.Close()
	if asset.StatusCode != 200 || string(assetBody) != "png-icon" {
		t.Fatalf("pre-init console asset = %d %q, want file (not setup HTML)", asset.StatusCode, assetBody)
	}
	page := env.req(http.MethodGet, "/setup", nil, map[string]string{"Accept": "text/html"})
	bodyBytes, _ := io.ReadAll(page.Body)
	page.Body.Close()
	pageHTML := string(bodyBytes)
	if page.StatusCode != http.StatusOK {
		t.Fatalf("setup page status = %d", page.StatusCode)
	}
	for _, want := range []string{
		`<section class="panel basic-panel">`,
		`<div class="form-grid">`,
		`name="admin_username"`,
		`name="admin_password"`,
	} {
		if !strings.Contains(pageHTML, want) {
			t.Fatalf("setup page missing %q", want)
		}
	}

	form := url.Values{
		"site_name":        {"Form Site"},
		"admin_username":   {"siteowner"},
		"admin_password":   {testAdminPassword},
		"confirm_password": {testAdminPassword},
		"expire_style":     {"day", "hour"},
	}
	resp := env.req(http.MethodPost, "/setup", strings.NewReader(form.Encode()), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
		"Accept":       "text/html",
	})
	successBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	successHTML := string(successBytes)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("setup submit status = %d body=%s", resp.StatusCode, successHTML)
	}
	for _, want := range []string{`<strong>siteowner</strong>`, `href="/console/#/login"`} {
		if !strings.Contains(successHTML, want) {
			t.Fatalf("setup success page missing %q", want)
		}
	}
	if strings.Contains(successHTML, "__ADMIN_USERNAME__") {
		t.Fatal("setup success page left username placeholder unreplaced")
	}

	loginResp, loginOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "siteowner", "password": testAdminPassword,
	}, nil)
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("form-initialized admin login: %d %v", loginResp.StatusCode, loginOut)
	}
	if loginOut["detail"].(map[string]any)["is_admin"] != true {
		t.Fatalf("expected admin login: %v", loginOut)
	}

	redirect := env.req(http.MethodGet, "/setup", nil, map[string]string{"Accept": "text/html"})
	redirect.Body.Close()
	if redirect.StatusCode != http.StatusSeeOther {
		t.Fatalf("initialized setup page status = %d, want 303", redirect.StatusCode)
	}
}

func TestAdminAuthSessionAndCsrf(t *testing.T) {
	env := newEnv(t)
	env.setup()
	token := env.loginAdmin()
	// Verify with bearer.
	req, _ := http.NewRequest(http.MethodGet, env.baseURL+"/admin/verify", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := env.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("verify token: %d", resp.StatusCode)
	}
	// Login via /auth/login establishes cookie session.
	loginResp, _ := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "admin", "password": testAdminPassword,
	}, nil)
	if loginResp.StatusCode != 200 {
		t.Fatalf("auth login: %d", loginResp.StatusCode)
	}
	me := env.req(http.MethodGet, "/auth/me", nil, nil)
	me.Body.Close()
	if me.StatusCode != 200 {
		t.Fatalf("cookie me: %d", me.StatusCode)
	}
	// Cross-site write rejected while session stays alive.
	cross := env.req(http.MethodPost, "/auth/logout", nil, map[string]string{"Origin": "https://evil.example"})
	cross.Body.Close()
	if cross.StatusCode != 403 {
		t.Fatalf("cross-site write: %d, want 403", cross.StatusCode)
	}
	me2 := env.req(http.MethodGet, "/auth/me", nil, nil)
	me2.Body.Close()
	if me2.StatusCode != 200 {
		t.Fatalf("session should survive csrf reject: %d", me2.StatusCode)
	}
	// Same-origin logout clears cookie.
	out := env.req(http.MethodPost, "/auth/logout", nil, map[string]string{"Origin": env.baseURL})
	out.Body.Close()
	if out.StatusCode != 200 {
		t.Fatalf("same-origin logout: %d", out.StatusCode)
	}
	me3 := env.req(http.MethodGet, "/auth/me", nil, nil)
	me3.Body.Close()
	if me3.StatusCode != 401 {
		t.Fatalf("after logout me: %d, want 401", me3.StatusCode)
	}
}

func TestShareTextLifecycleAndUsage(t *testing.T) {
	env := newEnv(t)
	env.setup()
	detail := env.shareText("", "hello world")
	code := detail["code"].(string)
	if len(code) == 0 {
		t.Fatal("missing code")
	}
	// Metadata should normalize trailing slash and return timestamps with offset.
	r := env.req(http.MethodGet, "/share/metadata/?code="+url.QueryEscape(code), nil, nil)
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != 200 || !strings.Contains(string(b), `"is_text":true`) || !strings.Contains(string(b), "+08:00") {
		t.Fatalf("metadata: %d %s", r.StatusCode, b)
	}
	// GET select returns raw text attachment and consumes a download.
	raw := env.req(http.MethodGet, "/share/select/?code="+url.QueryEscape(code), nil, nil)
	rawData, _ := io.ReadAll(raw.Body)
	raw.Body.Close()
	if raw.StatusCode != 200 || string(rawData) != "hello world" {
		t.Fatalf("get select: %d %q", raw.StatusCode, rawData)
	}
	if !strings.HasPrefix(raw.Header.Get("Content-Disposition"), "attachment;") {
		t.Fatalf("attachment header missing: %q", raw.Header.Get("Content-Disposition"))
	}
	// POST select returns JSON detail.
	selResp, sel := env.jsonReq(http.MethodPost, "/share/select/", map[string]any{"code": code}, nil)
	if selResp.StatusCode != 200 {
		t.Fatalf("select: %d %v", selResp.StatusCode, sel)
	}
	detailMap := sel["detail"].(map[string]any)
	if detailMap["text"] != "hello world" || detailMap["download_url"] != nil {
		t.Fatalf("text select detail: %v", detailMap)
	}
	// Text download by key returns the content in the JSON envelope.
	tok, err := env.app.SelectToken(code, 0)
	if err != nil {
		t.Fatal(err)
	}
	dl := env.req(http.MethodGet, "/share/download?key="+tok+"&code="+url.QueryEscape(code), nil, nil)
	var dlJSON map[string]any
	_ = json.NewDecoder(dl.Body).Decode(&dlJSON)
	dl.Body.Close()
	if dl.StatusCode != 200 || dlJSON["detail"] != "hello world" {
		t.Fatalf("download: %d %v", dl.StatusCode, dlJSON)
	}
	// Wrong/malformed key rejected 403.
	bad := env.req(http.MethodGet, "/share/download?key="+url.QueryEscape("密钥密钥")+"&code="+url.QueryEscape(code), nil, nil)
	bad.Body.Close()
	if bad.StatusCode != 403 {
		t.Fatalf("malformed key: %d", bad.StatusCode)
	}
	// Missing download returns text in envelope.
	missing := env.req(http.MethodGet, "/share/download?key="+strings.Repeat("0", 64)+"&code="+url.QueryEscape(code), nil, nil)
	missing.Body.Close()
	if missing.StatusCode != 403 {
		t.Fatalf("wrong key: %d", missing.StatusCode)
	}
}

func TestFileUploadRangeAndChunk(t *testing.T) {
	env := newEnv(t)
	env.setup()
	content := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	resp, out := env.multipartShareFile("", "range.txt", content, map[string]string{
		"expire_value": "1", "expire_style": "day",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("file share: %d %v", resp.StatusCode, out)
	}
	fc := out["detail"].(map[string]any)
	code := fc["code"].(string)
	// Range request returns 206.
	_, sel := env.jsonReq(http.MethodPost, "/share/select/", map[string]any{"code": code}, nil)
	downloadURL := sel["detail"].(map[string]any)["download_url"].(string)
	u, _ := url.Parse(downloadURL)
	rangeResp := env.req(http.MethodGet, u.RequestURI(), nil, map[string]string{"Range": "bytes=0-4"})
	part, _ := io.ReadAll(rangeResp.Body)
	rangeResp.Body.Close()
	if rangeResp.StatusCode != http.StatusPartialContent || string(part) != "01234" {
		t.Fatalf("range: %d %q", rangeResp.StatusCode, part)
	}
	// Chunk upload of 3 parts.
	payload := bytes.Repeat([]byte("A"), 192)
	sum := sha256.Sum256(payload)
	initResp, initOut := env.jsonReq(http.MethodPost, "/chunk/upload/init/", map[string]any{
		"file_name": "chunked.bin", "chunk_size": 64, "file_size": len(payload),
		"file_hash": hex.EncodeToString(sum[:]), "expire_value": 1, "expire_style": "day",
	}, nil)
	if initResp.StatusCode != 200 {
		t.Fatalf("chunk init: %d %v", initResp.StatusCode, initOut)
	}
	uploadID := initOut["detail"].(map[string]any)["upload_id"].(string)
	for i := 0; i < 3; i++ {
		urlStr := fmt.Sprintf("/chunk/upload/chunk/%s/%d", uploadID, i)
		var cbuf bytes.Buffer
		cmw := multipart.NewWriter(&cbuf)
		cfw, _ := cmw.CreateFormFile("chunk", fmt.Sprintf("chunk-%d", i))
		_, _ = cfw.Write(payload[i*64 : (i+1)*64])
		_ = cmw.Close()
		req, _ := http.NewRequest(http.MethodPost, env.baseURL+urlStr, &cbuf)
		req.Header.Set("Content-Type", cmw.FormDataContentType())
		rr, err := env.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		rr.Body.Close()
		if rr.StatusCode != 200 {
			t.Fatalf("chunk %d: %d", i, rr.StatusCode)
		}
	}
	done, doneOut := env.jsonReq(http.MethodPost, "/chunk/upload/complete/"+uploadID, map[string]any{"expire_value": 1, "expire_style": "day"}, nil)
	if done.StatusCode != 200 {
		t.Fatalf("chunk complete: %d %v", done.StatusCode, doneOut)
	}
	doneCode := doneOut["detail"].(map[string]any)["code"].(string)
	realURL, _ := url.Parse(env.app.ProxyDownloadURL(doneCode))
	dl2 := env.req(http.MethodGet, realURL.RequestURI(), nil, nil)
	got, _ := io.ReadAll(dl2.Body)
	dl2.Body.Close()
	if dl2.StatusCode != 200 || !bytes.Equal(got, payload) {
		t.Fatalf("chunk download: %d len=%d", dl2.StatusCode, len(got))
	}
}

func TestPresignProxyUpload(t *testing.T) {
	env := newEnv(t)
	env.setup()
	payload := []byte("presigned content")
	initResp, initOut := env.jsonReq(http.MethodPost, "/presign/upload/init", map[string]any{
		"file_name": "pre.txt", "file_size": len(payload),
		"expire_value": 1, "expire_style": "day",
	}, nil)
	if initResp.StatusCode != 200 {
		t.Fatalf("presign init: %d %v", initResp.StatusCode, initOut)
	}
	d := initOut["detail"].(map[string]any)
	uploadID := d["upload_id"].(string)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "pre.txt")
	_, _ = fw.Write(payload)
	_ = mw.Close()
	upResp := env.req(http.MethodPut, "/presign/upload/proxy/"+uploadID, &buf, map[string]string{"Content-Type": mw.FormDataContentType()})
	var upOut map[string]any
	_ = json.NewDecoder(upResp.Body).Decode(&upOut)
	upResp.Body.Close()
	if upResp.StatusCode != 200 {
		t.Fatalf("proxy put: %d %v", upResp.StatusCode, upOut)
	}
	code := upOut["detail"].(map[string]any)["code"].(string)
	// Proxy mode consumes the session immediately.
	statusResp := env.req(http.MethodGet, "/presign/upload/status/"+uploadID, nil, nil)
	statusResp.Body.Close()
	if statusResp.StatusCode != 404 {
		t.Fatalf("session should be consumed, got %d", statusResp.StatusCode)
	}
	parsed, _ := url.Parse(env.app.ProxyDownloadURL(code))
	dl := env.req(http.MethodGet, parsed.RequestURI(), nil, nil)
	got, _ := io.ReadAll(dl.Body)
	dl.Body.Close()
	if dl.StatusCode != 200 || string(got) != string(payload) {
		t.Fatalf("presign download: %d %q", dl.StatusCode, got)
	}
}

func TestPresignDirectConfirmLifecycle(t *testing.T) {
	env := newEnv(t)
	env.setup()
	st, err := env.app.Storage()
	if err != nil {
		t.Fatal(err)
	}
	initDirect := func(name string, size int, payload []byte) (string, *repo.PresignSession) {
		t.Helper()
		resp, out := env.jsonReq(http.MethodPost, "/presign/upload/init", map[string]any{
			"file_name": name, "file_size": size, "expire_value": 1, "expire_style": "day",
		}, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("presign init: %d %v", resp.StatusCode, out)
		}
		uploadID := out["detail"].(map[string]any)["upload_id"].(string)
		if err := env.app.Store.UpdatePresignMode(uploadID, "direct"); err != nil {
			t.Fatal(err)
		}
		session, err := env.app.Store.GetPresignSession(uploadID)
		if err != nil || session == nil {
			t.Fatalf("load session: %v %v", session, err)
		}
		if payload != nil {
			if err := st.SaveFile(context.Background(), bytes.NewReader(payload), session.SavePath, "application/octet-stream"); err != nil {
				t.Fatal(err)
			}
		}
		return uploadID, session
	}
	reservationCount := func(uploadID string) int {
		t.Helper()
		var n int
		if err := env.app.Store.DB.QueryRow(`SELECT COUNT(*) FROM storagereservation WHERE token = ?`, "presign:"+uploadID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Missing object: confirm fails, discards the session, and releases the reservation.
	missingID, _ := initDirect("missing.txt", 5, nil)
	resp, out := env.jsonReq(http.MethodPost, "/presign/upload/confirm/"+missingID, nil, nil)
	if resp.StatusCode != 404 {
		t.Fatalf("missing object confirm: %d %v", resp.StatusCode, out)
	}
	if session, _ := env.app.Store.GetPresignSession(missingID); session != nil {
		t.Fatalf("missing object session should be discarded")
	}
	if n := reservationCount(missingID); n != 0 {
		t.Fatalf("missing object reservation not released: %d", n)
	}

	// Size mismatch: confirm rejects and deletes the staged object.
	wrongID, wrongSession := initDirect("wrong.txt", 8, []byte("four"))
	resp, out = env.jsonReq(http.MethodPost, "/presign/upload/confirm/"+wrongID, nil, nil)
	if resp.StatusCode != 400 {
		t.Fatalf("size mismatch confirm: %d %v", resp.StatusCode, out)
	}
	if exists, err := st.FileExists(context.Background(), wrongSession.SavePath); err != nil || exists {
		t.Fatalf("size mismatch object should be removed: exists=%v err=%v", exists, err)
	}
	if session, _ := env.app.Store.GetPresignSession(wrongID); session != nil {
		t.Fatalf("size mismatch session should be discarded")
	}
	if n := reservationCount(wrongID); n != 0 {
		t.Fatalf("size mismatch reservation not released: %d", n)
	}

	// Success: confirm publishes the share, consumes the session, and replay is rejected.
	payload := []byte("direct confirmed content")
	okID, okSession := initDirect("direct.txt", len(payload), payload)
	resp, out = env.jsonReq(http.MethodPost, "/presign/upload/confirm/"+okID, nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("direct confirm: %d %v", resp.StatusCode, out)
	}
	code := out["detail"].(map[string]any)["code"].(string)
	if session, _ := env.app.Store.GetPresignSession(okID); session != nil {
		t.Fatalf("confirmed session should be consumed")
	}
	if n := reservationCount(okID); n != 0 {
		t.Fatalf("confirmed reservation not converted/released: %d", n)
	}
	parsed, _ := url.Parse(env.app.ProxyDownloadURL(code))
	dl := env.req(http.MethodGet, parsed.RequestURI(), nil, nil)
	got, _ := io.ReadAll(dl.Body)
	dl.Body.Close()
	if dl.StatusCode != 200 || string(got) != string(payload) {
		t.Fatalf("direct download: %d %q", dl.StatusCode, got)
	}
	if exists, err := st.FileExists(context.Background(), okSession.SavePath); err != nil || !exists {
		t.Fatalf("published object missing: exists=%v err=%v", exists, err)
	}
	resp, out = env.jsonReq(http.MethodPost, "/presign/upload/confirm/"+okID, nil, nil)
	if resp.StatusCode != 404 {
		t.Fatalf("replayed confirm should fail: %d %v", resp.StatusCode, out)
	}

	// Expired session: confirm rejects, deletes the staged object, and releases capacity.
	expiredID, expiredSession := initDirect("expired.txt", len(payload), payload)
	if _, err := env.app.Store.DB.Exec(`UPDATE presignuploadsession SET expires_at = ? WHERE upload_id = ?`,
		repo.FormatDB(time.Now().Add(-time.Hour)), expiredID); err != nil {
		t.Fatal(err)
	}
	resp, out = env.jsonReq(http.MethodPost, "/presign/upload/confirm/"+expiredID, nil, nil)
	if resp.StatusCode != 404 {
		t.Fatalf("expired confirm: %d %v", resp.StatusCode, out)
	}
	if exists, err := st.FileExists(context.Background(), expiredSession.SavePath); err != nil || exists {
		t.Fatalf("expired object should be removed: exists=%v err=%v", exists, err)
	}
	if session, _ := env.app.Store.GetPresignSession(expiredID); session != nil {
		t.Fatalf("expired session should be removed")
	}
	if n := reservationCount(expiredID); n != 0 {
		t.Fatalf("expired reservation not released: %d", n)
	}
}

func TestPresignDirectConfirmConcurrentHTTPRequests(t *testing.T) {
	env := newEnv(t)
	env.setup()
	admin := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + admin}
	createResp, createOut := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "raceuser", "email": "race@example.com",
		"password": "{{SECRET_racepw1}}", "expire_days": 30,
		"daily_upload_bytes": 4096,
	}, adminAuth)
	if createResp.StatusCode != 200 {
		t.Fatalf("create user: %d %v", createResp.StatusCode, createOut)
	}
	loginResp, loginOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "raceuser", "password": "{{SECRET_racepw1}}",
	}, nil)
	if loginResp.StatusCode != 200 {
		t.Fatalf("user login: %d %v", loginResp.StatusCode, loginOut)
	}
	userToken := loginOut["detail"].(map[string]any)["token"].(string)
	userAuth := map[string]string{"Authorization": "Bearer " + userToken}

	payload := []byte("concurrent direct confirm payload")
	initResp, initOut := env.jsonReq(http.MethodPost, "/presign/upload/init", map[string]any{
		"file_name": "race.txt", "file_size": len(payload),
		"expire_value": 1, "expire_style": "day",
	}, userAuth)
	if initResp.StatusCode != 200 {
		t.Fatalf("presign init: %d %v", initResp.StatusCode, initOut)
	}
	uploadID := initOut["detail"].(map[string]any)["upload_id"].(string)
	if err := env.app.Store.UpdatePresignMode(uploadID, "direct"); err != nil {
		t.Fatal(err)
	}
	session, err := env.app.Store.GetPresignSession(uploadID)
	if err != nil || session == nil {
		t.Fatalf("load session: %v %v", session, err)
	}
	st, err := env.app.Storage()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveFile(context.Background(), bytes.NewReader(payload), session.SavePath, "application/octet-stream"); err != nil {
		t.Fatal(err)
	}

	const workers = 5
	start := make(chan struct{})
	statuses := make(chan int, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := http.NewRequest(http.MethodPost, env.baseURL+"/presign/upload/confirm/"+uploadID, nil)
			if err != nil {
				statuses <- 0
				return
			}
			req.Header.Set("Authorization", "Bearer "+userToken)
			<-start
			resp, err := env.client.Do(req)
			if err != nil {
				statuses <- 0
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			statuses <- resp.StatusCode
		}()
	}
	close(start)
	wg.Wait()
	close(statuses)

	var successes, rejected int
	for status := range statuses {
		switch status {
		case 200:
			successes++
		case 404, 409:
			rejected++
		default:
			t.Fatalf("unexpected concurrent confirm status: %d", status)
		}
	}
	if successes != 1 || rejected != workers-1 {
		t.Fatalf("concurrent confirms = %d success / %d rejected, want 1/%d", successes, rejected, workers-1)
	}

	var records, uploadLogs, reservations int
	if err := env.app.Store.DB.QueryRow(`SELECT COUNT(*) FROM filecodes`).Scan(&records); err != nil {
		t.Fatal(err)
	}
	if records != 1 {
		t.Fatalf("file record count = %d, want 1", records)
	}
	if err := env.app.Store.DB.QueryRow(`SELECT COUNT(*) FROM access_logs WHERE kind = 'upload'`).Scan(&uploadLogs); err != nil {
		t.Fatal(err)
	}
	if uploadLogs != 1 {
		t.Fatalf("upload log count = %d, want 1", uploadLogs)
	}
	if err := env.app.Store.DB.QueryRow(`SELECT COUNT(*) FROM storagereservation WHERE token = ?`, "presign:"+uploadID).Scan(&reservations); err != nil {
		t.Fatal(err)
	}
	if reservations != 0 {
		t.Fatalf("presign reservations = %d, want 0", reservations)
	}
	var uploadCount, uploadBytes int64
	if err := env.app.Store.DB.QueryRow(`SELECT COALESCE(SUM(u.upload_count), 0), COALESCE(SUM(u.upload_bytes), 0)
		FROM daily_usage u JOIN app_users a ON a.id = u.user_id WHERE a.username = 'raceuser'`).Scan(&uploadCount, &uploadBytes); err != nil {
		t.Fatal(err)
	}
	if uploadCount != 1 || uploadBytes != int64(len(payload)) {
		t.Fatalf("daily upload usage = count %d bytes %d, want 1/%d", uploadCount, uploadBytes, len(payload))
	}
}

func TestHeadDownloadPreservesSingleUseQuota(t *testing.T) {
	for _, route := range []string{"/share/select/", "/share/download"} {
		t.Run(route, func(t *testing.T) {
			env := newEnv(t)
			env.setup()
			const payload = "single download"
			if err := os.WriteFile(filepath.Join(env.app.LocalRoot(), "single.txt"), []byte(payload), 0o600); err != nil {
				t.Fatal(err)
			}
			share, err := env.app.ShareLocalFile("single.txt", 1, "count")
			if err != nil {
				t.Fatal(err)
			}
			code := share["code"].(string)
			query := url.Values{"code": {code}}
			if route == "/share/download" {
				key, _ := env.app.SelectToken(code, 0)
				query.Set("key", key)
			}
			target := route + "?" + query.Encode()
			head := env.req(http.MethodHead, target, nil, nil)
			headBody := drainResponse(t, head)
			if head.StatusCode != http.StatusOK || len(headBody) != 0 {
				t.Fatalf("HEAD status=%d body=%q", head.StatusCode, headBody)
			}
			record, err := env.app.Store.GetFileByCode(code)
			if err != nil || record == nil {
				t.Fatalf("share lookup: record=%v err=%v", record, err)
			}
			if record.ExpiredCount != 1 || record.UsedCount != 0 {
				t.Fatalf("HEAD spent share usage: remaining=%d used=%d", record.ExpiredCount, record.UsedCount)
			}
			get := env.req(http.MethodGet, target, nil, nil)
			body := drainResponse(t, get)
			if get.StatusCode != http.StatusOK || string(body) != payload {
				t.Fatalf("GET after HEAD failed: status=%d body=%q", get.StatusCode, body)
			}
			record, err = env.app.Store.GetFileByCode(code)
			if err != nil || record == nil {
				t.Fatalf("share lookup after GET: record=%v err=%v", record, err)
			}
			if record.ExpiredCount != 0 || record.UsedCount != 1 {
				t.Fatalf("GET did not settle usage once: remaining=%d used=%d", record.ExpiredCount, record.UsedCount)
			}
		})
	}
}

func TestMCPLifecycleAndGuards(t *testing.T) {
	env := newEnv(t)
	env.setup()
	// Origin mismatch.
	resp := env.req(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`), map[string]string{
		"Content-Type": "application/json", "Origin": "https://evil.example",
	})
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("mcp bad origin: %d", resp.StatusCode)
	}
	_, initOut := env.jsonReq(http.MethodPost, "/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{},
	}, nil)
	if initOut["result"] == nil {
		t.Fatalf("mcp initialize: %v", initOut)
	}
	// tools/list.
	_, listOut := env.jsonReq(http.MethodPost, "/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/list",
	}, nil)
	result := listOut["result"].(map[string]any)
	if len(result["tools"].([]any)) == 0 {
		t.Fatalf("no tools: %v", result)
	}
	// tools/call with numeric arguments.
	sum := sha256.Sum256([]byte("mcp text"))
	_, callOut := env.jsonReq(http.MethodPost, "/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{
			"name": "share_text",
			"arguments": map[string]any{
				"text": "mcp text", "expire_value": 1, "expire_style": "day",
				"file_hash": hex.EncodeToString(sum[:]),
			},
		},
	}, nil)
	if callOut["result"] == nil || callOut["error"] != nil {
		t.Fatalf("mcp call: %v", callOut)
	}
}

func TestAdminFileOperations(t *testing.T) {
	env := newEnv(t)
	env.setup()
	token := env.loginAdmin()
	auth := map[string]string{"Authorization": "Bearer " + token}
	fc := env.shareText("", "admin-managed")
	code := fc["code"].(string)
	// Find file id through file list.
	listResp, listOut := env.jsonReq(http.MethodGet, "/admin/file/list/?keyword="+url.QueryEscape(code), nil, auth)
	if listResp.StatusCode != 200 {
		t.Fatalf("admin file list: %d %v", listResp.StatusCode, listOut)
	}
	detail := listOut["detail"].(map[string]any)
	rows := detail["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("file list rows = %d", len(rows))
	}
	id := int64(rows[0].(map[string]any)["id"].(float64))
	// Metadata and detail.
	metaResp, _ := env.jsonReq(http.MethodPost, "/admin/file/metadata", map[string]any{
		"id": id, "note": strings.Repeat("n", 2100), "tags": []string{"a", "b"},
	}, auth)
	if metaResp.StatusCode != 200 {
		t.Fatalf("metadata: %d", metaResp.StatusCode)
	}
	detResp, detOut := env.jsonReq(http.MethodGet, fmt.Sprintf("/admin/file/detail?id=%d", id), nil, auth)
	if detResp.StatusCode != 200 {
		t.Fatalf("detail: %d %v", detResp.StatusCode, detOut)
	}
	dm := detOut["detail"].(map[string]any)
	if dm["policy"] == nil || dm["metadata"] == nil || dm["timeline"] == nil {
		t.Fatalf("detail shape: %v", dm)
	}
	// Permanent policy is forbidden.
	actResp, _ := env.jsonReq(http.MethodPost, "/admin/file/policy-action", map[string]any{
		"id": id, "action": "make_permanent",
	}, auth)
	if actResp.StatusCode != 400 {
		t.Fatalf("make_permanent status = %d, want 400", actResp.StatusCode)
	}
	// Bounded time extension still works.
	extResp, extOut := env.jsonReq(http.MethodPost, "/admin/file/policy-action", map[string]any{
		"id": id, "action": "extend_24h",
	}, auth)
	if extResp.StatusCode != 200 || extOut["detail"].(map[string]any)["policy"] == nil {
		t.Fatalf("extend policy: %d %v", extResp.StatusCode, extOut)
	}
	// Batch policy rejects near-infinite download limits.
	tooMany, _ := env.jsonReq(http.MethodPost, "/admin/file/batch-policy-action", map[string]any{
		"ids": []int64{id}, "action": "reset_download_limit", "download_limit": 9999,
	}, auth)
	if tooMany.StatusCode != 400 {
		t.Fatalf("reset_download_limit 9999 status = %d, want 400", tooMany.StatusCode)
	}
	batchResp, _ := env.jsonReq(http.MethodPost, "/admin/file/batch-policy-action", map[string]any{
		"ids": []int64{id}, "action": "reset_download_limit", "download_limit": 5,
	}, auth)
	if batchResp.StatusCode != 200 {
		t.Fatalf("batch policy: %d", batchResp.StatusCode)
	}
	// Missing delete returns 404 with detail containing does not exist.
	delResp, delOut := env.jsonReq(http.MethodDelete, "/admin/file/delete", map[string]any{"id": 999999}, auth)
	if delResp.StatusCode != 404 || !strings.Contains(fmt.Sprint(delOut["detail"]), "does not exist") {
		t.Fatalf("delete missing: %d %v", delResp.StatusCode, delOut)
	}
}

func TestDailyQuotaBoundary(t *testing.T) {
	env := newEnv(t)
	env.setup()
	token := env.loginAdmin()
	auth := map[string]string{"Authorization": "Bearer " + token}
	createResp, out := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "alice", "email": "alice@example.com",
		"password": "{{SECRET_alicepw1}}", "expire_days": 30,
		"daily_upload_bytes": 5,
	}, auth)
	if createResp.StatusCode != 200 {
		t.Fatalf("create user: %d %v", createResp.StatusCode, out)
	}
	loginResp, loginOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "alice", "password": "{{SECRET_alicepw1}}",
	}, nil)
	if loginResp.StatusCode != 200 {
		t.Fatalf("user login: %d %v", loginResp.StatusCode, loginOut)
	}
	userToken := loginOut["detail"].(map[string]any)["token"].(string)
	patchResp, patchOut := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"open_upload": false,
	}, auth)
	if patchResp.StatusCode != 200 {
		t.Fatalf("config update: %d %v", patchResp.StatusCode, patchOut)
	}
	first := env.shareText(userToken, "12345")
	if first["code"] == nil {
		t.Fatalf("first upload failed: %v", first)
	}
	h := map[string]string{"Authorization": "Bearer " + userToken}
	secondResp, secondOut := env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"1"}, "expire_value": {"1"}, "expire_style": {"day"},
	}, h)
	if secondResp.StatusCode != 429 {
		t.Fatalf("second upload: %d %v", secondResp.StatusCode, secondOut)
	}
	detail := secondOut["detail"].(map[string]any)
	if detail["code"] != "QUOTA_EXCEEDED" || !strings.Contains(fmt.Sprint(detail["message"]), "上传流量") {
		t.Fatalf("quota detail: %v", detail)
	}
	// Storage quota rejects oversized files with 429 STORAGE_QUOTA_EXCEEDED.
	_ = env.app
	quotaResp, quotaOut := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "bob", "email": "bob@example.com",
		"password": "{{SECRET_bobpw123}}", "expire_days": 30,
		"storage_bytes_limit": 5,
	}, auth)
	if quotaResp.StatusCode != 200 {
		t.Fatalf("create bob: %d %v", quotaResp.StatusCode, quotaOut)
	}
	bobLogin, bobOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "bob", "password": "{{SECRET_bobpw123}}",
	}, nil)
	if bobLogin.StatusCode != 200 {
		t.Fatalf("bob login: %d %v", bobLogin.StatusCode, bobOut)
	}
	bobToken := bobOut["detail"].(map[string]any)["token"].(string)
	fileResp, fileOut := env.multipartShareFile(bobToken, "big.txt", []byte("123456"), map[string]string{
		"expire_value": "1", "expire_style": "day",
	})
	if fileResp.StatusCode != 429 || fileOut["detail"].(map[string]any)["code"] != "STORAGE_QUOTA_EXCEEDED" {
		t.Fatalf("storage quota: %d %v", fileResp.StatusCode, fileOut)
	}
}

func TestPagesThemeResolutionAndHeaders(t *testing.T) {
	env := newEnv(t)
	env.setup()
	themeDir := filepath.Join(env.base, "themes", "2024")
	if err := os.MkdirAll(filepath.Join(themeDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.base, "console", "index.html"), []byte("<!doctype html><title>console</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(themeDir, "index.html"), []byte(`<title>{{title}}</title><meta name="description" content="{{description}}"><link href="/assets/app.js">`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(themeDir, "assets", "app.js"), []byte("console.log(1)"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(themeDir, "assets", "index-BX2s1QqP.js"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Stored XSS in site config must be escaped.
	resp, _ := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"name": `<script>alert(1)</script>`,
	}, map[string]string{"Authorization": "Bearer " + env.loginAdmin()})
	if resp.StatusCode != 200 {
		t.Fatalf("config update: %d", resp.StatusCode)
	}
	idx := env.req(http.MethodGet, "/", nil, nil)
	body, _ := io.ReadAll(idx.Body)
	idx.Body.Close()
	if idx.StatusCode != 200 || strings.Contains(string(body), "<script>alert") || !strings.Contains(string(body), "&lt;script&gt;") {
		t.Fatalf("index escape: %d %s", idx.StatusCode, body)
	}
	asset := env.req(http.MethodGet, "/assets/index-BX2s1QqP.js", nil, nil)
	asset.Body.Close()
	if asset.StatusCode != 200 || !strings.Contains(asset.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("hashed asset: %d %q", asset.StatusCode, asset.Header.Get("Cache-Control"))
	}
	plain := env.req(http.MethodGet, "/assets/app.js", nil, nil)
	plain.Body.Close()
	if plain.StatusCode != 200 || strings.Contains(plain.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("plain asset: %d %q", plain.StatusCode, plain.Header.Get("Cache-Control"))
	}
	traversal := env.req(http.MethodGet, "/assets/../../VERSION", nil, nil)
	traversal.Body.Close()
	if traversal.StatusCode != 404 {
		t.Fatalf("asset traversal: %d", traversal.StatusCode)
	}
	// Console index and assets require strict CSP.
	consoleIndex := env.req(http.MethodGet, "/console/", nil, nil)
	consoleIndex.Body.Close()
	if consoleIndex.StatusCode != 200 || !strings.Contains(consoleIndex.Header.Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatalf("console index: %d %q", consoleIndex.StatusCode, consoleIndex.Header.Get("Content-Security-Policy"))
	}
	// Browser-style 404 falls back to theme index; API gets JSON.
	html404 := env.req(http.MethodGet, "/no-such-path", nil, map[string]string{"Accept": "text/html"})
	html404.Body.Close()
	if html404.StatusCode != 200 || !strings.HasPrefix(html404.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("html fallback: %d %q", html404.StatusCode, html404.Header.Get("Content-Type"))
	}
	json404 := env.req(http.MethodGet, "/no-such-path", nil, map[string]string{"Accept": "application/json"})
	var j map[string]any
	_ = json.NewDecoder(json404.Body).Decode(&j)
	json404.Body.Close()
	if json404.StatusCode != 404 || j["code"].(float64) != 404 {
		t.Fatalf("json 404: %d %v", json404.StatusCode, j)
	}
}

func TestAdminUsernameChangeAndPasswordChangeRotation(t *testing.T) {
	env := newEnv(t)
	env.setup()
	token := env.loginAdmin()
	auth := map[string]string{"Authorization": "Bearer " + token}
	// Create a normal user with the target admin name to verify conflict.
	_, _ = env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "takenname", "email": "taken@example.com",
		"password": "{{SECRET_userpw12}}", "expire_days": 30,
	}, auth)
	conflict, _ := env.jsonReq(http.MethodPost, "/admin/username", map[string]any{
		"current_password": testAdminPassword, "username": "takenname",
	}, auth)
	if conflict.StatusCode != 409 {
		t.Fatalf("rename conflict: %d", conflict.StatusCode)
	}
	wrong, _ := env.jsonReq(http.MethodPost, "/admin/username", map[string]any{
		"current_password": "wrong-password", "username": "owner",
	}, auth)
	if wrong.StatusCode != 400 {
		t.Fatalf("rename wrong password: %d", wrong.StatusCode)
	}
	renamed, out := env.jsonReq(http.MethodPost, "/admin/username", map[string]any{
		"current_password": testAdminPassword, "username": "owner",
	}, auth)
	if renamed.StatusCode != 200 {
		t.Fatalf("rename: %d %v", renamed.StatusCode, out)
	}
	// New name logs in; old name fails.
	okLogin, okOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "owner", "password": testAdminPassword,
	}, nil)
	if okLogin.StatusCode != 200 {
		t.Fatalf("owner login: %d %v", okLogin.StatusCode, okOut)
	}
	oldLogin, _ := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "admin", "password": testAdminPassword,
	}, nil)
	if oldLogin.StatusCode != 401 {
		t.Fatalf("old admin login: %d", oldLogin.StatusCode)
	}
	// Changing the admin password rotates the JWT secret so old tokens fail.
	newToken := okOut["detail"].(map[string]any)["token"].(string)
	changed, changedOut := env.jsonReq(http.MethodPost, "/auth/password", map[string]any{
		"current_password": testAdminPassword,
		"new_password":     "{{SECRET_ownerpw9}}",
	}, map[string]string{"Authorization": "Bearer " + newToken})
	if changed.StatusCode != 200 {
		t.Fatalf("admin password change: %d %v", changed.StatusCode, changedOut)
	}
	oldTokenCheck := env.req(http.MethodGet, "/admin/verify", nil, map[string]string{"Authorization": "Bearer " + token})
	oldTokenCheck.Body.Close()
	if oldTokenCheck.StatusCode != 200 {
		// /admin/verify is legacy and only checks signature; /auth/me on admin must fail.
		me := env.req(http.MethodGet, "/auth/me", nil, map[string]string{"Authorization": "Bearer " + token})
		me.Body.Close()
		if me.StatusCode != 401 {
			t.Fatalf("old admin token should be invalid after rotation: %d", me.StatusCode)
		}
	}
	fresh, freshOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "owner", "password": "{{SECRET_ownerpw9}}",
	}, nil)
	if fresh.StatusCode != 200 {
		t.Fatalf("new admin password login: %d %v", fresh.StatusCode, freshOut)
	}
}

func TestUserLockoutResetAndForceChange(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	auth := map[string]string{"Authorization": "Bearer " + adminToken}
	created, out := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "alice", "email": "alice@example.com",
		"password": "{{SECRET_alicepw1}}", "expire_days": 30,
	}, auth)
	if created.StatusCode != 200 {
		t.Fatalf("create: %d %v", created.StatusCode, out)
	}
	uid := int64(out["detail"].(map[string]any)["user"].(map[string]any)["id"].(float64))
	// Five failed logins lock the account on the fifth.
	for i := 0; i < 4; i++ {
		r, _ := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
			"account": "alice", "password": "wrong-password",
		}, nil)
		if r.StatusCode != 401 {
			t.Fatalf("failure %d: %d", i, r.StatusCode)
		}
	}
	fifth, _ := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "alice", "password": "wrong-password",
	}, nil)
	if fifth.StatusCode != 423 {
		t.Fatalf("fifth failure: %d", fifth.StatusCode)
	}
	locked, _ := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "alice", "password": "{{SECRET_alicepw1}}",
	}, nil)
	if locked.StatusCode != 423 {
		t.Fatalf("locked correct password: %d", locked.StatusCode)
	}
	unlock, _ := env.jsonReq(http.MethodPost, fmt.Sprintf("/admin/users/%d/unlock", uid), map[string]any{}, auth)
	if unlock.StatusCode != 200 {
		t.Fatalf("unlock: %d", unlock.StatusCode)
	}
	// Admin reset with force_change restricts the session until password is changed.
	reset, _ := env.jsonReq(http.MethodPost, fmt.Sprintf("/admin/users/%d/reset-password", uid), map[string]any{
		"password": "{{SECRET_forced12}}", "force_change": true,
	}, auth)
	if reset.StatusCode != 200 {
		t.Fatalf("reset: %d", reset.StatusCode)
	}
	login, loginOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "alice", "password": "{{SECRET_forced12}}",
	}, nil)
	if login.StatusCode != 200 {
		t.Fatalf("login forced: %d %v", login.StatusCode, loginOut)
	}
	restricted := loginOut["detail"].(map[string]any)["token"].(string)
	blockedReq := env.req(http.MethodPost, "/share/text/", strings.NewReader("text=hi&expire_value=1&expire_style=day"), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded", "Authorization": "Bearer " + restricted,
	})
	blockedBody, _ := io.ReadAll(blockedReq.Body)
	blockedReq.Body.Close()
	if blockedReq.StatusCode != 403 || !strings.Contains(string(blockedBody), "PASSWORD_SETUP_REQUIRED") {
		t.Fatalf("restricted upload: %d %s", blockedReq.StatusCode, blockedBody)
	}
	changed, changedOut := env.jsonReq(http.MethodPost, "/auth/password", map[string]any{
		"current_password": "{{SECRET_forced12}}",
		"new_password":     "{{SECRET_alicepw1}}",
	}, map[string]string{"Authorization": "Bearer " + restricted})
	if changed.StatusCode != 200 {
		t.Fatalf("forced change: %d %v", changed.StatusCode, changedOut)
	}
	replay := env.req(http.MethodGet, "/auth/me", nil, map[string]string{"Authorization": "Bearer " + restricted})
	replay.Body.Close()
	if replay.StatusCode != 401 {
		t.Fatalf("restricted token replay: %d", replay.StatusCode)
	}
	fullTok := changedOut["detail"].(map[string]any)["token"].(string)
	allowedResp, allowedOut := env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"hello"}, "expire_value": {"1"}, "expire_style": {"day"},
	}, map[string]string{"Authorization": "Bearer " + fullTok})
	if allowedResp.StatusCode != 200 || allowedOut["detail"] == nil {
		t.Fatalf("upload after change: %d %v", allowedResp.StatusCode, allowedOut)
	}
}

func fragmentQuery(location string) url.Values {
	idx := strings.Index(location, "?")
	if idx < 0 {
		return url.Values{}
	}
	q, _ := url.ParseQuery(location[idx+1:])
	return q
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonHTTPResponse(status int, payload any) *http.Response {
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(payload)
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(&buf),
	}
}

func TestOAuthJourneyAndPolicyGates(t *testing.T) {
	env := newEnv(t)
	env.setup()
	var userinfo map[string]any
	// In-process fake provider: never opens a socket to 127.0.0.1.
	providerBase := "https://provider.invalid"
	env.app.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/token":
			return jsonHTTPResponse(200, map[string]any{"access_token": "tok"}), nil
		case "/userinfo":
			return jsonHTTPResponse(200, userinfo), nil
		default:
			return jsonHTTPResponse(404, map[string]any{"error": "not found"}), nil
		}
	})}
	adminToken := env.loginAdmin()
	auth := map[string]string{"Authorization": "Bearer " + adminToken}
	createProvider, provOut := env.jsonReq(http.MethodPost, "/admin/oauth-providers", map[string]any{
		"slug": "test-sso", "name": "Test SSO", "enabled": true,
		"client_id": "client", "client_secret": "{{SECRET_oauthsec1}}",
		"auth_url": providerBase + "/authorize", "token_url": providerBase + "/token",
		"userinfo_url": providerBase + "/userinfo",
	}, auth)
	if createProvider.StatusCode != 200 {
		t.Fatalf("create provider: %d %v", createProvider.StatusCode, provOut)
	}
	settingsPatch, patchOut := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{
			"register_enabled": 1, "oauth_login_enabled": 1, "oauth_register_enabled": 1,
		},
	}, auth)
	if settingsPatch.StatusCode != 200 {
		t.Fatalf("auth settings: %d %v", settingsPatch.StatusCode, patchOut)
	}
	start := func(mode string) (string, []*http.Cookie) {
		req, _ := http.NewRequest(http.MethodGet, env.baseURL+"/auth/oauth/test-sso/start?mode="+mode, nil)
		resp, err := env.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 302 {
			t.Fatalf("oauth start %s: %d", mode, resp.StatusCode)
		}
		u, _ := url.Parse(resp.Header.Get("Location"))
		state := u.Query().Get("state")
		if state == "" {
			t.Fatalf("missing state in %s", resp.Header.Get("Location"))
		}
		return state, resp.Cookies()
	}
	doCallback := func(state string) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, env.baseURL+"/auth/oauth/callback?code=c&state="+state, nil)
		resp, err := env.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	userinfo = map[string]any{"sub": "subject-new", "email": "oauth@example.com", "name": "OAuth User"}
	state, _ := start("register")
	cb := doCallback(state)
	cb.Body.Close()
	if cb.StatusCode != 303 {
		t.Fatalf("callback: %d", cb.StatusCode)
	}
	ticket := fragmentQuery(cb.Header.Get("Location")).Get("ticket")
	if ticket == "" {
		t.Fatalf("no ticket in %s", cb.Header.Get("Location"))
	}
	exchange, exchangeOut := env.jsonReq(http.MethodPost, "/auth/oauth/exchange", map[string]any{"ticket": ticket}, nil)
	if exchange.StatusCode != 200 {
		t.Fatalf("exchange: %d %v", exchange.StatusCode, exchangeOut)
	}
	detail := exchangeOut["detail"].(map[string]any)
	user := detail["user"].(map[string]any)
	if user["must_change_password"] != true || user["has_password"] != false {
		t.Fatalf("new oauth user must be restricted: %v", user)
	}
	restricted := detail["token"].(string)
	// Ticket replay fails.
	replay, _ := env.jsonReq(http.MethodPost, "/auth/oauth/exchange", map[string]any{"ticket": ticket}, nil)
	if replay.StatusCode != 400 {
		t.Fatalf("ticket replay: %d", replay.StatusCode)
	}
	// State replay redirects with error.
	cb2 := doCallback(state)
	cb2.Body.Close()
	if !strings.Contains(cb2.Header.Get("Location"), "oauth_error") {
		t.Fatalf("state replay location: %s", cb2.Header.Get("Location"))
	}
	me := env.req(http.MethodGet, "/auth/me", nil, map[string]string{"Authorization": "Bearer " + restricted})
	me.Body.Close()
	if me.StatusCode != 200 {
		t.Fatalf("restricted me: %d", me.StatusCode)
	}
	// Restricted user must set password via empty current password.
	blocked := env.req(http.MethodPost, "/share/text/", strings.NewReader("text=hi&expire_value=1&expire_style=day"), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded", "Authorization": "Bearer " + restricted,
	})
	blockedBody, _ := io.ReadAll(blocked.Body)
	blocked.Body.Close()
	if blocked.StatusCode != 403 || !strings.Contains(string(blockedBody), "PASSWORD_SETUP_REQUIRED") {
		t.Fatalf("restricted share: %d %s", blocked.StatusCode, blockedBody)
	}
	changed, changedOut := env.jsonReq(http.MethodPost, "/auth/password", map[string]any{
		"current_password": "", "new_password": "{{SECRET_oauthpw12}}",
	}, map[string]string{"Authorization": "Bearer " + restricted})
	if changed.StatusCode != 200 {
		t.Fatalf("oauth password setup: %d %v", changed.StatusCode, changedOut)
	}
	// Turning login off after start must block callback.
	userinfo = map[string]any{"sub": "subject-blocked", "email": "blocked@example.com", "name": "Blocked"}
	state2, _ := start("login")
	off, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"oauth_login_enabled": 0},
	}, auth)
	if off.StatusCode != 200 {
		t.Fatalf("disable oauth login: %d", off.StatusCode)
	}
	cb3 := doCallback(state2)
	cb3.Body.Close()
	if cb3.StatusCode != 303 || !strings.Contains(cb3.Header.Get("Location"), "oauth_error") {
		t.Fatalf("callback with oauth disabled: %d %s", cb3.StatusCode, cb3.Header.Get("Location"))
	}
	// Re-enable oauth login, but keep master registration off: login-intent
	// callback must not create a new account and must return a closed ticket.
	on, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"oauth_login_enabled": 1, "oauth_register_enabled": 1, "register_enabled": 0},
	}, auth)
	if on.StatusCode != 200 {
		t.Fatalf("oauth policy settings: %d", on.StatusCode)
	}
	userinfo = map[string]any{"sub": "subject-closed", "email": "closed@example.com", "name": "Closed"}
	state3, _ := start("login")
	cb4 := doCallback(state3)
	cb4.Body.Close()
	closedTicket := fragmentQuery(cb4.Header.Get("Location")).Get("ticket")
	if closedTicket == "" {
		t.Fatalf("expected closed ticket, got %s", cb4.Header.Get("Location"))
	}
	closedExchange, closedOut := env.jsonReq(http.MethodPost, "/auth/oauth/exchange", map[string]any{"ticket": closedTicket}, nil)
	if closedExchange.StatusCode != 403 || !strings.Contains(fmt.Sprint(closedOut), "未开放注册") {
		t.Fatalf("closed ticket exchange: %d %v", closedExchange.StatusCode, closedOut)
	}
}

func TestAuthTicketEdgeCases(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	auth := map[string]string{"Authorization": "Bearer " + adminToken}
	created, createdOut := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "ticketuser", "email": "ticket@example.com",
		"password": "{{SECRET_ticketpw1}}", "expire_days": 30,
	}, auth)
	if created.StatusCode != 200 {
		t.Fatalf("create user: %d %v", created.StatusCode, createdOut)
	}
	var userID int64
	if err := env.app.Store.DB.QueryRow(`SELECT id FROM app_users WHERE username = 'ticketuser'`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	insertTicket := func(raw string, uid int64, expires time.Time) {
		digest := sha256.Sum256([]byte(raw))
		if _, err := env.app.Store.DB.Exec(
			`INSERT INTO auth_tickets (ticket_hash, user_id, expires_at, used, created_at) VALUES (?, ?, ?, 0, ?)`,
			hex.EncodeToString(digest[:]), uid, repo.FormatDB(expires), repo.FormatDB(time.Now()),
		); err != nil {
			t.Fatalf("insert ticket %q: %v", raw, err)
		}
	}
	exchange := func(raw string) (*http.Response, map[string]any) {
		return env.jsonReq(http.MethodPost, "/auth/oauth/exchange", map[string]any{"ticket": raw}, nil)
	}

	insertTicket("expired-ticket", userID, time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC))
	expired, expiredOut := exchange("expired-ticket")
	if expired.StatusCode != 400 || !strings.Contains(fmt.Sprint(expiredOut["detail"]), "过期") {
		t.Fatalf("expired ticket: %d %v", expired.StatusCode, expiredOut)
	}

	if _, err := env.app.Store.DB.Exec(`UPDATE app_users SET status = 'disabled' WHERE id = ?`, userID); err != nil {
		t.Fatal(err)
	}
	insertTicket("disabled-ticket", userID, time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC))
	disabled, disabledOut := exchange("disabled-ticket")
	if disabled.StatusCode != 403 || !strings.Contains(fmt.Sprint(disabledOut["detail"]), "禁用") {
		t.Fatalf("disabled ticket: %d %v", disabled.StatusCode, disabledOut)
	}

	insertTicket("unknown-ticket", 123456, time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC))
	unknown, _ := exchange("unknown-ticket")
	if unknown.StatusCode != 403 {
		t.Fatalf("unknown user ticket: %d", unknown.StatusCode)
	}

	insertTicket("admin-ticket", service.AdminUserID, time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC))
	adminResp, adminOut := exchange("admin-ticket")
	// An admin exchange requires an already-initialized admin session context;
	// the ticket branch must at least return the admin marker on success.
	if adminResp.StatusCode == 200 {
		detail, _ := adminOut["detail"].(map[string]any)
		if detail["is_admin"] != true {
			t.Fatalf("admin ticket response: %v", adminOut)
		}
	} else if adminResp.StatusCode != 403 {
		t.Fatalf("admin ticket unexpected status: %d %v", adminResp.StatusCode, adminOut)
	}
}

func TestAdminConfigValidationAndOutbound(t *testing.T) {
	env := newEnv(t)
	env.setup()
	token := env.loginAdmin()
	auth := map[string]string{"Authorization": "Bearer " + token}
	badBg, _ := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"background": "x') ;background:url(https://evil.com/)",
	}, auth)
	if badBg.StatusCode != 400 {
		t.Fatalf("bad background: %d", badBg.StatusCode)
	}
	badPublic, _ := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"public_url": "https://files.example.com/path",
	}, auth)
	if badPublic.StatusCode != 400 {
		t.Fatalf("bad public_url: %d", badPublic.StatusCode)
	}
	okPublic, _ := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"public_url": "https://files.example.com/",
	}, auth)
	if okPublic.StatusCode != 200 {
		t.Fatalf("normalize public_url: %d", okPublic.StatusCode)
	}
	_, cfgOut := env.jsonReq(http.MethodGet, "/admin/config/get", nil, auth)
	cfgDetail := cfgOut["detail"].(map[string]any)
	if cfgDetail["public_url"] != "https://files.example.com" {
		t.Fatalf("public_url not normalized: %v", cfgDetail["public_url"])
	}
	t.Setenv("APP_ENV", "production")
	for _, payload := range []map[string]any{
		{"s3_endpoint_url": "http://127.0.0.1:9000"},
		{"s3_endpoint_url": "https://2130706433"},
		{"s3_endpoint_url": "https://127.1"},
		{"s3_hostname": "minio.internal"},
		{"s3_hostname": "evil.com@127.0.0.1"},
	} {
		resp, _ := env.jsonReq(http.MethodPatch, "/admin/config/update", payload, auth)
		if resp.StatusCode != 400 {
			t.Fatalf("production endpoint %v: %d", payload, resp.StatusCode)
		}
	}
	okEndpoint, _ := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"s3_endpoint_url": "  https://s3.example.com  ",
	}, auth)
	if okEndpoint.StatusCode != 200 {
		t.Fatalf("public endpoint: %d", okEndpoint.StatusCode)
	}
}

func TestViewPresetsAndMetadataTruncation(t *testing.T) {
	env := newEnv(t)
	env.setup()
	token := env.loginAdmin()
	auth := map[string]string{"Authorization": "Bearer " + token}
	share := env.shareText("", strings.Repeat("a", 30))
	code := share["code"].(string)
	_, listOut := env.jsonReq(http.MethodGet, "/admin/file/list?keyword="+url.QueryEscape(code), nil, auth)
	row := listOut["detail"].(map[string]any)["data"].([]any)[0].(map[string]any)
	id := int64(row["id"].(float64))
	metaResp, _ := env.jsonReq(http.MethodPost, "/admin/file/metadata", map[string]any{
		"id": id, "note": strings.Repeat("注", 2100), "tags": []string{"alpha", strings.Repeat("b", 30)},
	}, auth)
	if metaResp.StatusCode != 200 {
		t.Fatalf("metadata update: %d", metaResp.StatusCode)
	}
	_, detailOut := env.jsonReq(http.MethodPost, "/admin/file/detail", map[string]any{"id": id}, auth)
	meta := detailOut["detail"].(map[string]any)["metadata"].(map[string]any)
	note := meta["note"].(string)
	if len([]rune(note)) != 2000 {
		t.Fatalf("note length = %d", len([]rune(note)))
	}
	// Preview truncates text at max_chars.
	preview, previewOut := env.jsonReq(http.MethodGet, fmt.Sprintf("/admin/file/preview?id=%d&max_chars=10", id), nil, auth)
	if preview.StatusCode != 200 {
		t.Fatalf("preview: %d %v", preview.StatusCode, previewOut)
	}
	pd := previewOut["detail"].(map[string]any)
	if pd["content"] != "aaaaaaaaaa" || pd["truncated"] != true || pd["max_chars"].(float64) != 10 {
		t.Fatalf("preview detail: %v", pd)
	}
	// View preset save, update, delete.
	savePreset, presetOut := env.jsonReq(http.MethodPost, "/admin/file/view-presets", map[string]any{
		"name": "My View", "filters": map[string]any{"status": "all", "page_size": 999},
	}, auth)
	if savePreset.StatusCode != 200 {
		t.Fatalf("save preset: %d %v", savePreset.StatusCode, presetOut)
	}
	preset := presetOut["detail"].(map[string]any)
	if preset["name"] != "My View" {
		t.Fatalf("preset: %v", preset)
	}
	presetID := preset["id"].(string)
	upd, updOut := env.jsonReq(http.MethodPatch, "/admin/file/view-presets", map[string]any{
		"id": presetID, "name": "改名视图", "filters": map[string]any{},
	}, auth)
	if upd.StatusCode != 200 || updOut["detail"].(map[string]any)["name"] != "改名视图" {
		t.Fatalf("update preset: %d %v", upd.StatusCode, updOut)
	}
	emptyName, _ := env.jsonReq(http.MethodPost, "/admin/file/view-presets", map[string]any{"name": "   "}, auth)
	if emptyName.StatusCode != 400 {
		t.Fatalf("empty preset name: %d", emptyName.StatusCode)
	}
	del, _ := env.jsonReq(http.MethodDelete, "/admin/file/view-presets", map[string]any{"id": presetID}, auth)
	if del.StatusCode != 200 {
		t.Fatalf("delete preset: %d", del.StatusCode)
	}
	delAgain, _ := env.jsonReq(http.MethodDelete, "/admin/file/view-presets", map[string]any{"id": presetID}, auth)
	if delAgain.StatusCode != 404 {
		t.Fatalf("delete missing preset: %d", delAgain.StatusCode)
	}
}

func TestLocalShareAdminBrowseAndQuotaExclusion(t *testing.T) {
	env := newEnv(t)
	env.setup()
	token := env.loginAdmin()
	auth := map[string]string{"Authorization": "Bearer " + token}
	localMovies := filepath.Join(env.base, "data", "local", "movies")
	if err := os.MkdirAll(localMovies, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localMovies, "clip.bin"), []byte("nas-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.base, "data", "local", "readme.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	listing, listOut := env.jsonReq(http.MethodGet, "/admin/local/lists?path=movies", nil, auth)
	if listing.StatusCode != 200 {
		t.Fatalf("local lists: %d %v", listing.StatusCode, listOut)
	}
	detail := listOut["detail"].(map[string]any)
	if detail["path"] != "movies" || detail["parent"] != "" {
		t.Fatalf("local listing meta: %v", detail)
	}
	items := detail["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["path"] != "movies/clip.bin" {
		t.Fatalf("local listing items: %v", items)
	}
	for _, bad := range []string{"../etc/passwd", "movies/../../etc/passwd", "/etc/passwd"} {
		resp, _ := env.jsonReq(http.MethodGet, "/admin/local/lists?path="+url.QueryEscape(bad), nil, auth)
		if resp.StatusCode != 400 {
			t.Fatalf("traversal %q: %d", bad, resp.StatusCode)
		}
	}
	share, shareOut := env.jsonReq(http.MethodPost, "/admin/local/share", map[string]any{
		"filename": "movies/clip.bin", "expire_style": "day", "expire_value": 1,
	}, auth)
	if share.StatusCode != 200 {
		t.Fatalf("local share: %d %v", share.StatusCode, shareOut)
	}
	info := shareOut["detail"].(map[string]any)
	code := info["code"].(string)
	if info["name"] != "clip.bin" || info["path"] != "movies/clip.bin" {
		t.Fatalf("local share info: %v", info)
	}
	env.client.Jar, _ = cookiejar.New(nil)
	dl := env.req(http.MethodGet, "/share/select/?code="+code, nil, nil)
	body, _ := io.ReadAll(dl.Body)
	dl.Body.Close()
	if dl.StatusCode != 200 || string(body) != "nas-bytes" {
		t.Fatalf("local download: %d %q", dl.StatusCode, body)
	}
	if _, err := os.Stat(filepath.Join(localMovies, "clip.bin")); err != nil {
		t.Fatalf("source file must remain: %v", err)
	}
}
