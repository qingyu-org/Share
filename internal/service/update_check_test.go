package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSemverComparisonForUpdateCheck(t *testing.T) {
	cases := []struct {
		current, latest string
		want            bool
		comparable      bool
	}{
		{"2.21.0", "2.22.0", true, true},
		{"2.21.0", "v2.21.0", false, true},
		{"2.21.0", "v2.21.1", true, true},
		{"2.21.0", "v2.20.9", false, true},
		{"2.21.0-rc.1", "v2.21.0", true, true},
		{"2.21.0", "v2.21.0-rc.1", false, true},
		{"2.21.0-rc.2", "v2.21.0-rc.10", true, true},
		{"2.21.0", "v2.9223372036854775808.0", true, true},
		{"2.22.0-9999999999999999999", "v2.22.0-10000000000000000000", true, true},
		{"2.22.0-10000000000000000000", "v2.22.0-9999999999999999999", false, true},
		{"dev", "v2.22.0", false, false},
		{"2.21.0", "not-a-version", false, false},
	}
	for _, tc := range cases {
		got, ok := isNewerVersion(tc.current, tc.latest)
		if ok != tc.comparable || got != tc.want {
			t.Fatalf("isNewerVersion(%q, %q) = (%v, %v), want (%v, %v)", tc.current, tc.latest, got, ok, tc.want, tc.comparable)
		}
	}
}

func TestUpdateCheckCachesAndForceRefresh(t *testing.T) {
	app := newTaskTestApp(t)
	app.Version = "2.21.0"
	requests := 0
	status := http.StatusOK
	app.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.URL.String() != updateLatestURL {
			t.Fatalf("update URL = %q, want %q", req.URL.String(), updateLatestURL)
		}
		if !strings.HasPrefix(req.Header.Get("User-Agent"), "QingyuShare/2.21.0") {
			t.Fatalf("unexpected User-Agent: %q", req.Header.Get("User-Agent"))
		}
		if status != http.StatusOK {
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("rate limited"))}, nil
		}
		header := make(http.Header)
		header.Set("Location", "https://github.com/qingyu-org/Share/releases/tag/v2.22.0")
		return &http.Response{StatusCode: http.StatusFound, Header: header, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}

	first := app.UpdateCheck(context.Background(), false)
	if first["update_available"] != true || first["latest_version"] != "2.22.0" ||
		first["current_version"] != "2.21.0" || first["from_cache"] != false || first["error"] != nil {
		t.Fatalf("first update check = %v", first)
	}
	if first["release_url"] != "https://github.com/qingyu-org/Share/releases/tag/v2.22.0" {
		t.Fatalf("release_url = %v", first["release_url"])
	}
	second := app.UpdateCheck(context.Background(), false)
	if second["from_cache"] != true || second["update_available"] != true || requests != 1 {
		t.Fatalf("cached update check = %v, requests=%d", second, requests)
	}
	refreshed := app.UpdateCheck(context.Background(), true)
	if refreshed["from_cache"] != false || requests != 2 {
		t.Fatalf("forced update check = %v, requests=%d", refreshed, requests)
	}

	// Failures are returned gracefully and cached briefly instead of breaking
	// the admin console.
	status = http.StatusForbidden
	failed := app.UpdateCheck(context.Background(), true)
	if failed["update_available"] != false || failed["latest_version"] != nil {
		t.Fatalf("failed update check = %v", failed)
	}
	if msg, _ := failed["error"].(string); !strings.Contains(msg, "403") {
		t.Fatalf("failed update check error = %v", failed["error"])
	}
	failedCached := app.UpdateCheck(context.Background(), false)
	if failedCached["from_cache"] != true || requests != 3 {
		t.Fatalf("cached failure = %v, requests=%d", failedCached, requests)
	}
}

func TestUpdateCheckCoalescesConcurrentForcedRefreshes(t *testing.T) {
	app := newTaskTestApp(t)
	app.Version = "2.21.0"
	var mu sync.Mutex
	requests := 0
	app.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		requests++
		mu.Unlock()
		time.Sleep(150 * time.Millisecond)
		header := make(http.Header)
		header.Set("Location", "https://github.com/qingyu-org/Share/releases/tag/v2.22.0")
		return &http.Response{StatusCode: http.StatusFound, Header: header, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}

	var wg sync.WaitGroup
	results := make([]map[string]any, 3)
	start := time.Now()
	for i := range results {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = app.UpdateCheck(context.Background(), true)
		}(i)
	}
	wg.Wait()
	elapsed := time.Since(start)
	mu.Lock()
	gotRequests := requests
	mu.Unlock()
	if gotRequests != 1 {
		t.Fatalf("concurrent forced refreshes made %d upstream requests, want 1", gotRequests)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("concurrent refreshes took %v, want coalesced", elapsed)
	}
	for i, result := range results {
		if result["update_available"] != true || result["latest_version"] != "2.22.0" {
			t.Fatalf("result %d = %v", i, result)
		}
	}
}

func TestUpdateCheckCanceledWaiterDoesNotStartUpstream(t *testing.T) {
	app := newTaskTestApp(t)
	app.Version = "2.21.0"
	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	requests := 0
	app.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		requests++
		mu.Unlock()
		close(started)
		<-release
		header := make(http.Header)
		header.Set("Location", "https://github.com/qingyu-org/Share/releases/tag/v2.22.0")
		return &http.Response{StatusCode: http.StatusFound, Header: header, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}

	firstDone := make(chan map[string]any, 1)
	go func() {
		firstDone <- app.UpdateCheck(context.Background(), true)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first update request did not start")
	}
	waitCtx, cancel := context.WithCancel(context.Background())
	waiterDone := make(chan map[string]any, 1)
	go func() {
		waiterDone <- app.UpdateCheck(waitCtx, true)
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case canceled := <-waiterDone:
		if canceled["error"] != "检查更新已取消" {
			t.Fatalf("canceled waiter result = %v", canceled)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled waiter did not return")
	}
	close(release)
	select {
	case first := <-firstDone:
		if first["update_available"] != true {
			t.Fatalf("first result = %v", first)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first update request did not finish")
	}
	mu.Lock()
	gotRequests := requests
	mu.Unlock()
	if gotRequests != 1 {
		t.Fatalf("canceled waiter caused %d upstream requests, want 1", gotRequests)
	}
}

func TestUpdateCheckContextCancellationPropagatesAndIsNotCached(t *testing.T) {
	app := newTaskTestApp(t)
	app.Version = "2.21.0"
	var mu sync.Mutex
	requests := 0
	app.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		requests++
		mu.Unlock()
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	result := app.UpdateCheck(ctx, false)
	if result["update_available"] != false {
		t.Fatalf("canceled result = %v", result)
	}
	if msg, _ := result["error"].(string); msg == "" {
		t.Fatalf("canceled result missing error: %v", result)
	}
	// Cancellation errors are not cached; a later call retries upstream.
	app.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		requests++
		mu.Unlock()
		header := make(http.Header)
		header.Set("Location", "https://github.com/qingyu-org/Share/releases/tag/v2.22.0")
		return &http.Response{StatusCode: http.StatusFound, Header: header, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	retry := app.UpdateCheck(context.Background(), false)
	if retry["update_available"] != true || retry["from_cache"] != false {
		t.Fatalf("retry after cancellation = %v", retry)
	}
	mu.Lock()
	gotRequests := requests
	mu.Unlock()
	if gotRequests != 2 {
		t.Fatalf("requests after cancellation retry = %d, want 2", gotRequests)
	}
}

func TestUpdateCheckLeaderCancelKeepsSharedFetchForWaiter(t *testing.T) {
	app := newTaskTestApp(t)
	app.Version = "2.21.0"
	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	requests := 0
	app.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		requests++
		mu.Unlock()
		close(started)
		<-release
		header := make(http.Header)
		header.Set("Location", "https://github.com/qingyu-org/Share/releases/tag/v2.22.0")
		return &http.Response{StatusCode: http.StatusFound, Header: header, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderDone := make(chan map[string]any, 1)
	go func() { leaderDone <- app.UpdateCheck(leaderCtx, true) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("leader request did not start")
	}
	waiterDone := make(chan map[string]any, 1)
	go func() { waiterDone <- app.UpdateCheck(context.Background(), true) }()
	time.Sleep(30 * time.Millisecond)
	cancelLeader()
	select {
	case leader := <-leaderDone:
		if leader["error"] != "检查更新已取消" {
			t.Fatalf("leader cancel result = %v", leader)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("leader did not return after cancel")
	}
	// The shared upstream request must remain alive for the other admin.
	select {
	case waiter := <-waiterDone:
		t.Fatalf("waiter finished before upstream released: %v", waiter)
	case <-time.After(80 * time.Millisecond):
	}
	close(release)
	select {
	case waiter := <-waiterDone:
		if waiter["update_available"] != true || waiter["latest_version"] != "2.22.0" {
			t.Fatalf("waiter result = %v", waiter)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not receive shared result")
	}
	mu.Lock()
	gotRequests := requests
	mu.Unlock()
	if gotRequests != 1 {
		t.Fatalf("shared fetch made %d upstream requests, want 1", gotRequests)
	}
}
