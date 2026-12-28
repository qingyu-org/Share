package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"testing"
)

func TestPublicConfigExposesPageExplain(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	explain := "请勿上传或分享违法内容。\n请合理使用本站服务。"
	resp, out := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"page_explain": explain},
	}, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("save page_explain: %d %v", resp.StatusCode, out)
	}
	_, pub := env.jsonReq(http.MethodGet, "/api/v1/config", nil, nil)
	cfg := pub["detail"].(map[string]any)["config"].(map[string]any)
	if cfg["page_explain"] != explain {
		t.Fatalf("public config page_explain = %v, want %q", cfg["page_explain"], explain)
	}
	if cfg["explain"] != explain {
		t.Fatalf("public config explain = %v, want %q", cfg["explain"], explain)
	}
}

func TestUploadCaptchaPreflightCountsOnePerUpload(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	resp, out := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{
			"captcha_enabled":  1,
			"captcha_provider": "cap",
			"cap_api_endpoint": "https://cap.example.com/site/",
			"cap_secret":       "{{SECRET_vv5m3mti}}",
			"upload_count":     1,
			"upload_minute":    15,
		},
	}, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("save captcha settings: %d %v", resp.StatusCode, out)
	}
	env.app.HTTP = &http.Client{Transport: captchaRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		h := make(http.Header)
		h.Set("Content-Type", "application/json")
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(bytes.NewReader([]byte(`{"success":true}`)))}, nil
	})}

	uploadPresignProxy := func(name string, payload []byte) (int, map[string]any) {
		t.Helper()
		initResp, initOut := env.jsonReq(http.MethodPost, "/presign/upload/init", map[string]any{
			"file_name": name, "file_size": len(payload),
			"expire_value": 1, "expire_style": "day",
		}, nil)
		if initResp.StatusCode != 200 {
			return initResp.StatusCode, initOut
		}
		// The init request charges the single upload allowance. The commit for
		// that same session must still succeed without a second limiter check or
		// the file upload would be challenged again mid-upload.
		uploadID := initOut["detail"].(map[string]any)["upload_id"].(string)
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("file", name)
		_, _ = fw.Write(payload)
		_ = mw.Close()
		upResp := env.req(http.MethodPut, "/presign/upload/proxy/"+uploadID, &buf, map[string]string{"Content-Type": mw.FormDataContentType()})
		var upOut map[string]any
		_ = json.NewDecoder(upResp.Body).Decode(&upOut)
		upResp.Body.Close()
		return upResp.StatusCode, upOut
	}

	// With upload_count=1 the first upload must complete both init and proxy put.
	if status, body := uploadPresignProxy("first.txt", []byte("first payload")); status != 200 {
		t.Fatalf("first upload: %d %v", status, body)
	}
	// The single upload exhausted the allowance: precheck now demands a captcha.
	_, preOut := env.jsonReq(http.MethodGet, "/captcha/precheck?scope=upload", nil, nil)
	preDetail := preOut["detail"].(map[string]any)
	if preDetail["required"] != true || preDetail["provider"] != "cap" || preDetail["scope"] != "upload" {
		t.Fatalf("precheck after upload = %v", preDetail)
	}
	// Verifying resets the upload limiter, so the next upload runs normally.
	verifyResp, verifyOut := env.jsonReq(http.MethodPost, "/captcha/verify", map[string]any{
		"provider": "cap", "scope": "upload", "token": "{{SECRET_4f7d8x2c}}",
	}, nil)
	if verifyResp.StatusCode != 200 {
		t.Fatalf("captcha verify: %d %v", verifyResp.StatusCode, verifyOut)
	}
	_, preOut = env.jsonReq(http.MethodGet, "/captcha/precheck?scope=upload", nil, nil)
	if required, _ := preOut["detail"].(map[string]any)["required"].(bool); required {
		t.Fatalf("precheck after verify = %v", preOut["detail"])
	}
	if status, body := uploadPresignProxy("second.txt", []byte("second payload")); status != 200 {
		t.Fatalf("second upload after verify: %d %v", status, body)
	}
}
