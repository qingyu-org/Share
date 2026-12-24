// Package cache provides an optional Redis-backed cache and rate-limit store.
// Every operation fails open: when Redis is disabled, unreachable or degraded,
// callers fall back to in-process state or SQLite.
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	DefaultPrefix  = "qingyu:share:"
	DefaultTimeout = 2 * time.Second
	// OperationTimeout caps cache/rate-limit round trips so a stalled Redis
	// connection falls back to in-process state quickly on request paths.
	OperationTimeout = time.Second
)

// Config is the runtime Redis configuration (environment overrides already
// applied by config.Settings).
type Config struct {
	Enabled bool
	URL     string
	Prefix  string
	Timeout time.Duration
}

// Status is safe to expose to administrators; credentials are never included.
type Status struct {
	Enabled     bool   `json:"enabled"`
	Configured  bool   `json:"configured"`
	Connected   bool   `json:"connected"`
	Degraded    bool   `json:"degraded"`
	Mode        string `json:"mode"`
	Endpoint    string `json:"endpoint"`
	Prefix      string `json:"prefix"`
	LastError   string `json:"last_error"`
	LastCheckAt string `json:"last_check_at"`
	LatencyMs   int64  `json:"latency_ms"`
}

// ValidateURL checks an optional redis:// or rediss:// connection URL.
func ValidateURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("Redis 地址格式不正确")
	}
	if u.Scheme != "redis" && u.Scheme != "rediss" {
		return fmt.Errorf("Redis 地址必须使用 redis:// 或 rediss://")
	}
	if u.Host == "" {
		return fmt.Errorf("Redis 地址缺少主机名")
	}
	return nil
}

func normalizePrefix(prefix string) string {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return DefaultPrefix
	}
	if !strings.HasSuffix(prefix, ":") {
		prefix += ":"
	}
	return prefix
}

func sanitizeEndpoint(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "redis" && u.Scheme != "rediss") {
		return ""
	}
	return u.Scheme + "://" + u.Host + u.Path
}

// Redis manages one optional Redis client and its health state.
type Redis struct {
	mu        sync.RWMutex
	client    *redis.Client
	cfg       Config
	hasConfig bool
	status    Status
	lastErr   string
	lastCheck time.Time
	latencyMs int64
	pingHook  func(*redis.Client) error
}

// NewRedis creates a disabled manager.
func NewRedis() *Redis {
	return &Redis{status: Status{Mode: "memory", Prefix: DefaultPrefix}}
}

// Configure applies a new configuration. Identical configurations are a no-op
// so frequent settings refreshes do not reconnect or ping Redis.
func (r *Redis) Configure(cfg Config) {
	cfg.URL = strings.TrimSpace(cfg.URL)
	cfg.Prefix = normalizePrefix(cfg.Prefix)
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	if cfg.Timeout > 30*time.Second {
		cfg.Timeout = 30 * time.Second
	}

	r.mu.Lock()
	if r.hasConfig && r.cfg == cfg {
		r.mu.Unlock()
		return
	}
	r.hasConfig = true
	r.cfg = cfg
	r.closeLocked()
	r.lastErr = ""
	r.lastCheck = time.Time{}
	r.latencyMs = 0
	next := Status{
		Enabled:  cfg.Enabled,
		Mode:     "memory",
		Prefix:   cfg.Prefix,
		Endpoint: sanitizeEndpoint(cfg.URL),
	}
	if !cfg.Enabled {
		next.Configured = false
		r.status = next
		r.mu.Unlock()
		return
	}
	if cfg.URL == "" {
		next.Degraded = true
		next.Mode = "degraded"
		next.LastError = "已启用 Redis 但未填写连接地址"
		r.status = next
		r.mu.Unlock()
		return
	}
	if err := ValidateURL(cfg.URL); err != nil {
		next.Degraded = true
		next.Mode = "degraded"
		next.Configured = true
		next.LastError = err.Error()
		r.status = next
		r.mu.Unlock()
		return
	}
	opts, err := redis.ParseURL(cfg.URL)
	if err != nil {
		next.Degraded = true
		next.Mode = "degraded"
		next.Configured = true
		next.LastError = "Redis 连接参数解析失败"
		r.status = next
		r.mu.Unlock()
		return
	}
	opTimeout := cfg.Timeout
	if opTimeout > OperationTimeout {
		opTimeout = OperationTimeout
	}
	opts.DialTimeout = cfg.Timeout
	opts.ReadTimeout = opTimeout
	opts.WriteTimeout = opTimeout
	opts.MaxRetries = -1
	r.client = redis.NewClient(opts)
	next.Configured = true
	next.Mode = "connecting"
	next.Degraded = true
	r.status = next
	client := r.client
	r.mu.Unlock()

	// Probe in the background: settings saves and startup must never wait for
	// an unreachable Redis endpoint before falling back to local state.
	go r.ping(client)
}

func (r *Redis) closeLocked() {
	if r.client != nil {
		_ = r.client.Close()
		r.client = nil
	}
}

// Close closes the underlying client.
func (r *Redis) Close() {
	r.mu.Lock()
	r.closeLocked()
	r.mu.Unlock()
}

func (r *Redis) ping(client *redis.Client) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), r.timeout())
	r.mu.RLock()
	hook := r.pingHook
	r.mu.RUnlock()
	var err error
	if hook != nil {
		err = hook(client)
	} else {
		err = client.Ping(ctx).Err()
	}
	cancel()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.client != client {
		return // configuration changed while pinging
	}
	r.lastCheck = time.Now()
	r.latencyMs = time.Since(start).Milliseconds()
	if err != nil {
		r.lastErr = err.Error()
		r.status.Connected = false
		r.status.Degraded = true
		r.status.Mode = "degraded"
		r.status.LastError = r.lastErr
	} else {
		r.lastErr = ""
		r.status.Connected = true
		r.status.Degraded = false
		r.status.Mode = "redis"
		r.status.LastError = ""
	}
	if !r.lastCheck.IsZero() {
		r.status.LastCheckAt = r.lastCheck.Format(time.RFC3339)
	}
	r.status.LatencyMs = r.latencyMs
}

func (r *Redis) timeout() time.Duration {
	r.mu.RLock()
	timeout := r.cfg.Timeout
	r.mu.RUnlock()
	if timeout <= 0 {
		return DefaultTimeout
	}
	return timeout
}

func (r *Redis) opTimeout() time.Duration {
	timeout := r.timeout()
	if timeout > OperationTimeout {
		return OperationTimeout
	}
	return timeout
}

// HealthCheck retries a configured Redis client (used by background tasks).
func (r *Redis) HealthCheck() {
	r.mu.RLock()
	client := r.client
	enabled := r.cfg.Enabled
	configured := r.status.Configured
	r.mu.RUnlock()
	if !enabled || !configured || client == nil {
		return
	}
	r.ping(client)
}

func (r *Redis) clientForOperation() (*redis.Client, string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.client == nil || !r.cfg.Enabled || !r.status.Connected {
		return nil, ""
	}
	return r.client, r.cfg.Prefix
}

func (r *Redis) markFailure(err error) {
	if err == nil {
		return
	}
	r.mu.Lock()
	r.lastErr = err.Error()
	r.status.Connected = false
	r.status.Degraded = true
	r.status.Mode = "degraded"
	r.status.LastError = r.lastErr
	r.lastCheck = time.Now()
	r.status.LastCheckAt = r.lastCheck.Format(time.RFC3339)
	r.mu.Unlock()
}

// Enabled reports whether Redis is configured as enabled (even if degraded).
func (r *Redis) Enabled() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg.Enabled
}

// Status returns a credential-free snapshot for the system status page.
func (r *Redis) Status() Status {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.status
}

func (r *Redis) key(prefix, key string) string {
	return prefix + strings.TrimLeft(key, ":")
}

// GetJSON reads a JSON value; returns false on miss, disabled, or failure.
func (r *Redis) GetJSON(key string, dest any) bool {
	client, prefix := r.clientForOperation()
	if client == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.opTimeout())
	defer cancel()
	raw, err := client.Get(ctx, r.key(prefix, key)).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			r.markFailure(err)
		}
		return false
	}
	if err := json.Unmarshal(raw, dest); err != nil {
		return false
	}
	return true
}

// SetJSON writes a JSON value with a TTL; failures are swallowed.
func (r *Redis) SetJSON(key string, value any, ttl time.Duration) bool {
	client, prefix := r.clientForOperation()
	if client == nil {
		return false
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.opTimeout())
	defer cancel()
	if err := client.Set(ctx, r.key(prefix, key), raw, ttl).Err(); err != nil {
		r.markFailure(err)
		return false
	}
	return true
}

// Del removes cache keys; failures are swallowed.
func (r *Redis) Del(keys ...string) {
	client, prefix := r.clientForOperation()
	if client == nil || len(keys) == 0 {
		return
	}
	full := make([]string, 0, len(keys))
	for _, key := range keys {
		full = append(full, r.key(prefix, key))
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.opTimeout())
	defer cancel()
	if err := client.Del(ctx, full...).Err(); err != nil {
		r.markFailure(err)
	}
}

func limitKey(prefix, bucket, identity string, window time.Duration) string {
	return fmt.Sprintf("%sratelimit:%s:%s:%d", prefix, bucket, identity, int64(window.Seconds()))
}

// limitAddScript increments the counter and guarantees the key always expires,
// even if a previous attempt failed between INCR and PEXPIRE.
var limitAddScript = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
if redis.call('PTTL', KEYS[1]) < 0 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return n
`)

// LimitCheck reports whether identity is still below limit for the window.
func (r *Redis) LimitCheck(bucket, identity string, limit int, window time.Duration) (bool, error) {
	client, prefix := r.clientForOperation()
	if client == nil {
		return false, fmt.Errorf("redis unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.opTimeout())
	defer cancel()
	n, err := client.Get(ctx, limitKey(prefix, bucket, identity, window)).Int()
	if errors.Is(err, redis.Nil) {
		return true, nil
	}
	if err != nil {
		r.markFailure(err)
		return false, err
	}
	return n < limit, nil
}

// LimitAdd increments the identity counter and sets its expiry on first use.
func (r *Redis) LimitAdd(bucket, identity string, limit int, window time.Duration) (int, error) {
	client, prefix := r.clientForOperation()
	if client == nil {
		return 0, fmt.Errorf("redis unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.opTimeout())
	defer cancel()
	key := limitKey(prefix, bucket, identity, window)
	windowMs := window.Milliseconds()
	if windowMs < 1 {
		windowMs = 1
	}
	n, err := limitAddScript.Run(ctx, client, []string{key}, windowMs).Int64()
	if err != nil {
		r.markFailure(err)
		return 0, err
	}
	return int(n), nil
}

// LimitReset clears an identity counter for the window.
func (r *Redis) LimitReset(bucket, identity string, window time.Duration) {
	client, prefix := r.clientForOperation()
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.opTimeout())
	defer cancel()
	if err := client.Del(ctx, limitKey(prefix, bucket, identity, window)).Err(); err != nil {
		r.markFailure(err)
	}
}
