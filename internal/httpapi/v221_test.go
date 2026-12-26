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

func strPtr(v string) *string { return &v }

func TestHardStorageCapAndAccessLogsHTTP(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	_, cfgOut := env.jsonReq(http.MethodGet, "/api/v1/config", nil, nil)
	pub := cfgOut["detail"].(map[string]any)["config"].(map[string]any)
	if pub["storage_hard_days"].(float64) != 60 {
		t.Fatalf("default storage_hard_days = %v, want 60", pub["storage_hard_days"])
	}

	for _, invalid := range []map[string]any{
		{"storage_hard_days": 0},
		{"storage_hard_days": 366},
		{"storage_hard_days": 2, "max_save_seconds": 3 * 86400},
		{"storage_hard_days": 2, "file_renew_days": 3, "max_save_seconds": 86400},
	} {
		r, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{"values": invalid}, adminAuth)
		if r.StatusCode != 400 {
			t.Fatalf("invalid storage policy %v status = %d, want 400", invalid, r.StatusCode)
		}
	}

	uploadResp, uploadOut := env.multipartShareFile(adminToken, "hardcap.txt", []byte("hard cap body"), map[string]string{
		"expire_style": "count", "expire_value": "2",
	})
	if uploadResp.StatusCode != 200 {
		t.Fatalf("upload count share: %d %v", uploadResp.StatusCode, uploadOut)
	}
	code := uploadOut["detail"].(map[string]any)["code"].(string)
	fc, err := env.app.Store.GetFileByCode(code)
	if err != nil || fc == nil || fc.ExpiredAt == nil || fc.HardExpireAt == nil {
		t.Fatalf("load uploaded file: %+v %v", fc, err)
	}
	wantHard := time.Now().AddDate(0, 0, 60)
	if diff := fc.HardExpireAt.Sub(wantHard); diff < -2*time.Minute || diff > 2*time.Minute {
		t.Fatalf("count share hard expiry = %v, want about %v", fc.HardExpireAt, wantHard)
	}
	if !fc.ExpiredAt.Equal(*fc.HardExpireAt) {
		t.Fatalf("count share expiry = %v, want hard cap %v", fc.ExpiredAt, fc.HardExpireAt)
	}

	// The upload itself is visible in access logs with quick-download metadata.
	_, accessOut := env.jsonReq(http.MethodGet, "/admin/access-logs?keyword="+url.QueryEscape(code), nil, adminAuth)
	rows := accessOut["detail"].(map[string]any)["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("access rows for upload = %d, want 1: %v", len(rows), rows)
	}
	uploadRow := rows[0].(map[string]any)
	if uploadRow["kind"] != "upload" || uploadRow["file_exists"] != true || uploadRow["file_active"] != true || uploadRow["file_tracked"] != true {
		t.Fatalf("upload access row = %v", uploadRow)
	}
	if uploadRow["file_id"].(float64) != float64(fc.ID) {
		t.Fatalf("access row file_id = %v, want %d", uploadRow["file_id"], fc.ID)
	}
	if uploadRow["ip"] == nil || strings.TrimSpace(fmt.Sprint(uploadRow["ip"])) == "" {
		t.Fatalf("access row missing IP: %v", uploadRow)
	}
	// Quick download works for the active file and revalidates at click time.
	dlResp := env.req(http.MethodGet, fmt.Sprintf("/admin/access-logs/download?id=%d", fc.ID), nil, adminAuth)
	dlResp.Body.Close()
	if dlResp.StatusCode != 200 {
		t.Fatalf("admin access quick download status = %d, want 200", dlResp.StatusCode)
	}

	// A retrieval creates a download record; only access kinds are returned.
	selectResp := env.reqFrom("203.0.113.55", http.MethodGet, "/share/select/?code="+url.QueryEscape(code), nil, nil)
	selectResp.Body.Close()
	if selectResp.StatusCode != 200 {
		t.Fatalf("share select status = %d, want 200", selectResp.StatusCode)
	}
	_, downloadOut := env.jsonReq(http.MethodGet, "/admin/access-logs?kind=download&keyword="+url.QueryEscape(code), nil, adminAuth)
	downloadRows := downloadOut["detail"].(map[string]any)["data"].([]any)
	if len(downloadRows) != 1 {
		t.Fatalf("download access rows = %d, want 1: %v", len(downloadRows), downloadOut)
	}
	if downloadRows[0].(map[string]any)["file_active"] != true {
		t.Fatalf("download access row should be active: %v", downloadRows[0])
	}
	// Only upload/download are accepted on the access-log endpoint.
	badKind, _ := env.jsonReq(http.MethodGet, "/admin/access-logs?kind=login", nil, adminAuth)
	if badKind.StatusCode != 400 {
		t.Fatalf("access-log invalid kind status = %d, want 400", badKind.StatusCode)
	}

	// Passing the hard cap makes the file unavailable even with remaining count.
	now := repo.Now()
	if _, err := env.app.Store.DB.Exec(`UPDATE filecodes SET hard_expire_at = ? WHERE id = ?`,
		repo.FormatDB(now.Add(-time.Minute)), fc.ID); err != nil {
		t.Fatal(err)
	}
	expiredList, err := env.app.Store.ExpiredFiles(now)
	if err != nil {
		t.Fatal(err)
	}
	foundExpired := false
	for _, item := range expiredList {
		if item.ID == fc.ID {
			foundExpired = true
			break
		}
	}
	if !foundExpired {
		t.Fatalf("hard-expired file %d was not selected for cleanup", fc.ID)
	}
	_, expiredAccessOut := env.jsonReq(http.MethodGet, "/admin/access-logs?keyword="+url.QueryEscape(code), nil, adminAuth)
	for _, raw := range expiredAccessOut["detail"].(map[string]any)["data"].([]any) {
		row := raw.(map[string]any)
		if row["file_active"] != false {
			t.Fatalf("hard-expired access row still active: %v", row)
		}
	}
	// A stale quick-download link must be rejected when clicked after expiry.
	staleDl := env.req(http.MethodGet, fmt.Sprintf("/admin/access-logs/download?id=%d", fc.ID), nil, adminAuth)
	staleDl.Body.Close()
	if staleDl.StatusCode == 200 {
		t.Fatalf("stale access quick download succeeded after hard expiry")
	}

	// Deleting the file keeps the record but marks download unavailable.
	deleteResp, _ := env.jsonReq(http.MethodDelete, "/admin/file/delete", map[string]any{"id": fc.ID}, adminAuth)
	if deleteResp.StatusCode != 200 {
		t.Fatalf("delete file status = %d, want 200", deleteResp.StatusCode)
	}
	_, deletedAccessOut := env.jsonReq(http.MethodGet, "/admin/access-logs?keyword="+url.QueryEscape(code), nil, adminAuth)
	for _, raw := range deletedAccessOut["detail"].(map[string]any)["data"].([]any) {
		row := raw.(map[string]any)
		if row["file_exists"] != false || row["file_active"] != false || row["file_id"] != nil || row["file_tracked"] != true {
			t.Fatalf("deleted-file access row = %v", row)
		}
	}

	// Reusing the old share code for a different file must not make old logs
	// point at the new file. Historical logs without a tracked file ID stay
	// disabled even when a file with that code currently exists.
	future := repo.Now().Add(24 * time.Hour)
	replacement := &repo.FileCode{
		Code: code, Prefix: "new", Suffix: ".txt", Size: 3,
		ExpiredAt: &future, HardExpireAt: &future, ExpiredCount: 2, UsedCount: 0,
	}
	if err := env.app.Store.CreateFileCode(replacement); err != nil {
		t.Fatal(err)
	}
	if err := env.app.Store.InsertLog(&repo.AccessLog{
		Kind: "upload", FileCode: &code, Detail: strPtr("legacy no file id"), Status: "ok", CreatedAt: repo.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	_, reusedAccessOut := env.jsonReq(http.MethodGet, "/admin/access-logs?keyword="+url.QueryEscape(code), nil, adminAuth)
	var sawLegacy, sawOldTracked bool
	for _, raw := range reusedAccessOut["detail"].(map[string]any)["data"].([]any) {
		row := raw.(map[string]any)
		if row["file_id"] == float64(replacement.ID) {
			t.Fatalf("old access log pointed at replacement file %d: %v", replacement.ID, row)
		}
		if row["file_tracked"] == false {
			sawLegacy = true
			if row["file_exists"] != false || row["file_active"] != false || row["file_id"] != nil {
				t.Fatalf("untracked legacy access row resolved a file: %v", row)
			}
		} else {
			sawOldTracked = true
			if row["file_exists"] != false || row["file_active"] != false {
				t.Fatalf("tracked deleted-file row resolved replacement: %v", row)
			}
		}
	}
	if !sawLegacy || !sawOldTracked {
		t.Fatalf("expected both legacy untracked and old tracked rows: legacy=%v tracked=%v", sawLegacy, sawOldTracked)
	}
}

func TestUserRecordsOnlyShowOwnOperationLogs(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	createAlice, aliceCreateOut := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "logalice", "email": "logalice@example.com", "password": "{{SECRET_logalicepw}}",
	}, adminAuth)
	if createAlice.StatusCode != 200 {
		t.Fatalf("create alice: %d %v", createAlice.StatusCode, aliceCreateOut)
	}
	aliceID := int64(aliceCreateOut["detail"].(map[string]any)["user"].(map[string]any)["id"].(float64))
	createBob, _ := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "logbob", "email": "logbob@example.com", "password": "{{SECRET_logbobpw}}",
	}, adminAuth)
	if createBob.StatusCode != 200 {
		t.Fatalf("create bob: %d", createBob.StatusCode)
	}
	_, aliceLogin := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "logalice", "password": "{{SECRET_logalicepw}}",
	}, nil)
	aliceToken := aliceLogin["detail"].(map[string]any)["token"].(string)
	aliceAuth := map[string]string{"Authorization": "Bearer " + aliceToken}
	_, bobLogin := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "logbob", "password": "{{SECRET_logbobpw}}",
	}, nil)
	bobToken := bobLogin["detail"].(map[string]any)["token"].(string)

	aliceUp, aliceUpOut := env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"alice operation"}, "expire_style": {"day"}, "expire_value": {"1"},
	}, aliceAuth)
	if aliceUp.StatusCode != 200 {
		t.Fatalf("alice upload: %d %v", aliceUp.StatusCode, aliceUpOut)
	}
	aliceCode := aliceUpOut["detail"].(map[string]any)["code"].(string)
	bobUp, bobUpOut := env.formReq(http.MethodPost, "/share/text/", url.Values{
		"text": {"bob operation"}, "expire_style": {"day"}, "expire_value": {"1"},
	}, map[string]string{"Authorization": "Bearer " + bobToken})
	if bobUp.StatusCode != 200 {
		t.Fatalf("bob upload: %d %v", bobUp.StatusCode, bobUpOut)
	}
	bobCode := bobUpOut["detail"].(map[string]any)["code"].(string)

	// Even if a system/admin event accidentally carries Alice's user id, the
	// user log page must still exclude it.
	if err := env.app.Store.InsertLog(&repo.AccessLog{
		Kind: "admin_user_update", UserID: &aliceID, Status: "ok", Detail: strPtr("system event"),
		CreatedAt: repo.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.app.Store.InsertLog(&repo.AccessLog{
		Kind: "ip_blacklist", UserID: &aliceID, Status: "ok", Detail: strPtr("system guard"),
		CreatedAt: repo.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.app.Store.InsertLog(&repo.AccessLog{
		Kind: "oauth_bind", UserID: &aliceID, Status: "ok", Detail: strPtr("bind provider"),
		CreatedAt: repo.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	resp, out := env.jsonReq(http.MethodGet, "/user/records?size=100", nil, aliceAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("alice records status = %d", resp.StatusCode)
	}
	rows := out["detail"].(map[string]any)["data"].([]any)
	if len(rows) == 0 {
		t.Fatal("alice records unexpectedly empty")
	}
	seenKinds := map[string]bool{}
	sawAliceUpload := false
	for _, raw := range rows {
		row := raw.(map[string]any)
		kind := fmt.Sprint(row["kind"])
		seenKinds[kind] = true
		if kind == "admin_user_update" || kind == "ip_blacklist" || strings.HasPrefix(kind, "admin_") {
			t.Fatalf("alice records leaked system log: %v", row)
		}
		if row["file_code"] == bobCode {
			t.Fatalf("alice records leaked bob's file: %v", row)
		}
		if row["file_code"] == aliceCode && kind == "upload" {
			sawAliceUpload = true
		}
	}
	if !sawAliceUpload || !seenKinds["login"] || !seenKinds["oauth_bind"] {
		t.Fatalf("alice records missing own operations: kinds=%v rows=%v", seenKinds, rows)
	}

	// The built-in admin's personal operation log must also exclude admin/system events.
	zero := int64(0)
	if err := env.app.Store.InsertLog(&repo.AccessLog{
		Kind: "admin_user_create", UserID: &zero, Status: "ok", Detail: strPtr("admin event"), CreatedAt: repo.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	_, adminRecordsOut := env.jsonReq(http.MethodGet, "/user/records?size=100", nil, adminAuth)
	for _, raw := range adminRecordsOut["detail"].(map[string]any)["data"].([]any) {
		row := raw.(map[string]any)
		kind := fmt.Sprint(row["kind"])
		if strings.HasPrefix(kind, "admin_") || kind == "ip_blacklist" {
			t.Fatalf("admin personal records leaked system log: %v", row)
		}
	}
}
