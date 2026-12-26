package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/qingyu-org/Share/internal/repo"
)

func (e *testEnv) reqFrom(ip, method, path string, body io.Reader, headers map[string]string) *http.Response {
	e.t.Helper()
	req, err := http.NewRequest(method, e.baseURL+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	req.RemoteAddr = ip + ":45678"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

func (e *testEnv) jsonFrom(ip, method, path string, payload any, headers map[string]string) (*http.Response, map[string]any) {
	e.t.Helper()
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			e.t.Fatal(err)
		}
		body = bytes.NewReader(b)
	}
	h := map[string]string{"Content-Type": "application/json"}
	for k, v := range headers {
		h[k] = v
	}
	resp := e.reqFrom(ip, method, path, body, h)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return resp, out
}

func TestShareHardLimitsRejectPermanentAndUnbounded(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	// Permanent expiry style is rejected at the public API boundary.
	resp, _ := env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"nope"}, "expire_value": {"1"}, "expire_style": {"forever"},
	}, nil)
	if resp.StatusCode != 400 {
		t.Fatalf("forever share status = %d, want 400", resp.StatusCode)
	}
	// 9999 / 101 downloads are rejected; 100 is accepted.
	for _, count := range []string{"9999", "101", "0"} {
		resp, _ = env.formReq(http.MethodPost, "/share/text/", url.Values{
			"text": {"count"}, "expire_value": {count}, "expire_style": {"count"},
		}, nil)
		if resp.StatusCode < 400 || resp.StatusCode >= 500 {
			t.Fatalf("count=%s status = %d, want 4xx", count, resp.StatusCode)
		}
	}
	resp, out := env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"count-ok"}, "expire_value": {"100"}, "expire_style": {"count"},
	}, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("count=100 status = %d out=%v", resp.StatusCode, out)
	}

	// Time-based shares also get a finite default download counter and expiry.
	resp, out = env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"timed"}, "expire_value": {"1"}, "expire_style": {"day"},
	}, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("day share status = %d out=%v", resp.StatusCode, out)
	}
	code := out["detail"].(map[string]any)["code"].(string)
	fc, err := env.app.Store.GetFileByCode(code)
	if err != nil || fc == nil {
		t.Fatalf("load timed share: %v %v", fc, err)
	}
	if fc.ExpiredAt == nil || fc.ExpiredCount != 20 {
		t.Fatalf("timed share bounds = expired_count=%d expired_at=%v, want 20/finite", fc.ExpiredCount, fc.ExpiredAt)
	}
	if fc.ExpiredAt.After(time.Now().Add(8 * 24 * time.Hour)) {
		t.Fatalf("timed share expiry too far: %v", fc.ExpiredAt)
	}
	// Exceeding max_save_seconds is rejected.
	resp, _ = env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"too-long"}, "expire_value": {"365"}, "expire_style": {"day"},
	}, nil)
	if resp.StatusCode != 403 {
		t.Fatalf("365-day share status = %d, want 403", resp.StatusCode)
	}

	// Time-based shares also stop at the finite default download counter.
	timedResp, timedOut := env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"limited-time"}, "expire_value": {"1"}, "expire_style": {"day"},
	}, nil)
	if timedResp.StatusCode != 200 {
		t.Fatalf("timed share for exhaustion: %d %v", timedResp.StatusCode, timedOut)
	}
	timedCode := timedOut["detail"].(map[string]any)["code"].(string)
	for i := 0; i < 20; i++ {
		r := env.req(http.MethodGet, "/share/select/?code="+url.QueryEscape(timedCode), nil, nil)
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatalf("timed download %d status = %d", i, r.StatusCode)
		}
	}
	exhausted, _ := env.app.Store.GetFileByCode(timedCode)
	if exhausted == nil || exhausted.ExpiredCount != 0 || exhausted.UsedCount != 20 {
		t.Fatalf("exhausted timed share = %+v", exhausted)
	}
	afterExhaust := env.req(http.MethodGet, "/share/select/?code="+url.QueryEscape(timedCode), nil, nil)
	afterBody, _ := io.ReadAll(afterExhaust.Body)
	afterExhaust.Body.Close()
	if !strings.Contains(string(afterBody), "文件已过期") {
		t.Fatalf("download after exhaustion body = %s", afterBody)
	}

	// Auth settings validate the hard bounds for admin-managed policy fields.
	authPatch, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{
			"max_save_seconds":       30 * 86400,
			"admin_session_expire":   7 * 86400,
			"default_download_limit": 50,
		},
	}, adminAuth)
	if authPatch.StatusCode != 200 {
		t.Fatalf("bounded auth settings patch: %d", authPatch.StatusCode)
	}
	for _, patch := range []map[string]any{
		{"max_save_seconds": 31 * 86400},
		{"admin_session_expire": 8 * 86400},
		{"default_download_limit": 101},
	} {
		r, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{"values": patch}, adminAuth)
		if r.StatusCode != 400 {
			t.Fatalf("invalid auth settings %v status = %d, want 400", patch, r.StatusCode)
		}
	}

	// Admin config cannot re-enable forever or raise the hard caps.
	cfgResp, _ := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"expire_style": []string{"day", "forever"},
	}, adminAuth)
	if cfgResp.StatusCode != 400 {
		t.Fatalf("enable forever config status = %d, want 400", cfgResp.StatusCode)
	}
	cfgResp, _ = env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"max_expire_count": 500,
	}, adminAuth)
	if cfgResp.StatusCode != 400 {
		t.Fatalf("raise max_expire_count status = %d, want 400", cfgResp.StatusCode)
	}
	cfgResp, _ = env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{
		"max_save_seconds": 31 * 24 * 3600,
	}, adminAuth)
	if cfgResp.StatusCode != 400 {
		t.Fatalf("raise max_save_seconds status = %d, want 400", cfgResp.StatusCode)
	}

	// Admin cannot turn a share permanent or set near-infinite counts.
	fileID := fc.ID
	policyResp, _ := env.jsonReq(http.MethodPost, "/admin/file/policy-action", map[string]any{
		"id": fileID, "action": "make_permanent",
	}, adminAuth)
	if policyResp.StatusCode != 400 {
		t.Fatalf("make_permanent status = %d, want 400", policyResp.StatusCode)
	}
	batchClear, _ := env.jsonReq(http.MethodPost, "/admin/file/batch-update", map[string]any{
		"ids": []int64{fileID}, "clear_expired_at": true,
	}, adminAuth)
	if batchClear.StatusCode != 400 {
		t.Fatalf("clear_expired_at status = %d, want 400", batchClear.StatusCode)
	}
	batchNeg, _ := env.jsonReq(http.MethodPost, "/admin/file/batch-update", map[string]any{
		"ids": []int64{fileID}, "expired_count": -1,
	}, adminAuth)
	if batchNeg.StatusCode != 400 {
		t.Fatalf("expired_count=-1 status = %d, want 400", batchNeg.StatusCode)
	}
	batchHuge, _ := env.jsonReq(http.MethodPost, "/admin/file/batch-update", map[string]any{
		"ids": []int64{fileID}, "expired_count": 9999,
	}, adminAuth)
	if batchHuge.StatusCode != 400 {
		t.Fatalf("expired_count=9999 status = %d, want 400", batchHuge.StatusCode)
	}
	updateNull, _ := env.jsonReq(http.MethodPatch, "/admin/file/update", map[string]any{
		"id": fileID, "expired_at": nil,
	}, adminAuth)
	if updateNull.StatusCode != 400 {
		t.Fatalf("admin clear share expiry status = %d, want 400", updateNull.StatusCode)
	}
	batchSet, _ := env.jsonReq(http.MethodPost, "/admin/file/batch-update", map[string]any{
		"ids": []int64{fileID}, "expired_count": 10,
	}, adminAuth)
	if batchSet.StatusCode != 200 {
		t.Fatalf("bounded batch update status = %d out=%v", batchSet.StatusCode, batchSet)
	}
}

func TestAccountsArePermanentAndFileRenewalStaysBounded(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	// Admin default cookie lifetime is bounded to 1 day.
	loginResp, loginOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "admin", "password": testAdminPassword,
	}, nil)
	if loginResp.StatusCode != 200 {
		t.Fatalf("admin login: %d %v", loginResp.StatusCode, loginOut)
	}
	foundCookie := false
	for _, c := range loginResp.Cookies() {
		if c.Name == "fcb_session" {
			foundCookie = true
			if c.MaxAge != 86400 {
				t.Fatalf("admin cookie MaxAge = %d, want 86400", c.MaxAge)
			}
		}
	}
	if !foundCookie {
		t.Fatal("admin login did not set session cookie")
	}

	createResp, createOut := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "alice", "email": "alice@example.com",
		"password": "{{SECRET_alicepw1}}",
	}, adminAuth)
	if createResp.StatusCode != 200 {
		t.Fatalf("create alice: %d %v", createResp.StatusCode, createOut)
	}
	createdUser := createOut["detail"].(map[string]any)["user"].(map[string]any)
	uid := int64(createdUser["id"].(float64))
	for _, retired := range []string{"expire_at", "is_expired", "last_renew_at", "max_valid_days", "max_expire_at"} {
		if _, present := createdUser[retired]; present {
			t.Fatalf("account payload still exposes %q: %v", retired, createdUser)
		}
	}

	// Even a legacy expiry timestamp in the database must not expire the account.
	if _, err := env.app.Store.DB.Exec(`UPDATE app_users SET expire_at = '2000-01-01 00:00:00' WHERE id = ?`, uid); err != nil {
		t.Fatal(err)
	}
	// Account renewal endpoints are retired; accounts are permanently valid.
	userRenew, _ := env.jsonReq(http.MethodPost, "/user/renew", map[string]any{}, nil)
	if userRenew.StatusCode != http.StatusUnauthorized && userRenew.StatusCode != http.StatusNotFound {
		t.Fatalf("retired user renew status = %d", userRenew.StatusCode)
	}
	adminRenew, _ := env.jsonReq(http.MethodPost, fmt.Sprintf("/admin/users/%d/renew", uid), map[string]any{"days": 30}, adminAuth)
	if adminRenew.StatusCode != http.StatusNotFound {
		t.Fatalf("retired admin renew status = %d, want 404", adminRenew.StatusCode)
	}

	// User login cookie defaults to 3 days; an expired legacy timestamp does
	// not block login or authenticated requests.
	ulogin, uloginOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "alice", "password": "{{SECRET_alicepw1}}",
	}, nil)
	if ulogin.StatusCode != 200 {
		t.Fatalf("alice login: %d %v", ulogin.StatusCode, uloginOut)
	}
	for _, c := range ulogin.Cookies() {
		if c.Name == "fcb_session" && c.MaxAge != 3*86400 {
			t.Fatalf("user cookie MaxAge = %d, want %d", c.MaxAge, 3*86400)
		}
	}
	aliceToken := uloginOut["detail"].(map[string]any)["token"].(string)
	aliceAuth := map[string]string{"Authorization": "Bearer " + aliceToken}
	meResp := env.req(http.MethodGet, "/auth/me", nil, aliceAuth)
	rawMe, _ := io.ReadAll(meResp.Body)
	meResp.Body.Close()
	if meResp.StatusCode != 200 {
		t.Fatalf("alice me with legacy expiry: %d %s", meResp.StatusCode, rawMe)
	}
	userRenew, _ = env.jsonReq(http.MethodPost, "/user/renew", map[string]any{"password": "{{SECRET_alicepw1}}"}, aliceAuth)
	if userRenew.StatusCode != http.StatusNotFound {
		t.Fatalf("retired user renew with auth status = %d, want 404", userRenew.StatusCode)
	}

	// Count-based files live until the storage hard cap and renewals never reset usage.
	uploadResp, uploadOut := env.multipartShareFile(aliceToken, "renew.txt", []byte("renew me"), map[string]string{
		"expire_value": "3", "expire_style": "count",
	})
	if uploadResp.StatusCode != 200 {
		t.Fatalf("alice upload: %d %v", uploadResp.StatusCode, uploadOut)
	}
	fileCode := uploadOut["detail"].(map[string]any)["code"].(string)
	fileRecord, _ := env.app.Store.GetFileByCode(fileCode)
	if fileRecord == nil {
		t.Fatal("uploaded file missing")
	}
	_, filesOut := env.jsonReq(http.MethodGet, "/user/files", nil, aliceAuth)
	rows := filesOut["detail"].(map[string]any)["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("alice files = %d", len(rows))
	}
	row := rows[0].(map[string]any)
	if row["can_renew"] != true || row["remaining_downloads"].(float64) != 3 {
		t.Fatalf("file row can_renew=%v remaining_downloads=%v, want true/3", row["can_renew"], row["remaining_downloads"])
	}
	fileID := int64(row["id"].(float64))
	if fileRecord.HardExpireAt == nil || fileRecord.ExpiredAt == nil || !fileRecord.HardExpireAt.Equal(*fileRecord.ExpiredAt) {
		t.Fatalf("count share expiry/hard cap = %v/%v, want equal", fileRecord.ExpiredAt, fileRecord.HardExpireAt)
	}
	wantFirstCap := time.Now().AddDate(0, 0, int(env.app.Cfg.StorageHardDays()))
	if diff := fileRecord.HardExpireAt.Sub(wantFirstCap); diff < -2*time.Minute || diff > 2*time.Minute {
		t.Fatalf("count share hard cap = %v, want about %v", fileRecord.HardExpireAt, wantFirstCap)
	}

	// Bob cannot renew Alice's file.
	createBob, _ := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "bob", "email": "bob@example.com",
		"password": "{{SECRET_bobpw123}}", "expire_days": 30,
	}, adminAuth)
	if createBob.StatusCode != 200 {
		t.Fatalf("create bob: %d", createBob.StatusCode)
	}
	_, bobLogin := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "bob", "password": "{{SECRET_bobpw123}}",
	}, nil)
	bobAuth := map[string]string{"Authorization": "Bearer " + bobLogin["detail"].(map[string]any)["token"].(string)}
	bobRenew, _ := env.jsonReq(http.MethodPost, fmt.Sprintf("/user/files/%d/renew", fileID), map[string]any{"days": 1}, bobAuth)
	if bobRenew.StatusCode != 404 {
		t.Fatalf("bob renew alice file status = %d, want 404", bobRenew.StatusCode)
	}

	// File renewal requires the current account password; a wrong proof is rejected.
	wrongFileRenew, _ := env.jsonReq(http.MethodPost, fmt.Sprintf("/user/files/%d/renew", fileID), map[string]any{"days": 1, "password": "wrong-password"}, aliceAuth)
	if wrongFileRenew.StatusCode != 400 {
		t.Fatalf("file renew with wrong proof status = %d, want 400", wrongFileRenew.StatusCode)
	}
	// Renewal days cannot exceed the hard storage cap.
	tooLongRenew, _ := env.jsonReq(http.MethodPost, fmt.Sprintf("/user/files/%d/renew", fileID), map[string]any{"days": 365, "password": "{{SECRET_alicepw1}}"}, aliceAuth)
	if tooLongRenew.StatusCode != 400 {
		t.Fatalf("file renew beyond hard cap status = %d, want 400", tooLongRenew.StatusCode)
	}
	// Alice renews her own file after moving near expiry; the hard ceiling is
	// refreshed from the renewal moment and the expiry is capped to it.
	renewNow := repo.Now()
	nearExpiry := renewNow.Add(12 * time.Hour)
	if _, err := env.app.Store.DB.Exec(`UPDATE filecodes SET expired_at = ?, hard_expire_at = ? WHERE id = ?`,
		repo.FormatDB(nearExpiry), repo.FormatDB(nearExpiry), fileID); err != nil {
		t.Fatal(err)
	}
	beforeRenew := nearExpiry
	fileRenew, fileRenewOut := env.jsonReq(http.MethodPost, fmt.Sprintf("/user/files/%d/renew", fileID), map[string]any{"days": 60, "password": "{{SECRET_alicepw1}}"}, aliceAuth)
	if fileRenew.StatusCode != 200 {
		t.Fatalf("alice file renew: %d %v", fileRenew.StatusCode, fileRenewOut)
	}
	renewedRecord, _ := env.app.Store.GetFileByID(fileID)
	if renewedRecord == nil || renewedRecord.ExpiredAt == nil || renewedRecord.HardExpireAt == nil {
		t.Fatalf("renewed record missing expiry: %+v", renewedRecord)
	}
	wantHard := renewNow.AddDate(0, 0, 60)
	if diff := renewedRecord.HardExpireAt.Sub(wantHard); diff < -2*time.Minute || diff > 2*time.Minute {
		t.Fatalf("refreshed hard cap = %v, want about %v", renewedRecord.HardExpireAt, wantHard)
	}
	if diff := renewedRecord.ExpiredAt.Sub(wantHard); diff < -2*time.Minute || diff > 2*time.Minute {
		t.Fatalf("renewed expiry = %v, want capped near %v (old %v)", renewedRecord.ExpiredAt, wantHard, beforeRenew)
	}
	if renewedRecord.ExpiredCount <= 0 {
		t.Fatalf("file renewal reset or lost download counter: %d", renewedRecord.ExpiredCount)
	}
	// A second immediate renewal cannot pre-accumulate beyond the refreshed hard cap.
	repeatRenew, repeatOut := env.jsonReq(http.MethodPost, fmt.Sprintf("/user/files/%d/renew", fileID), map[string]any{"days": 1, "password": "{{SECRET_alicepw1}}"}, aliceAuth)
	if repeatRenew.StatusCode == 200 {
		t.Fatalf("repeat file renew unexpectedly succeeded: %v", repeatOut)
	}
	repeatRecord, _ := env.app.Store.GetFileByID(fileID)
	if repeatRecord == nil || repeatRecord.ExpiredAt == nil || repeatRecord.HardExpireAt == nil ||
		repeatRecord.ExpiredAt.After(wantHard.Add(2*time.Minute)) || repeatRecord.HardExpireAt.After(wantHard.Add(2*time.Minute)) {
		t.Fatalf("repeat renewal pre-accumulated beyond hard cap: %+v", repeatRecord)
	}
}

func TestIPFailureBlacklistAutoAndAdminMaintenance(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	adminIP := "203.0.113.20"
	attackerIP := "203.0.113.10"

	// Admin manual validation: rejects invalid, loopback, and current IP.
	for _, payload := range []map[string]any{
		{"ip": "not-an-ip"},
		{"ip": "127.0.0.1"},
		{"ip": adminIP},
		{"ip": "203.0.113.30", "duration_minutes": 0},
	} {
		resp, out := env.jsonFrom(adminIP, http.MethodPost, "/admin/ip-blacklist", payload, adminAuth)
		if resp.StatusCode != 400 {
			t.Fatalf("invalid blacklist add %v status = %d out=%v", payload, resp.StatusCode, out)
		}
	}

	// Repeated pickup failures automatically blacklist the IP at threshold 10.
	for i := 0; i < 10; i++ {
		resp := env.reqFrom(attackerIP, http.MethodGet, "/share/metadata/?code=missing"+fmt.Sprint(i), nil, nil)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("failure request %d status = %d", i, resp.StatusCode)
		}
	}
	blocked := env.reqFrom(attackerIP, http.MethodGet, "/share/metadata/?code=anything", nil, nil)
	blockedBody, _ := io.ReadAll(blocked.Body)
	blocked.Body.Close()
	if blocked.StatusCode != 403 || !strings.Contains(string(blockedBody), "IP") {
		t.Fatalf("auto-blacklisted request status=%d body=%s", blocked.StatusCode, blockedBody)
	}

	// Admin list shows the automatic rule and can remove it.
	listResp, listOut := env.jsonFrom(adminIP, http.MethodGet, "/admin/ip-blacklist?source=auto", nil, adminAuth)
	if listResp.StatusCode != 200 {
		t.Fatalf("blacklist list: %d %v", listResp.StatusCode, listOut)
	}
	listDetail := listOut["detail"].(map[string]any)
	if int(listDetail["total"].(float64)) != 1 {
		t.Fatalf("auto blacklist total = %v out=%v", listDetail["total"], listDetail)
	}
	entry := listDetail["data"].([]any)[0].(map[string]any)
	ruleID := int64(entry["id"].(float64))
	delResp, _ := env.jsonFrom(adminIP, http.MethodDelete, fmt.Sprintf("/admin/ip-blacklist/%d", ruleID), nil, adminAuth)
	if delResp.StatusCode != 200 {
		t.Fatalf("delete blacklist: %d", delResp.StatusCode)
	}
	unblocked := env.reqFrom(attackerIP, http.MethodGet, "/api/v1/config", nil, nil)
	unblocked.Body.Close()
	if unblocked.StatusCode != 200 {
		t.Fatalf("after unblock status = %d, want 200", unblocked.StatusCode)
	}

	// Manual time-limited and CIDR rules take effect immediately.
	addResp, addOut := env.jsonFrom(adminIP, http.MethodPost, "/admin/ip-blacklist", map[string]any{
		"ip": "203.0.113.30", "reason": "test block", "duration_minutes": 60,
	}, adminAuth)
	if addResp.StatusCode != 200 {
		t.Fatalf("manual add: %d %v", addResp.StatusCode, addOut)
	}
	manualBlocked := env.reqFrom("203.0.113.30", http.MethodGet, "/share/metadata/?code=x", nil, nil)
	manualBlocked.Body.Close()
	if manualBlocked.StatusCode != 403 {
		t.Fatalf("manual blacklisted status = %d, want 403", manualBlocked.StatusCode)
	}
	cidrResp, _ := env.jsonFrom(adminIP, http.MethodPost, "/admin/ip-blacklist", map[string]any{
		"ip": "198.51.100.0/24", "reason": "cidr test", "duration_minutes": 1,
	}, adminAuth)
	if cidrResp.StatusCode != 200 {
		t.Fatalf("cidr add: %d", cidrResp.StatusCode)
	}
	cidrBlocked := env.reqFrom("198.51.100.77", http.MethodGet, "/share/metadata/?code=x", nil, nil)
	cidrBlocked.Body.Close()
	if cidrBlocked.StatusCode != 403 {
		t.Fatalf("cidr blacklisted status = %d, want 403", cidrBlocked.StatusCode)
	}
}

func TestLoginFailuresTriggerAutomaticBlacklist(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	adminIP := "203.0.113.20"
	// Lower threshold to 3 through the auth settings surface.
	cfgResp, cfgOut := env.jsonFrom(adminIP, http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"ip_blacklist_threshold": 3},
	}, adminAuth)
	if cfgResp.StatusCode != 200 {
		t.Fatalf("set threshold: %d %v", cfgResp.StatusCode, cfgOut)
	}
	attackerIP := "203.0.113.60"
	for i := 0; i < 3; i++ {
		resp, out := env.jsonFrom(attackerIP, http.MethodPost, "/auth/login", map[string]any{
			"account": "nobody", "password": "wrong-password",
		}, nil)
		if resp.StatusCode != 401 {
			t.Fatalf("login failure %d status=%d out=%v", i, resp.StatusCode, out)
		}
	}
	blocked := env.reqFrom(attackerIP, http.MethodPost, "/auth/login", bytes.NewReader([]byte(`{"account":"nobody","password":"wrong-password"}`)), map[string]string{
		"Content-Type": "application/json",
	})
	blocked.Body.Close()
	if blocked.StatusCode != 403 {
		t.Fatalf("login after auto-blacklist status = %d, want 403", blocked.StatusCode)
	}
	// Local health endpoint remains reachable and list contains the auto rule.
	listResp, listOut := env.jsonFrom(adminIP, http.MethodGet, "/admin/ip-blacklist?source=auto", nil, adminAuth)
	if listResp.StatusCode != 200 || int(listOut["detail"].(map[string]any)["total"].(float64)) != 1 {
		t.Fatalf("auto login blacklist list: %d %v", listResp.StatusCode, listOut)
	}
}
