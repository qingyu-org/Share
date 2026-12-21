// Package database opens the SQLite file with production pragmas and applies
// an idempotent schema that is byte-for-byte compatible with the legacy
// Tortoise migrations, so swapping the Docker image migrates in place.
package database

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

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
    expired_count INTEGER NOT NULL DEFAULT -1,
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

CREATE TABLE IF NOT EXISTS access_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    kind VARCHAR(24) NOT NULL,
    user_id INTEGER,
    username VARCHAR(64),
    file_code VARCHAR(255),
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
`

const baselineIndexes = `
CREATE INDEX IF NOT EXISTS idx_filecodes_code_1c7ee7 ON filecodes (code);
CREATE INDEX IF NOT EXISTS idx_filecodes_expired_at ON filecodes (expired_at);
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
CREATE INDEX IF NOT EXISTS idx_access_logs_ip ON access_logs (ip);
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
`

// columnUpgrades are additive columns introduced by later Python migrations;
// they are applied only when missing so existing databases migrate in place.
var columnUpgrades = []struct{ table, column, ddl string }{
	{"filecodes", "file_hash", "ALTER TABLE filecodes ADD COLUMN file_hash VARCHAR(128)"},
	{"filecodes", "ref_cnt", "ALTER TABLE filecodes ADD COLUMN ref_cnt INTEGER NOT NULL DEFAULT 1"},
	{"filecodes", "is_chunked", "ALTER TABLE filecodes ADD COLUMN is_chunked BOOL NOT NULL DEFAULT 0"},
	{"filecodes", "upload_id", "ALTER TABLE filecodes ADD COLUMN upload_id VARCHAR(128)"},
	{"filecodes", "owner_id", "ALTER TABLE filecodes ADD COLUMN owner_id INTEGER"},
	{"uploadchunk", "save_path", "ALTER TABLE uploadchunk ADD COLUMN save_path VARCHAR(512) NULL"},
	{"uploadchunk", "owner_id", "ALTER TABLE uploadchunk ADD COLUMN owner_id INTEGER"},
	{"presignuploadsession", "owner_id", "ALTER TABLE presignuploadsession ADD COLUMN owner_id INTEGER"},
	{"storagereservation", "owner_id", "ALTER TABLE storagereservation ADD COLUMN owner_id INTEGER"},
	{"app_users", "failed_login_count", "ALTER TABLE app_users ADD COLUMN failed_login_count INTEGER NOT NULL DEFAULT 0"},
	{"app_users", "locked_until", "ALTER TABLE app_users ADD COLUMN locked_until DATETIME"},
	{"app_users", "download_bytes_limit", "ALTER TABLE app_users ADD COLUMN download_bytes_limit BIGINT"},
	{"app_users", "storage_bytes_limit", "ALTER TABLE app_users ADD COLUMN storage_bytes_limit BIGINT"},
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
	for _, name := range legacyMigrations {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO migrates (migration_file) VALUES (?)`, name); err != nil {
			return err
		}
	}
	for _, name := range []string{"go_001_baseline_schema", "go_002_settings_snake_case"} {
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

// DBPathFromEnv resolves the SQLite path used by the deployment.
func DBPathFromEnv() string {
	if p := strings.TrimSpace(os.Getenv("DB_PATH")); p != "" {
		return p
	}
	return filepath.Join("data", "filecodebox.db")
}

// EscapeDSNPath is a helper for tests building file DSNs.
func EscapeDSNPath(p string) string { return url.PathEscape(filepath.ToSlash(p)) }
