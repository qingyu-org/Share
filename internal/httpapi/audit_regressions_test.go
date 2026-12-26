package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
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
			"max_save_seconds":     12 * 3600,
			"default_expire_style": "day",
			"default_expire_value": 1,
			"chunk_expire_hours":   12,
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

	// Admin-created users are permanent and never carry account-expiry fields.
	createResp, createOut := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "defaultdays", "email": "defaultdays@example.com", "password": "{{SECRET_defaultpw}}",
	}, adminAuth)
	if createResp.StatusCode != 200 {
		t.Fatalf("create user: %d %v", createResp.StatusCode, createOut)
	}
	user := createOut["detail"].(map[string]any)["user"].(map[string]any)
	for _, retired := range []string{"expire_at", "is_expired", "max_valid_days", "max_expire_at", "last_renew_at"} {
		if _, present := user[retired]; present {
			t.Fatalf("account payload exposes retired field %q: %v", retired, user)
		}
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

func TestAdminFileRenewalRefreshesHardCap(t *testing.T) {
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
	created := now.Add(-6 * 24 * time.Hour) // old 7-day creation cap would be now + 1d
	if _, err := env.app.Store.DB.Exec(`UPDATE filecodes SET created_at = ?, expired_at = ?, hard_expire_at = ? WHERE id = ?`,
		repo.FormatDB(created), repo.FormatDB(now.Add(12*time.Hour)), repo.FormatDB(now.Add(12*time.Hour)), fc.ID); err != nil {
		t.Fatal(err)
	}
	extResp, extOut := env.jsonReq(http.MethodPost, "/admin/file/policy-action", map[string]any{
		"id": fc.ID, "action": "extend_7d",
	}, adminAuth)
	if extResp.StatusCode != 200 {
		t.Fatalf("extend action: %d %v", extResp.StatusCode, extOut)
	}
	updated, _ := env.app.Store.GetFileByID(fc.ID)
	if updated == nil || updated.ExpiredAt == nil || updated.HardExpireAt == nil {
		t.Fatalf("updated share missing expiry: %+v", updated)
	}
	want := now.Add(12*time.Hour + 7*24*time.Hour)
	if diff := updated.ExpiredAt.Sub(want); diff < -2*time.Minute || diff > 2*time.Minute {
		t.Fatalf("extended expiry = %v, want about %v", updated.ExpiredAt, want)
	}
	wantHard := now.AddDate(0, 0, int(env.app.Cfg.StorageHardDays()))
	if diff := updated.HardExpireAt.Sub(wantHard); diff < -2*time.Minute || diff > 2*time.Minute {
		t.Fatalf("refreshed hard expiry = %v, want about %v", updated.HardExpireAt, wantHard)
	}
	oldCap := created.Add(time.Duration(env.app.Cfg.MaxSaveSeconds()) * time.Second)
	if !updated.ExpiredAt.After(oldCap) {
		t.Fatalf("extension did not move past old creation cap: expiry=%v oldCap=%v", updated.ExpiredAt, oldCap)
	}
	// Direct admin edit beyond the single-share time limit is rejected.
	badEdit, _ := env.jsonReq(http.MethodPatch, "/admin/file/update", map[string]any{
		"id": fc.ID, "expired_at": now.Add(30 * 24 * time.Hour).Format("2006-01-02T15:04:05+08:00"),
	}, adminAuth)
	if badEdit.StatusCode != 400 {
		t.Fatalf("admin edit beyond share time limit status = %d, want 400", badEdit.StatusCode)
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

func TestFileRenewalUsesHardLimitAndRefreshesCap(t *testing.T) {
	now := repo.Now()
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	patchResp, patchOut := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{
			"max_save_seconds":  86400,
			"storage_hard_days": 2,
			"file_renew_days":   2,
		},
	}, adminAuth)
	if patchResp.StatusCode != 200 {
		t.Fatalf("set hard storage limit: %d %v", patchResp.StatusCode, patchOut)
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
		"expire_style": "day", "expire_value": "1",
	})
	if upResp.StatusCode != 200 {
		t.Fatalf("upload: %d %v", upResp.StatusCode, upOut)
	}
	code := upOut["detail"].(map[string]any)["code"].(string)
	fc, _ := env.app.Store.GetFileByCode(code)
	if fc == nil || fc.HardExpireAt == nil {
		t.Fatalf("file missing hard expiry: %+v", fc)
	}
	_, filesOut := env.jsonReq(http.MethodGet, "/user/files", nil, auth)
	row := filesOut["detail"].(map[string]any)["data"].([]any)[0].(map[string]any)
	if row["can_renew"] != true {
		t.Fatalf("active file should be renewable immediately: %v", row)
	}
	tooLong, _ := env.jsonReq(http.MethodPost, fmt.Sprintf("/user/files/%d/renew", fc.ID), map[string]any{
		"days": 3, "password": "{{SECRET_windowpw}}",
	}, auth)
	if tooLong.StatusCode != 400 {
		t.Fatalf("renew beyond hard limit status = %d, want 400", tooLong.StatusCode)
	}
	firstRenew, firstOut := env.jsonReq(http.MethodPost, fmt.Sprintf("/user/files/%d/renew", fc.ID), map[string]any{
		"days": 2, "password": "{{SECRET_windowpw}}",
	}, auth)
	if firstRenew.StatusCode != 200 {
		t.Fatalf("renew within hard limit: %d %v", firstRenew.StatusCode, firstOut)
	}
	renewed, _ := env.app.Store.GetFileByID(fc.ID)
	if renewed == nil || renewed.ExpiredAt == nil || renewed.HardExpireAt == nil || !renewed.HardExpireAt.Equal(*renewed.ExpiredAt) {
		t.Fatalf("renewal did not refresh hard cap: %+v", renewed)
	}
	// Immediate repeated renewal cannot pre-accumulate lifetime past the
	// refreshed storage hard ceiling.
	secondRenew, secondOut := env.jsonReq(http.MethodPost, fmt.Sprintf("/user/files/%d/renew", fc.ID), map[string]any{
		"days": 1, "password": "{{SECRET_windowpw}}",
	}, auth)
	if secondRenew.StatusCode == 200 {
		t.Fatalf("immediate repeat renewal unexpectedly succeeded: %v", secondOut)
	}
	again, _ := env.app.Store.GetFileByID(fc.ID)
	if again == nil || again.ExpiredAt == nil || again.HardExpireAt == nil {
		t.Fatalf("record missing expiry after rejected renewal: %+v", again)
	}
	if again.ExpiredAt.After(now.AddDate(0, 0, 2).Add(2 * time.Minute)) {
		t.Fatalf("renewal pre-accumulated beyond refreshed hard cap: expiry=%v hard=%v", again.ExpiredAt, again.HardExpireAt)
	}
	if !again.ExpiredAt.Equal(*renewed.ExpiredAt) || !again.HardExpireAt.Equal(*renewed.HardExpireAt) {
		t.Fatalf("rejected repeat renewal changed expiry: before=%v/%v after=%v/%v", renewed.ExpiredAt, renewed.HardExpireAt, again.ExpiredAt, again.HardExpireAt)
	}

	// Admin policy extensions share the same renewal-day and hard-ceiling checks.
	adminText, adminTextOut := env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"admin renewal cap"}, "expire_style": {"day"}, "expire_value": {"1"},
	}, adminAuth)
	if adminText.StatusCode != 200 {
		t.Fatalf("create admin text share: %d %v", adminText.StatusCode, adminTextOut)
	}
	adminCode := adminTextOut["detail"].(map[string]any)["code"].(string)
	adminFile, _ := env.app.Store.GetFileByCode(adminCode)
	if adminFile == nil {
		t.Fatal("admin share missing")
	}
	extendTooLong, _ := env.jsonReq(http.MethodPost, "/admin/file/policy-action", map[string]any{
		"id": adminFile.ID, "action": "extend_7d",
	}, adminAuth)
	if extendTooLong.StatusCode != 400 {
		t.Fatalf("admin extend_7d beyond 2-day hard limit status = %d, want 400", extendTooLong.StatusCode)
	}
	extendWithin, extendOut := env.jsonReq(http.MethodPost, "/admin/file/policy-action", map[string]any{
		"id": adminFile.ID, "action": "extend_24h",
	}, adminAuth)
	if extendWithin.StatusCode != 200 {
		t.Fatalf("admin extend_24h within hard limit: %d %v", extendWithin.StatusCode, extendOut)
	}
	adminUpdated, _ := env.app.Store.GetFileByID(adminFile.ID)
	if adminUpdated == nil || adminUpdated.ExpiredAt == nil || adminUpdated.HardExpireAt == nil {
		t.Fatalf("admin extended file missing expiry: %+v", adminUpdated)
	}
	if adminUpdated.ExpiredAt.After(now.AddDate(0, 0, 2).Add(2*time.Minute)) ||
		adminUpdated.HardExpireAt.After(now.AddDate(0, 0, 2).Add(2*time.Minute)) {
		t.Fatalf("admin extension exceeded refreshed hard cap: expiry=%v hard=%v", adminUpdated.ExpiredAt, adminUpdated.HardExpireAt)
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
