package database

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/repo"
)

func TestMigrateLegacyDatabaseInPlaceAndIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Simulate a pre-upgrade Python database: old filecodes without large
	// size/owner columns, old uploadchunk without save_path/owner_id,
	// legacy camelCase settings and a partially populated migrates table.
	legacy := `
CREATE TABLE filecodes (
  id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
  code VARCHAR(255) NOT NULL UNIQUE,
  prefix VARCHAR(255) NOT NULL DEFAULT '',
  suffix VARCHAR(255) NOT NULL DEFAULT '',
  uuid_file_name VARCHAR(255),
  file_path VARCHAR(255),
  size INT NOT NULL DEFAULT 0,
  text TEXT,
  expired_at TIMESTAMP,
  expired_count INT NOT NULL DEFAULT 0,
  used_count INT NOT NULL DEFAULT 0,
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_filecodes_code_1c7ee7 ON filecodes (code);
CREATE TABLE keyvalue (
  id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
  key VARCHAR(255) NOT NULL UNIQUE,
  value JSON,
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE uploadchunk (
  id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
  upload_id VARCHAR(36) NOT NULL,
  chunk_index INT NOT NULL,
  chunk_hash VARCHAR(128) NOT NULL,
  total_chunks INT NOT NULL,
  file_size BIGINT NOT NULL,
  chunk_size INT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL,
  file_name VARCHAR(255) NOT NULL,
  completed BOOL NOT NULL
);
CREATE TABLE migrates (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  migration_file VARCHAR(255) NOT NULL UNIQUE,
  executed_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO filecodes (code, prefix, suffix, size, expired_count, used_count) VALUES ('legacy', 'doc', '.txt', 42, -1, 2);
INSERT INTO filecodes (code, prefix, suffix, size, expired_at, expired_count, used_count, created_at) VALUES ('over', 'big', '.bin', 10, '2026-04-01 00:00:00', 9999, 0, '2026-01-01 00:00:00');
INSERT INTO keyvalue (key, value) VALUES ('settings', '{"adminToken":"old","uploadSize":123,"themesSelect":"themes/2024","customKey":1,"expire_style":["day","forever","count"],"max_expire_count":100000,"max_save_seconds":0,"max_user_valid_days":0,"default_user_valid_days":0,"user_session_expire_days":365,"admin_session_expire":2592000,"default_expire_style":"minute","default_expire_value":500,"file_renew_days":999,"chunk_expire_hours":0,"error_count":0,"login_count":9999}');
INSERT INTO migrates (migration_file) VALUES ('migrations_001.py');
`
	if _, err := db.Exec(legacy); err != nil {
		t.Fatalf("seed legacy db: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("first migrate: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	// Legacy data preserved.
	var code string
	var size, refCnt int64
	var legacyCount int
	var legacyExpired sql.NullString
	if err := db.QueryRow(`SELECT code, size, ref_cnt, expired_count, expired_at FROM filecodes WHERE code = 'legacy'`).Scan(&code, &size, &refCnt, &legacyCount, &legacyExpired); err != nil || code != "legacy" || size != 42 || refCnt != 1 {
		t.Fatalf("legacy file row lost: %q %d ref_cnt=%d %v", code, size, refCnt, err)
	}
	if legacyCount != 20 || !legacyExpired.Valid || strings.TrimSpace(legacyExpired.String) == "" {
		t.Fatalf("legacy permanent/unbounded row was not normalized: count=%d expired=%v", legacyCount, legacyExpired)
	}
	var overCount int
	var overExpired string
	if err := db.QueryRow(`SELECT expired_count, expired_at FROM filecodes WHERE code = 'over'`).Scan(&overCount, &overExpired); err != nil {
		t.Fatal(err)
	}
	if overCount != 100 {
		t.Fatalf("legacy oversized count = %d, want clamped 100", overCount)
	}
	created, ok := parsePolicyTimeText("2026-01-01 00:00:00", time.FixedZone("CST", 8*3600))
	if !ok {
		t.Fatal("cannot parse seeded created_at")
	}
	expired, ok := parsePolicyTimeText(overExpired, time.FixedZone("CST", 8*3600))
	if !ok {
		t.Fatalf("cannot parse migrated expiry %q", overExpired)
	}
	if expired.After(created.Add(30*24*time.Hour + time.Second)) {
		t.Fatalf("legacy oversized expiry = %s, want <= created+30d", overExpired)
	}
	// Legacy settings keys normalized and unknown keys preserved.
	var raw string
	if err := db.QueryRow(`SELECT value FROM keyvalue WHERE key = 'settings'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		t.Fatal(err)
	}
	if settings["upload_size"] != float64(123) || settings["themes_select"] != "themes/2024" || settings["customKey"] != float64(1) {
		t.Fatalf("settings migration mismatch: %v", settings)
	}
	if _, old := settings["uploadSize"]; old {
		t.Fatalf("old camelCase key kept: %v", settings)
	}
	styles, _ := settings["expire_style"].([]any)
	for _, item := range styles {
		if item == "forever" {
			t.Fatalf("forever expire_style survived migration: %v", settings["expire_style"])
		}
	}
	if settings["max_expire_count"] != float64(100) || settings["max_save_seconds"] != float64(604800) ||
		settings["user_session_expire_days"] != float64(3) || settings["admin_session_expire"] != float64(86400) ||
		settings["default_expire_value"] != float64(1) || settings["file_renew_days"] != float64(7) ||
		settings["chunk_expire_hours"] != float64(24) || settings["error_count"] != float64(10) ||
		settings["login_count"] != float64(5) || settings["default_expire_style"] != "day" {
		t.Fatalf("unbounded policy settings were not normalized: %v", settings)
	}
	for _, retired := range []string{"max_user_valid_days", "default_user_valid_days", "renew_days"} {
		if _, exists := settings[retired]; exists {
			t.Fatalf("retired account validity setting %q survived migration: %v", retired, settings)
		}
	}
	// Additive columns created.
	for _, col := range []struct{ table, name string }{
		{"filecodes", "file_hash"}, {"filecodes", "ref_cnt"}, {"filecodes", "is_chunked"}, {"filecodes", "upload_id"},
		{"filecodes", "owner_id"}, {"filecodes", "hard_expire_at"}, {"access_logs", "file_id"}, {"uploadchunk", "save_path"}, {"uploadchunk", "owner_id"},
	} {
		ok, err := columnExistsQuery(db, col.table, col.name)
		if err != nil || !ok {
			t.Fatalf("missing %s.%s (err=%v)", col.table, col.name, err)
		}
	}
	// Legacy migration names registered exactly once.
	rows, err := db.Query(`SELECT migration_file FROM migrates`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		counts[name]++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if counts["migrations_001.py"] != 1 || counts["migrations_012.py"] != 1 || counts["go_001_baseline_schema"] != 1 {
		t.Fatalf("migrates rows: %v", counts)
	}
}

func columnExistsQuery(db *sql.DB, table, column string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func TestMigrateSettingsCanonicalKeysWinConflicts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conflict.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	payload := `{"upload_size":100,"uploadSize":999,"open_upload":1,"openUpload":0,"trusted_proxies":"canonical","trustedProxies":"legacy","themesSelect":"themes/2024"}`
	if _, err := db.Exec(`INSERT INTO keyvalue (key, value) VALUES ('settings', ?)`, payload); err != nil {
		t.Fatal(err)
	}
	read := func() map[string]any {
		t.Helper()
		var raw string
		if err := db.QueryRow(`SELECT value FROM keyvalue WHERE key = 'settings'`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for i := 0; i < 3; i++ {
		if err := Migrate(db); err != nil {
			t.Fatalf("migrate pass %d: %v", i, err)
		}
		got := read()
		if got["upload_size"] != float64(100) {
			t.Fatalf("canonical upload_size lost: %v", got)
		}
		if got["open_upload"] != float64(1) {
			t.Fatalf("canonical open_upload lost: %v", got)
		}
		if got["trusted_proxies"] != "canonical" {
			t.Fatalf("canonical trusted_proxies lost: %v", got)
		}
		if got["themes_select"] != "themes/2024" {
			t.Fatalf("legacy-only themesSelect not migrated: %v", got)
		}
		for _, legacy := range []string{"uploadSize", "openUpload", "trustedProxies", "themesSelect"} {
			if _, exists := got[legacy]; exists {
				t.Fatalf("legacy key %s kept: %v", legacy, got)
			}
		}
	}
}

func TestMigrateClearsLegacyAccountExpiryAndCreatesIPGuardTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-users.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO app_users (username, role, status, created_at, updated_at, expire_at, last_renew_at) VALUES ('olduser', 'user', 'active', '2024-01-01 00:00:00', '2024-01-01 00:00:00', '2024-02-01 00:00:00', '2024-01-20 00:00:00')`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	var expire, lastRenew sql.NullString
	if err := db.QueryRow(`SELECT expire_at, last_renew_at FROM app_users WHERE username = 'olduser'`).Scan(&expire, &lastRenew); err != nil {
		t.Fatal(err)
	}
	if expire.Valid || lastRenew.Valid {
		t.Fatalf("legacy account expiry was not cleared: expire=%v renew=%v", expire, lastRenew)
	}
	for _, table := range []string{"ip_failures", "ip_blacklist", "guest_daily_usage"} {
		var name string
		if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name); err != nil {
			t.Fatalf("missing table %s: %v", table, err)
		}
	}
	ok, err := columnExistsQuery(db, "app_users", "last_renew_at")
	if err != nil || !ok {
		t.Fatalf("missing app_users.last_renew_at: ok=%v err=%v", ok, err)
	}
}

func TestMigrateNormalizesInconsistentDefaultSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "defaults.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	payload := `{"max_save_seconds":43200,"expire_style":["day","hour"],"default_expire_style":"day","default_expire_value":100,"max_user_valid_days":7,"default_user_valid_days":30,"renew_days":30,"email_login_enabled":1,"email_register_verify":1,"email_code_login_enabled":1}`
	if _, err := db.Exec(`INSERT INTO keyvalue (key, value) VALUES ('settings', ?)`, payload); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := db.QueryRow(`SELECT value FROM keyvalue WHERE key = 'settings'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		t.Fatal(err)
	}
	if settings["default_expire_style"] != "hour" || settings["default_expire_value"] != float64(12) {
		t.Fatalf("default expiry not normalized for 12h cap: %v", settings)
	}
	for _, retired := range []string{"max_user_valid_days", "default_user_valid_days", "renew_days"} {
		if _, exists := settings[retired]; exists {
			t.Fatalf("retired account validity setting %q survived migration: %v", retired, settings)
		}
	}
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled"} {
		if settings[key] != float64(0) {
			t.Fatalf("email switch %s was not disabled without verified SMTP: %v", key, settings)
		}
	}
}

func TestMigrateNormalizesHardStorageDaysAndDropsRenewalWindowSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hardcap.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	payload := `{"max_save_seconds":2592000,"storage_hard_days":10,"file_renew_days":365,"renew_window_days":1,"renew_cooldown_hours":24}`
	if _, err := db.Exec(`INSERT INTO keyvalue (key, value) VALUES ('settings', ?)`, payload); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := db.QueryRow(`SELECT value FROM keyvalue WHERE key = 'settings'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		t.Fatal(err)
	}
	if settings["storage_hard_days"] != float64(30) {
		t.Fatalf("storage_hard_days = %v, want raised to 30 to cover max_save_seconds: %v", settings["storage_hard_days"], settings)
	}
	if settings["file_renew_days"] != float64(30) {
		t.Fatalf("file_renew_days = %v, want clamped to hard cap 30: %v", settings["file_renew_days"], settings)
	}
	for _, retired := range []string{"renew_window_days", "renew_cooldown_hours"} {
		if _, exists := settings[retired]; exists {
			t.Fatalf("retired renewal setting %q survived migration: %v", retired, settings)
		}
	}
	ok, err := columnExistsQuery(db, "filecodes", "hard_expire_at")
	if err != nil || !ok {
		t.Fatalf("missing filecodes.hard_expire_at: ok=%v err=%v", ok, err)
	}
}

func TestMigratePreservesNewHardCapExpiryAndBackfillsLegacyRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hardcap-restart.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(time.FixedZone("CST", 8*3600))
	newExpiry := now.Add(60 * 24 * time.Hour)
	newExpiryText := newExpiry.Format("2006-01-02 15:04:05")
	// A new v2.21 row already has hard_expire_at and a 60-day expiry.
	if _, err := db.Exec(`INSERT INTO filecodes (code, prefix, suffix, uuid_file_name, file_path, size, expired_at, hard_expire_at, expired_count, used_count, created_at)
		VALUES ('NEW60', 'new', '.txt', 'new.txt', 'share/data/new', 10, ?, ?, 3, 0, ?)`,
		newExpiryText, newExpiryText, now.Format("2006-01-02 15:04:05")); err != nil {
		t.Fatal(err)
	}
	// A legacy row has no hard cap and an oversized old expiry.
	createdText := "2026-01-01 00:00:00"
	if _, err := db.Exec(`INSERT INTO filecodes (code, prefix, suffix, uuid_file_name, file_path, size, expired_at, expired_count, used_count, created_at)
		VALUES ('LEGACY', 'old', '.txt', 'old.txt', 'share/data/old', 10, '2026-04-01 00:00:00', 5, 0, ?)`, createdText); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("restart migration: %v", err)
	}
	var gotExpired, gotHard string
	if err := db.QueryRow(`SELECT expired_at, hard_expire_at FROM filecodes WHERE code = 'NEW60'`).Scan(&gotExpired, &gotHard); err != nil {
		t.Fatal(err)
	}
	expired, ok := parsePolicyTimeText(gotExpired, time.FixedZone("CST", 8*3600))
	if !ok || expired.Before(newExpiry.Add(-2*time.Second)) {
		t.Fatalf("new row expiry shortened by restart migration: got %q want ~%q", gotExpired, newExpiryText)
	}
	hard, ok := parsePolicyTimeText(gotHard, time.FixedZone("CST", 8*3600))
	if !ok || hard.Before(newExpiry.Add(-2*time.Second)) {
		t.Fatalf("new row hard expiry shortened by restart migration: got %q want ~%q", gotHard, newExpiryText)
	}
	var legacyExpired, legacyHard string
	if err := db.QueryRow(`SELECT expired_at, hard_expire_at FROM filecodes WHERE code = 'LEGACY'`).Scan(&legacyExpired, &legacyHard); err != nil {
		t.Fatal(err)
	}
	legacyCreated, _ := parsePolicyTimeText(createdText, time.FixedZone("CST", 8*3600))
	legacyCap := legacyCreated.Add(30 * 24 * time.Hour)
	legacyExp, ok := parsePolicyTimeText(legacyExpired, time.FixedZone("CST", 8*3600))
	if !ok || legacyExp.After(legacyCap.Add(time.Second)) {
		t.Fatalf("legacy row expiry = %q, want <= created+30d %v", legacyExpired, legacyCap)
	}
	legacyHardTime, ok := parsePolicyTimeText(legacyHard, time.FixedZone("CST", 8*3600))
	if !ok || legacyHardTime.Before(legacyCap.Add(-time.Second)) || legacyHardTime.After(legacyCap.Add(time.Second)) {
		t.Fatalf("legacy row hard expiry = %q, want backfilled to created+30d %v", legacyHard, legacyCap)
	}
}

func TestMigrateRetiresLegacyLocalRefRowsIdempotently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "localref.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(7 * 24 * time.Hour).In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04:05")
	if _, err := db.Exec(`INSERT INTO filecodes (code, prefix, suffix, uuid_file_name, file_path, size, expired_at, expired_count, used_count, created_at)
		VALUES ('OLDREF', 'old', '.txt', 'old.txt', 'local-ref', 12, ?, 5, 1, ?)`, future, future); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO filecodes (code, prefix, suffix, uuid_file_name, file_path, size, expired_at, expired_count, used_count, created_at)
		VALUES ('NORMAL', 'keep', '.txt', 'keep.txt', 'share/data', 24, ?, 5, 0, ?)`, future, future); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := Migrate(db); err != nil {
			t.Fatalf("Migrate pass %d: %v", i+1, err)
		}
	}
	var expiredCount int
	var expiredAt string
	if err := db.QueryRow(`SELECT expired_count, expired_at FROM filecodes WHERE code = 'OLDREF'`).Scan(&expiredCount, &expiredAt); err != nil {
		t.Fatal(err)
	}
	if expiredCount != 0 || expiredAt == future {
		t.Fatalf("local-ref row not retired: expired_count=%d expired_at=%s", expiredCount, expiredAt)
	}
	var normalCount int
	if err := db.QueryRow(`SELECT expired_count FROM filecodes WHERE code = 'NORMAL'`).Scan(&normalCount); err != nil {
		t.Fatal(err)
	}
	if normalCount != 5 {
		t.Fatalf("normal local upload was modified: expired_count=%d", normalCount)
	}
	rows, err := repo.New(db).ExpiredFiles(time.Now().Add(24 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Code == "OLDREF" {
			t.Fatal("retired local-ref row should not be selected by ExpiredFiles")
		}
	}
}

func TestMigrateRequiresExactSMTPVerificationSignatureForEmailSwitches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "smtp-sig.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	settings := map[string]any{
		"smtp_enabled": 1, "smtp_host": "smtp.example.com", "smtp_port": 587,
		"smtp_username": "noreply@example.com", "smtp_from": "noreply@example.com",
		"smtp_from_name": "分享", "smtp_use_tls": 1, "smtp_use_ssl": 0,
		"email_login_enabled": 1, "email_register_verify": 1, "email_code_login_enabled": 1,
	}
	writeSettings := func(m map[string]any) {
		t.Helper()
		raw, marshalErr := json.Marshal(m)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		if _, execErr := db.Exec(`INSERT INTO keyvalue (key, value) VALUES ('settings', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, string(raw)); execErr != nil {
			t.Fatal(execErr)
		}
	}
	readSettings := func() map[string]any {
		t.Helper()
		var raw string
		if err := db.QueryRow(`SELECT value FROM keyvalue WHERE key = 'settings'`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// A non-empty signature from an older SMTP configuration must not keep
	// email switches enabled after restart.
	stale := map[string]any{"smtp_verified_sig": "stale-signature"}
	for k, v := range settings {
		stale[k] = v
	}
	writeSettings(stale)
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	afterStale := readSettings()
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled"} {
		if afterStale[key] != float64(0) {
			t.Fatalf("stale signature kept %s = %v", key, afterStale[key])
		}
	}

	// A signature matching the current configuration preserves the switches.
	valid := map[string]any{}
	for k, v := range settings {
		valid[k] = v
	}
	valid["smtp_verified_sig"] = config.SMTPSignatureFrom(func(key string) any { return valid[key] })
	writeSettings(valid)
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	afterValid := readSettings()
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled"} {
		if afterValid[key] != float64(1) {
			t.Fatalf("valid signature cleared %s = %v", key, afterValid[key])
		}
	}
	// Legacy string-encoded switches must follow runtime Settings parsing:
	// "1.0" counts as enabled, so a matching signature preserves the values.
	legacyStrings := map[string]any{
		"smtp_enabled": "1.0", "smtp_host": "smtp.example.com", "smtp_port": "587",
		"smtp_username": "noreply@example.com", "smtp_from": "noreply@example.com",
		"smtp_from_name": "分享", "smtp_use_tls": "1.0", "smtp_use_ssl": "0",
		"email_login_enabled": "1.0", "email_register_verify": "1.0", "email_code_login_enabled": "1.0",
	}
	legacyView := config.NewSettings(legacyStrings)
	legacyStrings["smtp_verified_sig"] = config.SMTPSignatureFrom(legacyView.Get)
	writeSettings(legacyStrings)
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	afterLegacyValid := readSettings()
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled"} {
		if afterLegacyValid[key] != "1.0" {
			t.Fatalf("matching string-encoded config cleared %s = %v", key, afterLegacyValid[key])
		}
	}
	// With a stale signature, string-encoded "1.0" switches must be persisted off.
	legacyStale := map[string]any{"smtp_verified_sig": "stale-signature"}
	for k, v := range legacyStrings {
		if k != "smtp_verified_sig" {
			legacyStale[k] = v
		}
	}
	writeSettings(legacyStale)
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	afterLegacyStale := readSettings()
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled"} {
		if afterLegacyStale[key] != float64(0) {
			t.Fatalf("stale signature kept string-encoded %s = %v", key, afterLegacyStale[key])
		}
	}
}
