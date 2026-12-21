package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qingyu-org/Share/internal/database"
	"github.com/qingyu-org/Share/internal/security"
)

func TestResetAdminPasswordSubcommandRotatesSecret(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dataDir, "filecodebox.db")
	db, err := database.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(db); err != nil {
		t.Fatal(err)
	}
	oldSecret := security.GenerateJWTSecret()
	initial, err := json.Marshal(map[string]any{
		"admin_username": "boss",
		"admin_token":    security.HashPassword("old-secret-pw"),
		"jwt_secret":     oldSecret,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO keyvalue (key, value) VALUES ('settings', ?)`, string(initial)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("APP_BASE_DIR", base)
	t.Setenv("DB_PATH", "")
	oldStdin := os.Stdin
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.WriteString("new-secret-pw\nnew-secret-pw\n"); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	os.Stdin = reader
	defer func() {
		os.Stdin = oldStdin
		_ = reader.Close()
	}()

	if code := run([]string{"reset-admin-password"}); code != 0 {
		t.Fatalf("reset command exit code = %d", code)
	}

	db, err = database.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var raw string
	if err := db.QueryRow(`SELECT value FROM keyvalue WHERE key = 'settings'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		t.Fatal(err)
	}
	hash, _ := stored["admin_token"].(string)
	if !security.VerifyPassword("new-secret-pw", hash) {
		t.Fatal("new admin password hash was not stored")
	}
	if security.VerifyPassword("old-secret-pw", hash) {
		t.Fatal("old admin password still verifies")
	}
	newSecret, _ := stored["jwt_secret"].(string)
	if newSecret == oldSecret || !security.IsValidJWTSecret(newSecret) {
		t.Fatal("jwt_secret was not rotated")
	}
	if stored["admin_username"] != "boss" {
		t.Fatalf("admin_username changed: %v", stored["admin_username"])
	}
}

func TestDockerfileEntrypointAllowsResetSubcommandOverride(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, `ENTRYPOINT ["/app/qingyu-share"]`) {
		t.Fatal("Dockerfile ENTRYPOINT must only name the binary")
	}
	if !strings.Contains(text, `CMD ["serve"]`) {
		t.Fatal("Dockerfile CMD must default to serve")
	}
	if strings.Contains(text, `ENTRYPOINT ["/app/qingyu-share", "serve"]`) {
		t.Fatal("ENTRYPOINT with fixed serve prevents reset-admin subcommand")
	}
}
