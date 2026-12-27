// Package database opens the SQLite file with production pragmas and applies
// an idempotent schema that is byte-for-byte compatible with the legacy
// Tortoise migrations, so swapping the Docker image migrates in place.
package database

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/logger"

	_ "modernc.org/sqlite"
	_ "time/tzdata"
)

// Open opens (creating parent directories) the SQLite database with WAL and
// busy timeout settings matching the Python deployment.
func Open(path string) (*sql.DB, error) {
	if path == "" {
		return nil, fmt.Errorf("database path is empty")
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if dir := filepath.Dir(path); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create database directory: %w", err)
			}
		}
	}
	dsn := path
	if path == ":memory:" {
		dsn = "file:filecodebox?mode=memory&cache=shared"
	} else if !strings.HasPrefix(path, "file:") {
		dsn = "file:" + filepath.ToSlash(path)
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	dsn += sep + "_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-8000)&_pragma=foreign_keys(ON)&_txlock=immediate&_timezone=Asia/Shanghai"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if path == ":memory:" {
		db.SetMaxOpenConns(1)
	} else {
		db.SetMaxOpenConns(8)
	}
	db.SetMaxIdleConns(4)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	for _, pragma := range []string{
		"PRAGMA busy_timeout = 10000",
		"PRAGMA journal_mode = WAL",
		"PRAGMA synchronous = NORMAL",
		"PRAGMA temp_store = MEMORY",
		"PRAGMA cache_size = -8000",
	} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("apply %s: %w", pragma, err)
		}
	}
	return db, nil
}

const baselineSchema = `
CREATE TABLE IF NOT EXISTS filecodes (
    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
    code VARCHAR(255) NOT NULL UNIQUE,
    prefix VARCHAR(255) NOT NULL DEFAULT '',
    suffix VARCHAR(255) NOT NULL DEFAULT '',
    uuid_file_name VARCHAR(255),
    file_path VARCHAR(255),
    owner_id INTEGER,
    size BIGINT NOT NULL DEFAULT 0,
    text TEXT,
    expired_at TIMESTAMP,
    hard_expire_at TIMESTAMP,
    expired_count INTEGER NOT NULL DEFAULT 20,
    used_count INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    file_hash VARCHAR(64),
    ref_cnt INTEGER NOT NULL DEFAULT 1,
    is_chunked BOOL NOT NULL DEFAULT 0,
    upload_id VARCHAR(36)
);

CREATE TABLE IF NOT EXISTS keyvalue (
    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
    key VARCHAR(255) NOT NULL UNIQUE,
    value JSON,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS uploadchunk (
    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
    upload_id VARCHAR(36) NOT NULL,
    chunk_index INTEGER NOT NULL,
    chunk_hash VARCHAR(64) NOT NULL,
    total_chunks INTEGER NOT NULL,
    file_size BIGINT NOT NULL,
    chunk_size INTEGER NOT NULL,
    file_name VARCHAR(255) NOT NULL,
    save_path VARCHAR(512),
    owner_id INTEGER,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    completed BOOL NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS presignuploadsession (
    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
    upload_id VARCHAR(36) NOT NULL UNIQUE,
    file_name VARCHAR(255) NOT NULL,
    file_size BIGINT NOT NULL,
    save_path VARCHAR(512) NOT NULL,
    mode VARCHAR(10) NOT NULL,
    owner_id INTEGER,
    expire_value INTEGER NOT NULL DEFAULT 1,
    expire_style VARCHAR(20) NOT NULL DEFAULT 'day',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS storagereservation (
    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
    token VARCHAR(64) NOT NULL UNIQUE,
    size BIGINT NOT NULL,
    expires_at TIMESTAMP NOT NULL,
    owner_id INTEGER
);

CREATE TABLE IF NOT EXISTS app_users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    username VARCHAR(64) NOT NULL UNIQUE,
    email VARCHAR(255),
    avatar VARCHAR(500),
    password_hash VARCHAR(255),
    role VARCHAR(16) NOT NULL DEFAULT 'user',
    status VARCHAR(16) NOT NULL DEFAULT 'active',
    must_change_password INTEGER NOT NULL DEFAULT 0,
    expire_at DATETIME,
    daily_upload_bytes BIGINT,
    daily_download_bytes BIGINT,
    daily_upload_count INTEGER,
    daily_download_count INTEGER,
    download_bytes_limit BIGINT,
    storage_bytes_limit BIGINT,
    upload_bytes_total BIGINT NOT NULL DEFAULT 0,
    download_bytes_total BIGINT NOT NULL DEFAULT 0,
    upload_count_total BIGINT NOT NULL DEFAULT 0,
    download_count_total BIGINT NOT NULL DEFAULT 0,
    token_version INTEGER NOT NULL DEFAULT 0,
    failed_login_count INTEGER NOT NULL DEFAULT 0,
    locked_until DATETIME,
    last_renew_at DATETIME,
    remark VARCHAR(500),
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    last_login_at DATETIME,
    last_login_ip VARCHAR(64),
    last_login_region VARCHAR(255),
    register_ip VARCHAR(64),
    register_region VARCHAR(255)
);

CREATE TABLE IF NOT EXISTS daily_usage (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL,
    day DATE NOT NULL,
    upload_bytes BIGINT NOT NULL DEFAULT 0,
    download_bytes BIGINT NOT NULL DEFAULT 0,
    upload_count INTEGER NOT NULL DEFAULT 0,
    download_count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS usage_totals (
    user_id INTEGER PRIMARY KEY,
    upload_bytes BIGINT NOT NULL DEFAULT 0,
    download_bytes BIGINT NOT NULL DEFAULT 0,
    upload_count INTEGER NOT NULL DEFAULT 0,
    download_count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS guest_daily_usage (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    ip VARCHAR(128) NOT NULL,
    day DATE NOT NULL,
    upload_bytes BIGINT NOT NULL DEFAULT 0,
    download_bytes BIGINT NOT NULL DEFAULT 0,
    upload_count INTEGER NOT NULL DEFAULT 0,
    download_count INTEGER NOT NULL DEFAULT 0,
    UNIQUE(ip, day)
);

CREATE TABLE IF NOT EXISTS access_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    kind VARCHAR(24) NOT NULL,
    user_id INTEGER,
    username VARCHAR(64),
    file_code VARCHAR(255),
    file_id INTEGER,
    file_name VARCHAR(255),
    file_size BIGINT NOT NULL DEFAULT 0,
    file_type VARCHAR(32),
    ip VARCHAR(64),
    region VARCHAR(255),
    user_agent VARCHAR(255),
    status VARCHAR(16) NOT NULL DEFAULT 'ok',
    detail VARCHAR(1000),
    created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS email_codes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    email VARCHAR(255) NOT NULL,
    code_hash VARCHAR(128) NOT NULL,
    purpose VARCHAR(24) NOT NULL DEFAULT 'register',
    expires_at DATETIME NOT NULL,
    used INTEGER NOT NULL DEFAULT 0,
    attempts INTEGER NOT NULL DEFAULT 0,
    ip VARCHAR(64),
    created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS oauth_providers (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    slug VARCHAR(32) NOT NULL UNIQUE,
    name VARCHAR(64) NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 0,
    client_id VARCHAR(255) NOT NULL DEFAULT '',
    client_secret VARCHAR(512) NOT NULL DEFAULT '',
    auth_url VARCHAR(512) NOT NULL DEFAULT '',
    token_url VARCHAR(512) NOT NULL DEFAULT '',
    userinfo_url VARCHAR(512) NOT NULL DEFAULT '',
    scopes VARCHAR(255) NOT NULL DEFAULT 'openid profile email',
    id_field VARCHAR(64) NOT NULL DEFAULT 'sub',
    email_field VARCHAR(64) NOT NULL DEFAULT 'email',
    name_field VARCHAR(64) NOT NULL DEFAULT 'name',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS oauth_accounts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    provider_id INTEGER NOT NULL,
    subject VARCHAR(255) NOT NULL,
    user_id INTEGER NOT NULL,
    email VARCHAR(255),
    created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS oauth_states (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    state VARCHAR(128) NOT NULL UNIQUE,
    provider_id INTEGER NOT NULL,
    mode VARCHAR(16) NOT NULL DEFAULT 'login',
    user_id INTEGER,
    expires_at DATETIME NOT NULL,
    created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS auth_tickets (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    ticket_hash VARCHAR(128) NOT NULL UNIQUE,
    user_id INTEGER NOT NULL,
    expires_at DATETIME NOT NULL,
    used INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS ip_failures (
    ip VARCHAR(128) NOT NULL PRIMARY KEY,
    failure_count INTEGER NOT NULL DEFAULT 0,
    window_started_at DATETIME,
    last_failure_at DATETIME,
    updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS ip_blacklist (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    ip VARCHAR(128) NOT NULL UNIQUE,
    reason VARCHAR(500) NOT NULL DEFAULT '',
    source VARCHAR(16) NOT NULL DEFAULT 'auto',
    failure_count INTEGER NOT NULL DEFAULT 0,
    expires_at DATETIME,
    created_by VARCHAR(64),
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);
`

const baselineIndexes = `
CREATE INDEX IF NOT EXISTS idx_filecodes_code_1c7ee7 ON filecodes (code);
CREATE INDEX IF NOT EXISTS idx_filecodes_expired_at ON filecodes (expired_at);
CREATE INDEX IF NOT EXISTS idx_filecodes_hard_expire_at ON filecodes (hard_expire_at);
CREATE INDEX IF NOT EXISTS idx_filecodes_created_at ON filecodes (created_at);
CREATE INDEX IF NOT EXISTS idx_filecodes_owner_id ON filecodes (owner_id);
CREATE INDEX IF NOT EXISTS idx_filecodes_hash_size ON filecodes (file_hash, size);
CREATE INDEX IF NOT EXISTS idx_filecodes_object ON filecodes (file_path, uuid_file_name);
CREATE INDEX IF NOT EXISTS idx_keyvalue_key_eab890 ON keyvalue (key);
CREATE INDEX IF NOT EXISTS idx_uploadchunk_upload_chunk ON uploadchunk (upload_id, chunk_index);
CREATE INDEX IF NOT EXISTS idx_uploadchunk_owner_id ON uploadchunk (owner_id);
CREATE INDEX IF NOT EXISTS idx_presignuploadsession_upload_id ON presignuploadsession (upload_id);
CREATE INDEX IF NOT EXISTS idx_presign_owner_id ON presignuploadsession (owner_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_storagereservation_token ON storagereservation (token);
CREATE INDEX IF NOT EXISTS idx_storagereservation_expires_at ON storagereservation (expires_at);
CREATE INDEX IF NOT EXISTS idx_storagereservation_owner_id ON storagereservation (owner_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_app_users_email_unique ON app_users (email);
CREATE INDEX IF NOT EXISTS idx_app_users_role ON app_users (role);
CREATE INDEX IF NOT EXISTS idx_app_users_status ON app_users (status);
CREATE INDEX IF NOT EXISTS idx_app_users_expire_at ON app_users (expire_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_daily_usage_user_day ON daily_usage (user_id, day);
CREATE INDEX IF NOT EXISTS idx_daily_usage_day ON daily_usage (day);
CREATE INDEX IF NOT EXISTS idx_access_logs_created_at ON access_logs (created_at);
CREATE INDEX IF NOT EXISTS idx_access_logs_kind ON access_logs (kind);
CREATE INDEX IF NOT EXISTS idx_access_logs_user_id ON access_logs (user_id);
CREATE INDEX IF NOT EXISTS idx_access_logs_username ON access_logs (username);
CREATE INDEX IF NOT EXISTS idx_access_logs_file_code ON access_logs (file_code);
CREATE INDEX IF NOT EXISTS idx_access_logs_file_id ON access_logs (file_id);
CREATE INDEX IF NOT EXISTS idx_access_logs_ip ON access_logs (ip);
CREATE INDEX IF NOT EXISTS idx_guest_daily_usage_day ON guest_daily_usage (day);
CREATE INDEX IF NOT EXISTS idx_email_codes_email ON email_codes (email);
CREATE INDEX IF NOT EXISTS idx_email_codes_purpose ON email_codes (purpose);
CREATE INDEX IF NOT EXISTS idx_email_codes_expires_at ON email_codes (expires_at);
CREATE INDEX IF NOT EXISTS idx_oauth_providers_slug ON oauth_providers (slug);
CREATE UNIQUE INDEX IF NOT EXISTS idx_oauth_accounts_provider_subject ON oauth_accounts (provider_id, subject);
CREATE INDEX IF NOT EXISTS idx_oauth_accounts_user_id ON oauth_accounts (user_id);
CREATE INDEX IF NOT EXISTS idx_oauth_states_state ON oauth_states (state);
CREATE INDEX IF NOT EXISTS idx_oauth_states_expires_at ON oauth_states (expires_at);
CREATE INDEX IF NOT EXISTS idx_auth_tickets_hash ON auth_tickets (ticket_hash);
CREATE INDEX IF NOT EXISTS idx_auth_tickets_expires_at ON auth_tickets (expires_at);
CREATE INDEX IF NOT EXISTS idx_ip_blacklist_expires_at ON ip_blacklist (expires_at);
CREATE INDEX IF NOT EXISTS idx_ip_blacklist_source ON ip_blacklist (source);
CREATE INDEX IF NOT EXISTS idx_ip_failures_updated_at ON ip_failures (updated_at);
`

// columnUpgrades are additive columns introduced by later Python migrations;
// they are applied only when missing so existing databases migrate in place.
var columnUpgrades = []struct{ table, column, ddl string }{
	{"filecodes", "file_hash", "ALTER TABLE filecodes ADD COLUMN file_hash VARCHAR(128)"},
	{"filecodes", "ref_cnt", "ALTER TABLE filecodes ADD COLUMN ref_cnt INTEGER NOT NULL DEFAULT 1"},
	{"filecodes", "is_chunked", "ALTER TABLE filecodes ADD COLUMN is_chunked BOOL NOT NULL DEFAULT 0"},
	{"filecodes", "upload_id", "ALTER TABLE filecodes ADD COLUMN upload_id VARCHAR(128)"},
	{"filecodes", "owner_id", "ALTER TABLE filecodes ADD COLUMN owner_id INTEGER"},
	{"filecodes", "hard_expire_at", "ALTER TABLE filecodes ADD COLUMN hard_expire_at TIMESTAMP"},
	{"access_logs", "file_id", "ALTER TABLE access_logs ADD COLUMN file_id INTEGER"},
	{"uploadchunk", "save_path", "ALTER TABLE uploadchunk ADD COLUMN save_path VARCHAR(512) NULL"},
	{"uploadchunk", "owner_id", "ALTER TABLE uploadchunk ADD COLUMN owner_id INTEGER"},
	{"presignuploadsession", "owner_id", "ALTER TABLE presignuploadsession ADD COLUMN owner_id INTEGER"},
	{"storagereservation", "owner_id", "ALTER TABLE storagereservation ADD COLUMN owner_id INTEGER"},
	{"app_users", "failed_login_count", "ALTER TABLE app_users ADD COLUMN failed_login_count INTEGER NOT NULL DEFAULT 0"},
	{"app_users", "locked_until", "ALTER TABLE app_users ADD COLUMN locked_until DATETIME"},
	{"app_users", "download_bytes_limit", "ALTER TABLE app_users ADD COLUMN download_bytes_limit BIGINT"},
	{"app_users", "storage_bytes_limit", "ALTER TABLE app_users ADD COLUMN storage_bytes_limit BIGINT"},
	{"app_users", "last_renew_at", "ALTER TABLE app_users ADD COLUMN last_renew_at DATETIME"},
	{"app_users", "avatar", "ALTER TABLE app_users ADD COLUMN avatar VARCHAR(500)"},
}

var legacyMigrations = []string{
	"migrations_001.py", "migrations_002.py", "migrations_003.py", "migrations_004.py",
	"migrations_005.py", "migrations_006.py", "migrations_007.py", "migrations_008.py",
	"migrations_009.py", "migrations_010.py", "migrations_011.py", "migrations_012.py",
}

// Migrate applies the baseline schema, additive column upgrades, legacy
// settings key normalization and registers migration names in `migrates`.
func Migrate(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS migrates (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		migration_file VARCHAR(255) NOT NULL UNIQUE,
		executed_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	)`); err != nil {
		return fmt.Errorf("create migrates table: %w", err)
	}
	if _, err := tx.Exec(baselineSchema); err != nil {
		return fmt.Errorf("apply baseline schema: %w", err)
	}
	for _, up := range columnUpgrades {
		exists, err := columnExists(tx, up.table, up.column)
		if err != nil {
			return err
		}
		if !exists {
			if _, err := tx.Exec(up.ddl); err != nil {
				return fmt.Errorf("upgrade %s.%s: %w", up.table, up.column, err)
			}
		}
	}
	if _, err := tx.Exec(baselineIndexes); err != nil {
		return fmt.Errorf("apply baseline indexes: %w", err)
	}
	if err := migrateSettingsKeys(tx); err != nil {
		return err
	}
	if err := normalizeHardPolicyData(tx); err != nil {
		return err
	}
	if err := expireLegacyLocalRefs(tx); err != nil {
		return err
	}
	for _, name := range legacyMigrations {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO migrates (migration_file) VALUES (?)`, name); err != nil {
			return err
		}
	}
	for _, name := range []string{"go_001_baseline_schema", "go_002_settings_snake_case", "go_003_hard_policy_and_ip_guard", "go_004_retire_local_file_sharing"} {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO migrates (migration_file) VALUES (?)`, name); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func columnExists(tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, fmt.Errorf("inspect %s: %w", table, err)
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

var keyRenames = map[string]string{
	"adminSessionExpire": "admin_session_expire",
	"enableChunk":        "enable_chunk",
	"errorCount":         "error_count",
	"errorMinute":        "error_minute",
	"expireStyle":        "expire_style",
	"loginCount":         "login_count",
	"loginMinute":        "login_minute",
	"openUpload":         "open_upload",
	"robotsText":         "robots_text",
	"serverHost":         "server_host",
	"serverPort":         "server_port",
	"serverWorkers":      "server_workers",
	"showAdminAddr":      "show_admin_addr",
	"storageLimit":       "storage_limit",
	"themesChoices":      "themes_choices",
	"themesSelect":       "themes_select",
	"trustedProxies":     "trusted_proxies",
	"uploadCount":        "upload_count",
	"uploadMinute":       "upload_minute",
	"uploadSize":         "upload_size",
}

func migrateSettingsKeys(tx *sql.Tx) error {
	type row struct {
		id    int64
		value any
	}
	updates, err := func() ([]row, error) {
		rows, err := tx.Query(`SELECT id, value FROM keyvalue WHERE key = 'settings'`)
		if err != nil {
			return nil, fmt.Errorf("read settings for key migration: %w", err)
		}
		defer rows.Close()
		var updates []row
		for rows.Next() {
			var id int64
			var raw any
			if err := rows.Scan(&id, &raw); err != nil {
				return nil, err
			}
			value := raw
			switch v := raw.(type) {
			case []byte:
				var parsed any
				if json.Unmarshal(v, &parsed) == nil {
					value = parsed
				}
			case string:
				var parsed any
				if json.Unmarshal([]byte(v), &parsed) == nil {
					value = parsed
				}
			}
			m, ok := value.(map[string]any)
			if !ok {
				continue
			}
			renamed := make(map[string]any, len(m))
			legacyKeys := make([]string, 0)
			for k, v := range m {
				if _, legacy := keyRenames[k]; legacy {
					legacyKeys = append(legacyKeys, k)
					continue
				}
				renamed[k] = v
			}
			sort.Strings(legacyKeys)
			changed := len(legacyKeys) > 0
			for _, k := range legacyKeys {
				canonical := keyRenames[k]
				// Canonical keys always take precedence over legacy aliases.
				if _, exists := m[canonical]; exists {
					continue
				}
				if _, exists := renamed[canonical]; exists {
					continue
				}
				renamed[canonical] = m[k]
			}
			if changed {
				updates = append(updates, row{id: id, value: renamed})
			}
		}
		return updates, rows.Err()
	}()
	if err != nil {
		return err
	}
	for _, u := range updates {
		payload, err := json.Marshal(u.value)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE keyvalue SET value = ? WHERE id = ?`, string(payload), u.id); err != nil {
			return fmt.Errorf("update settings keys: %w", err)
		}
	}
	return nil
}

// normalizeHardPolicyData migrates legacy unlimited/permanent share values in
// place. It is idempotent and only ever tightens legacy shares: active shares
// must keep a finite expiry and a finite remaining download counter. User
// accounts are permanent, so legacy account-expiry timestamps are cleared.
func normalizeHardPolicyData(tx *sql.Tx) error {
	now := time.Now().In(time.FixedZone("CST", 8*3600))
	fallbackExpiry := now.Add(time.Duration(config.DefaultMaxSaveSeconds) * time.Second).Format("2006-01-02 15:04:05.999999")

	// Legacy time-limited rows used -1 as an unlimited-download sentinel. Give
	// them a bounded remaining count instead, and make sure nothing has a NULL
	// expiry time or survives past the hard count / holding caps.
	if _, err := tx.Exec(`UPDATE filecodes SET expired_count = ? WHERE expired_count < 0`, config.DefaultShareDownloads); err != nil {
		return fmt.Errorf("normalize filecodes expired_count: %w", err)
	}
	if _, err := tx.Exec(`UPDATE filecodes SET expired_at = ? WHERE expired_at IS NULL`, fallbackExpiry); err != nil {
		return fmt.Errorf("normalize filecodes expired_at: %w", err)
	}
	if _, err := tx.Exec(`UPDATE filecodes SET expired_count = ? WHERE expired_count > ?`, config.MaxShareDownloads, config.MaxShareDownloads); err != nil {
		return fmt.Errorf("clamp filecodes expired_count: %w", err)
	}
	if err := clampLegacyShareExpiry(tx); err != nil {
		return err
	}
	// Accounts are permanent; clear legacy expiry/renewal timestamps so old
	// installations do not carry a stale account-expiry concept forward.
	if _, err := tx.Exec(`UPDATE app_users SET expire_at = NULL, last_renew_at = NULL WHERE expire_at IS NOT NULL OR last_renew_at IS NOT NULL`); err != nil {
		return fmt.Errorf("clear legacy app_users expire_at: %w", err)
	}

	return normalizePolicySettingsTx(tx)
}

// expireLegacyLocalRefs keeps historical local-file-reference rows for audit
// but makes them immediately unusable after local-file sharing was removed.
func expireLegacyLocalRefs(tx *sql.Tx) error {
	now := time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04:05.999999")
	res, err := tx.Exec(`UPDATE filecodes SET expired_count = 0, expired_at = ?
		WHERE file_path = 'local-ref' AND (expired_count != 0 OR expired_at IS NULL OR expired_at > ?)`, now, now)
	if err != nil {
		return fmt.Errorf("retire legacy local-ref shares: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		logger.Warnf("已将 %d 条旧版本地文件分享标记为过期并保留审计记录", n)
	}
	return nil
}

func clampLegacyShareExpiry(tx *sql.Tx) error {
	type expiryUpdate struct {
		id        int64
		expiredAt string
		hardAt    string
	}
	updates := []expiryUpdate{}
	err := func() error {
		// Only legacy rows predating hard_expire_at are normalized here. New
		// rows already carry an explicit hard ceiling and their expiry may
		// legitimately exceed the old 30-day legacy cap (e.g. 60 days).
		rows, err := tx.Query(`SELECT id, created_at, expired_at FROM filecodes
			WHERE expired_at IS NOT NULL AND hard_expire_at IS NULL`)
		if err != nil {
			return fmt.Errorf("read filecodes expiry for normalization: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var createdRaw, expiredRaw any
			if err := rows.Scan(&id, &createdRaw, &expiredRaw); err != nil {
				return err
			}
			created, okCreated := parsePolicyTime(createdRaw)
			expired, okExpired := parsePolicyTime(expiredRaw)
			if !okCreated || !okExpired {
				continue
			}
			legacyCap := created.Add(time.Duration(config.MaxSaveSecondsHard) * time.Second)
			if expired.After(legacyCap) {
				expired = legacyCap
			}
			updates = append(updates, expiryUpdate{
				id:        id,
				expiredAt: expired.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04:05.999999"),
				hardAt:    legacyCap.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04:05.999999"),
			})
		}
		return rows.Err()
	}()
	if err != nil {
		return err
	}
	for _, u := range updates {
		if _, err := tx.Exec(`UPDATE filecodes SET expired_at = ?, hard_expire_at = ? WHERE id = ?`, u.expiredAt, u.hardAt, u.id); err != nil {
			return fmt.Errorf("clamp filecodes expired_at: %w", err)
		}
	}
	return nil
}

func parsePolicyTime(raw any) (time.Time, bool) {
	cst := time.FixedZone("CST", 8*3600)
	switch v := raw.(type) {
	case time.Time:
		if v.IsZero() {
			return time.Time{}, false
		}
		return v.In(cst), true
	case []byte:
		return parsePolicyTimeText(string(v), cst)
	case string:
		return parsePolicyTimeText(v, cst)
	}
	return time.Time{}, false
}

func parsePolicyTimeText(raw string, loc *time.Location) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02T15:04:05.999999999Z07:00",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		time.RFC3339Nano,
		time.RFC3339,
	} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return t.In(loc), true
		}
	}
	return time.Time{}, false
}

type policySettingsUpdate struct {
	id    int64
	value map[string]any
}

func normalizePolicySettingsTx(tx *sql.Tx) error {
	updates, err := readPolicySettingsUpdates(tx)
	if err != nil {
		return err
	}
	for _, u := range updates {
		payload, err := json.Marshal(u.value)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE keyvalue SET value = ? WHERE id = ?`, string(payload), u.id); err != nil {
			return fmt.Errorf("update policy settings: %w", err)
		}
	}
	return nil
}

func readPolicySettingsUpdates(tx *sql.Tx) ([]policySettingsUpdate, error) {
	rows, err := tx.Query(`SELECT id, value FROM keyvalue WHERE key = 'settings'`)
	if err != nil {
		return nil, fmt.Errorf("read settings for policy normalization: %w", err)
	}
	defer rows.Close()
	var updates []policySettingsUpdate
	for rows.Next() {
		var id int64
		var raw any
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		value := raw
		switch v := raw.(type) {
		case []byte:
			var parsed any
			if json.Unmarshal(v, &parsed) == nil {
				value = parsed
			}
		case string:
			var parsed any
			if json.Unmarshal([]byte(v), &parsed) == nil {
				value = parsed
			}
		}
		m, ok := value.(map[string]any)
		if !ok {
			continue
		}
		changed := false
		allowedStyles := map[string]bool{"day": true, "hour": true, "minute": true, "count": true}
		if styles, ok := m["expire_style"].([]any); ok {
			filtered := make([]any, 0, len(styles))
			for _, item := range styles {
				style := fmt.Sprint(item)
				if allowedStyles[style] {
					filtered = append(filtered, style)
				}
			}
			if len(filtered) == 0 {
				filtered = []any{"day", "hour", "minute", "count"}
			}
			if fmt.Sprint(styles) != fmt.Sprint(filtered) {
				m["expire_style"] = filtered
				changed = true
			}
		}
		allowedList := []string{"day", "hour", "minute", "count"}
		if styles, ok := m["expire_style"].([]any); ok && len(styles) > 0 {
			allowedList = make([]string, 0, len(styles))
			for _, item := range styles {
				allowedList = append(allowedList, fmt.Sprint(item))
			}
		}
		if raw, exists := m["default_expire_style"]; exists {
			style := strings.TrimSpace(fmt.Sprint(raw))
			valid := false
			for _, allowed := range allowedList {
				if style == allowed {
					valid = true
					break
				}
			}
			if !valid {
				m["default_expire_style"] = allowedList[0]
				changed = true
			}
		}
		intClamp := func(key string, min, max int64, fallback int64) {
			raw, exists := m[key]
			if !exists {
				return
			}
			n, ok := numberFromAny(raw)
			if !ok {
				return
			}
			if n < min || n > max {
				m[key] = fallback
				changed = true
			}
		}
		intClamp("max_expire_count", 1, config.MaxShareDownloads, config.MaxShareDownloads)
		intClamp("default_download_limit", 1, config.MaxShareDownloads, config.DefaultShareDownloads)
		intClamp("default_expire_value", 1, config.DefaultExpireValueMax, 1)
		intClamp("file_renew_days", 1, config.FileRenewDaysMax, config.FileRenewDaysDefault)
		intClamp("max_save_seconds", 3600, config.MaxSaveSecondsHard, config.DefaultMaxSaveSeconds)
		intClamp("storage_hard_days", 1, config.StorageHardDaysMax, config.StorageHardDaysDefault)
		intClamp("chunk_expire_hours", 1, config.ChunkExpireHoursMax, config.ChunkExpireHoursDefault)
		intClamp("error_count", 1, config.RateLimitCountMax, 10)
		intClamp("error_minute", 1, config.RateLimitWindowMax, 1)
		intClamp("login_count", 1, config.RateLimitCountMax, 5)
		intClamp("login_minute", 1, config.RateLimitWindowMax, 15)
		intClamp("register_count", 1, config.RateLimitCountMax, 5)
		intClamp("register_minute", 1, config.RateLimitWindowMax, 60)
		intClamp("upload_count", 1, config.RateLimitCountMax, 10)
		intClamp("upload_minute", 1, config.RateLimitWindowMax, 1)
		intClamp("user_session_expire_days", 1, config.UserSessionExpireMaxDays, config.UserSessionExpireDefault)
		intClamp("admin_session_expire", config.AdminSessionExpireMin, config.AdminSessionExpireMax, config.AdminSessionExpireDefault)
		intClamp("ip_blacklist_threshold", 3, 100, 10)
		intClamp("ip_blacklist_window_minutes", 1, 1440, 10)
		intClamp("ip_blacklist_duration_minutes", 1, 10080, 60)
		maxSave := int64(config.DefaultMaxSaveSeconds)
		if n, ok := numberFromAny(m["max_save_seconds"]); ok && n > 0 {
			maxSave = n
		}
		maxCount := int64(config.MaxShareDownloads)
		if n, ok := numberFromAny(m["max_expire_count"]); ok && n > 0 {
			maxCount = n
		}
		maxSaveDays := (maxSave + 86399) / 86400
		hardDays := int64(config.StorageHardDaysDefault)
		if n, ok := numberFromAny(m["storage_hard_days"]); ok && n > 0 {
			hardDays = n
		}
		if maxSaveDays > 0 && hardDays < maxSaveDays {
			hardDays = maxSaveDays
			m["storage_hard_days"] = hardDays
			changed = true
		}
		if n, ok := numberFromAny(m["file_renew_days"]); ok && n > hardDays {
			m["file_renew_days"] = hardDays
			changed = true
		}
		effectiveStyles := []string{"day", "hour", "minute", "count"}
		if styles, ok := m["expire_style"].([]any); ok && len(styles) > 0 {
			effectiveStyles = make([]string, 0, len(styles))
			for _, item := range styles {
				effectiveStyles = append(effectiveStyles, fmt.Sprint(item))
			}
		}
		requestedStyle := strings.TrimSpace(fmt.Sprint(m["default_expire_style"]))
		requestedValue := int64(1)
		if n, ok := numberFromAny(m["default_expire_value"]); ok {
			requestedValue = n
		}
		if style, value, ok := config.NormalizeDefaultExpire(effectiveStyles, maxSave, maxCount, requestedStyle, requestedValue); ok {
			if strings.TrimSpace(fmt.Sprint(m["default_expire_style"])) != style {
				m["default_expire_style"] = style
				changed = true
			}
			if n, exists := numberFromAny(m["default_expire_value"]); !exists || n != value {
				m["default_expire_value"] = value
				changed = true
			}
		}
		// Accounts are permanent; drop retired account-validity settings.
		for _, obsolete := range []string{"max_user_valid_days", "default_user_valid_days", "renew_days", "renew_window_days", "renew_cooldown_hours"} {
			if _, exists := m[obsolete]; exists {
				delete(m, obsolete)
				changed = true
			}
		}
		// Email-based login/registration/code login can only stay enabled while
		// SMTP is configured and its saved verification signature matches the
		// current transport settings exactly. Build a merged Settings view and
		// reuse the runtime helpers so legacy string/float boolean encodings are
		// interpreted identically at migration and request time.
		policySettings := config.NewSettings(m)
		savedSig := strings.TrimSpace(policySettings.String("smtp_verified_sig"))
		smtpVerified := policySettings.SMTPConfigured() && savedSig != "" &&
			savedSig == config.SMTPSignatureFrom(policySettings.Get)
		if !smtpVerified {
			for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled"} {
				if policySettings.Bool(key) {
					m[key] = 0
					changed = true
				}
			}
		}
		if changed {
			updates = append(updates, policySettingsUpdate{id: id, value: m})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return updates, nil
}

func numberFromAny(v any) (int64, bool) {
	switch t := v.(type) {
	case int:
		return int64(t), true
	case int64:
		return t, true
	case float64:
		if t != math.Trunc(t) {
			return 0, false
		}
		return int64(t), true
	case json.Number:
		n, err := t.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		return n, err == nil
	}
	return 0, false
}

// DBPathFromEnv resolves the SQLite path used by the deployment.
func DBPathFromEnv() string {
	if p := strings.TrimSpace(os.Getenv("DB_PATH")); p != "" {
		return p
	}
	return filepath.Join("data", "filecodebox.db")
}

// EscapeDSNPath is a helper for tests building file DSNs.
func EscapeDSNPath(p string) string { return url.PathEscape(filepath.ToSlash(p)) }
