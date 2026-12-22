package httpapi_test

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func localShareDownloadRoutes(t *testing.T, env *testEnv) (string, []string) {
	t.Helper()
	root := env.app.LocalRoot()
	const payload = "0123456789abcdefghijklmnopqrstuvwxyz"
	target := filepath.Join(root, "handles.txt")
	if err := os.WriteFile(target, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	share, err := env.app.ShareLocalFile("handles.txt", 100, "count")
	if err != nil {
		t.Fatal(err)
	}
	code := share["code"].(string)
	token, _ := env.app.SelectToken(code, 0)
	routes := []string{
		"/share/select/?code=" + url.QueryEscape(code),
		"/share/download?code=" + url.QueryEscape(code) + "&key=" + url.QueryEscape(token),
	}
	return target, routes
}

func drainResponse(t *testing.T, resp *http.Response) []byte {
	t.Helper()
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestLocalShareDownloadClosesHandlesOnUsageFailure(t *testing.T) {
	env := newEnv(t)
	env.setup()
	target, routes := localShareDownloadRoutes(t, env)
	oldGC := debug.SetGCPercent(-1)
	defer func() {
		debug.SetGCPercent(oldGC)
		runtime.GC()
	}()

	checkFailure := func(t *testing.T, triggerSQL, dropSQL string, wantStatus int, wantBody string) {
		t.Helper()
		if _, err := env.app.Store.DB.Exec(triggerSQL); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := env.app.Store.DB.Exec(dropSQL); err != nil {
				t.Errorf("drop trigger: %v", err)
			}
		}()
		for _, route := range routes {
			// Warm up lazy route/runtime state before measuring.
			resp := env.req(http.MethodGet, route, nil, nil)
			body := drainResponse(t, resp)
			if resp.StatusCode != wantStatus || (wantBody != "" && !strings.Contains(string(body), wantBody)) {
				t.Fatalf("warmup %s: status=%d body=%s", route, resp.StatusCode, body)
			}
			before := measureOpenFileHandles(t, target)
			const requests = 24
			for i := 0; i < requests; i++ {
				resp := env.req(http.MethodGet, route, nil, nil)
				body := drainResponse(t, resp)
				if resp.StatusCode != wantStatus || (wantBody != "" && !strings.Contains(string(body), wantBody)) {
					t.Fatalf("%s request %d: status=%d body=%s", route, i, resp.StatusCode, body)
				}
			}
			after := measureOpenFileHandles(t, target)
			if delta := after - before; delta >= requests/2 {
				t.Fatalf("%s leaked handles on early return: before=%d after=%d delta=%d", route, before, after, delta)
			}
		}
	}

	t.Run("database error", func(t *testing.T) {
		checkFailure(t,
			`CREATE TRIGGER handle_test_usage_fail BEFORE UPDATE ON filecodes BEGIN SELECT RAISE(ABORT, 'injected usage failure'); END`,
			`DROP TRIGGER handle_test_usage_fail`, http.StatusInternalServerError, "")
	})
	t.Run("usage exhausted", func(t *testing.T) {
		checkFailure(t,
			`CREATE TRIGGER handle_test_usage_ignore BEFORE UPDATE ON filecodes BEGIN SELECT RAISE(IGNORE); END`,
			`DROP TRIGGER handle_test_usage_ignore`, http.StatusOK, "文件已过期")
	})
}

func TestLocalShareDownloadClosesHandlesOnSuccessfulPaths(t *testing.T) {
	env := newEnv(t)
	env.setup()
	target, routes := localShareDownloadRoutes(t, env)
	oldGC := debug.SetGCPercent(-1)
	defer func() {
		debug.SetGCPercent(oldGC)
		runtime.GC()
	}()

	for _, route := range routes {
		resp := env.req(http.MethodGet, route, nil, nil)
		body := drainResponse(t, resp)
		if resp.StatusCode != http.StatusOK || string(body) != "0123456789abcdefghijklmnopqrstuvwxyz" {
			t.Fatalf("warmup %s: status=%d body=%q", route, resp.StatusCode, body)
		}
		before := measureOpenFileHandles(t, target)
		const rounds = 8
		for i := 0; i < rounds; i++ {
			// Full download.
			resp := env.req(http.MethodGet, route, nil, nil)
			body := drainResponse(t, resp)
			if resp.StatusCode != http.StatusOK || len(body) == 0 {
				t.Fatalf("%s GET %d: status=%d body=%q", route, i, resp.StatusCode, body)
			}
			// Range download.
			resp = env.req(http.MethodGet, route, nil, map[string]string{"Range": "bytes=0-5"})
			part := drainResponse(t, resp)
			if resp.StatusCode != http.StatusPartialContent || string(part) != "012345" {
				t.Fatalf("%s Range %d: status=%d body=%q", route, i, resp.StatusCode, part)
			}
			// HEAD download.
			resp = env.req(http.MethodHead, route, nil, nil)
			_ = drainResponse(t, resp)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s HEAD %d: status=%d", route, i, resp.StatusCode)
			}
		}
		after := measureOpenFileHandles(t, target)
		if delta := after - before; delta >= rounds {
			t.Fatalf("%s leaked handles on download paths: before=%d after=%d delta=%d", route, before, after, delta)
		}
	}
}
