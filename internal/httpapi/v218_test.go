package httpapi_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/qingyu-org/Share/internal/repo"
)

func TestAdminSystemStatusAndRedisSettings(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminAuth := map[string]string{"Authorization": "Bearer " + env.loginAdmin()}

	resp, out := env.jsonReq(http.MethodGet, "/admin/system/status", nil, adminAuth)
	if resp.StatusCode != 200 {
		t.Fatalf("system status: %d %v", resp.StatusCode, out)
	}
	status := out["detail"].(map[string]any)
	for _, key := range []string{"version", "go_version", "os", "arch", "timezone", "uptime_seconds", "sqlite_size", "storage", "ip2region", "captcha", "redis", "log_cleanup", "tasks"} {
		if _, ok := status[key]; !ok {
			t.Fatalf("system status missing %q: %v", key, status)
		}
	}
	if status["version"] != "2.11.0" {
		t.Fatalf("version = %v, want 2.11.0", status["version"])
	}
	redis := status["redis"].(map[string]any)
	if redis["enabled"] != false || redis["mode"] != "memory" {
		t.Fatalf("default redis status = %v, want disabled memory mode", redis)
	}
	cleanup := status["log_cleanup"].(map[string]any)
	if cleanup["retention_days"].(float64) != 90 {
		t.Fatalf("default log retention = %v, want 90", cleanup["retention_days"])
	}

	// Enabling Redis without a URL and saving a malformed URL are rejected.
	badEnable, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"redis_enabled": 1},
	}, adminAuth)
	if badEnable.StatusCode != 400 {
		t.Fatalf("enable Redis without URL status = %d, want 400", badEnable.StatusCode)
	}
	badURL, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"redis_enabled": 0, "redis_url": "http://cache.example:6379"},
	}, adminAuth)
	if badURL.StatusCode != 400 {
		t.Fatalf("invalid Redis URL status = %d, want 400", badURL.StatusCode)
	}
	badPrefix, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"redis_prefix": "bad prefix!"},
	}, adminAuth)
	if badPrefix.StatusCode != 400 {
		t.Fatalf("invalid Redis prefix status = %d, want 400", badPrefix.StatusCode)
	}

	// Saving a disabled Redis config persists the URL but never returns it in clear text.
	saveResp, saveOut := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{
			"redis_enabled": 0, "redis_url": "redis://:demo-pass@cache.example:6379/0",
			"redis_prefix": "demo", "redis_timeout_seconds": 3, "log_retention_days": 120,
		},
	}, adminAuth)
	if saveResp.StatusCode != 200 {
		t.Fatalf("save Redis settings: %d %v", saveResp.StatusCode, saveOut)
	}
	_, authOut := env.jsonReq(http.MethodGet, "/admin/auth-settings", nil, adminAuth)
	auth := authOut["detail"].(map[string]any)
	values := auth["values"].(map[string]any)
	if values["redis_url"] != "••••••••" {
		t.Fatalf("redis_url was not masked: %v", values["redis_url"])
	}
	if values["redis_prefix"] != "demo:" || values["redis_timeout_seconds"].(float64) != 3 {
		t.Fatalf("saved Redis values = prefix %v timeout %v", values["redis_prefix"], values["redis_timeout_seconds"])
	}
	_, statusOut := env.jsonReq(http.MethodGet, "/admin/system/status", nil, adminAuth)
	updated := statusOut["detail"].(map[string]any)
	if got := updated["log_cleanup"].(map[string]any)["retention_days"].(float64); got != 120 {
		t.Fatalf("updated log retention = %v, want 120", got)
	}
	updatedRedis := updated["redis"].(map[string]any)
	if updatedRedis["prefix"] != "demo:" || updatedRedis["enabled"] != false {
		t.Fatalf("updated Redis status = %v", updatedRedis)
	}
	if updatedRedis["endpoint"] != "redis://cache.example:6379/0" {
		t.Fatalf("Redis endpoint = %v, want credential-free endpoint", updatedRedis["endpoint"])
	}

	// Placeholder or empty URL keeps the stored URL instead of erasing it.
	keepResp, _ := env.jsonReq(http.MethodPatch, "/admin/auth-settings", map[string]any{
		"values": map[string]any{"redis_url": "••••••••", "redis_prefix": "demo2"},
	}, adminAuth)
	if keepResp.StatusCode != 200 {
		t.Fatalf("save with masked Redis URL status = %d, want 200", keepResp.StatusCode)
	}
	if got := env.app.Cfg.String("redis_url"); got != "redis://:demo-pass@cache.example:6379/0" {
		t.Fatalf("stored Redis URL = %q, want preserved", got)
	}
}

func TestLocalFileRoutesRemovedAndLegacyRefRejected(t *testing.T) {
	env := newEnv(t)
	env.setup()
	adminAuth := map[string]string{"Authorization": "Bearer " + env.loginAdmin()}

	for _, path := range []string{"/admin/local/lists", "/admin/local/delete"} {
		resp := env.req(http.MethodGet, path, nil, adminAuth)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", path, resp.StatusCode)
		}
	}
	shareResp := env.req(http.MethodPost, "/admin/local/share", strings.NewReader("{}"), map[string]string{"Content-Type": "application/json", "Authorization": adminAuth["Authorization"]})
	shareResp.Body.Close()
	if shareResp.StatusCode != http.StatusNotFound {
		t.Fatalf("POST /admin/local/share status = %d, want 404", shareResp.StatusCode)
	}

	// A historical local-ref row remains for audit but can no longer be retrieved.
	localPath := "local-ref"
	file := &repo.FileCode{
		Code: "12345", Prefix: "old", Suffix: ".txt", FilePath: &localPath,
		Size: 12, ExpiredCount: 5, UsedCount: 1,
		CreatedAt: time.Now(), ExpiredAt: ptrTime(time.Now().Add(time.Hour)),
	}
	if err := env.app.Store.CreateFileCode(file); err != nil {
		t.Fatalf("create legacy local-ref row: %v", err)
	}
	_, out := env.jsonReq(http.MethodPost, "/share/select/", map[string]any{"code": "12345"}, nil)
	if code, _ := out["code"].(float64); code != 404 {
		t.Fatalf("legacy local-ref select code = %v, want 404 (%v)", out["code"], out)
	}
	if msg, _ := out["detail"].(string); !strings.Contains(msg, "本地文件分享功能已移除") {
		t.Fatalf("legacy local-ref detail = %q, want removal notice", msg)
	}
	// Metadata lookups use the same guard and never expose a retired share.
	_, metaOut := env.jsonReq(http.MethodGet, "/share/metadata/?code="+url.QueryEscape("12345"), nil, nil)
	if msg, _ := metaOut["detail"].(string); !strings.Contains(msg, "本地文件分享功能已移除") {
		t.Fatalf("legacy local-ref metadata detail = %q, want removal notice", msg)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
