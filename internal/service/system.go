package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/logger"
	"github.com/qingyu-org/Share/internal/repo"
)

const logCleanupKV = "log_cleanup"

type logCleanupState struct {
	LastAt  time.Time `json:"last_cleanup_at"`
	Deleted int64     `json:"last_deleted"`
}

func (a *App) loadLogCleanupState() {
	raw, ok, err := a.Store.GetKV(logCleanupKV)
	if err != nil || !ok || len(raw) == 0 {
		return
	}
	var state logCleanupState
	if err := json.Unmarshal(raw, &state); err != nil {
		return
	}
	a.logCleanupMu.Lock()
	a.lastLogCleanupAt = state.LastAt
	a.lastLogCleanupDel = state.Deleted
	a.logCleanupMu.Unlock()
}

func (a *App) recordLogCleanup(at time.Time, deleted int64) {
	a.logCleanupMu.Lock()
	a.lastLogCleanupAt = at
	a.lastLogCleanupDel = deleted
	a.logCleanupMu.Unlock()
	payload, err := json.Marshal(logCleanupState{LastAt: at, Deleted: deleted})
	if err == nil {
		if err := a.Store.SetKV(logCleanupKV, json.RawMessage(payload)); err != nil {
			logger.Warnf("记录日志清理状态失败: %v", err)
		}
	}
}

// RunLogCleanupAt deletes audit logs older than the configured retention.
func (a *App) RunLogCleanupAt(now time.Time) int64 {
	a.logCleanupRunMu.Lock()
	defer a.logCleanupRunMu.Unlock()
	days := a.Cfg.Int("log_retention_days")
	if days < 1 {
		days = config.LogRetentionDaysDefault
	}
	if days > config.LogRetentionDaysMax {
		days = config.LogRetentionDaysMax
	}
	deleted, err := a.Store.DeleteLogsBefore(now.AddDate(0, 0, -days))
	if err != nil {
		logger.Warnf("清理过期审计日志失败: %v", err)
		return 0
	}
	a.recordLogCleanup(now, deleted)
	return deleted
}

// RunLogCleanup runs retention cleanup using the current server time.
func (a *App) RunLogCleanup() int64 {
	return a.RunLogCleanupAt(repo.Now())
}

func (a *App) logCleanupSummary(now time.Time) map[string]any {
	days := a.Cfg.Int("log_retention_days")
	if days < 1 {
		days = config.LogRetentionDaysDefault
	}
	if days > config.LogRetentionDaysMax {
		days = config.LogRetentionDaysMax
	}
	a.logCleanupMu.Lock()
	last := a.lastLogCleanupAt
	deleted := a.lastLogCleanupDel
	a.logCleanupMu.Unlock()
	nextCleanup := now.Add(time.Hour)
	summary := map[string]any{
		"retention_days":     days,
		"last_cleanup_at":    nil,
		"last_cleanup_count": deleted,
		"next_cleanup_at":    nextCleanup.In(repo.CST).Format(time.RFC3339),
	}
	if !last.IsZero() {
		summary["last_cleanup_at"] = last.In(repo.CST).Format(time.RFC3339)
		next := last.Add(time.Hour)
		if next.Before(now) {
			next = now.Add(time.Hour)
		}
		summary["next_cleanup_at"] = next.In(repo.CST).Format(time.RFC3339)
	}
	return summary
}

func (a *App) sqliteInfo() (string, int64) {
	path := ""
	rows, err := a.Store.DB.Query(`PRAGMA database_list`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var seq int
			var name, file string
			if rows.Scan(&seq, &name, &file) == nil && name == "main" {
				path = file
				break
			}
		}
		if err := rows.Err(); err != nil {
			logger.Warnf("读取 SQLite 数据库路径失败: %v", err)
		}
	}
	if path == "" {
		return "", 0
	}
	if st, err := os.Stat(path); err == nil {
		return path, st.Size()
	}
	return path, 0
}

func (a *App) redisStatusMap() map[string]any {
	status := a.Cache.Status()
	env := a.Cfg.EnvOverrides()
	envKeys := make([]string, 0, len(env))
	for _, key := range []string{"redis_enabled", "redis_url", "redis_prefix", "redis_timeout_seconds"} {
		if _, ok := env[key]; ok {
			envKeys = append(envKeys, key)
		}
	}
	return map[string]any{
		"enabled":       status.Enabled,
		"configured":    status.Configured,
		"connected":     status.Connected,
		"degraded":      status.Degraded,
		"mode":          status.Mode,
		"endpoint":      status.Endpoint,
		"prefix":        status.Prefix,
		"last_error":    status.LastError,
		"last_check_at": status.LastCheckAt,
		"latency_ms":    status.LatencyMs,
		"env_override":  len(envKeys) > 0,
		"env_keys":      envKeys,
	}
}

// SystemStatus returns detailed, non-secret system information for the admin console.
func (a *App) SystemStatus() map[string]any {
	now := repo.Now()
	started := now
	if raw, ok, err := a.Store.GetKV("sys_start"); err == nil && ok && len(raw) > 0 {
		var ms int64
		if json.Unmarshal(raw, &ms) == nil && ms > 0 {
			started = time.UnixMilli(ms).In(repo.CST)
		}
	}
	dbPath, dbSize := a.sqliteInfo()
	storageUsed, _ := a.Store.SumOwnedStorage(nil, nil, nil)
	files, _ := a.Store.ListAllFiles()
	usersTotal, usersActive, usersDisabled, usersExpired, _ := a.Store.CountUsers()
	cleanup := a.logCleanupSummary(now)
	return map[string]any{
		"version":        a.Version,
		"go_version":     runtime.Version(),
		"os":             runtime.GOOS,
		"arch":           runtime.GOARCH,
		"timezone":       repo.CST.String(),
		"started_at":     repo.FormatISOValue(started),
		"uptime_seconds": int64(now.Sub(started).Seconds()),
		"sqlite_file":    filepath.Base(dbPath),
		"sqlite_size":    dbSize,
		"storage": map[string]any{
			"backend":        a.Cfg.String("file_storage"),
			"used":           storageUsed,
			"limit":          a.Cfg.Int64("storage_limit"),
			"files_total":    len(files),
			"users_total":    usersTotal,
			"users_active":   usersActive,
			"users_disabled": usersDisabled,
			"users_expired":  usersExpired,
		},
		"ip2region":   a.IP.Status(),
		"captcha":     a.CaptchaStatus(),
		"redis":       a.redisStatusMap(),
		"log_cleanup": cleanup,
		"tasks": []map[string]any{
			{"name": "过期分享清理", "interval_seconds": 600},
			{"name": "未完成上传清理", "interval_seconds": 3600},
			{"name": "预签名会话清理", "interval_seconds": 900},
			{"name": "日志审计清理", "interval_seconds": 3600},
			{"name": "Redis 健康检查", "interval_seconds": 30},
		},
	}
}
