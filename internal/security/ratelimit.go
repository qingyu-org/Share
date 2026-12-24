package security

import (
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const defaultMaxTrackedIPs = 10000

type ipRecord struct {
	count    int
	lastSeen time.Time
}

// IPRateLimiter is a bounded in-process sliding-window failure/attempt limiter.
type IPRateLimiter struct {
	mu      sync.Mutex
	ips     map[string]*ipRecord
	order   []string
	count   int
	minutes int
	maxIPs  int
}

func NewIPRateLimiter(count, minutes int) *IPRateLimiter {
	if count <= 0 {
		count = 1
	}
	if minutes <= 0 {
		minutes = 1
	}
	return &IPRateLimiter{ips: map[string]*ipRecord{}, count: count, minutes: minutes, maxIPs: defaultMaxTrackedIPs}
}

func (l *IPRateLimiter) SetLimit(count, minutes int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if count <= 0 {
		count = 1
	}
	if minutes <= 0 {
		minutes = 1
	}
	l.count = count
	l.minutes = minutes
}

// RateLimitKey groups IPv6 addresses by /64 to avoid rotating-address bypass.
func RateLimitKey(ip string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return ip
	}
	if addr.Is6() {
		prefix, err := addr.Prefix(64)
		if err == nil {
			return prefix.String()
		}
	}
	return addr.String()
}

func (l *IPRateLimiter) window() time.Duration {
	return time.Duration(l.minutes) * time.Minute
}

func (l *IPRateLimiter) Check(ip string) bool {
	key := RateLimitKey(ip)
	l.mu.Lock()
	defer l.mu.Unlock()
	rec, ok := l.ips[key]
	if !ok {
		return true
	}
	if rec.count >= l.count {
		if rec.lastSeen.Add(l.window()).After(time.Now()) {
			return false
		}
		l.removeLocked(key)
	}
	return true
}

func (l *IPRateLimiter) removeLocked(key string) {
	delete(l.ips, key)
	for i, k := range l.order {
		if k == key {
			l.order = append(l.order[:i], l.order[i+1:]...)
			break
		}
	}
}

func (l *IPRateLimiter) Add(ip string) int {
	key := RateLimitKey(ip)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	rec, ok := l.ips[key]
	if !ok {
		rec = &ipRecord{}
		l.ips[key] = rec
		l.order = append(l.order, key)
	} else {
		for i, k := range l.order {
			if k == key {
				l.order = append(l.order[:i], l.order[i+1:]...)
				break
			}
		}
		l.order = append(l.order, key)
	}
	rec.count++
	rec.lastSeen = now
	for len(l.order) > l.maxIPs {
		oldest := l.order[0]
		l.order = l.order[1:]
		delete(l.ips, oldest)
	}
	return rec.count
}

func (l *IPRateLimiter) RemoveExpired() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-l.window())
	for len(l.order) > 0 {
		oldest := l.order[0]
		rec, ok := l.ips[oldest]
		if ok && rec.lastSeen.Before(cutoff) {
			l.order = l.order[1:]
			delete(l.ips, oldest)
			continue
		}
		break
	}
}

func (l *IPRateLimiter) Reset(ip string) {
	key := RateLimitKey(ip)
	l.mu.Lock()
	l.removeLocked(key)
	l.mu.Unlock()
}

func (l *IPRateLimiter) Clear() {
	l.mu.Lock()
	l.ips = map[string]*ipRecord{}
	l.order = nil
	l.mu.Unlock()
}

// Client IP / trusted proxies -------------------------------------------------

func parseTrustedProxies(raw []string) []netip.Prefix {
	var out []netip.Prefix
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			if p, err := netip.ParsePrefix(item); err == nil {
				out = append(out, p.Masked())
			}
			continue
		}
		if a, err := netip.ParseAddr(item); err == nil {
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	return out
}

func isTrustedProxy(ipStr string, trusted []netip.Prefix) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(ipStr))
	if err != nil {
		return false
	}
	for _, p := range trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// GetClientIP resolves the effective client address, honoring trusted proxies.
func GetClientIP(remoteAddr string, headers map[string]string, trustedRaw []string, forwardedAllowIPs string) string {
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" || host == "@" {
		host = "unknown"
	}
	trusted := parseTrustedProxies(trustedRaw)
	if strings.TrimSpace(forwardedAllowIPs) != "" {
		trusted = append(trusted, parseTrustedProxies(strings.Split(forwardedAllowIPs, ","))...)
	}
	if !isTrustedProxy(host, trusted) {
		return host
	}
	if xff := headerGet(headers, "X-Forwarded-For"); xff != "" {
		chain := make([]string, 0)
		for _, part := range strings.Split(xff, ",") {
			if p := strings.TrimSpace(part); p != "" {
				chain = append(chain, p)
			}
		}
		if len(chain) == 0 {
			return host
		}
		for i := len(chain) - 1; i >= 0; i-- {
			candidate := chain[i]
			if net.ParseIP(candidate) == nil {
				return host
			}
			if !isTrustedProxy(candidate, trusted) {
				return candidate
			}
		}
		return chain[0]
	}
	if realIP := headerGet(headers, "X-Real-IP"); realIP != "" {
		if net.ParseIP(strings.TrimSpace(realIP)) == nil {
			return host
		}
		return strings.TrimSpace(realIP)
	}
	return host
}

func headerGet(headers map[string]string, name string) string {
	if v, ok := headers[name]; ok {
		return v
	}
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}
