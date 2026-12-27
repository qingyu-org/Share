package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func guestShareTextFrom(env *testEnv, ip, token, text string) (*http.Response, map[string]any) {
	env.t.Helper()
	form := url.Values{"text": {text}, "expire_style": {"day"}, "expire_value": {"1"}}
	headers := map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
		"Accept":       "application/json",
	}
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	}
	req, err := http.NewRequest(http.MethodPost, env.baseURL+"/share/text/", strings.NewReader(form.Encode()))
	if err != nil {
		env.t.Fatal(err)
	}
	req.RemoteAddr = ip + ":45678"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Transport: handlerTransport{h: env.handler}}
	resp, err := client.Do(req)
	if err != nil {
		env.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return resp, out
}

func guestGetFrom(env *testEnv, ip, path string, headers map[string]string) *http.Response {
	env.t.Helper()
	req, err := http.NewRequest(http.MethodGet, env.baseURL+path, nil)
	if err != nil {
		env.t.Fatal(err)
	}
	req.RemoteAddr = ip + ":45678"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Transport: handlerTransport{h: env.handler}}
	resp, err := client.Do(req)
	if err != nil {
		env.t.Fatal(err)
	}
	return resp
}

func TestGuestAndLoggedInQuotaPolicy(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	patchResp, patchOut := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{
			"guest_daily_upload_bytes":     10,
			"guest_daily_upload_count":     2,
			"guest_daily_download_bytes":   10,
			"guest_daily_download_count":   1,
			"default_daily_upload_bytes":   100,
			"default_daily_upload_count":   10,
			"default_daily_download_count": 10,
		},
	}, adminAuth)
	if patchResp.StatusCode != 200 {
		t.Fatalf("save quota policy: %d %v", patchResp.StatusCode, patchOut)
	}
	_, authOut := env.jsonReq(http.MethodGet, "/admin/auth-settings", nil, adminAuth)
	values := authOut["detail"].(map[string]any)["values"].(map[string]any)
	if values["guest_daily_upload_bytes"].(float64) != 10 || values["guest_daily_upload_count"].(float64) != 2 ||
		values["guest_daily_download_bytes"].(float64) != 10 || values["guest_daily_download_count"].(float64) != 1 {
		t.Fatalf("saved guest quota values = %v", values)
	}
	for _, invalid := range []map[string]any{
		{"guest_daily_upload_bytes": -1},
		{"guest_daily_upload_count": -1},
		{"guest_daily_download_bytes": -1},
		{"guest_daily_download_count": -1},
	} {
		r, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{"values": invalid}, adminAuth)
		if r.StatusCode != 400 {
			t.Fatalf("invalid guest quota %v status = %d, want 400", invalid, r.StatusCode)
		}
	}

	// Guest upload quotas are enforced per IP: bytes first, then count.
	ip1 := "203.0.113.201"
	resp1, out1 := guestShareTextFrom(env, ip1, "", "123456")
	if resp1.StatusCode != 200 {
		t.Fatalf("first guest upload: %d %v", resp1.StatusCode, out1)
	}
	code1 := out1["detail"].(map[string]any)["code"].(string)
	// HEAD/release path not used here; verify first upload was counted.
	if usage, _ := env.app.Store.GuestUsageSnapshot(ip1); usage == nil || usage.UploadBytes != 6 || usage.UploadCount != 1 {
		t.Fatalf("guest usage after first upload = %+v", usage)
	}
	resp2, out2 := guestShareTextFrom(env, ip1, "", "1234567")
	if resp2.StatusCode != 429 {
		t.Fatalf("guest upload over bytes: %d %v", resp2.StatusCode, out2)
	}
	detail2 := out2["detail"].(map[string]any)
	if detail2["code"] != "QUOTA_EXCEEDED" || !strings.Contains(detail2["message"].(string), "游客上传流量") {
		t.Fatalf("guest byte quota detail = %v", detail2)
	}
	// The failed byte-limit attempt did not consume quota, so a small second
	// upload is accepted and the third upload hits the count limit.
	resp3, out3 := guestShareTextFrom(env, ip1, "", "x")
	if resp3.StatusCode != 200 {
		t.Fatalf("second guest upload within limits: %d %v", resp3.StatusCode, out3)
	}
	resp4, out4 := guestShareTextFrom(env, ip1, "", "y")
	if resp4.StatusCode != 429 {
		t.Fatalf("guest upload over count: %d %v", resp4.StatusCode, out4)
	}
	detail4 := out4["detail"].(map[string]any)
	if detail4["code"] != "QUOTA_EXCEEDED" || !strings.Contains(detail4["message"].(string), "游客上传次数") {
		t.Fatalf("guest count quota detail = %v", detail4)
	}
	// A different guest IP gets its own daily quota.
	respOtherIP, outOtherIP := guestShareTextFrom(env, "203.0.113.202", "", "123456")
	if respOtherIP.StatusCode != 200 {
		t.Fatalf("second guest IP upload: %d %v", respOtherIP.StatusCode, outOtherIP)
	}

	// Logged-in users use the user quota policy, not the guest quota policy.
	createAlice, _ := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "quotaalice", "email": "quotaalice@example.com", "password": "{{SECRET_quotaalice}}",
	}, adminAuth)
	if createAlice.StatusCode != 200 {
		t.Fatalf("create alice: %d", createAlice.StatusCode)
	}
	_, aliceLogin := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "quotaalice", "password": "{{SECRET_quotaalice}}",
	}, nil)
	aliceToken := aliceLogin["detail"].(map[string]any)["token"].(string)
	aliceResp, aliceOut := guestShareTextFrom(env, ip1, aliceToken, "1234567")
	if aliceResp.StatusCode != 200 {
		t.Fatalf("logged-in upload from same IP: %d %v", aliceResp.StatusCode, aliceOut)
	}
	// Admin personal uploads are exempt from user and guest quotas.
	adminResp, adminOut := guestShareTextFrom(env, ip1, adminToken, "admin text")
	if adminResp.StatusCode != 200 {
		t.Fatalf("admin upload from same IP: %d %v", adminResp.StatusCode, adminOut)
	}

	// Guest download quotas use the same per-IP daily bucket.
	shareResp, shareOut := env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"hi"}, "expire_style": {"day"}, "expire_value": {"1"},
	}, adminAuth)
	if shareResp.StatusCode != 200 {
		t.Fatalf("create admin download share: %d %v", shareResp.StatusCode, shareOut)
	}
	shareCode := shareOut["detail"].(map[string]any)["code"].(string)
	dlIP := "203.0.113.203"
	dl1 := guestGetFrom(env, dlIP, "/share/select/?code="+url.QueryEscape(shareCode), nil)
	dl1.Body.Close()
	if dl1.StatusCode != 200 {
		t.Fatalf("first guest download: %d", dl1.StatusCode)
	}
	dl2 := guestGetFrom(env, dlIP, "/share/select/?code="+url.QueryEscape(shareCode), nil)
	dl2.Body.Close()
	if dl2.StatusCode != 429 {
		t.Fatalf("second guest download over quota status = %d, want 429", dl2.StatusCode)
	}
	dlOther := guestGetFrom(env, "203.0.113.204", "/share/select/?code="+url.QueryEscape(shareCode), nil)
	dlOther.Body.Close()
	if dlOther.StatusCode != 200 {
		t.Fatalf("other guest IP download status = %d, want 200", dlOther.StatusCode)
	}
	// Admin download is not limited by guest download quota.
	dlAdmin := guestGetFrom(env, dlIP, "/share/select/?code="+url.QueryEscape(shareCode), adminAuth)
	dlAdmin.Body.Close()
	if dlAdmin.StatusCode != 200 {
		t.Fatalf("admin download from same IP status = %d, want 200", dlAdmin.StatusCode)
	}
	_ = code1
}
