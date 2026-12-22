package service

import (
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/security"
)

func normalizeBlacklistTarget(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", apperr.BadRequest("IP 不能为空")
	}
	if strings.Contains(value, "/") {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return "", apperr.BadRequest("IP 或 CIDR 格式不正确")
		}
		if prefix.Addr().IsLoopback() {
			return "", apperr.BadRequest("不能拉黑本机回环地址")
		}
		return prefix.Masked().String(), nil
	}
	addr, err := netip.ParseAddr(value)
	if err != nil {
		return "", apperr.BadRequest("IP 地址格式不正确")
	}
	if addr.IsLoopback() {
		return "", apperr.BadRequest("不能拉黑本机回环地址")
	}
	return addr.Unmap().String(), nil
}

func blacklistEntryMatches(entry *repo.IPBlacklistEntry, ip string) bool {
	if entry == nil {
		return false
	}
	target := strings.TrimSpace(entry.IP)
	if target == "" {
		return false
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return target == strings.TrimSpace(ip)
	}
	addr = addr.Unmap()
	if strings.Contains(target, "/") {
		prefix, err := netip.ParsePrefix(target)
		if err != nil {
			return false
		}
		return prefix.Contains(addr)
	}
	other, err := netip.ParseAddr(target)
	if err != nil {
		return target == addr.String()
	}
	return other.Unmap() == addr
}

// CheckIPBlacklisted returns the first active rule matching ip. Expired
// automatic leases are ignored even if the cleanup task has not removed them.
func (a *App) CheckIPBlacklisted(ip string) (*repo.IPBlacklistEntry, error) {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return nil, nil
	}
	now := repo.Now()
	entries, err := a.Store.ListActiveIPBlacklist(now)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.ExpiresAt != nil && !entry.ExpiresAt.After(now) {
			continue
		}
		if blacklistEntryMatches(entry, ip) {
			return entry, nil
		}
	}
	return nil, nil
}

// RecordIPFailure persists one security failure for an IP and automatically
// blacklists it once the configured threshold is reached within the window.
// Loopback and disabled policies are skipped so a reverse proxy can never be
// self-blocked by a local health check.
func (a *App) RecordIPFailure(ip, kind, detail string) {
	if !a.Cfg.Bool("ip_blacklist_enabled") {
		return
	}
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return
	}
	if addr, err := netip.ParseAddr(ip); err == nil && addr.IsLoopback() {
		return
	}
	threshold := a.Cfg.Int("ip_blacklist_threshold")
	if threshold < 3 || threshold > 100 {
		threshold = 10
	}
	window := a.Cfg.Int("ip_blacklist_window_minutes")
	if window < 1 || window > 1440 {
		window = 10
	}
	duration := a.Cfg.Int("ip_blacklist_duration_minutes")
	if duration < 1 || duration > 10080 {
		duration = 60
	}
	key := security.RateLimitKey(ip)
	banned, count, err := a.Store.RecordIPFailure(key, threshold, window, duration)
	if err != nil {
		return
	}
	if banned {
		reason := "连续失败次数达到阈值"
		if kind != "" {
			reason += "：" + kind
		}
		region := a.LookupRegion(ip)
		a.WriteLog("ip_blacklist", LogInput{
			Status: "ok", IP: ip, Region: region,
			Detail: fmt.Sprintf("自动拉黑 %s（连续失败 %d 次，封禁 %d 分钟）%s", key, count, duration, detail),
		})
		_ = a.RecordAdminActivity("ip_blacklist.auto", "ip", nil, key, 1, map[string]any{
			"ip": key, "failure_count": count, "duration_minutes": duration, "reason": reason,
		})
	}
}

func (a *App) ListIPBlacklist(page, size int, keyword, source string) map[string]any {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	rows, total, err := a.Store.ListIPBlacklist(keyword, strings.ToLower(strings.TrimSpace(source)), page, size)
	if err != nil {
		return map[string]any{"page": page, "size": size, "total": 0, "data": []any{}}
	}
	now := repo.Now()
	data := make([]map[string]any, 0, len(rows))
	for _, e := range rows {
		expired := e.ExpiresAt != nil && !e.ExpiresAt.After(now)
		item := map[string]any{
			"id": e.ID, "ip": e.IP, "reason": e.Reason, "source": e.Source,
			"failure_count": e.FailureCount, "expires_at": repo.FormatISO(e.ExpiresAt),
			"created_by": nullableString(e.CreatedBy),
			"created_at": repo.FormatISOValue(e.CreatedAt),
			"updated_at": repo.FormatISOValue(e.UpdatedAt),
			"is_expired": expired,
			"is_active":  !expired,
		}
		if e.ExpiresAt != nil && !expired {
			item["remaining_seconds"] = int64(e.ExpiresAt.Sub(now).Seconds())
		}
		data = append(data, item)
	}
	return map[string]any{"page": page, "size": size, "total": total, "data": data}
}

func (a *App) AddIPBlacklist(actor *Actor, rawIP, reason string, durationMinutes *int, currentIP string) (*repo.IPBlacklistEntry, error) {
	target, err := normalizeBlacklistTarget(rawIP)
	if err != nil {
		return nil, err
	}
	if currentIP != "" && blacklistEntryMatches(&repo.IPBlacklistEntry{IP: target}, currentIP) {
		return nil, apperr.BadRequest("不能拉黑当前操作 IP")
	}
	if durationMinutes != nil && *durationMinutes < 1 {
		return nil, apperr.BadRequest("封禁时长必须大于 0 分钟")
	}
	if durationMinutes != nil && *durationMinutes > 525600 {
		return nil, apperr.BadRequest("封禁时长不能超过 1 年")
	}
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > 500 {
		reason = string([]rune(reason)[:500])
	}
	if reason == "" {
		reason = "管理员手动拉黑"
	}
	var expiresAt *time.Time
	if durationMinutes != nil {
		t := repo.Now().Add(time.Duration(*durationMinutes) * time.Minute)
		expiresAt = &t
	}
	var createdBy *string
	if actor != nil && strings.TrimSpace(actor.Username) != "" {
		name := actor.Username
		createdBy = &name
	}
	entry, err := a.Store.UpsertIPBlacklist(target, reason, "manual", 0, expiresAt, createdBy)
	if err != nil {
		return nil, err
	}
	_ = a.RecordAdminActivity("ip_blacklist.add", "ip", nil, target, 1, map[string]any{
		"reason": reason, "duration_minutes": durationMinutes,
	})
	return entry, nil
}

func (a *App) RemoveIPBlacklist(actor *Actor, id int64) error {
	entry, err := a.Store.GetIPBlacklistByID(id)
	if err != nil {
		return err
	}
	if entry == nil {
		return apperr.NotFound("黑名单记录不存在")
	}
	if _, err := a.Store.DeleteIPBlacklistByID(id); err != nil {
		return err
	}
	_ = a.RecordAdminActivity("ip_blacklist.remove", "ip", nil, entry.IP, 1, map[string]any{"id": id})
	return nil
}
