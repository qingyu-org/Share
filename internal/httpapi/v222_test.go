package httpapi_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func jsonResponseForTest(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestAdminUpdateCheckEndpoint(t *testing.T) {
	env := newEnv(t)
	env.setup()
	// Anonymous callers cannot access update checks (checked before login sets
	// the shared test client's session cookie).
	anon := env.req(http.MethodGet, "/admin/update-check", nil, nil)
	anon.Body.Close()
	if anon.StatusCode != http.StatusUnauthorized && anon.StatusCode != http.StatusForbidden {
		t.Fatalf("anonymous update check status = %d", anon.StatusCode)
	}
	adminAuth := map[string]string{"Authorization": "Bearer " + env.loginAdmin()}
	env.app.Version = "2.21.0"
	requests := 0
	env.app.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		header := make(http.Header)
		header.Set("Location", "https://github.com/qingyu-org/Share/releases/tag/v2.22.0")
		return &http.Response{StatusCode: http.StatusFound, Header: header, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}

	resp, out := env.jsonReq(http.MethodGet, "/admin/update-check", nil, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("update check status = %d out=%v", resp.StatusCode, out)
	}
	detail := out["detail"].(map[string]any)
	if detail["update_available"] != true || detail["latest_version"] != "2.22.0" ||
		detail["current_version"] != "2.21.0" || detail["from_cache"] != false {
		t.Fatalf("update check detail = %v", detail)
	}
	if detail["release_url"] != "https://github.com/qingyu-org/Share/releases/tag/v2.22.0" {
		t.Fatalf("release_url = %v", detail["release_url"])
	}
	// Cached result avoids another GitHub request; refresh=1 bypasses cache.
	_, cachedOut := env.jsonReq(http.MethodGet, "/admin/update-check", nil, adminAuth)
	if cachedOut["detail"].(map[string]any)["from_cache"] != true || requests != 1 {
		t.Fatalf("cached update check = %v requests=%d", cachedOut, requests)
	}
	_, refreshedOut := env.jsonReq(http.MethodGet, "/admin/update-check?refresh=1", nil, adminAuth)
	if refreshedOut["detail"].(map[string]any)["from_cache"] != false || requests != 2 {
		t.Fatalf("refreshed update check = %v requests=%d", refreshedOut, requests)
	}

	// GitHub failures are returned in-band so the admin UI can display them
	// without treating the endpoint as broken.
	env.app.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return jsonResponseForTest(500, "upstream error"), nil
	})}
	failResp, failOut := env.jsonReq(http.MethodGet, "/admin/update-check?refresh=1", nil, adminAuth)
	if failResp.StatusCode != 200 {
		t.Fatalf("failed update check status = %d, want 200", failResp.StatusCode)
	}
	failDetail := failOut["detail"].(map[string]any)
	if failDetail["update_available"] != false || !strings.Contains(failDetail["error"].(string), "500") {
		t.Fatalf("failed update detail = %v", failDetail)
	}
}
