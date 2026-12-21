package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qingyu-org/Share/internal/repo"
)

func storedDataFiles(t *testing.T, app *App) []string {
	t.Helper()
	root := filepath.Join(app.DataRoot, "share", "data")
	var out []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if filepath.Base(path) == "ip2region.xdb" {
			return nil
		}
		out = append(out, path)
		return nil
	})
	return out
}

func uploadDuplicate(t *testing.T, app *App, name string, data []byte, ownerID *int64) string {
	t.Helper()
	detail, err := app.CreateFileShare(UploadInput{
		Reader: bytes.NewReader(data), Name: name, Size: int64(len(data)),
		ContentType: "text/plain", Header: data,
	}, 1, "day", ownerID, 0)
	if err != nil {
		t.Fatalf("CreateFileShare(%s): %v", name, err)
	}
	return detail["code"]
}

func fileCodeByCode(t *testing.T, app *App, code string) *repo.FileCode {
	t.Helper()
	fc, err := app.Store.GetFileByCode(code)
	if err != nil || fc == nil {
		t.Fatalf("GetFileByCode(%s): %v, %v", code, fc, err)
	}
	return fc
}

func TestDuplicateFileUploadReusesStoredObject(t *testing.T) {
	app := newTaskTestApp(t)
	owner := int64(7)
	data := bytes.Repeat([]byte("dedup-payload-"), 64)

	firstCode := uploadDuplicate(t, app, "first.txt", data, &owner)
	secondCode := uploadDuplicate(t, app, "second.txt", data, &owner)

	first := fileCodeByCode(t, app, firstCode)
	second := fileCodeByCode(t, app, secondCode)
	if first.ID == second.ID {
		t.Fatal("duplicate uploads reused the same share row")
	}
	if first.FilePath == nil || second.FilePath == nil || *first.FilePath != *second.FilePath {
		t.Fatalf("file paths differ: %v vs %v", first.FilePath, second.FilePath)
	}
	if first.UUIDFileName == nil || second.UUIDFileName == nil || *first.UUIDFileName != *second.UUIDFileName {
		t.Fatalf("stored object names differ: %v vs %v", first.UUIDFileName, second.UUIDFileName)
	}
	if first.FileHash == nil || second.FileHash == nil || *first.FileHash != *second.FileHash {
		t.Fatalf("content hashes differ: %v vs %v", first.FileHash, second.FileHash)
	}
	if first.Prefix+first.Suffix != "first.txt" || second.Prefix+second.Suffix != "second.txt" {
		t.Fatalf("display names not preserved: %q %q", first.Prefix+first.Suffix, second.Prefix+second.Suffix)
	}
	if first.RefCnt != 2 || second.RefCnt != 2 {
		t.Fatalf("ref_cnt = %d/%d, want 2/2", first.RefCnt, second.RefCnt)
	}
	files := storedDataFiles(t, app)
	if len(files) != 1 {
		t.Fatalf("stored physical files = %d (%v), want 1", len(files), files)
	}
	used, err := app.Store.SumOwnedStorage(&owner, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if used != int64(len(data)) {
		t.Fatalf("owned storage = %d, want %d", used, len(data))
	}
	globalUsed, err := app.Store.SumOwnedStorage(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if globalUsed != int64(len(data)) {
		t.Fatalf("global storage = %d, want %d", globalUsed, len(data))
	}

	// Both share codes remain independently downloadable.
	st, err := app.Storage()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{firstCode, secondCode} {
		fc := fileCodeByCode(t, app, code)
		dl, err := app.GetStoredDownload(fc, st)
		if err != nil {
			t.Fatalf("download %s: %v", code, err)
		}
		if dl.File != nil {
			got, rerr := io.ReadAll(dl.File)
			_ = dl.File.Close()
			if rerr != nil || !bytes.Equal(got, data) {
				t.Fatalf("download %s content mismatch: err=%v len=%d", code, rerr, len(got))
			}
			continue
		}
		raw, rerr := os.ReadFile(dl.Path)
		if rerr != nil || !bytes.Equal(raw, data) {
			t.Fatalf("download %s path content mismatch: err=%v", code, rerr)
		}
	}

	// Removing the first share keeps the object alive for the second one.
	if err := app.DeleteFileRecord(first, st); err != nil {
		t.Fatalf("delete first: %v", err)
	}
	if len(storedDataFiles(t, app)) != 1 {
		t.Fatal("physical object deleted while a second reference exists")
	}
	remaining := fileCodeByCode(t, app, secondCode)
	if remaining.RefCnt != 1 {
		t.Fatalf("remaining ref_cnt = %d, want 1", remaining.RefCnt)
	}
	// Removing the last reference deletes the physical object and row.
	if err := app.DeleteFileRecord(remaining, st); err != nil {
		t.Fatalf("delete last: %v", err)
	}
	if got := storedDataFiles(t, app); len(got) != 0 {
		t.Fatalf("stored files after last delete = %v, want none", got)
	}
	if fc, err := app.Store.GetFileByCode(secondCode); err != nil || fc != nil {
		t.Fatalf("last share row after delete = %v, err=%v", fc, err)
	}
}

func TestExpiredDuplicateKeepsLiveReference(t *testing.T) {
	app := newTaskTestApp(t)
	data := []byte("shared-expiry-content")
	firstCode := uploadDuplicate(t, app, "a.txt", data, nil)
	secondCode := uploadDuplicate(t, app, "b.txt", data, nil)
	first := fileCodeByCode(t, app, firstCode)
	now := repo.Now()
	if _, err := app.Store.DB.Exec(`UPDATE filecodes SET expired_at = ?, expired_count = -1 WHERE id = ?`, repo.FormatDB(now.Add(-time.Hour)), first.ID); err != nil {
		t.Fatal(err)
	}

	app.taskExpireFiles(context.Background())

	if fc, _ := app.Store.GetFileByCode(firstCode); fc != nil {
		t.Fatalf("expired share still present: %+v", fc)
	}
	live := fileCodeByCode(t, app, secondCode)
	if live.RefCnt != 1 {
		t.Fatalf("live ref_cnt = %d, want 1", live.RefCnt)
	}
	if got := storedDataFiles(t, app); len(got) != 1 {
		t.Fatalf("stored files after expiring one reference = %v, want 1", got)
	}

	if _, err := app.Store.DB.Exec(`UPDATE filecodes SET expired_at = ?, expired_count = -1 WHERE id = ?`, repo.FormatDB(now.Add(-time.Hour)), live.ID); err != nil {
		t.Fatal(err)
	}
	app.taskExpireFiles(context.Background())
	if got := storedDataFiles(t, app); len(got) != 0 {
		t.Fatalf("stored files after expiring last reference = %v, want none", got)
	}
	if fc, _ := app.Store.GetFileByCode(secondCode); fc != nil {
		t.Fatalf("last expired share still present: %+v", fc)
	}
}

func TestPresignProxyDuplicateReusesStoredObject(t *testing.T) {
	app := newTaskTestApp(t)
	data := bytes.Repeat([]byte("proxy-dedup-"), 48)
	originalCode := uploadDuplicate(t, app, "original.txt", data, nil)
	original := fileCodeByCode(t, app, originalCode)

	guest := app.GuestActor("127.0.0.1", "")
	detail, err := app.PresignUploadInit("proxy-copy.txt", int64(len(data)), 1, "day", guest)
	if err != nil {
		t.Fatalf("PresignUploadInit: %v", err)
	}
	uploadID, _ := detail["upload_id"].(string)
	session, err := app.Store.GetPresignSession(uploadID)
	if err != nil || session == nil {
		t.Fatalf("GetPresignSession: %v %v", session, err)
	}
	code, err := app.CommitProxyUpload(session, UploadInput{
		Reader: bytes.NewReader(data), Name: session.FileName, Size: int64(len(data)),
		ContentType: "text/plain", Header: data,
	}, 0)
	if err != nil {
		t.Fatalf("CommitProxyUpload: %v", err)
	}
	copied := fileCodeByCode(t, app, code)
	if copied.FilePath == nil || original.FilePath == nil || *copied.FilePath != *original.FilePath {
		t.Fatalf("proxy duplicate path = %v, want %v", copied.FilePath, original.FilePath)
	}
	if copied.RefCnt != 2 || fileCodeByCode(t, app, originalCode).RefCnt != 2 {
		t.Fatalf("proxy duplicate ref_cnt mismatch: %d / %d", copied.RefCnt, fileCodeByCode(t, app, originalCode).RefCnt)
	}
	if got := storedDataFiles(t, app); len(got) != 1 {
		t.Fatalf("stored files after proxy duplicate = %v, want 1", got)
	}
	if current, err := app.Store.GetPresignSession(uploadID); err != nil || current != nil {
		t.Fatalf("presign session after commit = %v, err=%v", current, err)
	}
}

func TestChunkedDuplicateReusesStoredObject(t *testing.T) {
	app := newTaskTestApp(t)
	data := bytes.Repeat([]byte("chunk-dedup-"), 96)
	originalCode := uploadDuplicate(t, app, "chunk-original.txt", data, nil)
	original := fileCodeByCode(t, app, originalCode)

	uploadID := "chunk-dup-upload"
	dir, _, _, _, savePath := app.BuildFilePath("chunk-copy.txt", uploadID)
	dirPtr, savePtr := dir, savePath
	session := &repo.UploadChunk{
		UploadID: uploadID, ChunkIndex: -1, ChunkHash: strings.Repeat("0", 64),
		TotalChunks: 1, FileSize: int64(len(data)), ChunkSize: int64(len(data)),
		FileName: "chunk-copy.txt", SavePath: &savePtr, Completed: false,
	}
	if err := app.Store.CreateUploadChunk(session); err != nil {
		t.Fatal(err)
	}
	st, err := app.Storage()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	chunkHash := hex.EncodeToString(sum[:])
	if err := st.SaveChunk(context.Background(), uploadID, 0, data, chunkHash, savePath); err != nil {
		t.Fatalf("SaveChunk: %v", err)
	}
	if err := app.Store.UpsertChunk(&repo.UploadChunk{
		UploadID: uploadID, ChunkIndex: 0, ChunkHash: chunkHash, Completed: true,
		FileSize: int64(len(data)), TotalChunks: 1, ChunkSize: int64(len(data)),
		FileName: "chunk-copy.txt", SavePath: &savePtr,
	}); err != nil {
		t.Fatal(err)
	}
	fresh, err := app.Store.GetUploadSession(uploadID)
	if err != nil || fresh == nil {
		t.Fatalf("GetUploadSession: %v %v", fresh, err)
	}
	share, err := app.CompleteChunkedUpload(uploadID, fresh, 1, "day", nil, 0)
	if err != nil {
		t.Fatalf("CompleteChunkedUpload: %v", err)
	}
	copied := fileCodeByCode(t, app, share["code"])
	if copied.FilePath == nil || *copied.FilePath != *original.FilePath {
		t.Fatalf("chunk duplicate path = %v, want %v", copied.FilePath, original.FilePath)
	}
	if copied.RefCnt != 2 || fileCodeByCode(t, app, originalCode).RefCnt != 2 {
		t.Fatalf("chunk duplicate ref_cnt mismatch: %d", copied.RefCnt)
	}
	if got := storedDataFiles(t, app); len(got) != 1 {
		t.Fatalf("stored files after chunk duplicate = %v, want 1 (dir=%s)", got, dirPtr)
	}
}

func TestDirectPresignDuplicateReusesStoredObject(t *testing.T) {
	app := newTaskTestApp(t)
	data := bytes.Repeat([]byte("direct-dedup-"), 40)
	originalCode := uploadDuplicate(t, app, "direct-original.txt", data, nil)
	original := fileCodeByCode(t, app, originalCode)

	st, err := app.Storage()
	if err != nil {
		t.Fatal(err)
	}
	uploadID := "direct-dup-session"
	savePath := "share/data/2026/02/02/" + uploadID + "/direct-copy.txt"
	now := repo.Now()
	session := &repo.PresignSession{
		UploadID: uploadID, FileName: "direct-copy.txt", FileSize: int64(len(data)),
		SavePath: savePath, Mode: "direct", ExpireValue: 1, ExpireStyle: "day",
		CreatedAt: now, ExpiresAt: now.Add(time.Hour),
	}
	if err := app.Store.CreatePresignSession(session); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveFile(context.Background(), bytes.NewReader(data), savePath, "text/plain"); err != nil {
		t.Fatal(err)
	}
	code, err := app.ConfirmDirectUpload(session, 0)
	if err != nil {
		t.Fatalf("ConfirmDirectUpload: %v", err)
	}
	copied := fileCodeByCode(t, app, code)
	if copied.FilePath == nil || *copied.FilePath != *original.FilePath {
		t.Fatalf("direct duplicate path = %v, want %v", copied.FilePath, original.FilePath)
	}
	if copied.RefCnt != 2 {
		t.Fatalf("direct duplicate ref_cnt = %d, want 2", copied.RefCnt)
	}
	if got := storedDataFiles(t, app); len(got) != 1 {
		t.Fatalf("stored files after direct duplicate = %v, want 1", got)
	}
}

func TestConcurrentDuplicateUploadsDeduplicate(t *testing.T) {
	app := newTaskTestApp(t)
	data := bytes.Repeat([]byte("concurrent-dedup-"), 128)
	const workers = 4
	codes := make(chan string, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			name := []string{"one.txt", "two.txt", "three.txt", "four.txt"}[i]
			detail, err := app.CreateFileShare(UploadInput{
				Reader: bytes.NewReader(data), Name: name, Size: int64(len(data)),
				ContentType: "text/plain", Header: data,
			}, 1, "day", nil, 0)
			if err != nil {
				errs <- err
				return
			}
			codes <- detail["code"]
		}(i)
	}
	close(start)
	wg.Wait()
	close(codes)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent upload failed: %v", err)
	}
	count := 0
	for range codes {
		count++
	}
	if count != workers {
		t.Fatalf("successful uploads = %d, want %d", count, workers)
	}
	files := storedDataFiles(t, app)
	if len(files) != 1 {
		t.Fatalf("concurrent stored files = %d (%v), want 1", len(files), files)
	}
	var rows, refCnt int
	if err := app.Store.DB.QueryRow(`SELECT COUNT(*), COALESCE(MIN(ref_cnt), 0) FROM filecodes WHERE file_hash IS NOT NULL`).Scan(&rows, &refCnt); err != nil {
		t.Fatal(err)
	}
	if rows != workers || refCnt != workers {
		t.Fatalf("rows=%d min_ref_cnt=%d, want %d/%d", rows, refCnt, workers, workers)
	}
}
