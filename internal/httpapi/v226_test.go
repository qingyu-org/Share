package httpapi_test

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestAdminFileReviewDownloadDoesNotConsumeQuota(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	upResp, upOut := env.multipartShareFile(adminToken, "review.txt", []byte("review me"), map[string]string{
		"expire_style": "count", "expire_value": "1",
	})
	if upResp.StatusCode != 200 {
		t.Fatalf("admin upload: %d %v", upResp.StatusCode, upOut)
	}
	adminFile := upOut["detail"].(map[string]any)
	code := adminFile["code"].(string)
	fc, err := env.app.Store.GetFileByCode(code)
	if err != nil || fc == nil {
		t.Fatalf("load uploaded file: %v", err)
	}
	fileID := fc.ID

	// Review download is admin-only: anonymous and regular-user requests are rejected.
	env.client.Jar = nil
	anon := env.req(http.MethodGet, fmt.Sprintf("/admin/access-logs/download?id=%d", fileID), nil, nil)
	anon.Body.Close()
	if anon.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous review download = %d, want 401", anon.StatusCode)
	}
	createUserResp, createUserOut := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
		"username": "reviewuser", "email": "reviewuser@example.com",
		"password": "Passw0rd!123", "role": "user",
	}, adminAuth)
	if createUserResp.StatusCode != 200 {
		t.Fatalf("create review user: %d %v", createUserResp.StatusCode, createUserOut)
	}
	userLoginResp, userLoginOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
		"account": "reviewuser", "password": "Passw0rd!123",
	}, nil)
	if userLoginResp.StatusCode != 200 {
		t.Fatalf("review user login: %d %v", userLoginResp.StatusCode, userLoginOut)
	}
	userToken := userLoginOut["detail"].(map[string]any)["token"].(string)
	userDL := env.req(http.MethodGet, fmt.Sprintf("/admin/access-logs/download?id=%d", fileID), nil, map[string]string{"Authorization": "Bearer " + userToken})
	userDL.Body.Close()
	if userDL.StatusCode != http.StatusUnauthorized {
		t.Fatalf("regular-user review download = %d, want 401", userDL.StatusCode)
	}

	// Review download returns the raw bytes and must not touch used_count/remaining count.
	dl := env.req(http.MethodGet, fmt.Sprintf("/admin/access-logs/download?id=%d", fileID), nil, adminAuth)
	body, err := io.ReadAll(dl.Body)
	dl.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if dl.StatusCode != 200 || string(body) != "review me" {
		t.Fatalf("admin review download = %d %q", dl.StatusCode, string(body))
	}
	_, detailOut := env.jsonReq(http.MethodGet, fmt.Sprintf("/admin/file/list/?keyword=%s", url.QueryEscape(code)), nil, adminAuth)
	rows := detailOut["detail"].(map[string]any)["data"].([]any)
	var row map[string]any
	for _, raw := range rows {
		if entry := raw.(map[string]any); entry["code"] == code {
			row = entry
			break
		}
	}
	if row == nil {
		t.Fatalf("uploaded file not found in admin list: %v", rows)
	}
	if row["used_count"].(float64) != 0 || row["is_expired"] != false || row["expired_count"].(float64) != 1 {
		t.Fatalf("review download changed quota/state: %v", row)
	}
	if row["owner_name"] != "管理员" || row["owner_nickname"] != "admin" || row["owner_is_admin"] != true {
		t.Fatalf("admin file owner label = %v/%v/%v", row["owner_name"], row["owner_nickname"], row["owner_is_admin"])
	}

	// The single retrieval is still available to a normal visitor.
	selectResp := env.reqFrom("203.0.113.77", http.MethodGet, "/share/select/?code="+url.QueryEscape(code), nil, nil)
	selectResp.Body.Close()
	if selectResp.StatusCode != 200 {
		t.Fatalf("share select status = %d, want 200", selectResp.StatusCode)
	}
	// Once used up, the admin review download is rejected at click time.
	stale := env.req(http.MethodGet, fmt.Sprintf("/admin/access-logs/download?id=%d", fileID), nil, adminAuth)
	stale.Body.Close()
	if stale.StatusCode != 409 {
		t.Fatalf("admin download after exhaustion = %d, want 409", stale.StatusCode)
	}

	// Text shares return the text payload and likewise do not consume a retrieval.
	textShare := env.shareText(adminToken, "text review body")
	textCode := textShare["code"].(string)
	textFC, err := env.app.Store.GetFileByCode(textCode)
	if err != nil || textFC == nil {
		t.Fatalf("load text share: %v", err)
	}
	beforeUsed, beforeRemaining := textFC.UsedCount, textFC.ExpiredCount
	textDL := env.req(http.MethodGet, fmt.Sprintf("/admin/access-logs/download?id=%d", textFC.ID), nil, adminAuth)
	textBody, _ := io.ReadAll(textDL.Body)
	textDL.Body.Close()
	if textDL.StatusCode != 200 || !strings.Contains(string(textBody), "text review body") {
		t.Fatalf("admin text review download = %d %s", textDL.StatusCode, string(textBody))
	}
	after, err := env.app.Store.GetFileByID(textFC.ID)
	if err != nil || after == nil {
		t.Fatalf("reload text share: %v", err)
	}
	if after.UsedCount != beforeUsed || after.ExpiredCount != beforeRemaining {
		t.Fatalf("text review download changed usage: used=%d->%d remaining=%d->%d", beforeUsed, after.UsedCount, beforeRemaining, after.ExpiredCount)
	}
}

func TestAdminFileOwnerFilterAndAdminRoleLabel(t *testing.T) {
	env := newEnv(t)
	env.setup()

	// Upload as a guest before the test client keeps an admin login cookie.
	guestResp, guestOut := env.multipartShareFile("", "guest.txt", []byte("guest file"), nil)
	if guestResp.StatusCode != 200 {
		t.Fatalf("guest upload: %d %v", guestResp.StatusCode, guestOut)
	}
	guestCode := guestOut["detail"].(map[string]any)["code"].(string)

	adminToken := env.loginAdmin()
	adminAuth := map[string]string{"Authorization": "Bearer " + adminToken}

	_, adminUp := env.multipartShareFile(adminToken, "admin.txt", []byte("admin file"), nil)
	adminCode := adminUp["detail"].(map[string]any)["code"].(string)

	createUser := func(username, role string) string {
		resp, out := env.jsonReq(http.MethodPost, "/admin/users", map[string]any{
			"username": username, "email": username + "@example.com",
			"password": "Passw0rd!123", "role": role,
		}, adminAuth)
		if resp.StatusCode != 200 {
			t.Fatalf("create user %s: %d %v", username, resp.StatusCode, out)
		}
		loginResp, loginOut := env.jsonReq(http.MethodPost, "/auth/login", map[string]any{
			"account": username, "password": "Passw0rd!123",
		}, nil)
		if loginResp.StatusCode != 200 {
			t.Fatalf("login %s: %d %v", username, loginResp.StatusCode, loginOut)
		}
		return loginOut["detail"].(map[string]any)["token"].(string)
	}
	aliceToken := createUser("aliceowner", "user")
	opsToken := createUser("opsowner", "admin")

	_, aliceUp := env.multipartShareFile(aliceToken, "alice.txt", []byte("alice file"), nil)
	aliceCode := aliceUp["detail"].(map[string]any)["code"].(string)
	_, opsUp := env.multipartShareFile(opsToken, "ops.txt", []byte("ops file"), nil)
	opsCode := opsUp["detail"].(map[string]any)["code"].(string)

	listCodes := func(query string) map[string]map[string]any {
		resp, out := env.jsonReq(http.MethodGet, "/admin/file/list/?size=100&"+query, nil, adminAuth)
		if resp.StatusCode != 200 {
			t.Fatalf("list %s: %d %v", query, resp.StatusCode, out)
		}
		result := map[string]map[string]any{}
		for _, raw := range out["detail"].(map[string]any)["data"].([]any) {
			entry := raw.(map[string]any)
			result[entry["code"].(string)] = entry
		}
		return result
	}

	adminOwned := listCodes("owner=admin")
	if _, ok := adminOwned[adminCode]; !ok {
		t.Fatalf("owner=admin missing built-in admin file: %v", adminOwned)
	}
	if entry, ok := adminOwned[opsCode]; !ok {
		t.Fatalf("owner=admin missing admin-role user file: %v", adminOwned)
	} else if entry["owner_name"] != "opsowner" || entry["owner_nickname"] != "opsowner" || entry["owner_is_admin"] != true {
		t.Fatalf("admin-role file owner label = %v/%v/%v", entry["owner_name"], entry["owner_nickname"], entry["owner_is_admin"])
	}
	if _, ok := adminOwned[aliceCode]; ok {
		t.Fatal("owner=admin includes regular user file")
	}
	if _, ok := adminOwned[guestCode]; ok {
		t.Fatal("owner=admin includes guest file")
	}

	guestOwned := listCodes("owner=guest")
	if _, ok := guestOwned[guestCode]; !ok || len(guestOwned) != 1 {
		t.Fatalf("owner=guest = %v", guestOwned)
	}
	userOwned := listCodes("owner=user")
	if _, ok := userOwned[aliceCode]; !ok {
		t.Fatalf("owner=user missing alice file: %v", userOwned)
	}
	if _, ok := userOwned[opsCode]; ok {
		t.Fatal("owner=user should exclude admin-role user file")
	}

	// Searching by the 管理员 label should find both the built-in admin and admin-role users.
	byAdminLabel := listCodes("keyword=" + url.QueryEscape("管理员"))
	if _, ok := byAdminLabel[adminCode]; !ok {
		t.Fatalf("管理员 search missing built-in admin file: %v", byAdminLabel)
	}
	if _, ok := byAdminLabel[opsCode]; !ok {
		t.Fatalf("管理员 search missing admin-role file: %v", byAdminLabel)
	}
	// Searching by nickname finds the uploader of regular and admin-role accounts.
	if got := listCodes("keyword=opsowner"); len(got) != 1 || got[opsCode] == nil {
		t.Fatalf("nickname search for admin-role user = %v", got)
	}
	if got := listCodes("keyword=aliceowner"); len(got) != 1 || got[aliceCode] == nil {
		t.Fatalf("nickname search for regular user = %v", got)
	}
	if guest := guestOwned[guestCode]; guest["owner_nickname"] != "" {
		t.Fatalf("guest owner_nickname = %v, want empty", guest["owner_nickname"])
	}
}
