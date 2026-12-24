package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/qingyu-org/Share/internal/service"
)

type captchaRoundTripFunc func(*http.Request) (*http.Response, error)

func (f captchaRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestRateLimitCaptchaChallengeAndReset(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	patchResp, patchOut := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{
			"captcha_enabled":  1,
			"captcha_provider": "cap",
			"cap_api_endpoint": "https://cap.example.com/site/",
			"cap_secret":       "cap-http-secret",
			"login_count":      1,
			"login_minute":     15,
		},
	}, adminAuth)
	if patchResp.StatusCode != 200 {
		t.Fatalf("save captcha settings: %d %v", patchResp.StatusCode, patchOut)
	}

	// Admin settings must never return the raw secret.
	_, settingsOut := env.jsonReq(http.MethodGet, "/admin/auth-settings", nil, adminAuth)
	values := settingsOut["detail"].(map[string]any)["values"].(map[string]any)
	if values["cap_secret"] == "cap-http-secret" {
		t.Fatal("admin auth settings leaked cap secret")
	}
	if ready, _ := settingsOut["detail"].(map[string]any)["captcha_ready"].(bool); !ready {
		t.Fatalf("captcha_ready = %v", settingsOut["detail"])
	}

	// Public config exposes only the endpoint and widget settings.
	cfgResp, cfgOut := env.jsonReq(http.MethodGet, "/captcha/config", nil, nil)
	if cfgResp.StatusCode != 200 {
		t.Fatalf("captcha config: %d %v", cfgResp.StatusCode, cfgOut)
	}
	rawCfg, _ := json.Marshal(cfgOut)
	if strings.Contains(string(rawCfg), "cap-http-secret") {
		t.Fatal("public captcha config leaked secret")
	}
	cfgDetail := cfgOut["detail"].(map[string]any)
	if cfgDetail["enabled"] != true || cfgDetail["provider"] != "cap" {
		t.Fatalf("captcha config = %v", cfgDetail)
	}
	capCfg := cfgDetail["cap"].(map[string]any)
	if capCfg["endpoint"] != "https://cap.example.com/site/" {
		t.Fatalf("cap endpoint = %v", capCfg["endpoint"])
	}

	verifyCalls := 0
	env.app.HTTP = &http.Client{Transport: captchaRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		verifyCalls++
		if req.URL.String() != "https://cap.example.com/site/siteverify" {
			t.Fatalf("siteverify URL = %q", req.URL.String())
		}
		h := make(http.Header)
		h.Set("Content-Type", "application/json")
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(`{"success":true}`))}, nil
	})}

	wrongLogin := map[string]any{"account": "admin", "password": "wrong-password-1"}
	firstResp, firstOut := env.jsonReq(http.MethodPost, "/auth/login", wrongLogin, nil)
	if firstResp.StatusCode != 401 {
		t.Fatalf("first failed login status = %d %v", firstResp.StatusCode, firstOut)
	}
	challengeResp, challengeOut := env.jsonReq(http.MethodPost, "/auth/login", wrongLogin, nil)
	if challengeResp.StatusCode != 423 {
		t.Fatalf("rate-limited login status = %d %v", challengeResp.StatusCode, challengeOut)
	}
	detail, ok := challengeOut["detail"].(map[string]any)
	if !ok || detail["code"] != "CAPTCHA_REQUIRED" || detail["scope"] != "login" || detail["provider"] != "cap" {
		t.Fatalf("captcha challenge detail = %v", challengeOut["detail"])
	}

	verifyResp, verifyOut := env.jsonReq(http.MethodPost, "/captcha/verify", map[string]any{
		"provider": "cap", "scope": "login", "token": "cap-token-1",
	}, nil)
	if verifyResp.StatusCode != 200 {
		t.Fatalf("captcha verify: %d %v", verifyResp.StatusCode, verifyOut)
	}
	if verifyCalls != 1 {
		t.Fatalf("siteverify calls = %d, want 1", verifyCalls)
	}

	// The login limiter was reset for this IP; the next attempt reaches the
	// login handler again instead of being rejected with CAPTCHA_REQUIRED.
	retryResp, retryOut := env.jsonReq(http.MethodPost, "/auth/login", wrongLogin, nil)
	if retryResp.StatusCode != 401 {
		t.Fatalf("login after captcha status = %d %v", retryResp.StatusCode, retryOut)
	}

	// A wrong provider is rejected.
	badResp, _ := env.jsonReq(http.MethodPost, "/captcha/verify", map[string]any{
		"provider": "geetest", "scope": "login", "token": "x",
	}, nil)
	if badResp.StatusCode != 400 {
		t.Fatalf("wrong provider status = %d, want 400", badResp.StatusCode)
	}
}

func TestAdminOverviewNormalizesLegacyReservedRegion(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	env.app.WriteLog("upload", service.LogInput{
		IP: "127.0.0.1", Region: "Reserved Reserved Reserved", Status: "ok", Detail: "legacy",
	})
	resp, out := env.jsonReq(http.MethodGet, "/admin/console/overview", nil, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("overview: %d %v", resp.StatusCode, out)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(strings.ToLower(string(raw)), "reserved") {
		t.Fatalf("overview still exposes Reserved: %s", string(raw))
	}
	detail := out["detail"].(map[string]any)
	regions := detail["top_regions"].([]any)
	if len(regions) != 1 || regions[0].(map[string]any)["region"] != "本地网络" {
		t.Fatalf("top_regions = %v", regions)
	}
	trend := detail["trend"].([]any)
	if len(trend) != 7 {
		t.Fatalf("trend length = %d, want 7", len(trend))
	}
	lastPoint := trend[len(trend)-1].(map[string]any)
	if got := int(lastPoint["uploads"].(float64)); got != 1 {
		t.Fatalf("today's trend uploads = %d, want 1", got)
	}
	if _, ok := detail["captcha"].(map[string]any); !ok {
		t.Fatalf("captcha status missing: %v", detail["captcha"])
	}
}
