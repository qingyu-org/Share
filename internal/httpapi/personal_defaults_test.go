package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAdminConfigurableDefaultsApplyEverywhere(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	patch := map[string]any{
		"default_expire_style": "hour",
		"default_expire_value": 6,
		"file_renew_days":      3,
		"chunk_expire_hours":   12,
		"error_count":          20,
		"error_minute":         2,
		"login_count":          7,
		"login_minute":         20,
		"upload_count":         15,
		"upload_minute":        3,
	}
	resp, out := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{"values": patch}, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("update defaults: %d %v", resp.StatusCode, out)
	}
	for _, invalid := range []map[string]any{
		{"default_expire_style": "invalid"},
		{"default_expire_value": 0},
		{"default_expire_value": 101},
		{"file_renew_days": 0},
		{"file_renew_days": 366},
		{"chunk_expire_hours": 0},
		{"chunk_expire_hours": 169},
		{"error_count": 0},
		{"login_minute": 1441},
		{"upload_count": 1001},
	} {
		r, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{"values": invalid}, adminAuth)
		if r.StatusCode != 400 {
			t.Fatalf("invalid defaults %v status = %d, want 400", invalid, r.StatusCode)
		}
	}

	_, cfgOut := env.jsonReq(http.MethodGet, "/api/v1/config", nil, nil)
	pub := cfgOut["detail"].(map[string]any)["config"].(map[string]any)
	if pub["default_expire_style"] != "hour" || pub["default_expire_value"].(float64) != 6 || pub["file_renew_days"].(float64) != 3 {
		t.Fatalf("public defaults = %v", pub)
	}

	// Omitting expiry fields on share creation uses the admin-configured defaults.
	shareResp, shareOut := env.formReq(http.MethodPost, "/share/text/", url.Values{"text": {"defaults"}}, nil)
	if shareResp.StatusCode != 200 {
		t.Fatalf("default text share: %d %v", shareResp.StatusCode, shareOut)
	}
	code := shareOut["detail"].(map[string]any)["code"].(string)
	fc, err := env.app.Store.GetFileByCode(code)
	if err != nil || fc == nil || fc.ExpiredAt == nil {
		t.Fatalf("load default share: %v %v", fc, err)
	}
	wantExpire := time.Now().Add(6 * time.Hour)
	if diff := fc.ExpiredAt.Sub(wantExpire); diff < -2*time.Minute || diff > 2*time.Minute {
		t.Fatalf("default share expiry = %v, want about %v", fc.ExpiredAt, wantExpire)
	}
	if fc.ExpiredCount != 20 {
		t.Fatalf("default share count = %d, want 20", fc.ExpiredCount)
	}

	// A normal user's file renewal defaults to file_renew_days and is owner-scoped.
	createAlice, _ := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "alice", "email": "alice@example.com",
		"password": "{{SECRET_alicepw1}}", "expire_days": 30,
	}, adminAuth)
	if createAlice.StatusCode != 200 {
		t.Fatalf("create alice: %d", createAlice.StatusCode)
	}
	_, aliceLogin := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "alice", "password": "{{SECRET_alicepw1}}",
	}, nil)
	aliceToken := aliceLogin["detail"].(map[string]any)["token"].(string)
	aliceAuth := map[string]string{"Authorization": "Bearer " + aliceToken}
	upResp, upOut := env.multipartShareFile(aliceToken, "alice.txt", []byte("owned by alice"), map[string]string{
		"expire_style": "day", "expire_value": "1",
	})
	if upResp.StatusCode != 200 {
		t.Fatalf("alice upload: %d %v", upResp.StatusCode, upOut)
	}
	aliceCode := upOut["detail"].(map[string]any)["code"].(string)
	_, aliceFilesOut := env.jsonReq(http.MethodGet, "/user/files", nil, aliceAuth)
	aliceRows := aliceFilesOut["detail"].(map[string]any)["data"].([]any)
	if len(aliceRows) != 1 {
		t.Fatalf("alice files = %d", len(aliceRows))
	}
	aliceRow := aliceRows[0].(map[string]any)
	if aliceRow["code"] != aliceCode || aliceRow["renew_default_days"].(float64) != 3 {
		t.Fatalf("alice row = %v", aliceRow)
	}
	fileID := int64(aliceRow["id"].(float64))
	renewResp, renewOut := env.jsonReq(http.MethodPost, fmt.Sprintf("/user/files/%d/renew", fileID), map[string]any{"password": "{{SECRET_alicepw1}}"}, aliceAuth)
	if renewResp.StatusCode != 200 {
		t.Fatalf("default file renew: %d %v", renewResp.StatusCode, renewOut)
	}
	if got := renewOut["detail"].(map[string]any)["days_added"].(float64); got != 3 {
		t.Fatalf("days_added = %v, want 3", got)
	}
}

func TestAdminPersonalWorkspaceAndPerUserOwnership(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	// Admin personal upload is owned by uid 0 and counted in personal usage.
	adminResp, adminOut := env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"admin note"}, "expire_style": {"day"}, "expire_value": {"1"},
	}, adminAuth)
	if adminResp.StatusCode != 200 {
		t.Fatalf("admin personal share: %d %v", adminResp.StatusCode, adminOut)
	}
	adminCode := adminOut["detail"].(map[string]any)["code"].(string)
	adminFile, _ := env.app.Store.GetFileByCode(adminCode)
	if adminFile == nil || adminFile.OwnerID == nil || *adminFile.OwnerID != 0 {
		t.Fatalf("admin share owner = %+v, want uid 0", adminFile)
	}

	_, overviewOut := env.jsonReq(http.MethodGet, "/user/overview", nil, adminAuth)
	overview := overviewOut["detail"].(map[string]any)
	if overview["personal_admin"] != true || overview["is_admin"] != true {
		t.Fatalf("admin overview flags = %v", overview)
	}
	held := overview["held_files"].(map[string]any)
	if int(held["count"].(float64)) != 1 {
		t.Fatalf("admin held files = %v, want 1", held)
	}
	usage := overview["usage"].(map[string]any)["usage"].(map[string]any)
	if int(usage["upload_count"].(float64)) < 1 {
		t.Fatalf("admin personal usage upload_count = %v", usage)
	}
	adminRecent := overview["recent_uploads"].([]any)
	if len(adminRecent) == 0 {
		t.Fatal("admin personal overview has no recent uploads")
	}
	_, adminFilesOut := env.jsonReq(http.MethodGet, "/user/files", nil, adminAuth)
	adminFiles := adminFilesOut["detail"].(map[string]any)["data"].([]any)
	if len(adminFiles) != 1 || adminFiles[0].(map[string]any)["code"] != adminCode {
		t.Fatalf("admin personal files = %v", adminFiles)
	}
	adminFileID := int64(adminFiles[0].(map[string]any)["id"].(float64))

	// A normal user sees only their own file and cannot touch the admin's file.
	createAlice, aliceCreateOut := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "alice", "email": "alice@example.com",
		"password": "{{SECRET_alicepw1}}", "expire_days": 30,
	}, adminAuth)
	if createAlice.StatusCode != 200 {
		t.Fatalf("create alice: %d %v", createAlice.StatusCode, aliceCreateOut)
	}
	_, aliceLogin := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "alice", "password": "{{SECRET_alicepw1}}",
	}, nil)
	aliceToken := aliceLogin["detail"].(map[string]any)["token"].(string)
	aliceAuth := map[string]string{"Authorization": "Bearer " + aliceToken}
	upResp, upOut := env.multipartShareFile(aliceToken, "alice.txt", []byte("owned by alice"), map[string]string{
		"expire_style": "day", "expire_value": "1",
	})
	if upResp.StatusCode != 200 {
		t.Fatalf("alice upload: %d %v", upResp.StatusCode, upOut)
	}
	aliceCode := upOut["detail"].(map[string]any)["code"].(string)

	_, aliceFilesOut := env.jsonReq(http.MethodGet, "/user/files", nil, aliceAuth)
	aliceFiles := aliceFilesOut["detail"].(map[string]any)["data"].([]any)
	if len(aliceFiles) != 1 || aliceFiles[0].(map[string]any)["code"] != aliceCode {
		t.Fatalf("alice sees unexpected files: %v", aliceFiles)
	}
	aliceDeleteAdmin, _ := env.jsonReq(http.MethodDelete, fmt.Sprintf("/user/files/%d", adminFileID), nil, aliceAuth)
	if aliceDeleteAdmin.StatusCode != 404 {
		t.Fatalf("alice delete admin file status = %d, want 404", aliceDeleteAdmin.StatusCode)
	}
	aliceRenewAdmin, _ := env.jsonReq(http.MethodPost, fmt.Sprintf("/user/files/%d/renew", adminFileID), nil, aliceAuth)
	if aliceRenewAdmin.StatusCode != 404 {
		t.Fatalf("alice renew admin file status = %d, want 404", aliceRenewAdmin.StatusCode)
	}

	// Admin file management exposes responsibility labels and supports searching by them.
	listResp, listOut := env.jsonReq(http.MethodGet, "/admin/file/list/?keyword="+url.QueryEscape("alice"), nil, adminAuth)
	if listResp.StatusCode != 200 {
		t.Fatalf("admin file owner search: %d %v", listResp.StatusCode, listOut)
	}
	rows := listOut["detail"].(map[string]any)["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("owner search rows = %d, want 1: %v", len(rows), rows)
	}
	row := rows[0].(map[string]any)
	if row["code"] != aliceCode || row["owner_name"] != "alice" {
		t.Fatalf("owner search row = %v", row)
	}
	adminSearch, adminSearchOut := env.jsonReq(http.MethodGet, "/admin/file/list/?keyword="+url.QueryEscape("管理员"), nil, adminAuth)
	if adminSearch.StatusCode != 200 {
		t.Fatalf("admin search by role: %d", adminSearch.StatusCode)
	}
	foundAdmin := false
	for _, item := range adminSearchOut["detail"].(map[string]any)["data"].([]any) {
		entry := item.(map[string]any)
		if entry["code"] == adminCode {
			foundAdmin = true
			if entry["owner_name"] != "管理员" {
				t.Fatalf("admin file owner label = %v", entry["owner_name"])
			}
		}
	}
	if !foundAdmin {
		t.Fatalf("admin personal file not found by owner label: %v", adminSearchOut)
	}

	// Default expiry style removed from allowed styles falls back cleanly.
	patchResp, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"expire_style": []string{"hour", "count"}},
	}, adminAuth)
	if patchResp.StatusCode != 200 {
		t.Fatalf("narrow expire styles: %d", patchResp.StatusCode)
	}
	_, cfgOut := env.jsonReq(http.MethodGet, "/api/v1/config", nil, nil)
	pub := cfgOut["detail"].(map[string]any)["config"].(map[string]any)
	style, _ := pub["default_expire_style"].(string)
	if style != "hour" && style != "count" {
		t.Fatalf("fallback default expire style = %q, want an enabled style", style)
	}
	if strings.TrimSpace(style) == "" {
		t.Fatal("empty default style")
	}
}
