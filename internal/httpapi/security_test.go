package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func createAndLoginUser(t *testing.T, env *testEnv, adminAuth map[string]string, username, email, password string) string {
	t.Helper()
	createResp, out := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": username, "email": email, "password": password, "expire_days": 30,
	}, adminAuth)
	if createResp.StatusCode != 200 {
		t.Fatalf("create user %s: %d %v", username, createResp.StatusCode, out)
	}
	loginResp, loginOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": username, "password": password,
	}, nil)
	if loginResp.StatusCode != 200 {
		t.Fatalf("login user %s: %d %v", username, loginResp.StatusCode, loginOut)
	}
	return loginOut["detail"].(map[string]any)["token"].(string)
}

func TestRegularUserCannotAccessAdminEndpointsOrOtherUsersFiles(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}
	aliceToken := createAndLoginUser(t, env, adminAuth, "alice", "alice@example.com", "{{SECRET_alicepw1}}")
	bobToken := createAndLoginUser(t, env, adminAuth, "bob", "bob@example.com", "{{SECRET_bobpw123}}")
	aliceAuth := map[string]string{"Authorization": "Bearer " + aliceToken}
	bobAuth := map[string]string{"Authorization": "Bearer " + bobToken}

	// /auth/me confirms non-admin roles and /admin/verify rejects user tokens.
	_, aliceMe := env.jsonReq(http.MethodGet, "/auth/me", nil, aliceAuth)
	if aliceMe["detail"].(map[string]any)["is_admin"] != false {
		t.Fatalf("alice is_admin: %v", aliceMe)
	}
	verify := env.req(http.MethodGet, "/admin/verify", nil, bobAuth)
	verify.Body.Close()
	if verify.StatusCode != 401 {
		t.Fatalf("regular user /admin/verify status = %d, want 401", verify.StatusCode)
	}

	// Alice creates a file; Bob cannot see or delete it through user APIs.
	uploadResp, uploadOut := env.multipartShareFile(aliceToken, "alice-secret.txt", []byte("alice only"), map[string]string{
		"expire_value": "1", "expire_style": "day",
	})
	if uploadResp.StatusCode != 200 {
		t.Fatalf("alice upload: %d %v", uploadResp.StatusCode, uploadOut)
	}
	aliceCode := uploadOut["detail"].(map[string]any)["code"].(string)
	_, aliceList := env.jsonReq(http.MethodGet, "/user/files", nil, aliceAuth)
	aliceRows := aliceList["detail"].(map[string]any)["data"].([]any)
	if len(aliceRows) != 1 {
		t.Fatalf("alice files = %d, want 1", len(aliceRows))
	}
	aliceFileID := int64(aliceRows[0].(map[string]any)["id"].(float64))
	_, bobList := env.jsonReq(http.MethodGet, "/user/files", nil, bobAuth)
	if len(bobList["detail"].(map[string]any)["data"].([]any)) != 0 {
		t.Fatalf("bob saw another user's file list: %v", bobList)
	}
	deleteResp, _ := env.jsonReq(http.MethodDelete, fmt.Sprintf("/user/files/%d", aliceFileID), nil, bobAuth)
	if deleteResp.StatusCode != 404 {
		t.Fatalf("bob deleting alice file status = %d, want 404", deleteResp.StatusCode)
	}
	if fc, err := env.app.Store.GetFileByCode(aliceCode); err != nil || fc == nil {
		t.Fatalf("alice file was deleted by bob: %v %v", fc, err)
	}

	// Every admin surface must reject a normal user token.
	adminChecks := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/admin/dashboard", nil},
		{http.MethodGet, "/admin/console/overview", nil},
		{http.MethodGet, "/admin/file/list", nil},
		{http.MethodGet, fmt.Sprintf("/admin/file/detail?id=%d", aliceFileID), nil},
		{http.MethodPost, "/admin/file/detail", map[string]any{"id": aliceFileID}},
		{http.MethodDelete, "/admin/file/delete", map[string]any{"id": aliceFileID}},
		{http.MethodDelete, "/admin/file/batch-delete", map[string]any{"ids": []int64{aliceFileID}}},
		{http.MethodPost, "/admin/file/policy-action", map[string]any{"id": aliceFileID, "action": "make_permanent"}},
		{http.MethodPost, "/admin/file/metadata", map[string]any{"id": aliceFileID, "note": "pwned"}},
		{http.MethodGet, "/admin/config/get", nil},
		{http.MethodPatch, "/admin/config/update", map[string]any{"open_upload": 0, "upload_size": 123}},
		{http.MethodGet, "/admin/users", nil},
		{http.MethodPost, "/admin/users", map[string]any{"username": "evil", "email": "evil@example.com", "password": "{{SECRET_evilpw12}}"}},
		{http.MethodGet, "/admin/users/1", nil},
		{http.MethodPatch, "/admin/users/1", map[string]any{"role": "admin"}},
		{http.MethodDelete, "/admin/users/1", nil},
		{http.MethodPost, "/admin/users/1/reset-password", map[string]any{"new_password": "{{SECRET_resetpw1}}"}},
		{http.MethodPost, "/admin/users/1/unlock", map[string]any{}},
		{http.MethodPost, "/admin/users/1/renew", map[string]any{"days": 30}},
		{http.MethodPost, "/admin/users/1/logout", map[string]any{}},
		{http.MethodGet, "/admin/logs", nil},
		{http.MethodGet, "/admin/auth-settings", nil},
		{http.MethodPatch, "/admin/auth-settings", map[string]any{"open_upload": 1}},
		{http.MethodPost, "/admin/smtp/test", map[string]any{"email": "x@example.com"}},
		{http.MethodGet, "/admin/oauth-providers", nil},
		{http.MethodPost, "/admin/username", map[string]any{"current_password": "{{SECRET_alicepw1}}", "username": "pwner"}},
		{http.MethodGet, "/admin/local/lists", nil},
		{http.MethodDelete, "/admin/local/delete", map[string]any{"filename": "x"}},
		{http.MethodPost, "/admin/local/share", map[string]any{"filename": "x", "expire_value": 1, "expire_style": "day"}},
		{http.MethodGet, "/admin/activities", nil},
		{http.MethodGet, "/admin/ip-blacklist", nil},
		{http.MethodPost, "/admin/ip-blacklist", map[string]any{"ip": "203.0.113.9"}},
	}
	for _, check := range adminChecks {
		resp, out := env.jsonReq(check.method, check.path, check.body, bobAuth)
		if resp.StatusCode != 401 && resp.StatusCode != 403 {
			t.Fatalf("%s %s with user token: status=%d out=%v, want 401/403", check.method, check.path, resp.StatusCode, out)
		}
	}

	// The attempted changes must not have taken effect.
	if fc, err := env.app.Store.GetFileByCode(aliceCode); err != nil || fc == nil {
		t.Fatalf("alice file missing after admin probes: %v %v", fc, err)
	}
	if _, cfg := env.jsonReq(http.MethodGet, "/api/v1/config", nil, nil); cfg["detail"].(map[string]any)["config"].(map[string]any)["open_upload"].(float64) != 1 {
		t.Fatalf("open_upload changed unexpectedly: %v", cfg)
	}
	if _, list := env.jsonReq(http.MethodGet, "/admin/users", nil, adminAuth); list["detail"].(map[string]any)["total"].(float64) != 2 {
		t.Fatalf("admin user count changed after denied create: %v", list)
	}
}

func TestGuestChunkSessionsAreNotResumedAcrossClients(t *testing.T) {
	env := newEnv(t)
	env.setup()
	initBody := url.Values{
		"file_name": {"shared.bin"}, "file_size": {"1048576"},
		"file_hash": {strings.Repeat("a", 64)}, "chunk_size": {"524288"},
	}
	resp1, raw1 := env.formReq(http.MethodPost, "/chunk/upload/init/", initBody, nil)
	if resp1.StatusCode != 200 {
		t.Fatalf("guest chunk init 1: %d %v", resp1.StatusCode, raw1)
	}
	d1 := raw1["detail"].(map[string]any)
	resp2, raw2 := env.formReq(http.MethodPost, "/chunk/upload/init/", initBody, nil)
	if resp2.StatusCode != 200 {
		t.Fatalf("guest chunk init 2: %d %v", resp2.StatusCode, raw2)
	}
	d2 := raw2["detail"].(map[string]any)
	if d1["upload_id"] == d2["upload_id"] {
		t.Fatalf("two guests shared chunk upload session id %v", d1["upload_id"])
	}
}
