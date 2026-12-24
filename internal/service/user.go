package service

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/security"
	"github.com/qingyu-org/Share/internal/storage"
)

func (a *App) PublicUser(actor *Actor) map[string]any {
	if actor == nil || actor.User == nil {
		return a.AdminPublicAccount()
	}
	return a.SerializeUser(actor.User, false)
}

// AuthPublicConfig mirrors GET /auth/config, with an optional short-lived
// Redis cache that is invalidated whenever settings or OAuth providers change.
func (a *App) AuthPublicConfig() map[string]any {
	var cached map[string]any
	if a.Cache != nil && a.Cache.GetJSON("config:auth", &cached) && len(cached) > 0 {
		return cached
	}
	providers, _ := a.Store.ListEnabledOAuthProviders()
	list := make([]map[string]any, 0, len(providers))
	for _, p := range providers {
		list = append(list, map[string]any{"slug": p.Slug, "name": p.Name})
	}
	minLen := a.Cfg.Int("password_min_length")
	if minLen < 6 {
		minLen = 6
	}
	emailVerify := a.Cfg.Bool("email_register_verify")
	out := map[string]any{
		"site": map[string]any{
			"name": a.Cfg.String("name"), "description": a.Cfg.String("description"), "icon": a.Cfg.String("site_icon"),
		},
		"auth": map[string]any{
			"register_enabled":         a.Cfg.Bool("register_enabled"),
			"password_login_enabled":   a.Cfg.Bool("password_login_enabled"),
			"email_login_enabled":      a.Cfg.Bool("email_login_enabled"),
			"email_code_login_enabled": a.Cfg.Bool("email_code_login_enabled"),
			"email_register_verify":    emailVerify,
			"email_register_enabled":   emailVerify,
			"email_register_available": emailVerify && a.SMTPVerified(),
			"oauth_login_enabled":      a.Cfg.Bool("oauth_login_enabled"),
			"oauth_register_enabled":   a.Cfg.Bool("oauth_register_enabled"),
			"smtp_configured":          a.SMTPConfigured(),
			"smtp_verified":            a.SMTPVerified(),
			"upload_require_login":     !a.Cfg.Bool("open_upload"),
			"download_require_login":   a.Cfg.Bool("download_require_login"),
			"password_min_length":      minLen,
			"default_user_valid_days":  a.Cfg.DefaultUserValidDays(),
			"self_renew_enabled":       a.Cfg.Bool("self_renew_enabled"),
			"renew_days":               a.Cfg.RenewDays(),
			"max_user_valid_days":      a.Cfg.MaxUserValidDays(),
			"renew_window_days":        a.Cfg.RenewWindowDays(),
			"renew_cooldown_hours":     a.Cfg.RenewCooldownHours(),
			"log_retention_days":       a.Cfg.Int("log_retention_days"),
		},
		"oauth_providers": list,
	}
	if a.Cache != nil {
		a.Cache.SetJSON("config:auth", out, 30*time.Second)
	}
	return out
}

// PublicConfigPayload is the /api/v1/config response body with optional caching.
func (a *App) PublicConfigPayload() map[string]any {
	var cached map[string]any
	if a.Cache != nil && a.Cache.GetJSON("config:public", &cached) && len(cached) > 0 {
		return cached
	}
	payload := map[string]any{
		"config": a.Cfg.PublicConfig(),
		"meta":   a.Cfg.PublicMeta(a.Version),
	}
	if a.Cache != nil {
		a.Cache.SetJSON("config:public", payload, 30*time.Second)
	}
	return payload
}

func (a *App) userFileItem(fc *repo.FileCode, now time.Time) map[string]any {
	name := fc.Prefix + fc.Suffix
	if name == "" {
		if fc.UUIDFileName != nil {
			name = *fc.UUIDFileName
		} else {
			name = "未命名"
		}
	}
	isExpired := shareExpired(fc, now)
	remaining := fc.ExpiredCount
	if remaining < 0 {
		remaining = 0
	}
	maxExpire := a.shareMaxExpireFromCreation(fc, now)
	windowOpen := fc.ExpiredAt != nil && !fc.ExpiredAt.After(now.AddDate(0, 0, a.Cfg.RenewWindowDays()))
	canRenew := a.Cfg.Bool("self_renew_enabled") && !isExpired && fc.ExpiredAt != nil &&
		windowOpen && fc.ExpiredAt.Before(maxExpire) && remaining > 0 &&
		(fc.OwnerID == nil || *fc.OwnerID != AdminUserID)
	return map[string]any{
		"id": fc.ID, "code": fc.Code, "name": name, "size": fc.Size,
		"is_text": fc.Text != nil, "is_chunked": fc.IsChunked,
		"expired_at": repo.FormatISO(fc.ExpiredAt), "expired_count": fc.ExpiredCount,
		"remaining_downloads": remaining, "used_count": fc.UsedCount,
		"created_at":    repo.FormatISOValue(fc.CreatedAt),
		"max_expire_at": repo.FormatISO(&maxExpire), "can_renew": canRenew,
		"renew_default_days": a.Cfg.FileRenewDays(),
		"is_expired":         isExpired,
	}
}

func userLogItem(l *repo.AccessLog) map[string]any {
	region := nullableString(l.Region)
	if s, ok := region.(string); ok && s != "" {
		region = normalizeStoredRegion(s)
	}
	return map[string]any{
		"id": l.ID, "kind": l.Kind, "file_code": nullableString(l.FileCode),
		"file_name": nullableString(l.FileName), "file_size": l.FileSize,
		"file_type": nullableString(l.FileType), "ip": nullableString(l.IP),
		"region": region, "status": l.Status,
		"detail": nullableString(l.Detail), "created_at": repo.FormatISOValue(l.CreatedAt),
	}
}

func (a *App) userExpiryInfo(actor *Actor, expireAt any, isExpired bool) map[string]any {
	now := repo.Now()
	info := map[string]any{
		"expire_at": expireAt, "is_expired": isExpired,
		"self_renew_enabled":   a.Cfg.Bool("self_renew_enabled") && actor != nil && actor.User != nil,
		"renew_days":           a.Cfg.RenewDays(),
		"renew_window_days":    a.Cfg.RenewWindowDays(),
		"renew_cooldown_hours": a.Cfg.RenewCooldownHours(),
		"max_user_valid_days":  a.Cfg.MaxUserValidDays(),
		"can_renew":            false,
		"renew_window_open":    false,
		"must_verify_password": true,
	}
	if actor == nil || actor.User == nil {
		return info
	}
	user := actor.User
	maxExpire := a.userMaxExpireAt(user, now)
	info["max_expire_at"] = repo.FormatISO(&maxExpire)
	info["last_renew_at"] = repo.FormatISO(user.LastRenewAt)
	info["must_verify_password"] = user.PasswordHash != nil && *user.PasswordHash != ""
	if user.ExpireAt == nil {
		return info
	}
	windowStart := user.ExpireAt.AddDate(0, 0, -a.Cfg.RenewWindowDays())
	windowOpen := !user.ExpireAt.After(now) || !now.Before(windowStart)
	info["renew_window_open"] = windowOpen
	info["renew_available_at"] = repo.FormatISOValue(windowStart)
	cooldownOK := true
	cooldownHours := a.Cfg.RenewCooldownHours()
	if cooldownHours > 0 && user.LastRenewAt != nil {
		next := user.LastRenewAt.Add(time.Duration(cooldownHours) * time.Hour)
		if now.Before(next) {
			cooldownOK = false
			info["renew_available_at"] = repo.FormatISOValue(next)
		}
	}
	info["can_renew"] = info["self_renew_enabled"].(bool) && windowOpen && cooldownOK && user.ExpireAt.Before(maxExpire)
	return info
}

func (a *App) UserOverview(actor *Actor) map[string]any {
	uid := actor.EffectiveUserID()
	var uidVal int64
	if uid != nil {
		uidVal = *uid
	}
	usage := a.UsageSnapshot(&uidVal)
	files, _ := a.Store.ListAllFiles()
	var count int
	var downloads int64
	for _, fc := range files {
		if fc.OwnerID != nil && *fc.OwnerID == uidVal {
			count++
			downloads += int64(fc.UsedCount)
		}
	}
	size := a.OwnedStorageBytes(uidVal)
	uploads, _ := a.Store.RecentUserLogs(uidVal, "upload", 6)
	downloadLogs, _ := a.Store.RecentUserLogs(uidVal, "download", 6)
	toItems := func(rows []*repo.AccessLog) []map[string]any {
		out := make([]map[string]any, 0, len(rows))
		for _, l := range rows {
			out = append(out, userLogItem(l))
		}
		return out
	}
	var expireAt any
	isExpired := false
	if actor.User != nil {
		expireAt = repo.FormatISO(actor.User.ExpireAt)
		isExpired = a.isUserExpired(actor.User, repo.Now())
	}
	return map[string]any{
		"user":           a.PublicUser(actor),
		"is_admin":       actor.IsAdmin,
		"personal_admin": actor.User == nil && actor.IsAdmin,
		"usage":          usage,
		"held_files": map[string]any{
			"count": count, "size": size, "downloads": downloads,
		},
		"expiry":           a.userExpiryInfo(actor, expireAt, isExpired),
		"recent_uploads":   toItems(uploads),
		"recent_downloads": toItems(downloadLogs),
	}
}

func (a *App) UserFiles(actor *Actor, page, size int, keyword, status string) map[string]any {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 1
	}
	if size > 100 {
		size = 100
	}
	uid := actor.EffectiveUserID()
	var uidVal int64
	if uid != nil {
		uidVal = *uid
	}
	now := repo.Now()
	rows, total, _ := a.Store.ListUserFiles(uidVal, page, size, keyword, status, now)
	data := make([]map[string]any, 0, len(rows))
	for _, fc := range rows {
		data = append(data, a.userFileItem(fc, now))
	}
	return map[string]any{"page": page, "size": size, "total": total, "data": data}
}

func (a *App) DeleteUserFile(actor *Actor, fileID int64) error {
	uid := actor.EffectiveUserID()
	var uidVal int64
	if uid != nil {
		uidVal = *uid
	}
	fc, err := a.Store.GetFileByID(fileID)
	if err != nil {
		return err
	}
	if fc == nil || fc.OwnerID == nil || *fc.OwnerID != uidVal {
		return apperr.NotFound("文件不存在或无权删除")
	}
	if isUploadPlaceholder(fc, repo.Now()) {
		return apperr.Conflict("文件正在上传中，暂时无法删除")
	}
	var st storage.Storage
	if !shouldSkipStorageDelete(fc) {
		var err error
		st, err = a.Storage()
		if err != nil {
			return err
		}
	}
	if err := a.DeleteFileRecord(fc, st); err != nil {
		return err
	}
	a.WriteLog("file_delete", LogInput{
		Actor: actor, FileCode: fc.Code, FileName: fc.Prefix + fc.Suffix,
		FileSize: fc.Size, Detail: "用户删除自己的分享",
	})
	return nil
}

// RenewUserFile extends one owned, still-active share up to its absolute
// holding ceiling (created_at + max_save_seconds). It requires re-verifying
// the current account password, observes the renewal window and per-share
// cooldown, and never resets used_count or restores a download counter.
func (a *App) RenewUserFile(actor *Actor, fileID int64, days *int, currentPassword, ip, region, ua string) (map[string]any, error) {
	if !a.Cfg.Bool("self_renew_enabled") {
		return nil, apperr.Forbidden("管理员已关闭自助续期，请联系管理员")
	}
	if actor == nil || actor.User == nil || actor.UserID == nil {
		return nil, apperr.BadRequest("管理员账号无需续期")
	}
	uidVal := actor.User.ID
	fc, err := a.Store.GetFileByID(fileID)
	if err != nil {
		return nil, err
	}
	if fc == nil || fc.OwnerID == nil || *fc.OwnerID != uidVal || uidVal == AdminUserID {
		return nil, apperr.NotFound("文件不存在或无权续期")
	}
	if actor.User.PasswordHash == nil || *actor.User.PasswordHash == "" {
		return nil, apperr.Forbidden("请先设置登录password后再使用自助续期，或联系管理员")
	}
	if !security.VerifyPassword(currentPassword, *actor.User.PasswordHash) {
		return nil, apperr.BadRequest("当前password不正确，无法续期")
	}
	now := repo.Now()
	if isUploadPlaceholder(fc, now) {
		return nil, apperr.Conflict("文件正在上传中，暂时无法续期")
	}
	if shareExpired(fc, now) || fc.ExpiredAt == nil {
		return nil, apperr.Conflict("分享已过期或取件次数已用尽，无法续期")
	}
	windowDays := a.Cfg.RenewWindowDays()
	windowStart := fc.ExpiredAt.AddDate(0, 0, -windowDays)
	if now.Before(windowStart) && fc.ExpiredAt.After(now) {
		return nil, apperr.Conflict("尚未进入续期窗口，到期前 " + itoaInt(int64(windowDays)) + " 天内才可自助续期")
	}
	cooldownHours := a.Cfg.RenewCooldownHours()
	if cooldownHours > 0 {
		since := now.Add(-time.Duration(cooldownHours) * time.Hour)
		recent, rerr := a.Store.HasRecentFileRenewal(uidVal, fc.Code, since)
		if rerr != nil {
			return nil, rerr
		}
		if recent {
			return nil, apperr.Conflict("该分享续期过于频繁，请 " + itoaInt(int64(cooldownHours)) + " 小时后再试")
		}
	}
	maxExpire := a.shareMaxExpireFromCreation(fc, now)
	if !maxExpire.After(now) {
		return nil, apperr.Conflict("分享已达到最大持有期限，无法继续续期")
	}
	requested := a.Cfg.FileRenewDays()
	if days != nil {
		if *days < 1 {
			return nil, apperr.BadRequest("续期天数必须大于 0")
		}
		if *days > 365 {
			return nil, apperr.BadRequest("单次续期天数不能超过 365 天")
		}
		requested = *days
	}
	base := now
	if fc.ExpiredAt.After(now) {
		base = *fc.ExpiredAt
	}
	newExpire := base.AddDate(0, 0, requested)
	if newExpire.After(maxExpire) {
		newExpire = maxExpire
	}
	if !newExpire.After(*fc.ExpiredAt) {
		return nil, apperr.Conflict("分享已达到最大持有期限，无法继续续期")
	}
	if _, err := a.Store.UpdateFileFields(fc.ID, map[string]any{"expired_at": newExpire}); err != nil {
		return nil, err
	}
	a.WriteLog("file_renew", LogInput{
		Actor: actor, FileCode: fc.Code, FileName: fc.Prefix + fc.Suffix, FileSize: fc.Size,
		Detail: "分享续期至 " + newExpire.Format("2006-01-02T15:04:05+08:00"), IP: ip, Region: region, UserAgent: ua,
	})
	added := int(newExpire.Sub(base).Hours() / 24)
	if added < 0 {
		added = 0
	}
	return map[string]any{
		"expire_at": repo.FormatISO(&newExpire), "days_added": added,
		"max_expire_at":  repo.FormatISO(&maxExpire),
		"cooldown_hours": cooldownHours,
	}, nil
}

// UpdateUserAvatar stores the signed-in user's editable avatar identifier or URL.
// Empty input clears the avatar so the UI falls back to the username initial.
func (a *App) UpdateUserAvatar(actor *Actor, avatar string) (map[string]any, error) {
	if actor == nil || actor.IsGuest {
		return nil, apperr.Unauthorized("请先登录")
	}
	value := strings.TrimSpace(avatar)
	if len([]rune(value)) > 500 {
		return nil, apperr.BadRequest("头像地址过长")
	}
	if strings.IndexFunc(value, unicode.IsSpace) >= 0 || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return nil, apperr.BadRequest("头像内容不能包含空白或控制字符")
	}
	if strings.HasPrefix(strings.ToLower(value), "weavatar.com/") {
		value = "https://" + value
	}
	if value != "" && strings.Contains(value, "://") {
		u, err := url.Parse(value)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, apperr.BadRequest("头像地址必须是 http(s) 链接")
		}
	} else if strings.ContainsAny(value, "/?#:") {
		return nil, apperr.BadRequest("头像仅支持邮箱、WeAvatar 哈希或完整图片地址")
	}
	var stored any
	if value != "" {
		stored = value
	}
	var result map[string]any
	if actor.User == nil {
		payload, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		if err := a.Store.SetKV("admin_avatar", json.RawMessage(payload)); err != nil {
			return nil, err
		}
		result = a.AdminPublicAccount()
	} else {
		if _, err := a.Store.UpdateUserFields(actor.User.ID, map[string]any{"avatar": stored}); err != nil {
			return nil, err
		}
		updated, err := a.Store.GetUserByID(actor.User.ID)
		if err != nil {
			return nil, err
		}
		if updated == nil {
			return nil, apperr.NotFound("用户不存在")
		}
		result = a.SerializeUser(updated, false)
	}
	a.WriteLog("profile_update", LogInput{Actor: actor, Detail: "更新个人头像"})
	return map[string]any{"user": result}, nil
}

// RenameUserFile updates the display name of a file owned by the signed-in user.
func (a *App) RenameUserFile(actor *Actor, fileID int64, name string) (map[string]any, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, apperr.BadRequest("文件名称不能为空")
	}
	if len([]rune(name)) > 255 {
		return nil, apperr.BadRequest("文件名称不能超过 255 个字符")
	}
	if strings.ContainsAny(name, "/\\") || strings.ContainsRune(name, 0) {
		return nil, apperr.BadRequest("文件名称不能包含路径分隔符")
	}
	uid := actor.EffectiveUserID()
	if uid == nil {
		return nil, apperr.Unauthorized("请先登录")
	}
	fc, err := a.Store.GetFileByID(fileID)
	if err != nil {
		return nil, err
	}
	if fc == nil || fc.OwnerID == nil || *fc.OwnerID != *uid {
		return nil, apperr.NotFound("文件不存在或无权修改")
	}
	now := repo.Now()
	if isUploadPlaceholder(fc, now) {
		return nil, apperr.Conflict("文件正在上传中，暂时无法修改")
	}
	oldName := fc.Prefix + fc.Suffix
	prefix, suffix := splitExt(name)
	if prefix == "" && suffix == "" {
		prefix = name
	}
	if _, err := a.Store.UpdateFileFields(fc.ID, map[string]any{"prefix": prefix, "suffix": suffix}); err != nil {
		return nil, err
	}
	fc.Prefix, fc.Suffix = prefix, suffix
	a.WriteLog("file_update", LogInput{
		Actor: actor, FileCode: fc.Code, FileName: name, FileSize: fc.Size,
		Detail: "重命名分享：" + oldName + " → " + name,
	})
	return a.userFileItem(fc, now), nil
}

func (a *App) UserRecords(actor *Actor, page, size int, kind string) map[string]any {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 1
	}
	if size > 100 {
		size = 100
	}
	uid := actor.EffectiveUserID()
	var uidVal int64
	if uid != nil {
		uidVal = *uid
	}
	filterKind := ""
	switch kind {
	case "upload", "download", "login", "register", "renew", "file_renew":
		filterKind = kind
	}
	rows, total, _ := a.Store.ListLogs(repo.LogFilter{UserID: &uidVal, Kind: filterKind, Page: page, Size: size})
	data := make([]map[string]any, 0, len(rows))
	for _, l := range rows {
		data = append(data, userLogItem(l))
	}
	return map[string]any{"page": page, "size": size, "total": total, "data": data}
}

func (a *App) UserOAuthAccounts(actor *Actor) map[string]any {
	if actor.User == nil {
		return map[string]any{"data": []any{}}
	}
	rows, _ := a.Store.ListOAuthAccountsByUser(actor.User.ID)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		name := "未知服务商"
		slug := ""
		if p, _ := a.Store.GetOAuthProviderByID(row.ProviderID); p != nil {
			name, slug = p.Name, p.Slug
		}
		out = append(out, map[string]any{
			"provider_id": row.ProviderID, "provider_name": name, "provider_slug": slug,
			"email": nullableString(row.Email), "created_at": repo.FormatISOValue(row.CreatedAt),
		})
	}
	return map[string]any{"data": out}
}

func (a *App) UnbindOAuth(actor *Actor, providerID int64) error {
	if actor.User == nil {
		return apperr.BadRequest("管理员账号不支持解绑")
	}
	rows, _ := a.Store.ListOAuthAccountsByUser(actor.User.ID)
	var target *repo.OAuthAccount
	for _, row := range rows {
		if row.ProviderID == providerID {
			target = row
			break
		}
	}
	if target == nil {
		return apperr.NotFound("未绑定该服务商")
	}
	hasPassword := actor.User.PasswordHash != nil && *actor.User.PasswordHash != ""
	if !hasPassword && len(rows) <= 1 {
		return apperr.BadRequest("这是账号最后一种登录方式，请先设置密码")
	}
	return a.Store.DeleteOAuthAccount(target.ID)
}

var _ = fmt.Sprint
