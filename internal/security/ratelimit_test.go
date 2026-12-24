package security

import "testing"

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
