package httpapi_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestUserFileRenameOwnershipAndValidation(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	for _, name := range []string{"alice", "bob"} {
		resp, out := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
			"username": name, "email": name + "@example.com",
			"password": "{{SECRET_renamepw1}}", "expire_days": 30,
		}, adminAuth)
		if resp.StatusCode != 200 {
			t.Fatalf("create %s: %d %v", name, resp.StatusCode, out)
		}
	}
	_, aliceLogin := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "alice", "password": "{{SECRET_renamepw1}}",
	}, nil)
	aliceAuth := map[string]string{"Authorization": "Bearer " + aliceLogin["detail"].(map[string]any)["token"].(string)}
	_, bobLogin := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "bob", "password": "{{SECRET_renamepw1}}",
	}, nil)
	bobAuth := map[string]string{"Authorization": "Bearer " + bobLogin["detail"].(map[string]any)["token"].(string)}

	upResp, upOut := env.multipartShareFile(aliceAuth["Authorization"][7:], "report.pdf", []byte("%PDF-1.4 rename"),
		map[string]string{"expire_style": "day", "expire_value": "3"})
	if upResp.StatusCode != 200 {
		t.Fatalf("upload: %d %v", upResp.StatusCode, upOut)
	}
	_, filesOut := env.jsonReq(http.MethodGet, "/user/files", nil, aliceAuth)
	row := filesOut["detail"].(map[string]any)["data"].([]any)[0].(map[string]any)
	id := int64(row["id"].(float64))

	// Another user cannot rename a file they do not own.
	denyResp, _ := env.jsonReq(http.MethodPatch, fmt.Sprintf("/user/files/%d", id), map[string]any{"name": "stolen.pdf"}, bobAuth)
	if denyResp.StatusCode != 404 {
		t.Fatalf("non-owner rename status = %d, want 404", denyResp.StatusCode)
	}
	// Empty / path-containing names are rejected.
	emptyResp, _ := env.jsonReq(http.MethodPatch, fmt.Sprintf("/user/files/%d", id), map[string]any{"name": "   "}, aliceAuth)
	if emptyResp.StatusCode != 400 {
		t.Fatalf("empty rename status = %d, want 400", emptyResp.StatusCode)
	}
	pathResp, _ := env.jsonReq(http.MethodPatch, fmt.Sprintf("/user/files/%d", id), map[string]any{"name": "../evil.pdf"}, aliceAuth)
	if pathResp.StatusCode != 400 {
		t.Fatalf("path rename status = %d, want 400", pathResp.StatusCode)
	}
	// Owner rename updates display name while keeping the extension.
	okResp, okOut := env.jsonReq(http.MethodPatch, fmt.Sprintf("/user/files/%d", id), map[string]any{"name": "季度报告.pdf"}, aliceAuth)
	if okResp.StatusCode != 200 {
		t.Fatalf("owner rename: %d %v", okResp.StatusCode, okOut)
	}
	if got := okOut["detail"].(map[string]any)["name"]; got != "季度报告.pdf" {
		t.Fatalf("renamed file name = %v", got)
	}
	// Bob still sees none and Alice still owns exactly the renamed row.
	_, bobFiles := env.jsonReq(http.MethodGet, "/user/files", nil, bobAuth)
	if n := len(bobFiles["detail"].(map[string]any)["data"].([]any)); n != 0 {
		t.Fatalf("bob files count = %d, want 0", n)
	}
	_, aliceOut := env.jsonReq(http.MethodGet, "/user/files", nil, aliceAuth)
	if got := aliceOut["detail"].(map[string]any)["data"].([]any)[0].(map[string]any)["name"]; got != "季度报告.pdf" {
		t.Fatalf("file list name = %v", got)
	}
}

func TestUserLogoutAllInvalidatesSessions(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	resp, out := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "sessionuser", "email": "sessionuser@example.com",
		"password": "{{SECRET_sessionpw}}", "expire_days": 30,
	}, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("create user: %d %v", resp.StatusCode, out)
	}
	login := func() string {
		r, o := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
			"account": "sessionuser", "password": "{{SECRET_sessionpw}}",
		}, nil)
		if r.StatusCode != 200 {
			t.Fatalf("login: %d %v", r.StatusCode, o)
		}
		return o["detail"].(map[string]any)["token"].(string)
	}
	first := login()
	second := login()
	firstAuth := map[string]string{"Authorization": "Bearer " + first}
	secondAuth := map[string]string{"Authorization": "Bearer " + second}
	for _, auth := range []map[string]string{firstAuth, secondAuth} {
		if r, _ := env.jsonReq(http.MethodGet, "/user/overview", nil, auth); r.StatusCode != 200 {
			t.Fatalf("session before logout-all status = %d", r.StatusCode)
		}
	}
	logoutResp, logoutOut := env.jsonReq(http.MethodPost, "/user/logout-all", nil, firstAuth)
	if logoutResp.StatusCode != 200 {
		t.Fatalf("logout-all: %d %v", logoutResp.StatusCode, logoutOut)
	}
	cookie := logoutResp.Header.Get("Set-Cookie")
	if !strings.Contains(cookie, "fcb_session=;") || !strings.Contains(cookie, "Max-Age=0") {
		t.Fatalf("logout-all Set-Cookie = %q, want cleared session cookie", cookie)
	}
	for _, auth := range []map[string]string{firstAuth, secondAuth} {
		if r, _ := env.jsonReq(http.MethodGet, "/user/overview", nil, auth); r.StatusCode != 401 {
			t.Fatalf("session after logout-all status = %d, want 401", r.StatusCode)
		}
	}
	// Other accounts and the administrator sessions stay valid.
	if r, _ := env.jsonReq(http.MethodGet, "/admin/console/overview", nil, adminAuth); r.StatusCode != 200 {
		t.Fatalf("admin session after user logout-all status = %d", r.StatusCode)
	}
	// Built-in administrator must use password rotation rather than token-version logout.
	rootResp, _ := env.jsonReq(http.MethodPost, "/user/logout-all", nil, adminAuth)
	if rootResp.StatusCode != 400 && rootResp.StatusCode != 401 && rootResp.StatusCode != 403 {
		t.Fatalf("root admin logout-all status = %d, want rejection", rootResp.StatusCode)
	}
}

func TestPublicAuthConfigRequiresVerifiedSMTPForEmailFlows(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	resp, out := env.jsonReq(http.MethodGet, "/auth/config", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("auth config: %d %v", resp.StatusCode, out)
	}
	auth := out["detail"].(map[string]any)["auth"].(map[string]any)
	for _, key := range []string{"smtp_verified", "smtp_configured", "email_register_available"} {
		if got, ok := auth[key]; !ok || got != false {
			t.Fatalf("default auth[%s] = %v (present=%v), want false", key, got, ok)
		}
	}

	// Enabling email-code login is rejected until SMTP is configured and tested.
	enableResp, enableOut := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"email_code_login_enabled": true},
	}, adminAuth)
	if enableResp.StatusCode != 400 {
		t.Fatalf("enable email login without SMTP status = %d out=%v, want 400", enableResp.StatusCode, enableOut)
	}
	// Configuring SMTP alone is still not enough to enable email code login.
	cfgResp, cfgOut := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{
			"smtp_enabled": true, "smtp_host": "smtp.example.com", "smtp_port": 587,
			"smtp_from": "noreply@example.com", "smtp_username": "noreply@example.com",
			"smtp_password": "smtp-secret", "smtp_use_tls": true,
		},
	}, adminAuth)
	if cfgResp.StatusCode != 200 {
		t.Fatalf("configure SMTP: %d %v", cfgResp.StatusCode, cfgOut)
	}
	enableResp2, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"email_code_login_enabled": true},
	}, adminAuth)
	if enableResp2.StatusCode != 400 {
		t.Fatalf("enable email login with untested SMTP status = %d, want 400", enableResp2.StatusCode)
	}
	// Sending a code also stays blocked before test verification.
	codeResp, codeOut := env.jsonReq(http.MethodPost, "/auth/email-code", map[string]any{
		"email": "someone@example.com", "purpose": "login",
	}, nil)
	if codeResp.StatusCode < 400 {
		t.Fatalf("email code with untested SMTP status = %d out=%v, want error", codeResp.StatusCode, codeOut)
	}
	// Admin overview reports SMTP test readiness explicitly.
	overResp, overOut := env.jsonReq(http.MethodGet, "/admin/console/overview", nil, adminAuth)
	if overResp.StatusCode != 200 {
		t.Fatalf("admin overview: %d", overResp.StatusCode)
	}
	overviewAuth := overOut["detail"].(map[string]any)["auth"].(map[string]any)
	if overviewAuth["smtp_verified"] != false || overviewAuth["smtp_configured"] != true {
		t.Fatalf("overview SMTP status = %v", overviewAuth)
	}
}

func TestUserAvatarUpdateValidationAndClear(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	resp, out := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "avataruser", "email": "avataruser@example.com",
		"password": "{{SECRET_avatarpw1}}", "expire_days": 30,
	}, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("create user: %d %v", resp.StatusCode, out)
	}
	_, loginOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "avataruser", "password": "{{SECRET_avatarpw1}}",
	}, nil)
	auth := map[string]string{"Authorization": "Bearer " + loginOut["detail"].(map[string]any)["token"].(string)}

	// Root admin can also edit their personal avatar (stored separately).
	rootResp, rootOut := env.jsonReq(http.MethodPatch, "/user/avatar", map[string]any{
		"avatar": "admin@example.com",
	}, adminAuth)
	if rootResp.StatusCode != 200 {
		t.Fatalf("root avatar update: %d %v", rootResp.StatusCode, rootOut)
	}
	if got := rootOut["detail"].(map[string]any)["user"].(map[string]any)["avatar"]; got != "admin@example.com" {
		t.Fatalf("root avatar = %v", got)
	}
	_, meOut := env.jsonReq(http.MethodGet, "/auth/me", nil, adminAuth)
	if got := meOut["detail"].(map[string]any)["user"].(map[string]any)["avatar"]; got != "admin@example.com" {
		t.Fatalf("auth/me root avatar = %v", got)
	}

	// Regular user: email/hash, URL and clearing back to initial fallback.
	for _, value := range []string{"avatar@example.com", "weavatar.com/avatar/avatar@example.com", "https://weavatar.com/avatar/demo"} {
		r, o := env.jsonReq(http.MethodPatch, "/user/avatar", map[string]any{"avatar": value}, auth)
		if r.StatusCode != 200 {
			t.Fatalf("set avatar %q: %d %v", value, r.StatusCode, o)
		}
	}
	_, meOut = env.jsonReq(http.MethodGet, "/auth/me", nil, auth)
	if got := meOut["detail"].(map[string]any)["user"].(map[string]any)["avatar"]; got != "https://weavatar.com/avatar/demo" {
		t.Fatalf("auth/me avatar = %v", got)
	}
	for _, bad := range []string{"has space", "ftp://example.com/a.png", "bad/path", "javascript:alert(1)"} {
		r, _ := env.jsonReq(http.MethodPatch, "/user/avatar", map[string]any{"avatar": bad}, auth)
		if r.StatusCode != 400 {
			t.Fatalf("invalid avatar %q status = %d, want 400", bad, r.StatusCode)
		}
	}
	clearResp, clearOut := env.jsonReq(http.MethodPatch, "/user/avatar", map[string]any{"avatar": ""}, auth)
	if clearResp.StatusCode != 200 {
		t.Fatalf("clear avatar: %d %v", clearResp.StatusCode, clearOut)
	}
	if got := clearOut["detail"].(map[string]any)["user"].(map[string]any)["avatar"]; got != nil {
		t.Fatalf("cleared avatar = %v, want nil", got)
	}
}
