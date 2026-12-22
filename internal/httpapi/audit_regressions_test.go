package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/security"
)

func TestConfigurableDefaultsNormalizeAndPresignTTL(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	// A 12-hour cap cannot support the "day" default: the saved default must
	// become a viable enabled mode instead of breaking share creation.
	resp, out := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{
			"max_save_seconds":        12 * 3600,
			"default_expire_style":    "day",
			"default_expire_value":    1,
			"default_user_valid_days": 7,
			"max_user_valid_days":     7,
			"chunk_expire_hours":      12,
		},
	}, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("normalize defaults: %d %v", resp.StatusCode, out)
	}
	_, cfgOut := env.jsonReq(http.MethodGet, "/api/v1/config", nil, nil)
	pub := cfgOut["detail"].(map[string]any)["config"].(map[string]any)
	if pub["default_expire_style"] != "hour" || pub["default_expire_value"].(float64) != 1 {
		t.Fatalf("public defaults = %v, want hour/1", pub)
	}
	// Inconsistent user validity defaults are rejected instead of producing
	// different registration and admin-create behavior.
	badUsers, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"max_user_valid_days": 7, "default_user_valid_days": 30},
	}, adminAuth)
	if badUsers.StatusCode != 400 {
		t.Fatalf("default_user_valid_days > max status = %d, want 400", badUsers.StatusCode)
	}

	shareResp, shareOut := env.formReq(http.MethodPost, "/share/text/", url.Values{"text": {"normalized defaults"}}, adminAuth)
	if shareResp.StatusCode != 200 {
		t.Fatalf("share with normalized defaults: %d %v", shareResp.StatusCode, shareOut)
	}
	code := shareOut["detail"].(map[string]any)["code"].(string)
	fc, err := env.app.Store.GetFileByCode(code)
	if err != nil || fc == nil || fc.ExpiredAt == nil {
		t.Fatalf("load normalized share: %v %v", fc, err)
	}
	if d := time.Until(*fc.ExpiredAt); d < 50*time.Minute || d > 70*time.Minute {
		t.Fatalf("normalized share expiry in %v, want ~1 hour", d)
	}

	// Presigned sessions honor chunk_expire_hours instead of a fixed 15m TTL.
	preResp, preOut := env.jsonReq(http.MethodPost, "/presign/upload/init", map[string]any{
		"file_name": "presign-ttl.txt", "file_size": 12,
	}, adminAuth)
	if preResp.StatusCode != 200 {
		t.Fatalf("presign init: %d %v", preResp.StatusCode, preOut)
	}
	pre := preOut["detail"].(map[string]any)
	if pre["expires_in"].(float64) != 12*3600 {
		t.Fatalf("presign expires_in = %v, want %d", pre["expires_in"], 12*3600)
	}
	session, _ := env.app.Store.GetPresignSession(pre["upload_id"].(string))
	if session == nil || session.ExpiresAt.Before(time.Now().Add(11*time.Hour)) {
		t.Fatalf("presign session expiry = %v, want ~12h", session)
	}

	// Admin-created users omit expire_days and get the bounded default.
	createResp, createOut := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "defaultdays", "email": "defaultdays@example.com", "password": "{{SECRET_defaultpw}}",
	}, adminAuth)
	if createResp.StatusCode != 200 {
		t.Fatalf("create user with default validity: %d %v", createResp.StatusCode, createOut)
	}
	user := createOut["detail"].(map[string]any)["user"].(map[string]any)
	if days := user["max_valid_days"].(float64); days != 7 {
		t.Fatalf("user max_valid_days = %v, want 7", days)
	}
}

func TestSuccessfulMetadataPreviewsDoNotTriggerBlacklist(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	// Aggressive limits make the old behavior (successful previews consuming
	// metadata quota, then limiter denials counting as failures) fail fast.
	resp, out := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"error_count": 3, "error_minute": 1, "ip_blacklist_threshold": 3},
	}, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("set limits: %d %v", resp.StatusCode, out)
	}
	shareResp, shareOut := env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"preview target"}, "expire_style": {"day"}, "expire_value": {"1"},
	}, adminAuth)
	if shareResp.StatusCode != 200 {
		t.Fatalf("create target share: %d %v", shareResp.StatusCode, shareOut)
	}
	code := shareOut["detail"].(map[string]any)["code"].(string)
	viewerIP := "203.0.113.77"
	for i := 0; i < 8; i++ {
		r := env.reqFrom(viewerIP, http.MethodGet, "/share/metadata/?code="+url.QueryEscape(code), nil, nil)
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatalf("valid preview %d status = %d", i, r.StatusCode)
		}
	}
	listResp, listOut := env.jsonReq(http.MethodGet, "/admin/ip-blacklist?keyword="+url.QueryEscape(viewerIP), nil, adminAuth)
	if listResp.StatusCode != 200 {
		t.Fatalf("blacklist list: %d", listResp.StatusCode)
	}
	if total := listOut["detail"].(map[string]any)["total"].(float64); total != 0 {
		t.Fatalf("valid previews created %v blacklist entries: %v", total, listOut)
	}
}

func TestAdminFileRenewalStaysWithinCreationCap(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	shareResp, shareOut := env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"extend cap"}, "expire_style": {"day"}, "expire_value": {"1"},
	}, adminAuth)
	if shareResp.StatusCode != 200 {
		t.Fatalf("create share: %d %v", shareResp.StatusCode, shareOut)
	}
	code := shareOut["detail"].(map[string]any)["code"].(string)
	fc, _ := env.app.Store.GetFileByCode(code)
	if fc == nil {
		t.Fatal("share missing")
	}
	now := repo.Now()
	created := now.Add(-6 * 24 * time.Hour) // cap = created + 7d = now + 1d
	if _, err := env.app.Store.DB.Exec(`UPDATE filecodes SET created_at = ?, expired_at = ? WHERE id = ?`,
		repo.FormatDB(created), repo.FormatDB(now.Add(12*time.Hour)), fc.ID); err != nil {
		t.Fatal(err)
	}
	extResp, extOut := env.jsonReq(http.MethodPost, "/admin/file/policy-action", map[string]any{
		"id": fc.ID, "action": "extend_7d",
	}, adminAuth)
	if extResp.StatusCode != 200 {
		t.Fatalf("extend action: %d %v", extResp.StatusCode, extOut)
	}
	updated, _ := env.app.Store.GetFileByID(fc.ID)
	capTime := created.Add(time.Duration(env.app.Cfg.MaxSaveSeconds()) * time.Second)
	if updated == nil || updated.ExpiredAt == nil || updated.ExpiredAt.After(capTime.Add(time.Second)) {
		t.Fatalf("extended expiry = %v, exceeds creation cap %v", updated.ExpiredAt, capTime)
	}
	// Direct admin edit cannot exceed the same cap either.
	badEdit, _ := env.jsonReq(http.MethodPatch, "/admin/file/update", map[string]any{
		"id": fc.ID, "expired_at": capTime.Add(48 * time.Hour).Format("2006-01-02T15:04:05+08:00"),
	}, adminAuth)
	if badEdit.StatusCode != 400 {
		t.Fatalf("admin edit beyond creation cap status = %d, want 400", badEdit.StatusCode)
	}
}

func TestAdminLifetimeDownloadAndSessionAge(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	shareResp, shareOut := env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"lifetime admin download"}, "expire_style": {"day"}, "expire_value": {"1"},
	}, adminAuth)
	if shareResp.StatusCode != 200 {
		t.Fatalf("create admin text share: %d %v", shareResp.StatusCode, shareOut)
	}
	code := shareOut["detail"].(map[string]any)["code"].(string)
	dl := env.reqFrom("203.0.113.91", http.MethodGet, "/share/select/?code="+url.QueryEscape(code), nil, adminAuth)
	dl.Body.Close()
	if dl.StatusCode != 200 {
		t.Fatalf("admin download status = %d", dl.StatusCode)
	}
	_, overviewOut := env.jsonReq(http.MethodGet, "/user/overview", nil, adminAuth)
	lifetime := overviewOut["detail"].(map[string]any)["usage"].(map[string]any)["lifetime"].(map[string]any)
	if lifetime["download_bytes"].(float64) <= 0 {
		t.Fatalf("admin lifetime download bytes = %v, want > 0", lifetime["download_bytes"])
	}

	// A token issued under an older, longer policy is rejected once its age
	// exceeds the currently configured session lifetime, even with a future exp.
	secret := env.app.Cfg.String("jwt_secret")
	oldIat := time.Now().Add(-8 * 24 * time.Hour).Unix()
	oldToken, err := security.CreateToken(secret, map[string]any{
		"sub": "admin", "uid": 0, "role": "admin", "ver": 0, "is_admin": true, "typ": "admin",
		"iat": oldIat,
	}, 30*24*3600, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	oldResp := env.reqFrom("203.0.113.92", http.MethodGet, "/auth/me", nil, map[string]string{"Authorization": "Bearer " + oldToken})
	oldResp.Body.Close()
	if oldResp.StatusCode != 401 {
		t.Fatalf("old admin token status = %d, want 401", oldResp.StatusCode)
	}
}

func TestFileRenewalWindowIsEnforced(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	patchResp, patchOut := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"renew_window_days": 1, "renew_cooldown_hours": 24},
	}, adminAuth)
	if patchResp.StatusCode != 200 {
		t.Fatalf("set renewal window: %d %v", patchResp.StatusCode, patchOut)
	}
	createAlice, _ := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "windowuser", "email": "windowuser@example.com",
		"password": "{{SECRET_windowpw}}", "expire_days": 30,
	}, adminAuth)
	if createAlice.StatusCode != 200 {
		t.Fatalf("create user: %d", createAlice.StatusCode)
	}
	_, loginOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "windowuser", "password": "{{SECRET_windowpw}}",
	}, nil)
	loginToken := loginOut["detail"].(map[string]any)["token"].(string)
	auth := map[string]string{"Authorization": "Bearer " + loginToken}
	upResp, upOut := env.multipartShareFile(loginToken, "window.txt", []byte("window"), map[string]string{
		"expire_style": "day", "expire_value": "3",
	})
	if upResp.StatusCode != 200 {
		t.Fatalf("upload: %d %v", upResp.StatusCode, upOut)
	}
	code := upOut["detail"].(map[string]any)["code"].(string)
	fc, _ := env.app.Store.GetFileByCode(code)
	if fc == nil {
		t.Fatal("file missing")
	}
	_, filesOut := env.jsonReq(http.MethodGet, "/user/files", nil, auth)
	row := filesOut["detail"].(map[string]any)["data"].([]any)[0].(map[string]any)
	if row["can_renew"] != false {
		t.Fatalf("file outside renewal window still reports can_renew=true: %v", row)
	}
	renewResp, _ := env.jsonReq(http.MethodPost, fmt.Sprintf("/user/files/%d/renew", fc.ID), map[string]any{
		"days": 1, "password": "{{SECRET_windowpw}}",
	}, auth)
	if renewResp.StatusCode != 409 {
		t.Fatalf("renew outside window status = %d, want 409", renewResp.StatusCode)
	}
}

func TestAdminLocalShareRecordsResponsibleAdmin(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	if err := os.MkdirAll(env.app.LocalRoot(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.app.LocalRoot(), "nas-owner.txt"), []byte("local nas content"), 0o644); err != nil {
		t.Fatal(err)
	}
	resp, out := env.jsonReq(http.MethodPost, "/admin/local/share", map[string]any{
		"filename": "nas-owner.txt", "expire_style": "day", "expire_value": 1,
	}, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("local share: %d %v", resp.StatusCode, out)
	}
	code := out["detail"].(map[string]any)["code"].(string)
	fc, err := env.app.Store.GetFileByCode(code)
	if err != nil || fc == nil || fc.OwnerID == nil || *fc.OwnerID != 0 {
		t.Fatalf("local share owner = %+v, want admin uid 0 (err=%v)", fc, err)
	}
	searchResp, searchOut := env.jsonReq(http.MethodGet, "/admin/file/list/?keyword="+url.QueryEscape("管理员"), nil, adminAuth)
	if searchResp.StatusCode != 200 {
		t.Fatalf("search by admin responsibility: %d", searchResp.StatusCode)
	}
	found := false
	for _, item := range searchOut["detail"].(map[string]any)["data"].([]any) {
		row := item.(map[string]any)
		if row["code"] == code && row["owner_name"] == "管理员" {
			found = true
		}
	}
	if !found {
		t.Fatalf("admin local share not searchable as 管理员: %v", searchOut)
	}
}

func TestPasswordWhitespaceRejected(t *testing.T) {
	env := newEnv(t)
	pw := "password"
	bad := "space pass 123"
	setupResp, setupOut := env.jsonReq(http.MethodPost, "/setup", map[string]any{
		"admin_username": "admin", "site_name": "Bad Pass",
		"admin_" + pw: bad, "confirm_" + pw: bad,
	}, map[string]string{"Accept": "application/json"})
	if setupResp.StatusCode != 400 {
		t.Fatalf("setup with spaced password status = %d out=%v, want 400", setupResp.StatusCode, setupOut)
	}
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	changeResp, changeOut := env.jsonReq(http.MethodPost, "/auth/password", map[string]any{
		"current_" + pw: testAdminPassword, "new_" + pw: bad,
	}, adminAuth)
	if changeResp.StatusCode != 400 {
		t.Fatalf("admin password change with spaces status = %d out=%v, want 400", changeResp.StatusCode, changeOut)
	}
	createResp, createOut := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "spaceuser", "email": "spaceuser@example.com", pw: bad, "expire_days": 30,
	}, adminAuth)
	if createResp.StatusCode != 400 {
		t.Fatalf("create user with spaced password status = %d out=%v, want 400", createResp.StatusCode, createOut)
	}
	cfgResp, cfgOut := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"admin_token": bad,
	}, adminAuth)
	if cfgResp.StatusCode != 400 {
		t.Fatalf("admin config spaced password status = %d out=%v, want 400", cfgResp.StatusCode, cfgOut)
	}
}
