package httpapi_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func TestCodeGenerateTypeSettingsPublicConfigAndRetrieval(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	secretCode := env.shareText(adminToken, "secret code payload")["code"].(string)
	// Secret codes are normalized to uppercase, so lowercase input still resolves.
	resp, _ := env.jsonReq(http.MethodGet, "/share/metadata/?code="+strings.ToLower(secretCode), nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("lowercase secret code lookup status = %d, want 200", resp.StatusCode)
	}

	badResp, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"code_generate_type": "letters"},
	}, adminAuth)
	if badResp.StatusCode != 400 {
		t.Fatalf("invalid code_generate_type status = %d, want 400", badResp.StatusCode)
	}

	resp, out := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"code_generate_type": "number"},
	}, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("enable number code type: %d %v", resp.StatusCode, out)
	}
	_, public := env.jsonReq(http.MethodGet, "/api/v1/config", nil, nil)
	cfg := public["detail"].(map[string]any)["config"].(map[string]any)
	if cfg["code_generate_type"] != "number" {
		t.Fatalf("public code_generate_type = %v, want number", cfg["code_generate_type"])
	}

	numberCode := env.shareText("", "number code payload")["code"].(string)
	if !regexp.MustCompile(`^\d{5}$`).MatchString(numberCode) {
		t.Fatalf("number-mode share code = %q, want 5 digits", numberCode)
	}
	resp, _ = env.jsonReq(http.MethodGet, "/share/metadata/?code="+numberCode, nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("numeric code lookup status = %d, want 200", resp.StatusCode)
	}
	// Number mode rejects letter-bearing codes before touching the database.
	resp, invalidOut := env.jsonReq(http.MethodGet, "/share/metadata/?code=ABCDE", nil, nil)
	if resp.StatusCode != 200 || invalidOut["code"] != float64(404) {
		t.Fatalf("letter code lookup in number mode = %d %v, want body code 404", resp.StatusCode, invalidOut)
	}

	// Switching back to secret still accepts existing numeric codes.
	resp, out = env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"code_generate_type": "secret"},
	}, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("restore secret code type: %d %v", resp.StatusCode, out)
	}
	resp, _ = env.jsonReq(http.MethodGet, "/share/metadata/?code="+numberCode, nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("existing numeric code after restoring secret mode status = %d, want 200", resp.StatusCode)
	}
}
