package service

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/qingyu-org/Share/internal/repo"
)

func TestConcurrentStorageReservationsRespectLimit(t *testing.T) {
	app := newTaskTestApp(t)
	app.Cfg.Replace(map[string]any{"storage_limit": 100})

	const workers = 16
	var wg sync.WaitGroup
	var admittedMu sync.Mutex
	admittedTokens := make([]string, 0, 3)
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			token := fmt.Sprintf("token-%d", i)
			err := app.ReserveStorage(token, 30, 3600, nil, 0)
			if err == nil {
				admittedMu.Lock()
				admittedTokens = append(admittedTokens, token)
				admittedMu.Unlock()
				return
			}
			errCh <- err
		}(i)
	}
	wg.Wait()
	close(errCh)
	if got := len(admittedTokens); got != 3 {
		t.Fatalf("admitted reservations = %d, want 3 (limit 100 / 30 bytes)", got)
	}
	if rejected := len(errCh); rejected != workers-3 {
		t.Fatalf("rejected reservations = %d, want %d", rejected, workers-3)
	}
	_, _, reserved, err := app.Store.StorageUsage()
	if err != nil {
		t.Fatal(err)
	}
	if reserved != 90 {
		t.Fatalf("reserved bytes = %d, want 90", reserved)
	}

	// Releasing an admitted reservation frees exactly one slot for a new admission.
	app.ReleaseStorage(admittedTokens[0])
	if err := app.ReserveStorage("token-after-release", 30, 3600, nil, 0); err != nil {
		t.Fatalf("reservation after release: %v", err)
	}
	_, _, reserved, err = app.Store.StorageUsage()
	if err != nil {
		t.Fatal(err)
	}
	if reserved != 90 {
		t.Fatalf("reserved bytes after release/retry = %d, want 90", reserved)
	}
}

func TestConcurrentUploadQuotaReservationsRespectLimit(t *testing.T) {
	app := newTaskTestApp(t)
	app.Cfg.Replace(map[string]any{"default_daily_upload_bytes": 100})
	uid := int64(42)
	actor := &Actor{ID: uid, UserID: &uid, User: &repo.User{ID: uid, Role: "user"}}

	const workers = 16
	var wg sync.WaitGroup
	var admitted atomic.Int64
	reservations := make(chan *QuotaReservation, workers)
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := app.EnforceUploadQuota(actor, 30, true)
			if err == nil {
				admitted.Add(1)
				reservations <- res
				return
			}
			errCh <- err
		}()
	}
	wg.Wait()
	close(reservations)
	close(errCh)
	if got := admitted.Load(); got != 3 {
		t.Fatalf("admitted upload quotas = %d, want 3 (100 / 30 bytes)", got)
	}
	if rejected := len(errCh); rejected != workers-3 {
		t.Fatalf("rejected upload quotas = %d, want %d", rejected, workers-3)
	}
	usage, err := app.Store.UsageSnapshot(uid)
	if err != nil || usage == nil {
		t.Fatalf("usage snapshot: %v %v", usage, err)
	}
	if usage.UploadBytes != 90 || usage.UploadCount != 3 {
		t.Fatalf("usage after contention = bytes %d count %d, want 90/3", usage.UploadBytes, usage.UploadCount)
	}

	// Releasing one admitted reservation lets a subsequent request through.
	app.ReleaseUploadQuota(<-reservations)
	if _, err := app.EnforceUploadQuota(actor, 30, true); err != nil {
		t.Fatalf("upload quota after release: %v", err)
	}
	usage, err = app.Store.UsageSnapshot(uid)
	if err != nil || usage == nil {
		t.Fatalf("usage snapshot 2: %v %v", usage, err)
	}
	if usage.UploadBytes != 90 {
		t.Fatalf("usage bytes after release/retry = %d, want 90", usage.UploadBytes)
	}
}

func TestConcurrentGuestUploadQuotaReservationsAndRelease(t *testing.T) {
	app := newTaskTestApp(t)
	app.Cfg.Replace(map[string]any{"guest_daily_upload_bytes": 100})
	actor := app.GuestActor("203.0.113.50", "")

	const workers = 16
	var wg sync.WaitGroup
	var admitted atomic.Int64
	reservations := make(chan *QuotaReservation, workers)
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := app.EnforceUploadQuota(actor, 30, true)
			if err == nil {
				admitted.Add(1)
				reservations <- res
				return
			}
			errCh <- err
		}()
	}
	wg.Wait()
	close(reservations)
	close(errCh)
	if got := admitted.Load(); got != 3 {
		t.Fatalf("admitted guest upload quotas = %d, want 3", got)
	}
	if rejected := len(errCh); rejected != workers-3 {
		t.Fatalf("rejected guest upload quotas = %d, want %d", rejected, workers-3)
	}
	usage, err := app.Store.GuestUsageSnapshot("203.0.113.50")
	if err != nil || usage == nil || usage.UploadBytes != 90 || usage.UploadCount != 3 {
		t.Fatalf("guest usage = %+v err=%v", usage, err)
	}
	app.ReleaseUploadQuota(<-reservations)
	if _, err := app.EnforceUploadQuota(actor, 30, true); err != nil {
		t.Fatalf("guest upload quota after release: %v", err)
	}
	// IPv6 addresses in the same /64 share one guest quota bucket.
	app.Cfg.Replace(map[string]any{"guest_daily_upload_count": 1})
	a1 := app.GuestActor("2001:db8:1:2::1", "")
	a2 := app.GuestActor("2001:db8:1:2::2", "")
	if _, err := app.EnforceUploadQuota(a1, 1, true); err != nil {
		t.Fatalf("first IPv6 guest quota: %v", err)
	}
	if _, err := app.EnforceUploadQuota(a2, 1, true); err == nil {
		t.Fatal("second address in same IPv6 /64 should share quota")
	}
}
