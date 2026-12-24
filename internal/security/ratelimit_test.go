package security

import (
	"errors"
	"testing"
	"time"
)

func TestIPRateLimiterResetAndWindow(t *testing.T) {
	limiter := NewIPRateLimiter(2, 1)
	if !limiter.Check("203.0.113.5") {
		t.Fatal("fresh ip should pass")
	}
	limiter.Add("203.0.113.5")
	limiter.Add("203.0.113.5")
	if limiter.Check("203.0.113.5") {
		t.Fatal("ip at limit should be blocked")
	}
	// IPv6 addresses in the same /64 share one bucket.
	limiter.Add("2001:db8:1:2::1")
	limiter.Add("2001:db8:1:2::2")
	if limiter.Check("2001:db8:1:2::ffff") {
		t.Fatal("ipv6 /64 bucket should be blocked")
	}
	limiter.Reset("203.0.113.5")
	if !limiter.Check("203.0.113.5") {
		t.Fatal("reset should clear the blocked bucket")
	}
}

type fakeDistributedLimiter struct {
	fail   bool
	counts map[string]int
}

func (f *fakeDistributedLimiter) LimitCheck(bucket, identity string, limit int, _ time.Duration) (bool, error) {
	if f.fail {
		return false, errors.New("redis down")
	}
	return f.counts[bucket+":"+identity] < limit, nil
}

func (f *fakeDistributedLimiter) LimitAdd(bucket, identity string, _ int, _ time.Duration) (int, error) {
	if f.fail {
		return 0, errors.New("redis down")
	}
	key := bucket + ":" + identity
	f.counts[key]++
	return f.counts[key], nil
}

func (f *fakeDistributedLimiter) LimitReset(bucket, identity string, _ time.Duration) {
	delete(f.counts, bucket+":"+identity)
}

func TestRateLimiterUsesDistributedBackendAndFallsBack(t *testing.T) {
	limiter := NewIPRateLimiter(2, 1)
	backend := &fakeDistributedLimiter{counts: map[string]int{}}
	limiter.BindRedis(backend, "login")
	if !limiter.Check("203.0.113.7") {
		t.Fatal("empty distributed bucket should allow")
	}
	limiter.Add("203.0.113.7")
	limiter.Add("203.0.113.7")
	if limiter.Check("203.0.113.7") {
		t.Fatal("distributed backend should block after limit")
	}
	limiter.Reset("203.0.113.7")
	if !limiter.Check("203.0.113.7") {
		t.Fatal("distributed reset should allow again")
	}

	// When Redis fails, the limiter falls back to its in-process counter.
	backend.fail = true
	limiter.Add("203.0.113.8")
	limiter.Add("203.0.113.8")
	if limiter.Check("203.0.113.8") {
		t.Fatal("memory fallback should block after limit")
	}
	limiter.Reset("203.0.113.8")
	if !limiter.Check("203.0.113.8") {
		t.Fatal("reset should clear memory fallback")
	}
}
