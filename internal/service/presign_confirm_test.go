package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/storage"
)

func TestDirectConfirmIsSingleUseUnderOverlap(t *testing.T) {
	app := newTaskTestApp(t)
	app.Cfg.Replace(map[string]any{"storage_limit": 4096})
	st, err := app.Storage()
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("overlapping direct confirm")
	uploadID := "direct-race-session"
	session := &repo.PresignSession{
		UploadID: uploadID, FileName: "race.txt", FileSize: int64(len(payload)),
		SavePath: "share/data/2026/01/01/uuid-race/race.txt", Mode: "direct",
		ExpireValue: 1, ExpireStyle: "day", CreatedAt: repo.Now(), ExpiresAt: repo.Now().Add(time.Hour),
	}
	if err := app.ReserveStorage("presign:"+uploadID, session.FileSize, PresignSessionExpires, nil, 0); err != nil {
		t.Fatal(err)
	}
	if err := app.Store.CreatePresignSession(session); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveFile(context.Background(), bytes.NewReader(payload), session.SavePath, "application/octet-stream"); err != nil {
		t.Fatal(err)
	}

	// Both callers finish reading the same valid session before either confirms.
	first, err := app.GetValidPresignSession(uploadID, "direct")
	if err != nil {
		t.Fatal(err)
	}
	second, err := app.GetValidPresignSession(uploadID, "direct")
	if err != nil {
		t.Fatal(err)
	}

	type outcome struct {
		code string
		err  error
	}
	start := make(chan struct{})
	results := make(chan outcome, 2)
	var wg sync.WaitGroup
	for _, s := range []*repo.PresignSession{first, second} {
		wg.Add(1)
		go func(s *repo.PresignSession) {
			defer wg.Done()
			<-start
			code, err := app.ConfirmDirectUpload(s, 0)
			results <- outcome{code: code, err: err}
		}(s)
	}
	close(start)
	wg.Wait()
	close(results)

	var successes, rejected int
	for res := range results {
		if res.err == nil {
			successes++
			if res.code == "" {
				t.Fatal("successful confirm returned an empty code")
			}
			continue
		}
		rejected++
		var ae *apperr.Error
		if !errors.As(res.err, &ae) || (ae.Status != 404 && ae.Status != 409) {
			t.Fatalf("rejected confirm error = %v, want 404 or 409", res.err)
		}
	}
	if successes != 1 || rejected != 1 {
		t.Fatalf("confirm outcomes = %d success / %d rejected, want 1/1", successes, rejected)
	}

	var records int
	if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM filecodes`).Scan(&records); err != nil {
		t.Fatal(err)
	}
	if records != 1 {
		t.Fatalf("file record count = %d, want 1", records)
	}
	var reservations int
	if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM storagereservation WHERE token = ?`, "presign:"+uploadID).Scan(&reservations); err != nil {
		t.Fatal(err)
	}
	if reservations != 0 {
		t.Fatalf("presign reservation rows = %d, want 0", reservations)
	}
	if current, err := app.Store.GetPresignSession(uploadID); err != nil || current != nil {
		t.Fatalf("session after confirm = %v, err=%v", current, err)
	}
	exists, err := st.FileExists(context.Background(), session.SavePath)
	if err != nil || !exists {
		t.Fatalf("published object missing: exists=%v err=%v", exists, err)
	}

	// Sequential retries from a fresh lookup and from a stale session both fail.
	if _, err := app.GetValidPresignSession(uploadID, "direct"); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("fresh lookup after confirm error = %v, want not found", err)
	}
	if _, err := app.ConfirmDirectUpload(first, 0); err == nil {
		t.Fatal("stale session re-confirm unexpectedly succeeded")
	}
	if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM filecodes`).Scan(&records); err != nil {
		t.Fatal(err)
	}
	if records != 1 {
		t.Fatalf("file record count after replay = %d, want 1", records)
	}
}

type faultyPresignStorage struct {
	storage.Storage
	failDelete bool
	failSize   bool
	deleteHits int
}

func (f *faultyPresignStorage) DeleteFile(ctx context.Context, ref storage.FileRef) error {
	f.deleteHits++
	if f.failDelete {
		return errors.New("injected transient delete failure")
	}
	return f.Storage.DeleteFile(ctx, ref)
}

func (f *faultyPresignStorage) GetFileSize(ctx context.Context, savePath string) (*int64, error) {
	if f.failSize {
		return nil, errors.New("injected metadata failure")
	}
	return f.Storage.GetFileSize(ctx, savePath)
}

func TestDirectConfirmRetainsCleanupMetadataUntilObjectRemoved(t *testing.T) {
	cases := []struct {
		name        string
		setupObject func(t *testing.T, base storage.Storage, session *repo.PresignSession)
		failSize    bool
		trigger     string
	}{
		{
			name: "size mismatch",
			setupObject: func(t *testing.T, base storage.Storage, session *repo.PresignSession) {
				t.Helper()
				if err := base.SaveFile(context.Background(), bytes.NewReader([]byte("wrong-size-object")), session.SavePath, "text/plain"); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:     "metadata read failure",
			failSize: true,
			setupObject: func(t *testing.T, base storage.Storage, session *repo.PresignSession) {
				t.Helper()
				if err := base.SaveFile(context.Background(), bytes.NewReader(bytes.Repeat([]byte("m"), int(session.FileSize))), session.SavePath, "text/plain"); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:    "record creation failure",
			trigger: `CREATE TRIGGER fail_confirm_record BEFORE INSERT ON filecodes BEGIN SELECT RAISE(ABORT, 'injected record failure'); END`,
			setupObject: func(t *testing.T, base storage.Storage, session *repo.PresignSession) {
				t.Helper()
				if err := base.SaveFile(context.Background(), bytes.NewReader(bytes.Repeat([]byte("r"), int(session.FileSize))), session.SavePath, "text/plain"); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := newTaskTestApp(t)
			app.Cfg.Replace(map[string]any{"storage_limit": 4096})
			base, err := app.Storage()
			if err != nil {
				t.Fatal(err)
			}
			faulty := &faultyPresignStorage{Storage: base, failDelete: true, failSize: tc.failSize}
			app.storageCache = faulty
			uploadID := "cleanup-failure"
			session := &repo.PresignSession{
				UploadID: uploadID, FileName: "object.txt", FileSize: 1,
				SavePath: "share/data/2026/01/01/" + uploadID + "/object.txt", Mode: "direct",
				ExpireValue: 1, ExpireStyle: "day", CreatedAt: repo.Now(), ExpiresAt: repo.Now().Add(time.Hour),
			}
			if err := app.ReserveStorage("presign:"+uploadID, session.FileSize, PresignSessionExpires, nil, 0); err != nil {
				t.Fatal(err)
			}
			if err := app.Store.CreatePresignSession(session); err != nil {
				t.Fatal(err)
			}
			tc.setupObject(t, base, session)
			if tc.trigger != "" {
				if _, err := app.Store.DB.Exec(tc.trigger); err != nil {
					t.Fatal(err)
				}
			}

			if _, err := app.ConfirmDirectUpload(session, 0); err == nil {
				t.Fatal("confirm unexpectedly succeeded")
			}
			if faulty.deleteHits == 0 {
				t.Fatal("failure path did not attempt object cleanup")
			}
			// The failed delete must leave recoverable cleanup state behind.
			current, err := app.Store.GetPresignSession(uploadID)
			if err != nil || current == nil {
				t.Fatalf("cleanup session lost after failed delete: session=%v err=%v", current, err)
			}
			if current.Mode != "cleanup" {
				t.Fatalf("session mode = %q, want cleanup", current.Mode)
			}
			if exists, err := base.FileExists(context.Background(), session.SavePath); err != nil || !exists {
				t.Fatalf("staged object missing before recovery: exists=%v err=%v", exists, err)
			}

			var reservations int
			if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM storagereservation WHERE token = ?`, "presign:"+uploadID).Scan(&reservations); err != nil {
				t.Fatal(err)
			}
			if reservations != 1 {
				t.Fatalf("reservation rows while cleanup pending = %d, want 1", reservations)
			}
			// Expire the session/reservation metadata as the periodic cleanup would see it.
			if _, err := app.Store.DB.Exec(`UPDATE presignuploadsession SET expires_at = ? WHERE upload_id = ?`, repo.FormatDB(repo.Now().Add(-time.Hour)), uploadID); err != nil {
				t.Fatal(err)
			}
			if _, err := app.Store.DB.Exec(`UPDATE storagereservation SET expires_at = ? WHERE token = ?`, repo.FormatDB(repo.Now().Add(-time.Hour)), "presign:"+uploadID); err != nil {
				t.Fatal(err)
			}

			// Restore storage and records; background tasks must find the cleanup metadata and finish cleanup.
			faulty.failDelete = false
			faulty.failSize = false
			if tc.trigger != "" {
				if _, err := app.Store.DB.Exec(`DROP TRIGGER fail_confirm_record`); err != nil {
					t.Fatal(err)
				}
			}
			ctx := context.Background()
			app.taskCleanExpiredPresign(ctx)
			app.taskExpireFiles(ctx)
			if exists, err := base.FileExists(context.Background(), session.SavePath); err != nil || exists {
				t.Fatalf("staged object still present after recovery: exists=%v err=%v", exists, err)
			}
			if current, err := app.Store.GetPresignSession(uploadID); err != nil || current != nil {
				t.Fatalf("cleanup session still present after recovery: session=%v err=%v", current, err)
			}
			if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM storagereservation WHERE token = ?`, "presign:"+uploadID).Scan(&reservations); err != nil {
				t.Fatal(err)
			}
			if reservations != 0 {
				t.Fatalf("reservation rows after recovery = %d, want 0", reservations)
			}
			var records int
			if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM filecodes`).Scan(&records); err != nil {
				t.Fatal(err)
			}
			if records != 0 {
				t.Fatalf("file records after failed cleanup = %d, want 0", records)
			}
		})
	}
}

type sizeBarrierStorage struct {
	storage.Storage
	entered chan struct{}
	resume  chan struct{}
}

func (s *sizeBarrierStorage) GetFileSize(ctx context.Context, savePath string) (*int64, error) {
	size, err := s.Storage.GetFileSize(ctx, savePath)
	close(s.entered)
	<-s.resume
	return size, err
}

func TestDirectConfirmOwnershipProtectsFromExpiryCleanup(t *testing.T) {
	app := newTaskTestApp(t)
	st, err := app.Storage()
	if err != nil {
		t.Fatal(err)
	}
	barrier := &sizeBarrierStorage{Storage: st, entered: make(chan struct{}), resume: make(chan struct{})}
	app.storageCache = barrier
	payload := []byte("staged object")
	session := &repo.PresignSession{
		UploadID: "expiry-during-confirm", Mode: "direct", FileName: "object.txt", FileSize: int64(len(payload)),
		SavePath: "share/data/expiry-during-confirm/object.txt", ExpireValue: 1, ExpireStyle: "day",
		CreatedAt: repo.Now(), ExpiresAt: repo.Now().Add(time.Hour),
	}
	if err := app.Store.CreatePresignSession(session); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveFile(context.Background(), bytes.NewReader(payload), session.SavePath, "text/plain"); err != nil {
		t.Fatal(err)
	}

	finished := make(chan error, 1)
	go func() {
		_, err := app.ConfirmDirectUpload(session, 0)
		finished <- err
	}()
	select {
	case <-barrier.entered:
	case err := <-finished:
		t.Fatalf("confirm finished before metadata barrier: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for confirm metadata barrier")
	}
	resumed := false
	defer func() {
		if !resumed {
			close(barrier.resume)
		}
	}()

	// Force the session's recorded expiry into the past while the confirm is
	// still live; cleanup must not steal the claimed object.
	if _, err := app.Store.DB.Exec(`UPDATE presignuploadsession SET expires_at = ? WHERE upload_id = ?`,
		repo.FormatDB(repo.Now().Add(-time.Second)), session.UploadID); err != nil {
		t.Fatal(err)
	}
	app.taskCleanExpiredPresign(context.Background())
	if exists, err := st.FileExists(context.Background(), session.SavePath); err != nil || !exists {
		t.Fatalf("cleanup removed live claimant object: exists=%v err=%v", exists, err)
	}
	close(barrier.resume)
	resumed = true
	if err := <-finished; err != nil {
		t.Fatalf("confirm failed: %v", err)
	}
	file, err := app.Store.GetFileByUploadID(session.UploadID)
	if err != nil || file == nil {
		t.Fatalf("published record missing: file=%v err=%v", file, err)
	}
	if exists, err := st.FileExists(context.Background(), session.SavePath); err != nil || !exists {
		t.Fatalf("confirm succeeded but published object missing: exists=%v err=%v", exists, err)
	}
	app.taskCleanExpiredPresign(context.Background())
	if exists, err := st.FileExists(context.Background(), session.SavePath); err != nil || !exists {
		t.Fatalf("post-confirm cleanup removed published object: exists=%v err=%v", exists, err)
	}
}

func TestStaleProxyUploadAfterCancelDoesNotReserveCapacity(t *testing.T) {
	app := newTaskTestApp(t)
	app.Cfg.Replace(map[string]any{"storage_limit": 4096})
	payload := []byte("proxy content")
	session := &repo.PresignSession{
		UploadID: "cancelled-proxy", Mode: "proxy", FileName: "object.txt", FileSize: int64(len(payload)),
		SavePath: "share/data/cancelled-proxy/object.txt", ExpireValue: 1, ExpireStyle: "day",
		CreatedAt: repo.Now(), ExpiresAt: repo.Now().Add(time.Hour),
	}
	token := "presign:" + session.UploadID
	if err := app.Store.CreatePresignSession(session); err != nil {
		t.Fatal(err)
	}
	if err := app.ReserveStorage(token, session.FileSize, PresignSessionExpires, nil, 0); err != nil {
		t.Fatal(err)
	}
	stale, err := app.GetValidPresignSession(session.UploadID, "proxy")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.CancelPresignSession(session); err != nil {
		t.Fatal(err)
	}
	_, err = app.CommitProxyUpload(stale, UploadInput{
		Reader: bytes.NewReader(payload), Name: session.FileName, Size: session.FileSize,
		ContentType: "text/plain", Header: payload,
	}, 0)
	if err == nil {
		t.Fatal("stale proxy upload unexpectedly succeeded")
	}
	var count, records int
	if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM storagereservation WHERE token = ?`, token).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("rejected stale proxy upload recreated reservation: %d", count)
	}
	if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM filecodes`).Scan(&records); err != nil {
		t.Fatal(err)
	}
	if records != 0 {
		t.Fatalf("stale proxy upload created file record: %d", records)
	}
}

func TestExpiredLookupDoesNotDeleteActiveConfirmObject(t *testing.T) {
	app := newTaskTestApp(t)
	st, err := app.Storage()
	if err != nil {
		t.Fatal(err)
	}
	barrier := &sizeBarrierStorage{Storage: st, entered: make(chan struct{}), resume: make(chan struct{})}
	app.storageCache = barrier
	payload := []byte("active confirm object")
	session := &repo.PresignSession{
		UploadID: "expired-active-confirm", Mode: "direct", FileName: "object.txt", FileSize: int64(len(payload)),
		SavePath: "share/data/expired-active-confirm/object.txt", ExpireValue: 1, ExpireStyle: "day",
		CreatedAt: repo.Now(), ExpiresAt: repo.Now().Add(time.Hour),
	}
	if err := app.Store.CreatePresignSession(session); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveFile(context.Background(), bytes.NewReader(payload), session.SavePath, "text/plain"); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() {
		_, err := app.ConfirmDirectUpload(session, 0)
		finished <- err
	}()
	select {
	case <-barrier.entered:
	case err := <-finished:
		t.Fatalf("confirm finished before size barrier: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for confirm size barrier")
	}
	if _, err := app.Store.DB.Exec(`UPDATE presignuploadsession SET expires_at = ? WHERE upload_id = ?`,
		repo.FormatDB(repo.Now().Add(-time.Second)), session.UploadID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.GetValidPresignSession(session.UploadID, "direct"); err == nil {
		close(barrier.resume)
		<-finished
		t.Fatal("expired lookup succeeded while confirm was active")
	}
	if exists, err := st.FileExists(context.Background(), session.SavePath); err != nil || !exists {
		close(barrier.resume)
		<-finished
		t.Fatalf("expired lookup removed active confirm object: exists=%v err=%v", exists, err)
	}
	close(barrier.resume)
	if err := <-finished; err != nil {
		t.Fatalf("active confirm failed: %v", err)
	}
	if exists, err := st.FileExists(context.Background(), session.SavePath); err != nil || !exists {
		t.Fatalf("published object missing: exists=%v err=%v", exists, err)
	}
	if record, err := app.Store.GetFileByUploadID(session.UploadID); err != nil || record == nil {
		t.Fatalf("published record missing: record=%v err=%v", record, err)
	}
}

func TestExpiredLookupCleansOwnedSessionAndPublishedObjectSurvives(t *testing.T) {
	app := newTaskTestApp(t)
	app.Cfg.Replace(map[string]any{"storage_limit": 4096})
	st, err := app.Storage()
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("expired owned object")
	session := &repo.PresignSession{
		UploadID: "expired-owned", Mode: "direct", FileName: "object.txt", FileSize: int64(len(payload)),
		SavePath: "share/data/expired-owned/object.txt", ExpireValue: 1, ExpireStyle: "day",
		CreatedAt: repo.Now().Add(-time.Hour), ExpiresAt: repo.Now().Add(-time.Second),
	}
	if err := app.Store.CreatePresignSession(session); err != nil {
		t.Fatal(err)
	}
	if err := app.ReserveStorage("presign:"+session.UploadID, session.FileSize, PresignSessionExpires, nil, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveFile(context.Background(), bytes.NewReader(payload), session.SavePath, "text/plain"); err != nil {
		t.Fatal(err)
	}
	if _, err := app.GetValidPresignSession(session.UploadID, "direct"); err == nil {
		t.Fatal("expired session unexpectedly valid")
	}
	if exists, err := st.FileExists(context.Background(), session.SavePath); err != nil || exists {
		t.Fatalf("expired owned object not removed: exists=%v err=%v", exists, err)
	}
	if current, err := app.Store.GetPresignSession(session.UploadID); err != nil || current != nil {
		t.Fatalf("expired owned session retained: session=%v err=%v", current, err)
	}
	var reservations int
	if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM storagereservation WHERE token = ?`, "presign:"+session.UploadID).Scan(&reservations); err != nil || reservations != 0 {
		t.Fatalf("expired owned reservation retained: count=%d err=%v", reservations, err)
	}

	// A cleanup owner must not delete an already published object even when
	// presented with a stale direct session snapshot.
	published := &repo.PresignSession{
		UploadID: "published-owner", Mode: "direct", FileName: "published.txt", FileSize: int64(len(payload)),
		SavePath: "share/data/published-owner/object.txt", ExpireValue: 1, ExpireStyle: "day",
		CreatedAt: repo.Now(), ExpiresAt: repo.Now().Add(time.Hour),
	}
	if err := app.Store.CreatePresignSession(published); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveFile(context.Background(), bytes.NewReader(payload), published.SavePath, "text/plain"); err != nil {
		t.Fatal(err)
	}
	if _, err := app.ConfirmDirectUpload(published, 0); err != nil {
		t.Fatal(err)
	}
	stale := *published
	stale.Mode = "cleanup"
	if !app.cleanupClaimedPresignSession(st, &stale) {
		t.Fatal("cleanup of stale published session failed")
	}
	if exists, err := st.FileExists(context.Background(), published.SavePath); err != nil || !exists {
		t.Fatalf("cleanup deleted published object: exists=%v err=%v", exists, err)
	}
}

func TestExpiredLookupAndStaleProxyCommitOwnership(t *testing.T) {
	t.Run("expired lookup wins", func(t *testing.T) {
		app := newTaskTestApp(t)
		app.Cfg.Replace(map[string]any{"storage_limit": 4096})
		payload := []byte("proxy payload")
		session := &repo.PresignSession{
			UploadID: "proxy-expired-wins", Mode: "proxy", FileName: "object.txt", FileSize: int64(len(payload)),
			SavePath: "share/data/proxy-expired-wins/object.txt", ExpireValue: 1, ExpireStyle: "day",
			CreatedAt: repo.Now().Add(-time.Hour), ExpiresAt: repo.Now().Add(-time.Second),
		}
		if err := app.Store.CreatePresignSession(session); err != nil {
			t.Fatal(err)
		}
		if err := app.ReserveStorage("presign:"+session.UploadID, session.FileSize, PresignSessionExpires, nil, 0); err != nil {
			t.Fatal(err)
		}
		stale := *session
		if _, err := app.GetValidPresignSession(session.UploadID, "proxy"); err == nil {
			t.Fatal("expired proxy session unexpectedly valid")
		}
		if _, err := app.CommitProxyUpload(&stale, UploadInput{
			Reader: bytes.NewReader(payload), Name: stale.FileName, Size: stale.FileSize,
			ContentType: "text/plain", Header: payload,
		}, 0); err == nil {
			t.Fatal("stale proxy commit succeeded after expired cleanup")
		}
		var reservations, records int
		if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM storagereservation WHERE token = ?`, "presign:"+session.UploadID).Scan(&reservations); err != nil {
			t.Fatal(err)
		}
		if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM filecodes`).Scan(&records); err != nil {
			t.Fatal(err)
		}
		if reservations != 0 || records != 0 {
			t.Fatalf("stale proxy side effects after expired cleanup: reservations=%d records=%d", reservations, records)
		}
	})

	t.Run("proxy claim stays protected", func(t *testing.T) {
		app := newTaskTestApp(t)
		base, err := app.Storage()
		if err != nil {
			t.Fatal(err)
		}
		barrier := &saveBarrierStorage{Storage: base, entered: make(chan struct{}), resume: make(chan struct{})}
		app.storageCache = barrier
		payload := []byte("proxy active")
		session := &repo.PresignSession{
			UploadID: "proxy-active-protected", Mode: "proxy", FileName: "object.txt", FileSize: int64(len(payload)),
			SavePath: "share/data/proxy-active-protected/object.txt", ExpireValue: 1, ExpireStyle: "day",
			CreatedAt: repo.Now(), ExpiresAt: repo.Now().Add(time.Hour),
		}
		if err := app.Store.CreatePresignSession(session); err != nil {
			t.Fatal(err)
		}
		valid, err := app.GetValidPresignSession(session.UploadID, "proxy")
		if err != nil {
			t.Fatal(err)
		}
		finished := make(chan error, 1)
		go func() {
			_, err := app.CommitProxyUpload(valid, UploadInput{
				Reader: bytes.NewReader(payload), Name: valid.FileName, Size: valid.FileSize,
				ContentType: "text/plain", Header: payload,
			}, 0)
			finished <- err
		}()
		select {
		case <-barrier.entered:
		case err := <-finished:
			t.Fatalf("proxy commit finished before save barrier: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for proxy save barrier")
		}
		if _, err := app.Store.DB.Exec(`UPDATE presignuploadsession SET expires_at = ? WHERE upload_id = ?`,
			repo.FormatDB(repo.Now().Add(-time.Second)), session.UploadID); err != nil {
			t.Fatal(err)
		}
		if _, err := app.GetValidPresignSession(session.UploadID, "proxy"); err == nil {
			close(barrier.resume)
			<-finished
			t.Fatal("expired lookup succeeded during active proxy commit")
		}
		close(barrier.resume)
		if err := <-finished; err != nil {
			t.Fatalf("active proxy commit failed: %v", err)
		}
		if exists, err := base.FileExists(context.Background(), session.SavePath); err != nil || !exists {
			t.Fatalf("active proxy object missing: exists=%v err=%v", exists, err)
		}
		if record, err := app.Store.GetFileByUploadID(session.UploadID); err != nil || record == nil {
			t.Fatalf("active proxy record missing: record=%v err=%v", record, err)
		}
	})
}

type saveBarrierStorage struct {
	storage.Storage
	entered chan struct{}
	resume  chan struct{}
}

func (s *saveBarrierStorage) SaveFile(ctx context.Context, r io.Reader, savePath, contentType string) error {
	close(s.entered)
	<-s.resume
	return s.Storage.SaveFile(ctx, r, savePath, contentType)
}

type deleteBarrierStorage struct {
	storage.Storage
	entered chan struct{}
	resume  chan struct{}
}

func (s *deleteBarrierStorage) DeleteFile(ctx context.Context, ref storage.FileRef) error {
	close(s.entered)
	<-s.resume
	return s.Storage.DeleteFile(ctx, ref)
}

func TestExpiredLookupOwnsCleanupBeforeStaleConfirm(t *testing.T) {
	app := newTaskTestApp(t)
	base, err := app.Storage()
	if err != nil {
		t.Fatal(err)
	}
	barrier := &deleteBarrierStorage{Storage: base, entered: make(chan struct{}), resume: make(chan struct{})}
	app.storageCache = barrier
	payload := []byte("expired lookup wins")
	session := &repo.PresignSession{
		UploadID: "expired-lookup-wins", Mode: "direct", FileName: "object.txt", FileSize: int64(len(payload)),
		SavePath: "share/data/expired-lookup-wins/object.txt", ExpireValue: 1, ExpireStyle: "day",
		CreatedAt: repo.Now().Add(-time.Hour), ExpiresAt: repo.Now().Add(-time.Second),
	}
	if err := app.Store.CreatePresignSession(session); err != nil {
		t.Fatal(err)
	}
	if err := base.SaveFile(context.Background(), bytes.NewReader(payload), session.SavePath, "text/plain"); err != nil {
		t.Fatal(err)
	}
	// A caller read the session while it was still valid and now tries to confirm.
	stale := *session
	stale.ExpiresAt = repo.Now().Add(time.Hour)
	lookupDone := make(chan error, 1)
	go func() {
		_, err := app.GetValidPresignSession(session.UploadID, "direct")
		lookupDone <- err
	}()
	select {
	case <-barrier.entered:
	case <-time.After(5 * time.Second):
		close(barrier.resume)
		t.Fatal("expired lookup did not reach cleanup deletion")
	}
	resumed := false
	defer func() {
		if !resumed {
			close(barrier.resume)
		}
	}()
	if _, err := app.ConfirmDirectUpload(&stale, 0); err == nil {
		close(barrier.resume)
		<-lookupDone
		t.Fatal("stale confirm succeeded after expired lookup took cleanup ownership")
	}
	close(barrier.resume)
	resumed = true
	if err := <-lookupDone; err == nil {
		t.Fatal("expired lookup unexpectedly succeeded")
	}
	if exists, err := base.FileExists(context.Background(), session.SavePath); err != nil || exists {
		t.Fatalf("expired lookup did not remove staged object: exists=%v err=%v", exists, err)
	}
	if record, err := app.Store.GetFileByUploadID(session.UploadID); err != nil || record != nil {
		t.Fatalf("stale confirm published a record: record=%v err=%v", record, err)
	}
}

func TestRequestCleanupHoldsOwnershipAgainstBackgroundTask(t *testing.T) {
	app := newTaskTestApp(t)
	app.Cfg.Replace(map[string]any{"storage_limit": 4096})
	base, err := app.Storage()
	if err != nil {
		t.Fatal(err)
	}
	barrier := &deleteBarrierStorage{Storage: base, entered: make(chan struct{}), resume: make(chan struct{})}
	app.storageCache = barrier
	payload := []byte("x")
	session := &repo.PresignSession{
		UploadID: "request-cleanup-owner", Mode: "direct", FileName: "object.txt", FileSize: 1,
		SavePath: "share/data/request-cleanup-owner/object.txt", ExpireValue: 1, ExpireStyle: "day",
		CreatedAt: repo.Now().Add(-time.Hour), ExpiresAt: repo.Now().Add(-time.Minute),
	}
	if err := app.Store.CreatePresignSession(session); err != nil {
		t.Fatal(err)
	}
	if err := app.ReserveStorage("presign:"+session.UploadID, 1, PresignSessionExpires, nil, 0); err != nil {
		t.Fatal(err)
	}
	if err := base.SaveFile(context.Background(), bytes.NewReader(payload), session.SavePath, "text/plain"); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = app.GetValidPresignSession(session.UploadID, "direct")
	}()
	resumed := false
	defer func() {
		if !resumed {
			close(barrier.resume)
		}
	}()
	select {
	case <-barrier.entered:
	case <-done:
		t.Fatal("expired request finished before reaching cleanup")
	case <-time.After(5 * time.Second):
		t.Fatal("expired request did not reach cleanup barrier")
	}
	// The background task must see the request's active cleanup ownership and
	// leave the row, object and reservation untouched.
	app.taskCleanExpiredPresign(context.Background())
	if exists, err := base.FileExists(context.Background(), session.SavePath); err != nil || !exists {
		close(barrier.resume)
		resumed = true
		<-done
		t.Fatalf("background task deleted object owned by request cleanup: exists=%v err=%v", exists, err)
	}
	row, err := app.Store.GetPresignSession(session.UploadID)
	if err != nil || row == nil || row.Mode != "cleanup" {
		close(barrier.resume)
		resumed = true
		<-done
		t.Fatalf("session state changed during active request cleanup: row=%v err=%v", row, err)
	}
	var reservations int
	if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM storagereservation WHERE token = ?`, "presign:"+session.UploadID).Scan(&reservations); err != nil || reservations != 1 {
		close(barrier.resume)
		resumed = true
		<-done
		t.Fatalf("reservation changed during active request cleanup: count=%d err=%v", reservations, err)
	}
	close(barrier.resume)
	resumed = true
	<-done
	if exists, err := base.FileExists(context.Background(), session.SavePath); err != nil || exists {
		t.Fatalf("request cleanup did not remove object: exists=%v err=%v", exists, err)
	}
	if row, err := app.Store.GetPresignSession(session.UploadID); err != nil || row != nil {
		t.Fatalf("request cleanup did not remove session: row=%v err=%v", row, err)
	}
	if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM storagereservation WHERE token = ?`, "presign:"+session.UploadID).Scan(&reservations); err != nil || reservations != 0 {
		t.Fatalf("request cleanup did not release reservation: count=%d err=%v", reservations, err)
	}
}

func TestPresignCleanupRetriesAfterSessionDeleteFailure(t *testing.T) {
	app := newTaskTestApp(t)
	app.Cfg.Replace(map[string]any{"storage_limit": 4096})
	base, err := app.Storage()
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("retry-cleanup")
	session := &repo.PresignSession{
		UploadID: "cleanup-session-delete-retry", Mode: "direct", FileName: "object.txt", FileSize: int64(len(payload)),
		SavePath: "share/data/cleanup-session-delete-retry/object.txt", ExpireValue: 1, ExpireStyle: "day",
		CreatedAt: repo.Now().Add(-time.Hour), ExpiresAt: repo.Now().Add(-time.Minute),
	}
	if err := app.Store.CreatePresignSession(session); err != nil {
		t.Fatal(err)
	}
	if err := app.ReserveStorage("presign:"+session.UploadID, session.FileSize, PresignSessionExpires, nil, 0); err != nil {
		t.Fatal(err)
	}
	if err := base.SaveFile(context.Background(), bytes.NewReader(payload), session.SavePath, "text/plain"); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Store.DB.Exec(`CREATE TRIGGER fail_cleanup_session_delete BEFORE DELETE ON presignuploadsession BEGIN SELECT RAISE(ABORT, 'injected session delete failure'); END`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	app.taskCleanExpiredPresign(ctx)
	// Object deletion succeeded but session deletion failed: retain cleanup
	// state and reservation so the next pass can retry.
	if exists, err := base.FileExists(ctx, session.SavePath); err != nil || exists {
		t.Fatalf("object should be deleted before session delete failure: exists=%v err=%v", exists, err)
	}
	row, err := app.Store.GetPresignSession(session.UploadID)
	if err != nil || row == nil || row.Mode != "cleanup" {
		t.Fatalf("cleanup row not retained after session delete failure: row=%v err=%v", row, err)
	}
	var reservations int
	if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM storagereservation WHERE token = ?`, "presign:"+session.UploadID).Scan(&reservations); err != nil || reservations != 1 {
		t.Fatalf("reservation not retained after failed cleanup: count=%d err=%v", reservations, err)
	}
	app.presignClaimMu.Lock()
	active := app.presignClaims[session.UploadID]
	app.presignClaimMu.Unlock()
	if active != 0 {
		t.Fatalf("cleanup ownership leaked after failure: %d", active)
	}
	if _, err := app.Store.DB.Exec(`DROP TRIGGER fail_cleanup_session_delete`); err != nil {
		t.Fatal(err)
	}
	app.taskCleanExpiredPresign(ctx)
	if row, err := app.Store.GetPresignSession(session.UploadID); err != nil || row != nil {
		t.Fatalf("cleanup retry did not remove session: row=%v err=%v", row, err)
	}
	if err := app.Store.DB.QueryRow(`SELECT COUNT(*) FROM storagereservation WHERE token = ?`, "presign:"+session.UploadID).Scan(&reservations); err != nil || reservations != 0 {
		t.Fatalf("cleanup retry did not release reservation: count=%d err=%v", reservations, err)
	}
}
