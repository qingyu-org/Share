package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/database"
	"github.com/qingyu-org/Share/internal/repo"
)

func TestLogRetentionSummaryAndCleanup(t *testing.T) {
	app := newTaskTestApp(t)
	if got := app.Cfg.Int("log_retention_days"); got != config.LogRetentionDaysDefault {
		t.Fatalf("log_retention_days = %d, want %d", got, config.LogRetentionDaysDefault)
	}
	now := repo.Now()
	old := now.AddDate(0, 0, -91)
	recent := now.AddDate(0, 0, -10)
	oldDetail, recentDetail := "old", "recent"
	if err := app.Store.InsertLog(&repo.AccessLog{Kind: "login", Detail: &oldDetail, CreatedAt: old}); err != nil {
		t.Fatal(err)
	}
	if err := app.Store.InsertLog(&repo.AccessLog{Kind: "login", Detail: &recentDetail, CreatedAt: recent}); err != nil {
		t.Fatal(err)
	}
	if deleted := app.RunLogCleanupAt(now); deleted != 1 {
		t.Fatalf("first cleanup deleted %d rows, want 1", deleted)
	}
	if deleted := app.RunLogCleanupAt(now); deleted != 0 {
		t.Fatalf("second cleanup deleted %d rows, want 0", deleted)
	}
	assertLogDetailCount := func(detail string, want int) {
		t.Helper()
		var n int
		if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM access_logs WHERE detail = ?`, detail).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Fatalf("log detail %q count = %d, want %d", detail, n, want)
		}
	}
	assertLogDetailCount("old", 0)
	assertLogDetailCount("recent", 1)

	status := app.SystemStatus()
	cleanup, ok := status["log_cleanup"].(map[string]any)
	if !ok {
		t.Fatalf("log_cleanup missing: %v", status)
	}
	if cleanup["retention_days"] != config.LogRetentionDaysDefault {
		t.Fatalf("retention summary = %v", cleanup)
	}
	if cleanup["last_cleanup_at"] == nil {
		t.Fatalf("last_cleanup_at missing: %v", cleanup)
	}
	redisStatus, ok := status["redis"].(map[string]any)
	if !ok || redisStatus["mode"] != "memory" || redisStatus["connected"] != false {
		t.Fatalf("disabled redis status = %v", status["redis"])
	}
	// Ensure the cleanup state survives a fresh App reading the same DB.
	reloaded := NewApp(app.Store.DB, config.NewSettings(nil), "test", app.BaseDir, app.DataRoot)
	reloaded.loadLogCleanupState()
	summary := reloaded.logCleanupSummary(time.Now())
	if summary["last_cleanup_at"] == nil {
		t.Fatalf("persisted cleanup state not loaded: %v", summary)
	}
}

func TestEnvRedisOverridesAreNotPersistedOnFirstStartup(t *testing.T) {
	overrides := map[string]any{
		"redis_enabled": 1, "redis_url": "http://invalid.example:6379/0",
		"redis_prefix": "env-prefix:", "redis_timeout_seconds": 9,
	}
	newEnvApp := func(t *testing.T) *App {
		t.Helper()
		base := t.TempDir()
		dataRoot := filepath.Join(base, "data")
		if err := os.MkdirAll(dataRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		db, err := database.Open(filepath.Join(dataRoot, "filecodebox.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := database.Migrate(db); err != nil {
			t.Fatal(err)
		}
		cfg := config.NewSettings(nil)
		cfg.SetEnvOverrides(overrides)
		return NewApp(db, cfg, "test", base, dataRoot)
	}
	assertNotPersisted := func(t *testing.T, app *App) {
		t.Helper()
		raw, ok, err := app.Store.GetKV("settings")
		if err != nil || !ok {
			t.Fatalf("settings row missing: ok=%v err=%v", ok, err)
		}
		stored := map[string]any{}
		if err := json.Unmarshal(raw, &stored); err != nil {
			t.Fatal(err)
		}
		if got := stored["redis_url"]; got != "" {
			t.Fatalf("env redis_url leaked into settings: %v", got)
		}
		if got, _ := config.IntValue(stored["redis_enabled"]); got != 0 {
			t.Fatalf("env redis_enabled leaked into settings: %v", stored["redis_enabled"])
		}
		if got := stored["redis_prefix"]; got != config.DefaultConfig["redis_prefix"] {
			t.Fatalf("env redis_prefix leaked into settings: %v", got)
		}
		wantTimeout, _ := config.IntValue(config.DefaultConfig["redis_timeout_seconds"])
		if got, _ := config.IntValue(stored["redis_timeout_seconds"]); got != wantTimeout {
			t.Fatalf("env redis_timeout_seconds leaked into settings: %v", stored["redis_timeout_seconds"])
		}
		// Runtime still sees environment overrides.
		if app.Cfg.String("redis_url") != "http://invalid.example:6379/0" || app.Cfg.String("redis_prefix") != "env-prefix:" {
			t.Fatalf("runtime env overrides missing: url=%q prefix=%q", app.Cfg.String("redis_url"), app.Cfg.String("redis_prefix"))
		}
		// Removing the environment on the next start must restore defaults.
		withoutEnv := config.NewSettings(stored)
		if withoutEnv.Bool("redis_enabled") || withoutEnv.String("redis_url") != "" || withoutEnv.String("redis_prefix") != "qingyu:share:" {
			t.Fatalf("restart without env kept leaked values: enabled=%v url=%q prefix=%q", withoutEnv.Bool("redis_enabled"), withoutEnv.String("redis_url"), withoutEnv.String("redis_prefix"))
		}
	}

	t.Run("startup", func(t *testing.T) {
		app := newEnvApp(t)
		if err := app.Startup(t.Context()); err != nil {
			t.Fatal(err)
		}
		assertNotPersisted(t, app)
	})

	t.Run("initialize", func(t *testing.T) {
		app := newEnvApp(t)
		if err := app.InitializeSystem(t.Context(), "adminpass123", "Env Site", nil, "admin"); err != nil {
			t.Fatal(err)
		}
		assertNotPersisted(t, app)
	})
}
