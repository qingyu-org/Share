package service

import (
	"fmt"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/repo"
)

func (a *App) PublicUser(actor *Actor) map[string]any {
	if actor == nil || actor.User == nil {
		return a.AdminPublicAccount()
	}
	return a.SerializeUser(actor.User, false)
}

// AuthPublicConfig mirrors GET /auth/config.
func (a *App) AuthPublicConfig() map[string]any {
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
	return map[string]any{
		"site": map[string]any{
			"name": a.Cfg.String("name"), "description": a.Cfg.String("description"), "icon": a.Cfg.String("site_icon"),
		},
		"auth": map[string]any{
			"register_enabled":         a.Cfg.Bool("register_enabled"),
			"password_login_enabled":   a.Cfg.Bool("password_login_enabled"),
			"email_login_enabled":      a.Cfg.Bool("email_login_enabled"),
			"email_code_login_enabled": a.Cfg.Bool("email_code_login_enabled"),
			"email_register_verify":    emailVerify,
			"email_register_available": emailVerify && a.SMTPConfigured(),
			"oauth_login_enabled":      a.Cfg.Bool("oauth_login_enabled"),
			"oauth_register_enabled":   a.Cfg.Bool("oauth_register_enabled"),
			"smtp_configured":          a.SMTPConfigured(),
			"upload_require_login":     !a.Cfg.Bool("open_upload"),
			"download_require_login":   a.Cfg.Bool("download_require_login"),
			"password_min_length":      minLen,
			"default_user_valid_days":  a.Cfg.Int("default_user_valid_days"),
			"self_renew_enabled":       a.Cfg.Bool("self_renew_enabled"),
			"renew_days":               a.Cfg.Int("renew_days"),
			"max_user_valid_days":      a.Cfg.Int("max_user_valid_days"),
		},
		"oauth_providers": list,
	}
}

func userFileItem(fc *repo.FileCode, now time.Time) map[string]any {
	name := fc.Prefix + fc.Suffix
	if name == "" {
		if fc.UUIDFileName != nil {
			name = *fc.UUIDFileName
		} else {
			name = "未命名"
		}
	}
	isExpired := fc.ExpiredCount == 0 || (fc.ExpiredCount < 0 && fc.ExpiredAt != nil && fc.ExpiredAt.Before(now))
	return map[string]any{
		"id": fc.ID, "code": fc.Code, "name": name, "size": fc.Size,
		"is_text": fc.Text != nil, "is_chunked": fc.IsChunked,
		"expired_at": repo.FormatISO(fc.ExpiredAt), "expired_count": fc.ExpiredCount,
		"used_count": fc.UsedCount, "created_at": repo.FormatISOValue(fc.CreatedAt),
		"is_expired": isExpired,
	}
}

func userLogItem(l *repo.AccessLog) map[string]any {
	return map[string]any{
		"id": l.ID, "kind": l.Kind, "file_code": nullableString(l.FileCode),
		"file_name": nullableString(l.FileName), "file_size": l.FileSize,
		"file_type": nullableString(l.FileType), "ip": nullableString(l.IP),
		"region": nullableString(l.Region), "status": l.Status,
		"detail": nullableString(l.Detail), "created_at": repo.FormatISOValue(l.CreatedAt),
	}
}

func (a *App) UserOverview(actor *Actor) map[string]any {
	uid := actor.EffectiveUserID()
	var uidVal int64
	if uid != nil {
		uidVal = *uid
	}
	var usage map[string]any
	if actor.User == nil && actor.IsAdmin {
		usage = a.UsageSnapshot(nil)
	} else {
		usage = a.UsageSnapshot(&uidVal)
	}
	files, _ := a.Store.ListAllFiles()
	var count int
	var size int64
	var downloads int64
	for _, fc := range files {
		if fc.OwnerID != nil && *fc.OwnerID == uidVal {
			count++
			if !isLocalRef(fc) {
				size += fc.Size
			}
			downloads += int64(fc.UsedCount)
		}
	}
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
		"user":     a.PublicUser(actor),
		"is_admin": actor.IsAdmin,
		"usage":    usage,
		"held_files": map[string]any{
			"count": count, "size": size, "downloads": downloads,
		},
		"expiry": map[string]any{
			"expire_at": expireAt, "is_expired": isExpired,
			"self_renew_enabled":  a.Cfg.Bool("self_renew_enabled") && actor.User != nil,
			"renew_days":          a.Cfg.Int("renew_days"),
			"max_user_valid_days": a.Cfg.Int("max_user_valid_days"),
		},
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
		data = append(data, userFileItem(fc, now))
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
	if !shouldSkipStorageDelete(fc) {
		st, err := a.Storage()
		if err != nil {
			return err
		}
		if err := a.DeleteStoredObject(st, storedFileOf(fc)); err != nil {
			return apperr.Unavailable("存储文件删除失败，请稍后重试")
		}
	}
	if err := a.Store.DeleteFileCode(fileID); err != nil {
		return err
	}
	a.WriteLog("file_delete", LogInput{
		Actor: actor, FileCode: fc.Code, FileName: fc.Prefix + fc.Suffix,
		FileSize: fc.Size, Detail: "用户删除自己的分享",
	})
	return nil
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
	case "upload", "download", "login", "register", "renew":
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
