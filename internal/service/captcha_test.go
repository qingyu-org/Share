package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/qingyu-org/Share/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func jsonResponse(status int, body string) *http.Response {
	h := make(http.Header)
	h.Set("Content-Type", "application/json")
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func TestCaptchaCapVerificationAndPublicConfig(t *testing.T) {
	app := newTaskTestApp(t)
	const capSecret = "cap-unit-secret"
	app.Cfg.Replace(map[string]any{
		"captcha_enabled":  1,
		"captcha_provider": "cap",
		"cap_api_endpoint": "https://cap.example.com/abc123/",
		"cap_secret":       capSecret,
	})

	if !app.CaptchaEnabled() {
		t.Fatal("cap captcha should be enabled")
	}
	public := app.CaptchaPublicConfig()
	capCfg := public["cap"].(map[string]any)
	if capCfg["endpoint"] != "https://cap.example.com/abc123/" {
		t.Fatalf("cap endpoint = %v", capCfg["endpoint"])
	}
	if strings.Contains(strings.ToLower(strings.TrimSpace(mustJSON(t, public))), "sk-test-secret") {
		t.Fatal("secret leaked into public captcha config")
	}

	var gotURL string
	var gotBody map[string]any
	app.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		gotURL = req.URL.String()
		if err := json.NewDecoder(req.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode cap siteverify body: %v", err)
		}
		return jsonResponse(200, `{"success":true}`), nil
	})}
	if err := app.VerifyCaptcha(context.Background(), "cap", "cap-token-1"); err != nil {
		t.Fatalf("VerifyCaptcha(cap): %v", err)
	}
	if gotURL != "https://cap.example.com/abc123/siteverify" {
		t.Fatalf("cap siteverify URL = %q", gotURL)
	}
	if gotBody["secret"] != capSecret || gotBody["response"] != "cap-token-1" || gotBody["action"] != CaptchaCapAction {
		t.Fatalf("cap siteverify body = %v", gotBody)
	}

	app.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return jsonResponse(200, `{"success":false,"error":"Token expired"}`), nil
	})}
	err := app.VerifyCaptcha(context.Background(), "cap", "expired")
	if err == nil || !strings.Contains(err.Error(), "过期") {
		t.Fatalf("expired cap token error = %v", err)
	}
}

func TestCaptchaGeetestVerification(t *testing.T) {
	app := newTaskTestApp(t)
	app.Cfg.Replace(map[string]any{
		"captcha_enabled":     1,
		"captcha_provider":    "geetest",
		"geetest_captcha_id":  "captcha-id-1",
		"geetest_captcha_key": "captcha-key-secret",
	})
	if !app.CaptchaEnabled() {
		t.Fatal("geetest captcha should be enabled")
	}
	public := app.CaptchaPublicConfig()
	gt := public["geetest"].(map[string]any)
	if gt["captcha_id"] != "captcha-id-1" {
		t.Fatalf("geetest captcha_id = %v", gt["captcha_id"])
	}
	if strings.Contains(mustJSON(t, public), "captcha-key-secret") {
		t.Fatal("geetest key leaked into public config")
	}

	var gotURL string
	var gotForm url.Values
	app.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		gotURL = req.URL.String()
		raw, _ := io.ReadAll(req.Body)
		gotForm, _ = url.ParseQuery(string(raw))
		return jsonResponse(200, `{"result":"success"}`), nil
	})}
	token := map[string]any{
		"lot_number": "lot-123", "captcha_output": "output-1",
		"pass_token": "pass-1", "gen_time": "1700000000",
	}
	if err := app.VerifyCaptcha(context.Background(), "geetest", token); err != nil {
		t.Fatalf("VerifyCaptcha(geetest): %v", err)
	}
	if !strings.HasPrefix(gotURL, "https://gcaptcha4.geetest.com/validate?captcha_id=captcha-id-1") {
		t.Fatalf("geetest verify URL = %q", gotURL)
	}
	mac := hmac.New(sha256.New, []byte("captcha-key-secret"))
	mac.Write([]byte("lot-123"))
	if gotForm.Get("sign_token") != hex.EncodeToString(mac.Sum(nil)) {
		t.Fatalf("geetest sign_token = %q", gotForm.Get("sign_token"))
	}
	if gotForm.Get("captcha_id") != "captcha-id-1" || gotForm.Get("pass_token") != "pass-1" {
		t.Fatalf("geetest form = %v", gotForm)
	}

	app.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return jsonResponse(200, `{"result":"failed","reason":"pass_token expire"}`), nil
	})}
	err := app.VerifyCaptcha(context.Background(), "geetest", token)
	if err == nil || !strings.Contains(err.Error(), "过期") {
		t.Fatalf("expired geetest token error = %v", err)
	}
	if err := app.VerifyCaptcha(context.Background(), "geetest", map[string]any{"lot_number": "x"}); err == nil {
		t.Fatal("incomplete geetest token should be rejected without calling provider")
	}
}

func TestCaptchaPublicConfigSolverDefaultsAndOverrides(t *testing.T) {
	app := newTaskTestApp(t)
	app.Cfg.Replace(map[string]any{"cap_wasm_url": "", "cap_hashwx_url": ""})
	capCfg := app.CaptchaPublicConfig()["cap"].(map[string]any)
	if capCfg["wasm_url"] != config.DefaultCapWasmURL || capCfg["hashwx_url"] != config.DefaultCapHashwxURL {
		t.Fatalf("empty solver urls should fall back to jsDelivr defaults: %v", capCfg)
	}
	if !strings.HasPrefix(config.DefaultCapWasmURL, "https://cdn.jsdelivr.net/npm/@cap.js/wasm@") ||
		!strings.HasPrefix(config.DefaultCapHashwxURL, "https://cdn.jsdelivr.net/npm/@cap.js/wasm@") {
		t.Fatalf("unexpected solver defaults: %q %q", config.DefaultCapWasmURL, config.DefaultCapHashwxURL)
	}

	app.Cfg.Replace(map[string]any{
		"cap_wasm_url":   "https://static.example.com/cap_wasm_bg.wasm",
		"cap_hashwx_url": "https://static.example.com/hashwx.wasm",
	})
	capCfg = app.CaptchaPublicConfig()["cap"].(map[string]any)
	if capCfg["wasm_url"] != "https://static.example.com/cap_wasm_bg.wasm" ||
		capCfg["hashwx_url"] != "https://static.example.com/hashwx.wasm" {
		t.Fatalf("custom solver urls should be respected: %v", capCfg)
	}

	fresh := newTaskTestApp(t)
	freshCfg := fresh.CaptchaPublicConfig()["cap"].(map[string]any)
	if freshCfg["wasm_url"] != config.DefaultCapWasmURL || freshCfg["hashwx_url"] != config.DefaultCapHashwxURL {
		t.Fatalf("fresh defaults should expose solver urls: %v", freshCfg)
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
