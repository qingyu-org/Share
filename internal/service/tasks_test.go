package service

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/database"
	"github.com/qingyu-org/Share/internal/repo"
)

func newTaskTestApp(t *testing.T) *App {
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
	return NewApp(db, config.NewSettings(nil), "test", base, dataRoot)
}

func writeStoredFile(t *testing.T, app *App, rel string, content []byte) string {
	t.Helper()
	abs := filepath.Join(app.DataRoot, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, content, 0o644); err != nil {
		t.Fatal(err)
	}
	return abs
}

func insertStoredFileCode(t *testing.T, app *App, code, filePath, uuid string, expiredAt time.Time) {
	t.Helper()
	_, err := app.Store.DB.Exec(`INSERT INTO filecodes
		(code, prefix, suffix, uuid_file_name, file_path, size, expired_at, expired_count, used_count, created_at)
		VALUES (?, 'p', '.bin', ?, ?, ?, ?, 10, 0, ?)`,
		code, uuid, filePath, int64(10), repo.FormatDB(expiredAt), repo.FormatDB(repo.Now()))
	if err != nil {
		t.Fatalf("insert filecode %s: %v", code, err)
	}
}

func insertReservation(t *testing.T, app *App, token string, expiresAt time.Time) {
	t.Helper()
	_, err := app.Store.DB.Exec(`INSERT INTO storagereservation (token, size, expires_at, owner_id) VALUES (?, ?, ?, NULL)`,
		token, int64(64), repo.FormatDB(expiresAt))
	if err != nil {
		t.Fatalf("insert reservation %s: %v", token, err)
	}
}

func hasRow(t *testing.T, db *sql.DB, query string, args ...any) bool {
	t.Helper()
	var one int
	err := db.QueryRow(query, args...).Scan(&one)
	if err == sql.ErrNoRows {
		return false
	}
	if err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	return true
}

func TestTaskExpireFilesCleansExpiredAndPreservesPendingReservations(t *testing.T) {
	app := newTaskTestApp(t)
	now := repo.Now()
	filePath := "share/data/2026/01/01"
	expiredPath := writeStoredFile(t, app, filePath+"/uuid-expired", []byte("old"))
	keptPath := writeStoredFile(t, app, filePath+"/uuid-alive", []byte("new"))
	insertStoredFileCode(t, app, "gone1", filePath, "uuid-expired", now.Add(-24*time.Hour))
	insertStoredFileCode(t, app, "keep1", filePath, "uuid-alive", now.Add(30*24*time.Hour))

	// Pending sessions prove their expired reservations must be retained.
	expiredPresign := now.Add(-time.Second)
	if err := app.Store.CreatePresignSession(&repo.PresignSession{
		UploadID: "pending-presign", FileName: "p.bin", FileSize: 64,
		SavePath: "share/data/2026/01/01/uuid-pp/p.bin", Mode: "direct",
		ExpireValue: 1, ExpireStyle: "day", ExpiresAt: expiredPresign,
	}); err != nil {
		t.Fatal(err)
	}
	oldSession := now.Add(-48 * time.Hour)
	savePath := "share/data/2026/01/01/uuid-pc/p.bin"
	if err := app.Store.CreateUploadChunk(&repo.UploadChunk{
		UploadID: "pending-chunk", ChunkIndex: -1, ChunkHash: strings.Repeat("b", 64),
		TotalChunks: 1, FileSize: 64, ChunkSize: 64, FileName: "p.bin",
		SavePath: &savePath, CreatedAt: oldSession,
	}); err != nil {
		t.Fatal(err)
	}
	resExpired := now.Add(-time.Second)
	insertReservation(t, app, "presign:pending-presign", resExpired)
	insertReservation(t, app, "chunk:pending-chunk", resExpired)
	insertReservation(t, app, "orphan:t", resExpired)

	app.taskExpireFiles(context.Background())

	if _, err := os.Stat(expiredPath); !os.IsNotExist(err) {
		t.Fatalf("expired file still exists: %v", err)
	}
	if !hasRow(t, app.Store.DB, `SELECT 1 FROM filecodes WHERE code='keep1'`) {
		t.Fatal("alive share record was deleted")
	}
	if hasRow(t, app.Store.DB, `SELECT 1 FROM filecodes WHERE code='gone1'`) {
		t.Fatal("expired share record was kept")
	}
	if _, err := os.Stat(keptPath); err != nil {
		t.Fatalf("alive file missing: %v", err)
	}
	for _, token := range []string{"presign:pending-presign", "chunk:pending-chunk"} {
		if !hasRow(t, app.Store.DB, `SELECT 1 FROM storagereservation WHERE token = ?`, token) {
			t.Fatalf("pending reservation %s was removed", token)
		}
	}
	if hasRow(t, app.Store.DB, `SELECT 1 FROM storagereservation WHERE token = 'orphan:t'`) {
		t.Fatal("orphan reservation was kept")
	}
}

func TestTaskExpireFilesRetriesAfterStorageDeleteFailure(t *testing.T) {
	app := newTaskTestApp(t)
	now := repo.Now()
	filePath := "share/data/2026/01/01"
	// A non-empty directory at the target path makes os.Remove fail, standing
	// in for a transient storage error.
	blocked := writeStoredFile(t, app, filePath+"/uuid-retry/child", []byte("x"))
	insertStoredFileCode(t, app, "retry1", filePath, "uuid-retry", now.Add(-24*time.Hour))

	app.taskExpireFiles(context.Background())
	if !hasRow(t, app.Store.DB, `SELECT 1 FROM filecodes WHERE code='retry1'`) {
		t.Fatal("record deleted although storage delete failed")
	}

	if err := os.RemoveAll(filepath.Dir(blocked)); err != nil {
		t.Fatal(err)
	}
	app.taskExpireFiles(context.Background())
	if hasRow(t, app.Store.DB, `SELECT 1 FROM filecodes WHERE code='retry1'`) {
		t.Fatal("record not deleted on retry")
	}
}

func TestTaskCleanIncompleteUploadsRemovesChunksAndMergedOrphans(t *testing.T) {
	app := newTaskTestApp(t)
	now := repo.Now()
	old := now.Add(-48 * time.Hour)

	staleSave := "share/data/2026/01/01/uuid-stale/stale.bin"
	if err := app.Store.CreateUploadChunk(&repo.UploadChunk{
		UploadID: "stale-uid", ChunkIndex: -1, ChunkHash: strings.Repeat("a", 64),
		TotalChunks: 2, FileSize: 64, ChunkSize: 64, FileName: "stale.bin",
		SavePath: &staleSave, CreatedAt: old,
	}); err != nil {
		t.Fatal(err)
	}
	staleDir := warehouseDir(app.DataRoot, "share/data/2026/01/01/uuid-stale/chunks/stale-uid")
	if err := os.MkdirAll(staleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staleDir, "0.part"), []byte("chunk"), 0o644); err != nil {
		t.Fatal(err)
	}
	insertReservation(t, app, "chunk:stale-uid", now.Add(-time.Second))

	// An untracked merged destination (no filecodes row with upload_id) must be
	// removed before the chunk metadata.
	orphanSave := "share/data/2026/01/01/uuid-final/orphan.bin"
	orphanFinal := writeStoredFile(t, app, orphanSave, []byte("merged"))
	if err := app.Store.CreateUploadChunk(&repo.UploadChunk{
		UploadID: "final-orphan", ChunkIndex: -1, ChunkHash: strings.Repeat("d", 64),
		TotalChunks: 1, FileSize: 64, ChunkSize: 64, FileName: "orphan.bin",
		SavePath: &orphanSave, CreatedAt: old,
	}); err != nil {
		t.Fatal(err)
	}
	orphanDir := warehouseDir(app.DataRoot, "share/data/2026/01/01/uuid-final/chunks/final-orphan")
	if err := os.MkdirAll(orphanDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphanDir, "0.part"), []byte("chunk"), 0o644); err != nil {
		t.Fatal(err)
	}
	insertReservation(t, app, "chunk:final-orphan", now.Add(-time.Second))

	app.taskCleanIncompleteUploads(context.Background())

	if _, err := os.Stat(staleDir); !os.IsNotExist(err) {
		t.Fatalf("stale chunks dir still exists: %v", err)
	}
	if hasRow(t, app.Store.DB, `SELECT 1 FROM uploadchunk WHERE upload_id='stale-uid'`) {
		t.Fatal("stale session row was kept")
	}
	if hasRow(t, app.Store.DB, `SELECT 1 FROM storagereservation WHERE token='chunk:stale-uid'`) {
		t.Fatal("stale reservation was kept")
	}
	if _, err := os.Stat(orphanFinal); !os.IsNotExist(err) {
		t.Fatalf("untracked merged file still exists: %v", err)
	}
	if _, err := os.Stat(orphanDir); !os.IsNotExist(err) {
		t.Fatalf("orphan chunks dir still exists: %v", err)
	}
	if hasRow(t, app.Store.DB, `SELECT 1 FROM uploadchunk WHERE upload_id='final-orphan'`) {
		t.Fatal("orphan session row was kept")
	}
	if hasRow(t, app.Store.DB, `SELECT 1 FROM storagereservation WHERE token='chunk:final-orphan'`) {
		t.Fatal("orphan reservation was kept")
	}
}

func TestTaskCleanExpiredPresignDeletesDirectFileOnly(t *testing.T) {
	app := newTaskTestApp(t)
	now := repo.Now()
	expiredAt := now.Add(-time.Second)
	directSave := "share/data/2026/01/01/uuid-pd/direct.bin"
	directPath := writeStoredFile(t, app, directSave, []byte("payload"))
	if err := app.Store.CreatePresignSession(&repo.PresignSession{
		UploadID: "presign-direct", FileName: "direct.bin", FileSize: 64,
		SavePath: directSave, Mode: "direct", ExpireValue: 1, ExpireStyle: "day", ExpiresAt: expiredAt,
	}); err != nil {
		t.Fatal(err)
	}
	insertReservation(t, app, "presign:presign-direct", now.Add(5*time.Minute))

	proxySave := "share/data/2026/01/01/uuid-pp/proxy.bin"
	if err := app.Store.CreatePresignSession(&repo.PresignSession{
		UploadID: "presign-proxy", FileName: "proxy.bin", FileSize: 64,
		SavePath: proxySave, Mode: "proxy", ExpireValue: 1, ExpireStyle: "day", ExpiresAt: expiredAt,
	}); err != nil {
		t.Fatal(err)
	}

	app.taskCleanExpiredPresign(context.Background())

	if _, err := os.Stat(directPath); !os.IsNotExist(err) {
		t.Fatalf("direct presign file still exists: %v", err)
	}
	for _, id := range []string{"presign-direct", "presign-proxy"} {
		if hasRow(t, app.Store.DB, `SELECT 1 FROM presignuploadsession WHERE upload_id = ?`, id) {
			t.Fatalf("presign session %s was kept", id)
		}
	}
	if hasRow(t, app.Store.DB, `SELECT 1 FROM storagereservation WHERE token='presign:presign-direct'`) {
		t.Fatal("presign reservation was kept")
	}
}

func TestTaskCleanExpiredPresignKeepsSessionOnDeleteFailure(t *testing.T) {
	app := newTaskTestApp(t)
	now := repo.Now()
	directSave := "share/data/2026/01/01/uuid-pr/direct.bin"
	// Non-empty directory blocks os.Remove, simulating storage failure.
	dirAsFile := writeStoredFile(t, app, directSave+"/child", []byte("x"))
	if err := app.Store.CreatePresignSession(&repo.PresignSession{
		UploadID: "presign-retry", FileName: "direct.bin", FileSize: 64,
		SavePath: directSave, Mode: "direct", ExpireValue: 1, ExpireStyle: "day",
		ExpiresAt: now.Add(-time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	insertReservation(t, app, "presign:presign-retry", now.Add(5*time.Minute))

	app.taskCleanExpiredPresign(context.Background())
	if !hasRow(t, app.Store.DB, `SELECT 1 FROM presignuploadsession WHERE upload_id='presign-retry'`) {
		t.Fatal("presign session deleted despite storage failure")
	}
	if !hasRow(t, app.Store.DB, `SELECT 1 FROM storagereservation WHERE token='presign:presign-retry'`) {
		t.Fatal("presign reservation deleted despite storage failure")
	}

	if err := os.RemoveAll(filepath.Dir(dirAsFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app.DataRoot, filepath.FromSlash(directSave)), []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.taskCleanExpiredPresign(context.Background())
	if hasRow(t, app.Store.DB, `SELECT 1 FROM presignuploadsession WHERE upload_id='presign-retry'`) {
		t.Fatal("presign session not cleaned on retry")
	}
	if hasRow(t, app.Store.DB, `SELECT 1 FROM storagereservation WHERE token='presign:presign-retry'`) {
		t.Fatal("presign reservation not cleaned on retry")
	}
}

func warehouseDir(root, rel string) string {
	return filepath.Join(root, filepath.FromSlash(rel))
}
