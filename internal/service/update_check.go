package service

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/repo"
)

const (
	updateRepo           = "qingyu-org/Share"
	updateLatestURL      = "https://github.com/" + updateRepo + "/releases/latest"
	updateReleaseBaseURL = "https://github.com/" + updateRepo + "/releases/tag/"
	updateReleasePath    = "/" + updateRepo + "/releases/tag/"
	updateCacheTTL       = 6 * time.Hour
	updateErrorCacheTTL  = 5 * time.Minute
	updateRequestTimeout = 10 * time.Second
)

type githubRelease struct {
	TagName string
	Name    string
	HTMLURL string
}

type parsedVersion struct {
	core [3]string
	pre  []string
}

type updateFlight struct {
	done    chan struct{}
	result  map[string]any
	cancel  context.CancelFunc
	waiters int
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// compareNumericIdentifier compares arbitrary-length non-negative decimal
// identifiers without integer overflow.
func compareNumericIdentifier(a, b string) int {
	a = strings.TrimLeft(a, "0")
	b = strings.TrimLeft(b, "0")
	if a == "" {
		a = "0"
	}
	if b == "" {
		b = "0"
	}
	if len(a) != len(b) {
		if len(a) > len(b) {
			return 1
		}
		return -1
	}
	if a == b {
		return 0
	}
	if a > b {
		return 1
	}
	return -1
}

// parseSemver parses vMAJOR.MINOR.PATCH[-prerelease][+build].
func parseSemver(raw string) (parsedVersion, bool) {
	var out parsedVersion
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	if i := strings.IndexByte(s, '-'); i >= 0 {
		pre := s[i+1:]
		s = s[:i]
		if pre == "" {
			return out, false
		}
		out.pre = strings.Split(pre, ".")
		for _, part := range out.pre {
			if part == "" {
				return out, false
			}
		}
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, part := range parts {
		if !isDigits(part) {
			return out, false
		}
		out.core[i] = part
	}
	return out, true
}

func compareSemver(a, b parsedVersion) int {
	for i := 0; i < 3; i++ {
		if cmp := compareNumericIdentifier(a.core[i], b.core[i]); cmp != 0 {
			return cmp
		}
	}
	aPre, bPre := len(a.pre) > 0, len(b.pre) > 0
	if !aPre && !bPre {
		return 0
	}
	if !aPre {
		return 1
	}
	if !bPre {
		return -1
	}
	limit := len(a.pre)
	if len(b.pre) < limit {
		limit = len(b.pre)
	}
	for i := 0; i < limit; i++ {
		av, bv := a.pre[i], b.pre[i]
		aNum, bNum := isDigits(av), isDigits(bv)
		switch {
		case aNum && bNum:
			if cmp := compareNumericIdentifier(av, bv); cmp != 0 {
				return cmp
			}
		case aNum != bNum:
			if aNum {
				return -1
			}
			return 1
		default:
			if av != bv {
				if av > bv {
					return 1
				}
				return -1
			}
		}
	}
	if len(a.pre) == len(b.pre) {
		return 0
	}
	if len(a.pre) > len(b.pre) {
		return 1
	}
	return -1
}

func normalizeVersion(raw string) string {
	return strings.TrimPrefix(strings.TrimSpace(raw), "v")
}

func isNewerVersion(current, latest string) (bool, bool) {
	cur, okCur := parseSemver(current)
	lat, okLat := parseSemver(latest)
	if !okCur || !okLat {
		return false, false
	}
	return compareSemver(lat, cur) > 0, true
}

func safeReleaseURL(tag, htmlURL string) string {
	prefix := "https://github.com/" + updateRepo + "/"
	if strings.HasPrefix(htmlURL, prefix) {
		return htmlURL
	}
	return updateReleaseBaseURL + url.PathEscape(strings.TrimSpace(tag))
}

func (a *App) updateHTTPClient() *http.Client {
	client := &http.Client{
		Timeout: updateRequestTimeout,
		// GitHub's /releases/latest redirects to the latest stable tag page;
		// reading the Location header avoids unauthenticated API rate limits.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if a.HTTP != nil {
		client.Transport = a.HTTP.Transport
	}
	return client
}

func (a *App) fetchLatestRelease(ctx context.Context) (*githubRelease, error) {
	ctx, cancel := context.WithTimeout(ctx, updateRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, updateLatestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("User-Agent", "QingyuShare/"+strings.TrimPrefix(a.Version, "v"))
	resp, err := a.updateHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return nil, fmt.Errorf("GitHub 返回 %d", resp.StatusCode)
	}
	location := strings.TrimSpace(resp.Header.Get("Location"))
	if location == "" {
		return nil, fmt.Errorf("GitHub 未返回最新版本地址")
	}
	base, _ := url.Parse(updateLatestURL)
	ref, err := url.Parse(location)
	if err != nil {
		return nil, fmt.Errorf("解析 GitHub 最新版本地址失败: %w", err)
	}
	resolved := base.ResolveReference(ref)
	if !strings.EqualFold(resolved.Host, "github.com") {
		return nil, fmt.Errorf("GitHub 返回了异常的最新版本地址")
	}
	if !strings.HasPrefix(resolved.Path, updateReleasePath) {
		return nil, fmt.Errorf("GitHub 尚未发布正式 Release")
	}
	tag, err := url.PathUnescape(strings.Trim(strings.TrimPrefix(resolved.Path, updateReleasePath), "/"))
	if err != nil || tag == "" || strings.Contains(tag, "/") {
		return nil, fmt.Errorf("GitHub 最新 Release 标签无效")
	}
	return &githubRelease{TagName: tag, Name: tag, HTMLURL: safeReleaseURL(tag, resolved.String())}, nil
}

func cloneUpdateResult(src map[string]any, fromCache bool) map[string]any {
	out := make(map[string]any, len(src)+1)
	for k, v := range src {
		out[k] = v
	}
	out["from_cache"] = fromCache
	return out
}

func updateCacheFresh(cache map[string]any, at, now time.Time) bool {
	if cache == nil {
		return false
	}
	ttl := updateCacheTTL
	if msg, _ := cache["error"].(string); msg != "" {
		ttl = updateErrorCacheTTL
	}
	return now.Sub(at) < ttl
}

func (a *App) baseUpdateResult(now time.Time) map[string]any {
	return map[string]any{
		"current_version":  normalizeVersion(a.Version),
		"latest_version":   nil,
		"latest_tag":       nil,
		"release_url":      nil,
		"release_name":     nil,
		"published_at":     nil,
		"update_available": false,
		"checked_at":       repo.FormatISOValue(now.In(repo.CST)),
		"from_cache":       false,
		"error":            nil,
	}
}

func (a *App) canceledUpdateResult(now time.Time) map[string]any {
	result := a.baseUpdateResult(now)
	result["error"] = "检查更新已取消"
	return result
}

func (a *App) performUpdateCheck(ctx context.Context) (map[string]any, bool) {
	now := time.Now()
	current := strings.TrimSpace(a.Version)
	result := a.baseUpdateResult(now)
	release, err := a.fetchLatestRelease(ctx)
	if err != nil {
		result["error"] = "检查更新失败：" + err.Error()
	} else {
		tag := strings.TrimSpace(release.TagName)
		latest := normalizeVersion(tag)
		result["latest_version"] = latest
		result["latest_tag"] = tag
		result["release_url"] = safeReleaseURL(tag, release.HTMLURL)
		name := strings.TrimSpace(release.Name)
		if name != "" && name != tag {
			result["release_name"] = name
		}
		newer, comparable := isNewerVersion(current, latest)
		if !comparable {
			result["error"] = "无法比较当前版本与最新版本"
		} else {
			result["update_available"] = newer
		}
	}
	return result, ctx.Err() == nil
}

// UpdateCheck compares the running version with the latest GitHub Release.
// Results are cached in memory (6 hours on success, 5 minutes on failure) so
// opening the admin console never repeatedly calls GitHub. Passing force=true
// bypasses the cache for a manual refresh. Concurrent callers (including
// forced refreshes) share one in-flight upstream request. A waiting caller can
// stop waiting when its own context is canceled without starting another
// GitHub call; the upstream request is canceled only when every caller has
// gone away, so one admin closing a tab does not abort another admin's check.
func (a *App) UpdateCheck(ctx context.Context, force bool) map[string]any {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now()
	a.updateMu.Lock()
	if !force && updateCacheFresh(a.updateCache, a.updateCacheAt, now) {
		result := cloneUpdateResult(a.updateCache, true)
		a.updateMu.Unlock()
		return result
	}
	if ctx.Err() != nil {
		a.updateMu.Unlock()
		return a.canceledUpdateResult(now)
	}
	if flight := a.updateInflight; flight != nil {
		flight.waiters++
		a.updateMu.Unlock()
		select {
		case <-flight.done:
			return cloneUpdateResult(flight.result, false)
		case <-ctx.Done():
			a.updateMu.Lock()
			flight.waiters--
			if flight.waiters == 0 && flight.cancel != nil {
				if a.updateInflight == flight {
					a.updateInflight = nil
				}
				flight.cancel()
			}
			a.updateMu.Unlock()
			return a.canceledUpdateResult(time.Now())
		}
	}
	// The upstream fetch is detached from any single caller's cancellation;
	// the flight is canceled only when no callers remain waiting.
	fetchCtx, cancel := context.WithTimeout(context.Background(), updateRequestTimeout)
	flight := &updateFlight{done: make(chan struct{}), cancel: cancel, waiters: 1}
	a.updateInflight = flight
	a.updateMu.Unlock()

	go func() {
		result, cacheable := a.performUpdateCheck(fetchCtx)
		a.updateMu.Lock()
		if cacheable {
			a.updateCache = result
			a.updateCacheAt = time.Now()
		}
		flight.result = result
		if a.updateInflight == flight {
			a.updateInflight = nil
		}
		close(flight.done)
		a.updateMu.Unlock()
		cancel()
	}()

	select {
	case <-flight.done:
		return cloneUpdateResult(flight.result, false)
	case <-ctx.Done():
		a.updateMu.Lock()
		flight.waiters--
		if flight.waiters == 0 && flight.cancel != nil {
			if a.updateInflight == flight {
				a.updateInflight = nil
			}
			flight.cancel()
		}
		a.updateMu.Unlock()
		return a.canceledUpdateResult(time.Now())
	}
}
