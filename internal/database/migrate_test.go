package database

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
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
INSERT INTO keyvalue (key, value) VALUES ('settings', '{"adminToken":"old","uploadSize":123,"themesSelect":"themes/2024","customKey":1}');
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
	if err := db.QueryRow(`SELECT code, size, ref_cnt FROM filecodes WHERE code = 'legacy'`).Scan(&code, &size, &refCnt); err != nil || code != "legacy" || size != 42 || refCnt != 1 {
		t.Fatalf("legacy file row lost: %q %d ref_cnt=%d %v", code, size, refCnt, err)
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
	// Additive columns created.
	for _, col := range []struct{ table, name string }{
		{"filecodes", "file_hash"}, {"filecodes", "ref_cnt"}, {"filecodes", "is_chunked"}, {"filecodes", "upload_id"},
		{"filecodes", "owner_id"}, {"uploadchunk", "save_path"}, {"uploadchunk", "owner_id"},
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
