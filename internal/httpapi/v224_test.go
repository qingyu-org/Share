package httpapi_test

import (
	"net/http"
	"strconv"
	"testing"
)

func TestOAuthSwitchesLockedWithoutEnabledProvider(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	readSettings := func() map[string]any {
		t.Helper()
		resp, out := env.jsonReq(http.MethodGet, "/admin/auth-settings", nil, adminAuth)
		if resp.StatusCode != 200 {
			t.Fatalf("get auth settings: %d %v", resp.StatusCode, out)
		}
		return out["detail"].(map[string]any)
	}
	assertOAuthOff := func(stage string, detail map[string]any) {
		t.Helper()
		if detail["oauth_ready"] != false {
			t.Fatalf("%s: oauth_ready = %v, want false", stage, detail["oauth_ready"])
		}
		values := detail["values"].(map[string]any)
		for _, key := range []string{"oauth_login_enabled", "oauth_register_enabled", "oauth_auto_link_email"} {
			if values[key].(float64) != 0 {
				t.Fatalf("%s: %s = %v, want 0", stage, key, values[key])
			}
		}
	}

	// Defaults without any provider: every OAuth switch is effectively off,
	// including the default-on auto-link setting, and cannot be enabled.
	assertOAuthOff("initial", readSettings())
	for _, payload := range []map[string]any{
		{"oauth_login_enabled": 1},
		{"oauth_register_enabled": 1},
		{"oauth_auto_link_email": 1},
	} {
		resp, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{"values": payload}, adminAuth)
		if resp.StatusCode != 400 {
			t.Fatalf("enabling %v without provider: status = %d, want 400", payload, resp.StatusCode)
		}
	}

	// Create an enabled provider: switches can now be enabled.
	providerBody := map[string]any{
		"slug": "test-sso", "name": "Test SSO", "enabled": true,
		"client_id": "client", "client_secret": "test-secret",
		"auth_url": "https://sso.example.com/authorize", "token_url": "https://sso.example.com/token",
		"userinfo_url": "https://sso.example.com/userinfo",
	}
	create, createOut := env.jsonReq(http.MethodPost, "/admin/oauth-providers", providerBody, adminAuth)
	if create.StatusCode != 200 {
		t.Fatalf("create provider: %d %v", create.StatusCode, createOut)
	}
	providerID := int64(createOut["detail"].(map[string]any)["provider"].(map[string]any)["id"].(float64))
	if detail := readSettings(); detail["oauth_ready"] != true {
		t.Fatalf("oauth_ready after enabling provider = %v, want true", detail["oauth_ready"])
	}
	enable, enableOut := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{
			"oauth_login_enabled": 1, "oauth_register_enabled": 1, "oauth_auto_link_email": 1,
			"register_enabled": 1,
		},
	}, adminAuth)
	if enable.StatusCode != 200 {
		t.Fatalf("enable oauth policy with provider: %d %v", enable.StatusCode, enableOut)
	}
	if detail := readSettings(); detail["oauth_ready"] != true {
		t.Fatalf("oauth_ready = %v", detail["oauth_ready"])
	}
	if !env.app.Cfg.Bool("oauth_login_enabled") || !env.app.Cfg.Bool("oauth_register_enabled") || !env.app.Cfg.Bool("oauth_auto_link_email") {
		t.Fatalf("oauth switches did not persist with enabled provider")
	}
	_, overviewOut := env.jsonReq(http.MethodGet, "/admin/console/overview", nil, adminAuth)
	overviewAuth := overviewOut["detail"].(map[string]any)["auth"].(map[string]any)
	if overviewAuth["oauth_login_enabled"] != true || overviewAuth["register_enabled"] != true {
		t.Fatalf("overview auth with provider = %v", overviewAuth)
	}
	_, publicOut := env.jsonReq(http.MethodGet, "/auth/config", nil, nil)
	publicAuth := publicOut["detail"].(map[string]any)["auth"].(map[string]any)
	if publicAuth["oauth_login_enabled"] != true || publicAuth["oauth_register_enabled"] != true {
		t.Fatalf("public auth with provider = %v", publicAuth)
	}

	// Disabling the last provider makes every OAuth switch effectively off
	// everywhere, even before the switches are explicitly re-saved.
	disabled := map[string]any{}
	for k, v := range providerBody {
		disabled[k] = v
	}
	disabled["enabled"] = false
	delete(disabled, "client_secret")
	update, updateOut := env.jsonReq(http.MethodPatch, "/admin/oauth-providers/"+strconv.FormatInt(providerID, 10), disabled, adminAuth)
	if update.StatusCode != 200 {
		t.Fatalf("disable provider: %d %v", update.StatusCode, updateOut)
	}
	assertOAuthOff("after disabling provider", readSettings())
	_, overviewOut = env.jsonReq(http.MethodGet, "/admin/console/overview", nil, adminAuth)
	overviewAuth = overviewOut["detail"].(map[string]any)["auth"].(map[string]any)
	if overviewAuth["oauth_login_enabled"] != false || overviewAuth["register_enabled"] != false {
		t.Fatalf("overview auth after disabling provider = %v", overviewAuth)
	}
	_, publicOut = env.jsonReq(http.MethodGet, "/auth/config", nil, nil)
	publicAuth = publicOut["detail"].(map[string]any)["auth"].(map[string]any)
	if publicAuth["oauth_login_enabled"] != false || publicAuth["oauth_register_enabled"] != false || publicAuth["register_enabled"] != false {
		t.Fatalf("public auth after disabling provider = %v", publicAuth)
	}
	// Explicitly enabling an OAuth switch while no provider is enabled is rejected.
	if resp, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"oauth_login_enabled": 1},
	}, adminAuth); resp.StatusCode != 400 {
		t.Fatalf("enable oauth login with provider disabled: status = %d, want 400", resp.StatusCode)
	}

	// Saving an unrelated setting normalizes the stored OAuth switches to off.
	if resp, out := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"description": "desc after provider disabled"},
	}, adminAuth); resp.StatusCode != 200 {
		t.Fatalf("save unrelated setting: %d %v", resp.StatusCode, out)
	}
	for _, key := range []string{"oauth_login_enabled", "oauth_register_enabled", "oauth_auto_link_email", "register_enabled"} {
		if env.app.Cfg.Bool(key) {
			t.Fatalf("stored %s stayed enabled after provider was disabled and settings were saved", key)
		}
	}

	// Re-enabling the provider restores availability, but the switches stay
	// off until the administrator explicitly turns them on again.
	providerBody["enabled"] = true
	delete(providerBody, "client_secret")
	if resp, out := env.jsonReq(http.MethodPatch, "/admin/oauth-providers/"+strconv.FormatInt(providerID, 10), providerBody, adminAuth); resp.StatusCode != 200 {
		t.Fatalf("re-enable provider: %d %v", resp.StatusCode, out)
	}
	detail := readSettings()
	if detail["oauth_ready"] != true {
		t.Fatalf("oauth_ready after re-enable = %v", detail["oauth_ready"])
	}
	values := detail["values"].(map[string]any)
	for _, key := range []string{"oauth_login_enabled", "oauth_register_enabled", "oauth_auto_link_email"} {
		if values[key].(float64) != 0 {
			t.Fatalf("after re-enable %s = %v, want 0 until explicitly enabled", key, values[key])
		}
	}
}
