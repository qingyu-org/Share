package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/security"
)

// LogItem converts an access log row to the public admin representation.
func LogItem(l *repo.AccessLog) map[string]any {
	if l == nil {
		return nil
	}
	region := nullableString(l.Region)
	if s, ok := region.(string); ok && s != "" {
		region = normalizeStoredRegion(s)
	}
	return map[string]any{
		"id":         l.ID,
		"kind":       l.Kind,
		"user_id":    nullableInt(l.UserID),
		"username":   nullableString(l.Username),
		"file_code":  nullableString(l.FileCode),
		"file_id":    nullableInt(l.FileID),
		"file_name":  nullableString(l.FileName),
		"file_size":  l.FileSize,
		"file_type":  nullableString(l.FileType),
		"ip":         nullableString(l.IP),
		"region":     region,
		"user_agent": nullableString(l.UserAgent),
		"status":     l.Status,
		"detail":     nullableString(l.Detail),
		"created_at": repo.FormatISOValue(l.CreatedAt),
	}
}

func (a *App) ConsoleOverview() map[string]any {
	now := repo.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, repo.CST)
	trendStart := start.AddDate(0, 0, -6)
	total, active, disabled, _, _ := a.Store.CountUsers()
	files, _ := a.Store.ListAllFiles()
	storageUsed, _ := a.Store.SumOwnedStorage(nil, nil, nil)
	uploadsToday, _ := a.Store.CountLogs("upload", &start, false)
	downloadsToday, _ := a.Store.CountLogs("download", &start, false)
	guestUploads, _ := a.Store.CountLogs("upload", &start, true)
	guestDownloads, _ := a.Store.CountLogs("download", &start, true)
	uploadBytes, _ := a.Store.SumLogFileSize("upload", &start)
	downloadBytes, _ := a.Store.SumLogFileSize("download", &start)
	recent, _ := a.Store.RecentLogs(10)
	recentLogs := make([]map[string]any, 0, len(recent))
	for _, l := range recent {
		recentLogs = append(recentLogs, LogItem(l))
	}
	// Rank regions over the same 7-day window as the trend chart so the card
	// reflects recent origin distribution instead of only today's logs.
	regions, _ := a.Store.TopRegionsSince(trendStart, 64)
	regionCounts := map[string]int64{}
	for _, r := range regions {
		label := normalizeStoredRegion(r.Region)
		if label == "保留地址" && r.IP != "" {
			if looked := a.IP.Lookup(r.IP); looked != "" {
				label = looked
			}
		}
		if label == "" {
			continue
		}
		regionCounts[label] += r.Count
	}
	regionLabels := make([]string, 0, len(regionCounts))
	for label := range regionCounts {
		regionLabels = append(regionLabels, label)
	}
	sort.Slice(regionLabels, func(i, j int) bool {
		if regionCounts[regionLabels[i]] != regionCounts[regionLabels[j]] {
			return regionCounts[regionLabels[i]] > regionCounts[regionLabels[j]]
		}
		return regionLabels[i] < regionLabels[j]
	})
	if len(regionLabels) > 8 {
		regionLabels = regionLabels[:8]
	}
	topRegions := make([]map[string]any, 0, len(regionLabels))
	for _, label := range regionLabels {
		topRegions = append(topRegions, map[string]any{"region": label, "count": regionCounts[label]})
	}

	activities, _ := a.Store.DailyActivitySince(trendStart)
	type trendPoint struct {
		uploads, downloads         int64
		uploadBytes, downloadBytes int64
	}
	byDay := map[string]*trendPoint{}
	for _, act := range activities {
		point := byDay[act.Day]
		if point == nil {
			point = &trendPoint{}
			byDay[act.Day] = point
		}
		switch act.Kind {
		case "upload":
			point.uploads += act.Count
			point.uploadBytes += act.Bytes
		case "download":
			point.downloads += act.Count
			point.downloadBytes += act.Bytes
		}
	}
	weekdays := []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
	trend := make([]map[string]any, 0, 7)
	for i := 0; i < 7; i++ {
		day := trendStart.AddDate(0, 0, i)
		key := day.Format("2006-01-02")
		point := byDay[key]
		if point == nil {
			point = &trendPoint{}
		}
		trend = append(trend, map[string]any{
			"date": key, "label": day.Format("01-02"), "weekday": weekdays[int(day.Weekday())],
			"uploads": point.uploads, "downloads": point.downloads,
			"upload_bytes": point.uploadBytes, "download_bytes": point.downloadBytes,
		})
	}
	blacklistActive, _ := a.Store.CountActiveIPBlacklist(now)
	oauthReady, _ := a.Store.HasEnabledOAuthProvider(0)
	smtpVerified := a.SMTPVerified()
	emailRegisterReady := smtpVerified && a.Cfg.Bool("email_register_verify")
	oauthRegisterReady := oauthReady && a.Cfg.Bool("oauth_register_enabled")
	oauthLoginEnabled := oauthReady && a.Cfg.Bool("oauth_login_enabled")
	return map[string]any{
		"users": map[string]any{"total": total, "active": active, "disabled": disabled},
		"files": map[string]any{
			"total": len(files), "storage_used": storageUsed,
			"storage_limit": a.Cfg.Int64("storage_limit"), "storage_backend": a.Cfg.String("file_storage"),
		},
		"today": map[string]any{
			"uploads": uploadsToday, "downloads": downloadsToday,
			"guest_uploads": guestUploads, "guest_downloads": guestDownloads,
			"upload_bytes": uploadBytes, "download_bytes": downloadBytes,
		},
		"trend":              trend,
		"recent_logs":        recentLogs,
		"top_regions":        topRegions,
		"ip2region":          a.IP.Status(),
		"captcha":            a.CaptchaStatus(),
		"blacklist":          map[string]any{"active": blacklistActive, "enabled": a.Cfg.Bool("ip_blacklist_enabled")},
		"log_retention_days": a.Cfg.Int("log_retention_days"),
		"limits": map[string]any{
			"login_count": a.Cfg.Int("login_count"), "login_minute": a.Cfg.Int("login_minute"),
			"upload_count": a.Cfg.Int("upload_count"), "upload_minute": a.Cfg.Int("upload_minute"),
			"error_count": a.Cfg.Int("error_count"), "error_minute": a.Cfg.Int("error_minute"),
		},
		"auth": map[string]any{
			"register_enabled":       a.Cfg.Bool("register_enabled") && (emailRegisterReady || oauthRegisterReady),
			"open_upload":            a.Cfg.Bool("open_upload"),
			"download_require_login": a.Cfg.Bool("download_require_login"),
			"oauth_login_enabled":    oauthLoginEnabled,
			"smtp_configured":        a.SMTPConfigured(),
			"smtp_verified":          smtpVerified,
		},
	}
}

func uniqueStoredSize(files []*repo.FileCode, include func(*repo.FileCode) bool) int64 {
	seen := map[string]bool{}
	var total int64
	for _, fc := range files {
		if fc == nil || isRetiredLocalRef(fc) || (include != nil && !include(fc)) {
			continue
		}
		key := fmt.Sprintf("row:%d", fc.ID)
		if fc.FilePath != nil && *fc.FilePath != "" && fc.UUIDFileName != nil && *fc.UUIDFileName != "" {
			key = "obj:" + *fc.FilePath + "\x1f" + *fc.UUIDFileName
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		total += fc.Size
	}
	return total
}

func (a *App) Dashboard() map[string]any {
	now := repo.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, repo.CST)
	yesterdayStart := todayStart.AddDate(0, 0, -1)
	yesterdayEnd := todayStart.Add(-time.Microsecond)
	all, _ := a.Store.ListAllFiles()
	var totalFiles, expiredCount, textCount, chunkedCount, usedCount int64
	var yesterdayCount, todayCount int
	suffixCounts := map[string]int{}
	for _, fc := range all {
		totalFiles++
		if a.fileIsExpired(fc, now) {
			expiredCount++
		}
		if fc.Text != nil {
			textCount++
		}
		if fc.IsChunked {
			chunkedCount++
		}
		usedCount += int64(fc.UsedCount)
		if !fc.CreatedAt.Before(yesterdayStart) && !fc.CreatedAt.After(yesterdayEnd) {
			yesterdayCount++
		}
		if !fc.CreatedAt.Before(todayStart) {
			todayCount++
		}
		if fc.Text == nil {
			suffix := fc.Suffix
			if suffix == "" {
				suffix = "file"
			}
			suffixCounts[suffix]++
		}
	}
	allSize := uniqueStoredSize(all, nil)
	yesterdaySize := uniqueStoredSize(all, func(fc *repo.FileCode) bool {
		return !fc.CreatedAt.Before(yesterdayStart) && !fc.CreatedAt.After(yesterdayEnd)
	})
	todaySize := uniqueStoredSize(all, func(fc *repo.FileCode) bool {
		return !fc.CreatedAt.Before(todayStart)
	})
	type suffixEntry struct {
		suffix string
		count  int
	}
	suffixes := make([]suffixEntry, 0, len(suffixCounts))
	for s, c := range suffixCounts {
		suffixes = append(suffixes, suffixEntry{s, c})
	}
	for i := 0; i < len(suffixes); i++ {
		for j := i + 1; j < len(suffixes); j++ {
			if suffixes[j].count > suffixes[i].count || (suffixes[j].count == suffixes[i].count && suffixes[j].suffix < suffixes[i].suffix) {
				suffixes[i], suffixes[j] = suffixes[j], suffixes[i]
			}
		}
	}
	if len(suffixes) > 8 {
		suffixes = suffixes[:8]
	}
	topSuffixes := make([]map[string]any, 0, len(suffixes))
	for _, s := range suffixes {
		topSuffixes = append(topSuffixes, map[string]any{"suffix": s.suffix, "count": s.count})
	}
	recentFiles := make([]map[string]any, 0, 8)
	for i := len(all) - 1; i >= 0 && len(recentFiles) < 8; i-- {
		fc := all[i]
		recentFiles = append(recentFiles, map[string]any{
			"id": fc.ID, "code": fc.Code, "name": fc.Prefix + fc.Suffix, "suffix": fc.Suffix,
			"size": fc.Size, "text": fc.Text != nil, "expired_at": repo.FormatISO(fc.ExpiredAt),
			"expired_count": fc.ExpiredCount, "used_count": fc.UsedCount,
			"created_at": repo.FormatISOValue(fc.CreatedAt), "is_expired": a.fileIsExpired(fc, now),
		})
	}
	// ListAllFiles is ordered by created_at ascending; sort defensively descending.
	for i := 0; i < len(all); i++ {
		for j := i + 1; j < len(all); j++ {
			if all[j].CreatedAt.After(all[i].CreatedAt) {
				all[i], all[j] = all[j], all[i]
			}
		}
	}
	recentFiles = recentFiles[:0]
	for i := 0; i < len(all) && len(recentFiles) < 8; i++ {
		fc := all[i]
		recentFiles = append(recentFiles, map[string]any{
			"id": fc.ID, "code": fc.Code, "name": fc.Prefix + fc.Suffix, "suffix": fc.Suffix,
			"size": fc.Size, "text": fc.Text != nil, "expired_at": repo.FormatISO(fc.ExpiredAt),
			"expired_count": fc.ExpiredCount, "used_count": fc.UsedCount,
			"created_at": repo.FormatISOValue(fc.CreatedAt), "is_expired": a.fileIsExpired(fc, now),
		})
	}
	healthSummary := a.BuildFileHealthSummary(all, now)
	activities := a.ListAdminActivities(8, "", "", "")
	var sysUptime any
	if raw, ok, _ := a.Store.GetKV("sys_start"); ok {
		s := strings.TrimSpace(string(raw))
		if s != "" {
			var n int64
			if _, err := fmt.Sscanf(s, "%d", &n); err == nil {
				sysUptime = n
			} else {
				sysUptime = strings.Trim(s, `"`)
			}
		}
	}
	out := map[string]any{
		"total_files":       totalFiles,
		"storage_used":      fmt.Sprintf("%d", allSize),
		"sys_uptime":        sysUptime,
		"yesterday_count":   yesterdayCount,
		"yesterday_size":    fmt.Sprintf("%d", yesterdaySize),
		"today_count":       todayCount,
		"today_size":        fmt.Sprintf("%d", todaySize),
		"active_count":      totalFiles - expiredCount,
		"expired_count":     expiredCount,
		"text_count":        textCount,
		"file_count":        totalFiles - textCount,
		"chunked_count":     chunkedCount,
		"used_count":        usedCount,
		"storage_backend":   a.Cfg.String("file_storage"),
		"upload_size_limit": a.Cfg.Int64("upload_size"),
		"open_upload":       a.Cfg.Int("open_upload"),
		"enable_chunk":      a.Cfg.Int("enable_chunk"),
		"max_save_seconds":  a.Cfg.MaxSaveSeconds(),
		"health_summary":    healthSummary,
		"top_suffixes":      topSuffixes,
		"recent_files":      recentFiles,
		"recent_activities": activities["activities"],
	}
	for k, v := range healthSummary {
		out[k] = v
	}
	return out
}

func (a *App) adminUserItem(user *repo.User, now time.Time) map[string]any {
	item := a.SerializeUser(user, true)
	usage, _ := a.Store.GetUsage(user.ID, now.In(repo.CST).Format("2006-01-02"))
	today := map[string]any{"upload_bytes": int64(0), "download_bytes": int64(0), "upload_count": int64(0), "download_count": int64(0)}
	if usage != nil {
		today["upload_bytes"] = usage.UploadBytes
		today["download_bytes"] = usage.DownloadBytes
		today["upload_count"] = usage.UploadCount
		today["download_count"] = usage.DownloadCount
	}
	item["today"] = today
	count, _ := a.Store.CountUserFiles(user.ID)
	item["file_count"] = count
	return item
}

func (a *App) AdminListUsers(page, size int, keyword, status, role string) map[string]any {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 1
	}
	if size > 100 {
		size = 100
	}
	rows, total, err := a.Store.ListUsers(keyword, status, role, page, size)
	if err != nil {
		return map[string]any{"page": page, "size": size, "total": 0, "data": []any{}}
	}
	now := repo.Now()
	data := make([]map[string]any, 0, len(rows))
	for _, u := range rows {
		data = append(data, a.adminUserItem(u, now))
	}
	return map[string]any{"page": page, "size": size, "total": total, "data": data}
}

func applyQuotaValue(v any, label string) (*int64, error) {
	if v == nil {
		return nil, nil
	}
	var parsed int64
	switch t := v.(type) {
	case float64:
		parsed = int64(t)
	case int:
		parsed = int64(t)
	case int64:
		parsed = t
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil, apperr.BadRequest(label + "格式不正确")
		}
		if _, err := fmt.Sscanf(s, "%d", &parsed); err != nil {
			return nil, apperr.BadRequest(label + "格式不正确")
		}
	default:
		return nil, apperr.BadRequest(label + "格式不正确")
	}
	if parsed < 0 {
		return nil, apperr.BadRequest(label + "不能小于 0")
	}
	return &parsed, nil
}

func (a *App) AdminCreateUser(ctx context.Context, body map[string]any) (map[string]any, error) {
	username, err := a.ValidateUsername(fmt.Sprint(body["username"]))
	if err != nil {
		return nil, err
	}
	password, err := a.ValidatePassword(fmt.Sprint(body["password"]))
	if err != nil {
		return nil, err
	}
	email := security.NormalizeEmail(fmt.Sprint(body["email"]))
	if email != "" && !security.IsValidEmail(email) {
		return nil, apperr.BadRequest("邮箱格式不正确")
	}
	if exists, _ := a.Store.UsernameExistsCI(username, 0); exists {
		return nil, apperr.Conflict("用户名已存在")
	}
	if email != "" {
		if exists, _ := a.Store.EmailExists(email, 0); exists {
			return nil, apperr.Conflict("邮箱已被使用")
		}
	}
	role := RoleUser
	if r, _ := body["role"].(string); r == RoleUser || r == RoleAdmin {
		role = r
	}
	now := repo.Now()
	// Accounts are permanent. Legacy expire_days fields in older clients are
	// ignored rather than stored.
	quotas := map[string]any{}
	for _, pair := range [][2]string{
		{"daily_upload_bytes", "每日上传流量"}, {"daily_download_bytes", "每日下载流量"},
		{"daily_upload_count", "每日上传次数"}, {"daily_download_count", "每日下载次数"},
		{"download_bytes_limit", "累计下载流量"}, {"storage_bytes_limit", "存储空间"},
	} {
		v, err := applyQuotaValue(body[pair[0]], pair[1])
		if err != nil {
			return nil, err
		}
		quotas[pair[0]] = v
	}
	hash := security.HashPassword(password)
	remark := truncateRunes(fmt.Sprint(body["remark"]), 500)
	user := &repo.User{
		Username: username, Email: nullableStr(email), PasswordHash: &hash, Role: role, Status: StatusActive,
		Remark:             nullableStr(remark),
		DailyUploadBytes:   quotas["daily_upload_bytes"].(*int64),
		DailyDownloadBytes: quotas["daily_download_bytes"].(*int64),
		DailyUploadCount:   quotas["daily_upload_count"].(*int64),
		DailyDownloadCount: quotas["daily_download_count"].(*int64),
		DownloadBytesLimit: quotas["download_bytes_limit"].(*int64),
		StorageBytesLimit:  quotas["storage_bytes_limit"].(*int64),
	}
	if err := a.Store.CreateUser(user); err != nil {
		return nil, err
	}
	user, _ = a.Store.GetUserByID(user.ID)
	a.WriteLog("admin_user_create", LogInput{Detail: fmt.Sprintf("创建用户 %s (id=%d)", user.Username, user.ID)})
	return map[string]any{"user": a.adminUserItem(user, now)}, nil
}

func (a *App) AdminGetUser(id int64) (map[string]any, error) {
	user, err := a.Store.GetUserByID(id)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, apperr.NotFound("用户不存在")
	}
	return map[string]any{"user": a.adminUserItem(user, repo.Now())}, nil
}

func (a *App) AdminUpdateUser(id int64, body map[string]any) (map[string]any, error) {
	user, err := a.Store.GetUserByID(id)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, apperr.NotFound("用户不存在")
	}
	update := map[string]any{}
	if v, ok := body["username"]; ok {
		username, err := a.ValidateUsername(fmt.Sprint(v))
		if err != nil {
			return nil, err
		}
		if username != user.Username {
			if exists, _ := a.Store.UsernameExistsCI(username, id); exists {
				return nil, apperr.Conflict("用户名已被占用")
			}
			update["username"] = username
		}
	}
	if v, ok := body["email"]; ok {
		email := security.NormalizeEmail(fmt.Sprint(v))
		if email == "<nil>" {
			email = ""
		}
		if email != "" && !security.IsValidEmail(email) {
			return nil, apperr.BadRequest("邮箱格式不正确")
		}
		if email != "" {
			if exists, _ := a.Store.EmailExists(email, id); exists {
				return nil, apperr.Conflict("邮箱已被其他用户使用")
			}
		}
		update["email"] = nullableStr(email)
	}
	if v, ok := body["status"]; ok {
		status, _ := v.(string)
		if status != StatusActive && status != StatusDisabled {
			return nil, apperr.BadRequest("状态不正确")
		}
		update["status"] = status
	}
	if v, ok := body["role"]; ok {
		role, _ := v.(string)
		if role != RoleUser && role != RoleAdmin {
			return nil, apperr.BadRequest("角色不正确")
		}
		update["role"] = role
	}
	if v, ok := body["remark"]; ok {
		remark := truncateRunes(fmt.Sprint(v), 500)
		if remark == "<nil>" {
			remark = ""
		}
		update["remark"] = nullableStr(remark)
	}
	if v, ok := body["must_change_password"]; ok {
		b, _ := v.(bool)
		update["must_change_password"] = boolIntValue(b)
	}
	for _, pair := range [][2]string{
		{"daily_upload_bytes", "每日上传流量"}, {"daily_download_bytes", "每日下载流量"},
		{"daily_upload_count", "每日上传次数"}, {"daily_download_count", "每日下载次数"},
		{"download_bytes_limit", "累计下载流量"}, {"storage_bytes_limit", "存储空间"},
	} {
		if v, ok := body[pair[0]]; ok {
			q, err := applyQuotaValue(v, pair[1])
			if err != nil {
				return nil, err
			}
			update[pair[0]] = q
		}
	}
	if status, _ := update["status"].(string); status == StatusDisabled {
		update["token_version"] = user.TokenVersion + 1
	} else if role, _ := update["role"].(string); role != "" && role != user.Role {
		update["token_version"] = user.TokenVersion + 1
	}
	if len(update) > 0 {
		if _, err := a.Store.UpdateUserFields(id, update); err != nil {
			return nil, err
		}
		user, _ = a.Store.GetUserByID(id)
	}
	keys := make([]string, 0, len(update))
	for k := range update {
		keys = append(keys, k)
	}
	a.WriteLog("admin_user_update", LogInput{Detail: fmt.Sprintf("更新用户 %s: %v", user.Username, sortedStrings(keys))})
	return map[string]any{"user": a.adminUserItem(user, repo.Now())}, nil
}

func boolIntValue(b bool) int {
	if b {
		return 1
	}
	return 0
}

func sortedStrings(items []string) []string {
	out := append([]string(nil), items...)
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func (a *App) AdminDeleteUser(id int64) error {
	user, err := a.Store.GetUserByID(id)
	if err != nil {
		return err
	}
	if user == nil {
		return apperr.NotFound("用户不存在")
	}
	if err := a.Store.DeleteUserCascade(id); err != nil {
		return err
	}
	a.WriteLog("admin_user_delete", LogInput{Detail: fmt.Sprintf("删除用户 %s (id=%d)", user.Username, id)})
	return nil
}

func (a *App) AdminResetPassword(id int64, newPassword string, forceChange bool) error {
	user, err := a.Store.GetUserByID(id)
	if err != nil {
		return err
	}
	if user == nil {
		return apperr.NotFound("用户不存在")
	}
	password, err := a.ValidatePassword(newPassword)
	if err != nil {
		return err
	}
	_, err = a.Store.UpdateUserFields(id, map[string]any{
		"password_hash": security.HashPassword(password), "must_change_password": boolIntValue(forceChange),
		"token_version": user.TokenVersion + 1, "failed_login_count": 0, "locked_until": nil,
	})
	if err != nil {
		return err
	}
	a.WriteLog("admin_password_reset", LogInput{Detail: fmt.Sprintf("重置用户 %s 的密码", user.Username)})
	return nil
}

func (a *App) AdminUnlockUser(id int64) error {
	user, err := a.Store.GetUserByID(id)
	if err != nil {
		return err
	}
	if user == nil {
		return apperr.NotFound("用户不存在")
	}
	if _, err := a.Store.UpdateUserFields(id, map[string]any{"failed_login_count": 0, "locked_until": nil}); err != nil {
		return err
	}
	a.WriteLog("admin_user_unlock", LogInput{Detail: fmt.Sprintf("解除用户 %s 的登录锁定", user.Username)})
	return nil
}

func (a *App) AdminForceLogout(id int64) error {
	user, err := a.Store.GetUserByID(id)
	if err != nil {
		return err
	}
	if user == nil {
		return apperr.NotFound("用户不存在")
	}
	if _, err := a.Store.IncrementUserTokenVersion(id); err != nil {
		return err
	}
	a.WriteLog("admin_user_logout", LogInput{Detail: fmt.Sprintf("强制用户 %s 下线", user.Username)})
	return nil
}

func parseDayRange(value string) (*time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	t, err := time.ParseInLocation("2006-01-02", value, repo.CST)
	if err != nil {
		return nil, apperr.BadRequest("日期格式不正确，应为 YYYY-MM-DD")
	}
	return &t, nil
}

func (a *App) AdminLogs(page, size int, kind, status, userIDRaw, keyword, ip, region, dateFrom, dateTo string) (map[string]any, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 1
	}
	if size > 100 {
		size = 100
	}
	filter := repo.LogFilter{Keyword: keyword, IP: ip, Region: region, Status: status, Page: page, Size: size}
	if kind == "admin" {
		filter.AdminOnly = true
	} else {
		filter.Kind = kind
	}
	if strings.TrimSpace(userIDRaw) != "" {
		var uid int64
		if _, err := fmt.Sscanf(strings.TrimSpace(userIDRaw), "%d", &uid); err != nil {
			return nil, apperr.BadRequest("user_id 必须是整数")
		}
		filter.UserID = &uid
	}
	if t, err := parseDayRange(dateFrom); err != nil {
		return nil, err
	} else if t != nil {
		filter.DateFrom = t
	}
	if t, err := parseDayRange(dateTo); err != nil {
		return nil, err
	} else if t != nil {
		end := time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 999999000, repo.CST)
		filter.DateTo = &end
	}
	rows, total, err := a.Store.ListLogs(filter)
	if err != nil {
		return nil, err
	}
	data := make([]map[string]any, 0, len(rows))
	for _, l := range rows {
		data = append(data, LogItem(l))
	}
	return map[string]any{"page": page, "size": size, "total": total, "data": data}, nil
}

// AdminAccessLogs lists storage (upload) and retrieval (download) records
// with a quick-download eligibility snapshot for the current file row.
func (a *App) AdminAccessLogs(page, size int, kind, status, keyword, ip, region, dateFrom, dateTo string) (map[string]any, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 1
	}
	if size > 100 {
		size = 100
	}
	filter := repo.LogFilter{
		Status: status, Keyword: keyword, IP: ip, Region: region, Page: page, Size: size,
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "upload", "download":
		filter.Kind = strings.ToLower(strings.TrimSpace(kind))
	case "":
		filter.Kinds = []string{"upload", "download"}
	default:
		return nil, apperr.BadRequest("存取类型只能为 upload 或 download")
	}
	if t, err := parseDayRange(dateFrom); err != nil {
		return nil, err
	} else if t != nil {
		filter.DateFrom = t
	}
	if t, err := parseDayRange(dateTo); err != nil {
		return nil, err
	} else if t != nil {
		end := time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 999999000, repo.CST)
		filter.DateTo = &end
	}
	rows, total, err := a.Store.ListLogs(filter)
	if err != nil {
		return nil, err
	}
	now := repo.Now()
	data := make([]map[string]any, 0, len(rows))
	for _, l := range rows {
		item := LogItem(l)
		item["file_exists"] = false
		item["file_active"] = false
		item["file_tracked"] = l.FileID != nil
		item["file_id"] = nil
		// Quick download is only offered when the log carries the immutable
		// file row ID recorded at write time. Historical logs without an ID
		// stay read-only disabled because a reused share code may now point
		// at an unrelated file.
		if l.FileID != nil {
			fc, ferr := a.Store.GetFileByID(*l.FileID)
			if ferr == nil && fc != nil {
				active := !a.fileIsExpired(fc, now) && !isUploadPlaceholder(fc, now) && !isRetiredLocalRef(fc)
				item["file_exists"] = true
				item["file_active"] = active
				item["file_id"] = fc.ID
				item["is_text"] = fc.Text != nil
				item["file_expired_at"] = repo.FormatISO(fc.ExpiredAt)
				item["hard_expire_at"] = repo.FormatISO(fc.HardExpireAt)
			}
		}
		data = append(data, item)
	}
	return map[string]any{"page": page, "size": size, "total": total, "data": data}, nil
}

func (a *App) SMTPTest(ctx context.Context, email string) error {
	if !a.SMTPConfigured() {
		return apperr.BadRequest("请先启用并配置 SMTP")
	}
	email = security.NormalizeEmail(email)
	if !security.IsValidEmail(email) {
		return apperr.BadRequest("邮箱格式不正确")
	}
	subject := fmt.Sprintf("【%s】SMTP 测试邮件", a.Cfg.String("name"))
	// Snapshot the transport fingerprint before sending so a concurrent SMTP
	// configuration change cannot cause an untested config to be marked verified.
	testedSig := smtpSignatureFrom(a.Cfg.Get)
	if err := a.SendEmail(ctx, email, subject, "这是一封来自清羽分享的 SMTP 测试邮件，收到即表示配置成功。", ""); err != nil {
		return apperr.New(502, "发送失败："+err.Error())
	}
	if err := a.markSMTPVerifiedSig(ctx, testedSig); err != nil {
		return apperr.New(409, err.Error())
	}
	return nil
}

// ProviderInputFromMap builds a ProviderInput from an API payload.
func ProviderInputFromMap(body map[string]any) ProviderInput {
	str := func(key string) string {
		if v, ok := body[key]; ok && v != nil {
			return fmt.Sprint(v)
		}
		return ""
	}
	enabled, _ := body["enabled"].(bool)
	return ProviderInput{
		Slug: str("slug"), Name: str("name"), Enabled: enabled, ClientID: str("client_id"),
		ClientSecret: str("client_secret"), AuthURL: str("auth_url"), TokenURL: str("token_url"),
		UserinfoURL: str("userinfo_url"), Scopes: str("scopes"), IDField: str("id_field"),
		EmailField: str("email_field"), NameField: str("name_field"),
	}
}

func (a *App) IP2RegionUpdate(ctx context.Context) (map[string]any, error) {
	result := a.IP.Download(ctx, "")
	if ok, _ := result["ok"].(bool); !ok {
		return nil, apperr.New(502, fmt.Sprintf("IP 库下载失败: %v", result["errors"]))
	}
	return result, nil
}

var _ = config.DefaultConfig
