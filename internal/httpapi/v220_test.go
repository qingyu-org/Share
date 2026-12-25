package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/qingyu-org/Share/internal/repo"
)

func TestPermanentAccountsAndEmailSwitchesHTTP(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	// Email switches default off and cannot be enabled without verified SMTP.
	_, settingsOut := env.jsonReq(http.MethodGet, "/admin/auth-settings", nil, adminAuth)
	values := settingsOut["detail"].(map[string]any)["values"].(map[string]any)
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled"} {
		if values[key] != float64(0) {
			t.Fatalf("default %s = %v, want 0", key, values[key])
		}
	}
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled"} {
		resp, out := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
			"values": map[string]any{key: true},
		}, adminAuth)
		if resp.StatusCode != 400 {
			t.Fatalf("enable %s without SMTP: status=%d out=%v, want 400", key, resp.StatusCode, out)
		}
	}
	// Configuring SMTP without a successful test still keeps them locked.
	cfgResp, cfgOut := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{
			"smtp_enabled": true, "smtp_host": "smtp.example.com", "smtp_port": 587,
			"smtp_from": "noreply@example.com", "smtp_username": "noreply@example.com",
			"smtp_password": "{{SECRET_smtp220pw}}", "smtp_use_tls": true,
		},
	}, adminAuth)
	if cfgResp.StatusCode != 200 {
		t.Fatalf("configure SMTP: %d %v", cfgResp.StatusCode, cfgOut)
	}
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled"} {
		resp, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
			"values": map[string]any{key: true},
		}, adminAuth)
		if resp.StatusCode != 400 {
			t.Fatalf("enable %s with untested SMTP: status=%d, want 400", key, resp.StatusCode)
		}
	}

	_, authOut := env.jsonReq(http.MethodGet, "/auth/config", nil, nil)
	auth := authOut["detail"].(map[string]any)["auth"].(map[string]any)
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_register_enabled", "email_register_available", "email_code_login_enabled", "register_enabled"} {
		if auth[key] != false {
			t.Fatalf("public auth[%s] = %v, want false", key, auth[key])
		}
	}

	// Accounts are permanent: legacy expire_days input is ignored and payloads
	// no longer expose any account expiry fields.
	createResp, createOut := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "permanent1", "email": "permanent1@example.com",
		"password": "{{SECRET_perm220pw1}}", "expire_days": 0,
	}, adminAuth)
	if createResp.StatusCode != 200 {
		t.Fatalf("create permanent user: %d %v", createResp.StatusCode, createOut)
	}
	created := createOut["detail"].(map[string]any)["user"].(map[string]any)
	uid := int64(created["id"].(float64))
	for _, retired := range []string{"expire_at", "is_expired", "last_renew_at", "max_valid_days", "max_expire_at"} {
		if _, present := created[retired]; present {
			t.Fatalf("created user still exposes %q: %v", retired, created)
		}
	}
	if _, err := env.app.Store.DB.Exec(`UPDATE app_users SET expire_at = '2000-01-01 00:00:00' WHERE id = ?`, uid); err != nil {
		t.Fatal(err)
	}
	loginResp, loginOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "permanent1", "password": "{{SECRET_perm220pw1}}",
	}, nil)
	if loginResp.StatusCode != 200 {
		t.Fatalf("login legacy-expired user: %d %v", loginResp.StatusCode, loginOut)
	}
	userAuth := map[string]string{"Authorization": "Bearer " + loginOut["detail"].(map[string]any)["token"].(string)}
	meResp := env.req(http.MethodGet, "/auth/me", nil, userAuth)
	meResp.Body.Close()
	if meResp.StatusCode != 200 {
		t.Fatalf("me after legacy expiry: %d", meResp.StatusCode)
	}
	filesResp := env.req(http.MethodGet, "/user/files", nil, userAuth)
	filesResp.Body.Close()
	if filesResp.StatusCode != 200 {
		t.Fatalf("user files after legacy expiry: %d", filesResp.StatusCode)
	}
	retiredUserRenew, _ := env.jsonReq(http.MethodPost, "/user/renew", map[string]any{"password": "{{SECRET_perm220pw1}}"}, userAuth)
	if retiredUserRenew.StatusCode != 404 {
		t.Fatalf("retired user renew status = %d, want 404", retiredUserRenew.StatusCode)
	}
	retiredAdminRenew, _ := env.jsonReq(http.MethodPost, fmt.Sprintf("/admin/users/%d/renew", uid), map[string]any{"days": 30}, adminAuth)
	if retiredAdminRenew.StatusCode != 404 {
		t.Fatalf("retired admin renew status = %d, want 404", retiredAdminRenew.StatusCode)
	}
	_, listOut := env.jsonReq(http.MethodGet, "/admin/users", nil, adminAuth)
	rows := listOut["detail"].(map[string]any)["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("admin users = %d, want 1", len(rows))
	}
	if _, present := rows[0].(map[string]any)["expire_at"]; present {
		t.Fatalf("admin user list exposes expire_at: %v", rows[0])
	}
	_, overviewOut := env.jsonReq(http.MethodGet, "/admin/console/overview", nil, adminAuth)
	overviewUsers := overviewOut["detail"].(map[string]any)["users"].(map[string]any)
	if _, present := overviewUsers["expired"]; present {
		t.Fatalf("overview users still exposes expired count: %v", overviewUsers)
	}
}

func TestBuiltInAdminAndUserOAuthBindings(t *testing.T) {
	env := newEnv(t)
	env.setup()
	var userinfo map[string]any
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
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	createProvider, provOut := env.jsonReq(http.MethodPost, "/admin/oauth-providers", map[string]any{
		"slug": "admin-sso", "name": "Admin SSO", "enabled": true,
		"client_id": "client", "client_secret": "{{SECRET_oauthsec2}}",
		"auth_url": providerBase + "/authorize", "token_url": providerBase + "/token",
		"userinfo_url": providerBase + "/userinfo",
	}, adminAuth)
	if createProvider.StatusCode != 200 {
		t.Fatalf("create provider: %d %v", createProvider.StatusCode, provOut)
	}
	providerID := int64(provOut["detail"].(map[string]any)["provider"].(map[string]any)["id"].(float64))
	settingsResp, settingsOut := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{
			"register_enabled": 1, "oauth_login_enabled": 1, "oauth_register_enabled": 1,
		},
	}, adminAuth)
	if settingsResp.StatusCode != 200 {
		t.Fatalf("enable oauth policy: %d %v", settingsResp.StatusCode, settingsOut)
	}
	_, authOut := env.jsonReq(http.MethodGet, "/auth/config", nil, nil)
	auth := authOut["detail"].(map[string]any)["auth"].(map[string]any)
	if auth["oauth_login_enabled"] != true || auth["oauth_register_enabled"] != true || auth["register_enabled"] != true {
		t.Fatalf("public auth did not sync OAuth switches: %v", auth)
	}
	providers := authOut["detail"].(map[string]any)["oauth_providers"].([]any)
	if len(providers) != 1 || providers[0].(map[string]any)["slug"] != "admin-sso" {
		t.Fatalf("public oauth providers = %v", providers)
	}

	start := func(mode, token string) (string, []*http.Cookie) {
		req, _ := http.NewRequest(http.MethodGet, env.baseURL+"/auth/oauth/admin-sso/start?mode="+mode, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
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
	callback := func(state, token string, cookies []*http.Cookie) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, env.baseURL+"/auth/oauth/callback?code=c&state="+state, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := env.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// Built-in administrator can bind a third-party account from the user profile.
	userinfo = map[string]any{"sub": "admin-subject", "email": "admin-oauth@example.com", "name": "Admin"}
	state, cookies := start("bind", adminToken)
	bindResp := callback(state, adminToken, cookies)
	bindResp.Body.Close()
	if bindResp.StatusCode != 303 {
		t.Fatalf("admin bind callback: %d", bindResp.StatusCode)
	}
	bindLocation := bindResp.Header.Get("Location")
	if !strings.Contains(bindLocation, "bound=1") {
		t.Fatalf("admin bind location = %s, want bound=1", bindLocation)
	}
	bindTicket := fragmentQuery(bindLocation).Get("ticket")
	if bindTicket == "" {
		t.Fatalf("admin bind missing ticket: %s", bindLocation)
	}
	bindExchange, bindOut := env.jsonReq(http.MethodPost, "/auth/oauth/exchange", map[string]any{"ticket": bindTicket}, nil)
	if bindExchange.StatusCode != 200 {
		t.Fatalf("admin bind exchange: %d %v", bindExchange.StatusCode, bindOut)
	}
	bindDetail := bindOut["detail"].(map[string]any)
	if bindDetail["is_admin"] != true || bindDetail["user"].(map[string]any)["id"] != float64(0) {
		t.Fatalf("admin bind exchange detail = %v", bindDetail)
	}
	var storedUID int64
	if err := env.app.Store.DB.QueryRow(`SELECT user_id FROM oauth_accounts WHERE provider_id = ? AND subject = ?`, providerID, "admin-subject").Scan(&storedUID); err != nil {
		t.Fatalf("admin oauth binding row missing: %v", err)
	}
	if storedUID != 0 {
		t.Fatalf("admin oauth binding user_id = %d, want 0", storedUID)
	}
	_, accountsOut := env.jsonReq(http.MethodGet, "/user/oauth-accounts", nil, adminAuth)
	accounts := accountsOut["detail"].(map[string]any)["data"].([]any)
	if len(accounts) != 1 || accounts[0].(map[string]any)["provider_slug"] != "admin-sso" {
		t.Fatalf("admin oauth accounts = %v", accounts)
	}

	// Bound admin OAuth account logs straight back into the admin console.
	loginState, loginCookies := start("login", "")
	loginResp := callback(loginState, "", loginCookies)
	loginResp.Body.Close()
	loginTicket := fragmentQuery(loginResp.Header.Get("Location")).Get("ticket")
	if loginTicket == "" {
		t.Fatalf("admin oauth login missing ticket: %s", loginResp.Header.Get("Location"))
	}
	loginExchange, loginOut := env.jsonReq(http.MethodPost, "/auth/oauth/exchange", map[string]any{"ticket": loginTicket}, nil)
	if loginExchange.StatusCode != 200 {
		t.Fatalf("admin oauth login exchange: %d %v", loginExchange.StatusCode, loginOut)
	}
	loginDetail := loginOut["detail"].(map[string]any)
	if loginDetail["is_admin"] != true || loginDetail["user"].(map[string]any)["id"] != float64(0) {
		t.Fatalf("admin oauth login detail = %v", loginDetail)
	}

	// Unbinding removes the admin binding without any password-safety blocker.
	unbindResp, unbindOut := env.jsonReq(http.MethodDelete, fmt.Sprintf("/user/oauth-accounts/%d", providerID), nil, adminAuth)
	if unbindResp.StatusCode != 200 {
		t.Fatalf("admin unbind: %d %v", unbindResp.StatusCode, unbindOut)
	}
	_, accountsAfter := env.jsonReq(http.MethodGet, "/user/oauth-accounts", nil, adminAuth)
	if got := len(accountsAfter["detail"].(map[string]any)["data"].([]any)); got != 0 {
		t.Fatalf("admin oauth accounts after unbind = %d, want 0", got)
	}

	// Regular users can self-service bind too.
	createUser, createOut := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "binduser", "email": "binduser@example.com",
		"password": "{{SECRET_bind220pw1}}",
	}, adminAuth)
	if createUser.StatusCode != 200 {
		t.Fatalf("create binduser: %d %v", createUser.StatusCode, createOut)
	}
	uLogin, uLoginOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "binduser", "password": "{{SECRET_bind220pw1}}",
	}, nil)
	if uLogin.StatusCode != 200 {
		t.Fatalf("binduser login: %d %v", uLogin.StatusCode, uLoginOut)
	}
	userToken := uLoginOut["detail"].(map[string]any)["token"].(string)
	userinfo = map[string]any{"sub": "user-subject", "email": "user-oauth@example.com", "name": "Bind User"}
	uState, uCookies := start("bind", userToken)
	uBindResp := callback(uState, userToken, uCookies)
	uBindResp.Body.Close()
	if uBindResp.StatusCode != 303 || !strings.Contains(uBindResp.Header.Get("Location"), "bound=1") {
		t.Fatalf("user bind callback: %d %s", uBindResp.StatusCode, uBindResp.Header.Get("Location"))
	}
	_, userAccounts := env.jsonReq(http.MethodGet, "/user/oauth-accounts", nil, map[string]string{"Authorization": "Bearer " + userToken})
	userAccountsList := userAccounts["detail"].(map[string]any)["data"].([]any)
	if len(userAccountsList) != 1 || userAccountsList[0].(map[string]any)["provider_slug"] != "admin-sso" {
		t.Fatalf("user oauth accounts = %v", userAccountsList)
	}

	// A user's expired legacy timestamp never blocks uploads/downloads.
	var userID int64
	if err := env.app.Store.DB.QueryRow(`SELECT id FROM app_users WHERE username = 'binduser'`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.app.Store.DB.Exec(`UPDATE app_users SET expire_at = ? WHERE id = ?`, repo.FormatDB(time.Now().Add(-24*time.Hour)), userID); err != nil {
		t.Fatal(err)
	}
	upResp, upOut := env.multipartShareFile(userToken, "still-ok.txt", []byte("permanent account upload"), nil)
	if upResp.StatusCode != 200 {
		t.Fatalf("upload with legacy-expired account: %d %v", upResp.StatusCode, upOut)
	}
}
