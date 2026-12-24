package cache

import (
	"errors"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestRedisValidationAndDisabledStatus(t *testing.T) {
	disabled := NewRedis()
	status := disabled.Status()
	if status.Enabled || status.Connected || status.Mode != "memory" {
		t.Fatalf("disabled status = %+v", status)
	}
	if err := ValidateURL(""); err != nil {
		t.Fatalf("empty URL should be allowed: %v", err)
	}
	for _, good := range []string{"redis://localhost:6379/0", "rediss://:secret@cache.example:6380/2"} {
		if err := ValidateURL(good); err != nil {
			t.Fatalf("ValidateURL(%q) = %v", good, err)
		}
	}
	for _, bad := range []string{"http://localhost:6379", "redis://", "not-a-url", "redis://host:badport"} {
		if err := ValidateURL(bad); err == nil {
			t.Fatalf("ValidateURL(%q) accepted invalid URL", bad)
		}
	}

	// Enabled without a URL must degrade immediately without network I/O.
	broken := NewRedis()
	broken.Configure(Config{Enabled: true, Prefix: "demo"})
	status = broken.Status()
	if !status.Enabled || status.Configured || !status.Degraded || status.Mode != "degraded" || status.Endpoint != "" {
		t.Fatalf("missing URL status = %+v", status)
	}
	if status.LastError == "" {
		t.Fatal("degraded status should explain the cause")
	}

	// Invalid URLs keep the enabled/configured flags and report degraded mode
	// without attempting any network connection.
	badURL := NewRedis()
	badURL.Configure(Config{Enabled: true, URL: "http://cache.example:6379/0", Prefix: "demo:"})
	status = badURL.Status()
	if !status.Enabled || !status.Configured || !status.Degraded || status.Mode != "degraded" {
		t.Fatalf("invalid URL status = %+v", status)
	}
	if status.Endpoint != "" || status.Prefix != "demo:" || status.LastError == "" {
		t.Fatalf("invalid URL status details = %+v", status)
	}
}

func TestRedisEndpointSanitizationDropsCredentials(t *testing.T) {
	if got := sanitizeEndpoint("redis://user:super-secret@cache.example:6379/3"); got != "redis://cache.example:6379/3" {
		t.Fatalf("sanitized endpoint = %q", got)
	}
	if got := normalizePrefix("qingyu"); got != "qingyu:" {
		t.Fatalf("normalizePrefix = %q, want trailing colon", got)
	}
	if got := normalizePrefix(""); got != DefaultPrefix {
		t.Fatalf("normalizePrefix empty = %q", got)
	}
}

func TestRedisConfigureIsAsyncAndRecovers(t *testing.T) {
	r := NewRedis()
	gate := make(chan struct{})
	r.mu.Lock()
	r.pingHook = func(*redis.Client) error {
		<-gate
		return errors.New("connection refused")
	}
	r.mu.Unlock()

	start := time.Now()
	r.Configure(Config{Enabled: true, URL: "redis://cache.example:6379/0", Prefix: "demo", Timeout: 30 * time.Second})
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("Configure blocked for %v; probing must be asynchronous", elapsed)
	}
	status := r.Status()
	if !status.Enabled || !status.Configured || status.Connected || status.Mode != "connecting" || !status.Degraded {
		t.Fatalf("connecting status = %+v", status)
	}
	if status.Endpoint != "redis://cache.example:6379/0" || status.Prefix != "demo:" {
		t.Fatalf("connecting status details = %+v", status)
	}

	close(gate)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		status = r.Status()
		if status.Mode == "degraded" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if status.Mode != "degraded" || !status.Degraded || status.Connected || status.LastError == "" {
		t.Fatalf("failed probe status = %+v", status)
	}

	r.mu.Lock()
	r.pingHook = func(*redis.Client) error { return nil }
	r.mu.Unlock()
	r.HealthCheck()
	status = r.Status()
	if !status.Connected || status.Degraded || status.Mode != "redis" || !status.Enabled || !status.Configured {
		t.Fatalf("recovered status = %+v", status)
	}
}
