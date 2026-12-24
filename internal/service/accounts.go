package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/logger"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/security"
)

var (
	usernameRe        = regexp.MustCompile(`^[A-Za-z0-9_\-一-龥]{2,32}$`)
	reservedUsernames = map[string]bool{
		"admin": true, "administrator": true, "root": true, "system": true, "support": true, "guest": true, "游客": true,
	}
	dummyOnce sync.Once
	dummyHash string
)

func (a *App) dummyPasswordHash() string {
	dummyOnce.Do(func() { dummyHash = security.HashPassword("fcb-timing-equalizer") })
	return dummyHash
}

func (a *App) ValidateUsername(username string) (string, error) {
	username = strings.TrimSpace(username)
	if !usernameRe.MatchString(username) {
		return "", apperr.BadRequest("用户名需为 2-32 位字母、数字、下划线、连字符或中文")
	}
	lower := strings.ToLower(username)
	if reservedUsernames[lower] {
		return "", apperr.BadRequest("该用户名已被系统保留")
	}
	if lower == strings.ToLower(a.Cfg.AdminUsername()) {
		return "", apperr.BadRequest("该用户名已被管理员使用")
	}
	return username, nil
}

func containsPasswordWhitespace(value string) bool {
	return strings.IndexFunc(value, unicode.IsSpace) >= 0
}

func (a *App) ValidatePassword(password string) (string, error) {
	if containsPasswordWhitespace(password) {
		return "", apperr.BadRequest("密码不能包含空格或其他空白字符")
	}
	minLen := a.Cfg.Int("password_min_length")
	if minLen < 6 {
		minLen = 6
	}
	if len([]rune(password)) < minLen {
		return "", apperr.BadRequest(fmt.Sprintf("密码至少需要 %d 位", minLen))
	}
	if len([]rune(password)) > 128 {
		return "", apperr.BadRequest("密码不能超过 128 位")
	}
	return password, nil
}

func (a *App) ValidateAdminUsername(username string) (string, error) {
	v, err := config.NormalizeAdminUsername(username)
	if err != nil {
		return "", apperr.BadRequest(err.Error())
	}
	return v, nil
}

func nullableInt(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func nullableString(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

func (a *App) SerializeUser(user *repo.User, includeAdminFields bool) map[string]any {
	if user == nil {
		return a.AdminPublicAccount()
	}
	data := map[string]any{
		"id":                   user.ID,
		"username":             user.Username,
		"email":                nullableString(user.Email),
		"avatar":               nullableString(user.Avatar),
		"role":                 user.Role,
		"status":               user.Status,
		"must_change_password": user.MustChangepassword,
		"has_password":         user.PasswordHash != nil && *user.PasswordHash != "",
		"expire_at":            repo.FormatISO(user.ExpireAt),
		"is_expired":           a.isUserExpired(user, repo.Now()),
		"created_at":           repo.FormatISOValue(user.CreatedAt),
		"last_renew_at":        repo.FormatISO(user.LastRenewAt),
		"max_valid_days":       a.Cfg.MaxUserValidDays(),
		"max_expire_at":        func() any { t := user.CreatedAt.AddDate(0, 0, a.Cfg.MaxUserValidDays()); return repo.FormatISO(&t) }(),
		"last_login_at":        repo.FormatISO(user.LastLoginAt),
		"last_login_ip":        nullableString(user.LastLoginIP),
		"last_login_region":    nullableString(user.LastLoginRegion),
		"quota_overrides": map[string]any{
			"daily_upload_bytes":   nullableInt(user.DailyUploadBytes),
			"daily_download_bytes": nullableInt(user.DailyDownloadBytes),
			"daily_upload_count":   nullableInt(user.DailyUploadCount),
			"daily_download_count": nullableInt(user.DailyDownloadCount),
			"download_bytes_limit": nullableInt(user.DownloadBytesLimit),
			"storage_bytes_limit":  nullableInt(user.StorageBytesLimit),
		},
		"totals": map[string]any{
			"upload_bytes":   user.UploadBytesTotal,
			"download_bytes": user.DownloadBytesTotal,
			"upload_count":   user.UploadCountTotal,
			"download_count": user.DownloadCountTotal,
		},
	}
	if includeAdminFields {
		data["remark"] = nullableString(user.Remark)
		data["register_ip"] = nullableString(user.RegisterIP)
		data["register_region"] = nullableString(user.RegisterRegion)
		data["token_version"] = user.TokenVersion
		data["failed_login_count"] = user.FailedLoginCount
		data["locked_until"] = repo.FormatISO(user.LockedUntil)
	}
	return data
}

func (a *App) AdminPublicAccount() map[string]any {
	return map[string]any{
		"id":                   AdminUserID,
		"username":             a.Cfg.AdminUsername(),
		"email":                nil,
		"avatar":               a.adminAvatar(),
		"role":                 RoleAdmin,
		"status":               StatusActive,
		"is_admin":             true,
		"must_change_password": false,
		"has_password":         true,
		"expire_at":            nil,
		"is_expired":           false,
		"quota_overrides": map[string]any{
			"daily_upload_bytes": nil, "daily_download_bytes": nil,
			"daily_upload_count": nil, "daily_download_count": nil,
		},
		"totals": map[string]any{
			"upload_bytes": 0, "download_bytes": 0, "upload_count": 0, "download_count": 0,
		},
	}
}

func (a *App) adminAvatar() string {
	raw, ok, err := a.Store.GetKV("admin_avatar")
	if err != nil || !ok || len(raw) == 0 {
		return ""
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return ""
	}
	return value
}

func (a *App) looksLikeAdminAccount(account string) bool {
	value := strings.ToLower(strings.TrimSpace(account))
	if value == "" {
		return false
	}
	name := strings.ToLower(a.Cfg.AdminUsername())
	if value == name {
		return true
	}
	return name == "admin" && value == "administrator"
}

func (a *App) AdminLogin(password, ip, ua string) (map[string]any, error) {
	if !a.VerifyAdminPassword(password) {
		a.WriteLog("login", LogInput{Status: "fail", Detail: "管理员密码错误", IP: ip, UserAgent: ua})
		return nil, apperr.Unauthorized("密码错误")
	}
	if security.PasswordNeedsRehash(a.Cfg.String("admin_token")) {
		a.ConfigMu.Lock()
		raw, ok, err := a.Store.GetKV("settings")
		if err == nil && ok {
			stored := map[string]any{}
			if json.Unmarshal(raw, &stored) == nil {
				stored["admin_token"] = security.HashPassword(password)
				_ = a.WriteSettingsLocked(context.Background(), stored)
				logger.Infof("管理员口令已升级为 scrypt 哈希")
			}
		}
		a.ConfigMu.Unlock()
	}
	expiresIn := int64(a.Cfg.AdminSessionExpireSeconds())
	token, err := a.CreateToken(map[string]any{"is_admin": true}, expiresIn)
	if err != nil {
		return nil, err
	}
	claims, _ := a.VerifyToken(token)
	return map[string]any{
		"id":         "admin",
		"username":   "admin",
		"token":      token,
		"token_type": "Bearer",
		"expires_at": claims["exp"],
		"expires_in": expiresIn,
	}, nil
}

func (a *App) LoginWithPassword(account, password, ip, region, ua string) (map[string]any, error) {
	account = strings.TrimSpace(account)
	if account == "" {
		return nil, apperr.BadRequest("请输入用户名或邮箱")
	}
	if a.looksLikeAdminAccount(account) {
		if !a.VerifyAdminPassword(password) {
			a.WriteLog("login", LogInput{Status: "fail", Detail: "管理员密码错误", IP: ip, Region: region, UserAgent: ua})
			return nil, apperr.Unauthorized("密码错误")
		}
		expiresIn := a.Cfg.AdminSessionExpireSeconds()
		token, err := a.CreateAdminToken(nil)
		if err != nil {
			return nil, err
		}
		a.WriteLog("login", LogInput{Actor: &Actor{Username: a.Cfg.AdminUsername(), IP: ip, Region: region}, Detail: "管理员登录", IP: ip, Region: region, UserAgent: ua})
		return a.TokenResponse(nil, token, expiresIn), nil
	}
	if !a.Cfg.Bool("password_login_enabled") {
		return nil, apperr.Forbidden("密码登录已被管理员关闭")
	}
	normalizedEmail := security.NormalizeEmail(account)
	isEmail := security.IsValidEmail(normalizedEmail)
	if isEmail && !a.Cfg.Bool("email_login_enabled") {
		return nil, apperr.Forbidden("邮箱密码登录已关闭，请使用用户名或 OAuth 登录")
	}
	user, err := a.Store.GetUserByUsername(account)
	if err != nil {
		return nil, err
	}
	if user == nil && isEmail {
		user, err = a.Store.GetUserByEmail(normalizedEmail)
		if err != nil {
			return nil, err
		}
	}
	now := repo.Now()
	if user != nil && user.LockedUntil != nil && user.LockedUntil.After(now) {
		remaining := int64(user.LockedUntil.Sub(now).Seconds())/60 + 1
		if remaining < 1 {
			remaining = 1
		}
		return nil, apperr.New(423, fmt.Sprintf("账号已临时锁定，请 %d 分钟后再试", remaining))
	}
	ok := false
	if user != nil && user.PasswordHash != nil && *user.PasswordHash != "" {
		ok = security.VerifyPassword(password, *user.PasswordHash)
	} else {
		security.VerifyPassword(password, a.dummyPasswordHash())
	}
	if user == nil || !ok {
		if user != nil {
			if err := a.registerLoginFailure(user, now); err != nil {
				a.WriteLog("login", LogInput{Status: "fail", Detail: "账号: " + truncateRunes(account, 64), IP: ip, Region: region, UserAgent: ua})
				return nil, err
			}
		}
		a.WriteLog("login", LogInput{Status: "fail", Detail: "账号: " + truncateRunes(account, 64), IP: ip, Region: region, UserAgent: ua})
		return nil, apperr.Unauthorized("账号或密码错误")
	}
	if user.Status != StatusActive {
		return nil, apperr.Forbidden("账号已被禁用")
	}
	expiresIn := a.Cfg.UserSessionExpireSeconds()
	token, err := a.CreateUserToken(user, nil, "")
	if err != nil {
		return nil, err
	}
	if user.FailedLoginCount != 0 || user.LockedUntil != nil {
		_, _ = a.Store.UpdateUserFields(user.ID, map[string]any{"failed_login_count": 0, "locked_until": nil})
		user, _ = a.Store.GetUserByID(user.ID)
	}
	regionTrim := truncateRunes(region, 255)
	_, _ = a.Store.UpdateUserFields(user.ID, map[string]any{
		"last_login_at": now, "last_login_ip": truncateRunes(ip, 64), "last_login_region": nullableIfEmpty(regionTrim),
	})
	user, _ = a.Store.GetUserByID(user.ID)
	a.WriteLog("login", LogInput{Actor: &Actor{UserID: &user.ID, Username: user.Username, IP: ip, Region: region}, Detail: "密码登录", IP: ip, Region: region, UserAgent: ua})
	return a.TokenResponse(user, token, expiresIn), nil
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func nullableIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func (a *App) registerLoginFailure(user *repo.User, now time.Time) error {
	attempts := user.FailedLoginCount + 1
	if attempts >= LoginMaxFailures {
		_, _ = a.Store.UpdateUserFields(user.ID, map[string]any{
			"failed_login_count": 0,
			"locked_until":       now.Add(LoginLockMinutes * time.Minute),
		})
		return apperr.New(423, fmt.Sprintf("登录失败次数过多，账号已锁定 %d 分钟", LoginLockMinutes))
	}
	_, _ = a.Store.UpdateUserFields(user.ID, map[string]any{"failed_login_count": attempts})
	return nil
}

func (a *App) RegisterUser(username, email, password, code, ip, region, ua string) (map[string]any, error) {
	if !a.Cfg.Bool("register_enabled") {
		return nil, apperr.Forbidden("本站未开放注册")
	}
	username, err := a.ValidateUsername(username)
	if err != nil {
		return nil, err
	}
	if _, err := a.ValidatePassword(password); err != nil {
		return nil, err
	}
	email = security.NormalizeEmail(email)
	if !security.IsValidEmail(email) {
		return nil, apperr.BadRequest("邮箱格式不正确")
	}
	if !a.Cfg.Bool("email_register_verify") || !a.SMTPVerified() {
		return nil, apperr.Forbidden("邮箱注册未启用，请使用 OAuth 第三方账号登录/注册")
	}
	if err := a.VerifyEmailCode(email, code, "register"); err != nil {
		return nil, err
	}
	if taken, _ := a.Store.UsernameExistsCI(username, 0); taken {
		return nil, apperr.Conflict("该用户名已被占用")
	}
	if taken, _ := a.Store.EmailExists(email, 0); taken {
		return nil, apperr.Conflict("该邮箱已被注册")
	}
	now := repo.Now()
	validDays := a.Cfg.DefaultUserValidDays()
	expireAtVal := now.AddDate(0, 0, validDays)
	expireAt := &expireAtVal
	hash := security.HashPassword(password)
	regIP := truncateRunes(ip, 64)
	regRegion := truncateRunes(region, 255)
	user := &repo.User{
		Username: username, Email: &email, PasswordHash: &hash, Role: RoleUser, Status: StatusActive,
		ExpireAt: expireAt, RegisterIP: &regIP, RegisterRegion: nullableStr(regRegion),
		LastLoginAt: &now, LastLoginIP: &regIP, LastLoginRegion: nullableStr(regRegion),
	}
	if err := a.Store.CreateUser(user); err != nil {
		return nil, err
	}
	a.WriteLog("register", LogInput{Actor: &Actor{UserID: &user.ID, Username: user.Username, IP: ip, Region: region}, Detail: "邮箱注册: " + email, IP: ip, Region: region, UserAgent: ua})
	token, err := a.CreateUserToken(user, nil, "")
	if err != nil {
		return nil, err
	}
	return a.TokenResponse(user, token, a.Cfg.UserSessionExpireSeconds()), nil
}

func nullableStr(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

func (a *App) LoginWithEmailCode(email, code, ip, region, ua string) (map[string]any, error) {
	if !a.Cfg.Bool("email_code_login_enabled") || !a.SMTPVerified() {
		return nil, apperr.Forbidden("邮箱验证码登录未开启")
	}
	email = security.NormalizeEmail(email)
	if err := a.VerifyEmailCode(email, code, "login"); err != nil {
		return nil, err
	}
	user, err := a.Store.GetUserByEmail(email)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, apperr.NotFound("该邮箱尚未注册")
	}
	if user.Status != StatusActive {
		return nil, apperr.Forbidden("账号已被禁用")
	}
	token, err := a.CreateUserToken(user, nil, "")
	if err != nil {
		return nil, err
	}
	now := repo.Now()
	_, _ = a.Store.UpdateUserFields(user.ID, map[string]any{
		"failed_login_count": 0, "locked_until": nil,
		"last_login_at": now, "last_login_ip": truncateRunes(ip, 64), "last_login_region": nullableIfEmpty(truncateRunes(region, 255)),
	})
	user, _ = a.Store.GetUserByID(user.ID)
	a.WriteLog("login", LogInput{Actor: &Actor{UserID: &user.ID, Username: user.Username, IP: ip, Region: region}, Detail: "邮箱验证码登录", IP: ip, Region: region, UserAgent: ua})
	return a.TokenResponse(user, token, a.Cfg.UserSessionExpireSeconds()), nil
}

func (a *App) emailCodeHash(email, purpose, code string) string {
	secret := a.Cfg.String("jwt_secret")
	mac := hmacSHA256([]byte(secret), purpose+":"+email+":"+code)
	return hexEncode(mac)
}

func (a *App) CreateAndSendEmailCode(ctx context.Context, email, purpose, ip string) (map[string]any, error) {
	email = security.NormalizeEmail(email)
	if !security.IsValidEmail(email) {
		return nil, apperr.BadRequest("邮箱格式不正确")
	}
	if purpose != "register" && purpose != "login" && purpose != "reset" {
		return nil, apperr.BadRequest("验证码用途不正确")
	}
	if !a.SMTPVerified() {
		return nil, apperr.Unavailable("管理员尚未完成 SMTP 配置与测试，无法发送验证码")
	}
	if purpose == "register" && !a.Cfg.Bool("register_enabled") {
		return nil, apperr.Forbidden("本站未开放注册")
	}
	if purpose == "login" && !a.Cfg.Bool("email_code_login_enabled") {
		return nil, apperr.Forbidden("邮箱验证码登录未开启")
	}
	now := repo.Now()
	cooldown := a.Cfg.Int("email_code_cooldown_seconds")
	if cooldown < 0 {
		cooldown = 0
	}
	dailyLimit := a.Cfg.Int("email_code_daily_limit")
	if dailyLimit < 1 {
		dailyLimit = 1
	}
	last, err := a.Store.LatestEmailCode(email, purpose, false)
	if err != nil {
		return nil, err
	}
	if last != nil {
		elapsed := now.Sub(last.CreatedAt).Seconds()
		if elapsed < float64(cooldown) {
			wait := int(float64(cooldown) - elapsed)
			if wait < 1 {
				wait = 1
			}
			return nil, apperr.New(429, fmt.Sprintf("发送过于频繁，请 %d 秒后再试", wait))
		}
	}
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, repo.CST)
	sent, err := a.Store.CountEmailCodesSince(email, purpose, start)
	if err != nil {
		return nil, err
	}
	if sent >= dailyLimit {
		return nil, apperr.New(429, "今日验证码发送次数已达上限")
	}
	code := security.RandomSixDigit()
	ttl := a.Cfg.Int("email_code_ttl_seconds")
	if ttl < 60 {
		ttl = 60
	}
	ipVal := truncateRunes(ip, 64)
	row := &repo.EmailCode{
		Email: email, CodeHash: a.emailCodeHash(email, purpose, code), Purpose: purpose,
		ExpiresAt: now.Add(time.Duration(ttl) * time.Second), IP: &ipVal,
	}
	if err := a.Store.CreateEmailCode(row); err != nil {
		return nil, err
	}
	siteName := a.Cfg.String("name")
	if siteName == "" {
		siteName = "清羽分享"
	}
	subject, text, htmlBody := a.BuildCodeMail(siteName, code, purpose)
	if err := a.SendEmail(ctx, email, subject, text, htmlBody); err != nil {
		_ = a.Store.DeleteEmailCode(row.ID)
		logger.Warnf("发送验证码邮件失败: %v", err)
		return nil, apperr.New(502, "验证码邮件发送失败，请稍后重试")
	}
	return map[string]any{"ok": true, "expires_in": ttl, "cooldown": cooldown}, nil
}

func (a *App) VerifyEmailCode(email, code, purpose string) error {
	email = security.NormalizeEmail(email)
	code = strings.TrimSpace(code)
	if code == "" {
		return apperr.BadRequest("请输入邮箱验证码")
	}
	row, err := a.Store.LatestEmailCode(email, purpose, true)
	if err != nil {
		return err
	}
	if row == nil {
		return apperr.BadRequest("验证码不存在或已使用，请重新获取")
	}
	if row.ExpiresAt.Before(repo.Now()) {
		return apperr.BadRequest("验证码已过期，请重新获取")
	}
	if row.Attempts >= 5 {
		_ = a.Store.UpdateEmailCode(row.ID, map[string]any{"used": true})
		return apperr.BadRequest("验证码尝试次数过多，请重新获取")
	}
	expected := a.emailCodeHash(email, purpose, code)
	if !hmacEqual(row.CodeHash, expected) {
		_ = a.Store.IncrementEmailCodeAttempts(row.ID)
		return apperr.BadRequest("验证码不正确")
	}
	consumed, err := a.Store.MarkEmailCodeUsed(row.ID)
	if err != nil {
		return err
	}
	if !consumed {
		return apperr.BadRequest("验证码不存在或已使用，请重新获取")
	}
	return nil
}

func (a *App) ResetPasswordByEmail(ctx context.Context, email, code, newPassword, ip, region, ua string) (map[string]any, error) {
	if !a.SMTPVerified() {
		return nil, apperr.Unavailable("管理员尚未完成 SMTP 配置与测试，无法通过邮箱重置密码")
	}
	newPassword, err := a.ValidatePassword(newPassword)
	if err != nil {
		return nil, err
	}
	if err := a.VerifyEmailCode(email, code, "reset"); err != nil {
		return nil, err
	}
	email = security.NormalizeEmail(email)
	user, err := a.Store.GetUserByEmail(email)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, apperr.NotFound("该邮箱尚未注册")
	}
	if user.Status != StatusActive {
		return nil, apperr.Forbidden("账号已被禁用")
	}
	hash := security.HashPassword(newPassword)
	_, _ = a.Store.UpdateUserFields(user.ID, map[string]any{
		"password_hash": hash, "token_version": user.TokenVersion + 1, "must_change_password": false,
	})
	user, _ = a.Store.GetUserByID(user.ID)
	token, err := a.CreateUserToken(user, nil, "")
	if err != nil {
		return nil, err
	}
	a.WriteLog("password_reset", LogInput{Actor: &Actor{UserID: &user.ID, Username: user.Username, IP: ip, Region: region}, Detail: "通过邮箱验证码重置密码", IP: ip, Region: region, UserAgent: ua})
	return map[string]any{"token": token, "user": a.SerializeUser(user, false), "is_admin": false}, nil
}

func (a *App) ChangeUserPassword(user *repo.User, current, newPassword string) (map[string]any, error) {
	if user.PasswordHash == nil || *user.PasswordHash == "" {
		if current != "" {
			return nil, apperr.BadRequest("当前账号尚未设置密码")
		}
	} else if !security.VerifyPassword(current, *user.PasswordHash) {
		return nil, apperr.BadRequest("当前密码不正确")
	}
	validated, err := a.ValidatePassword(newPassword)
	if err != nil {
		return nil, err
	}
	if user.PasswordHash != nil && *user.PasswordHash != "" && user.MustChangepassword && validated == current {
		return nil, apperr.BadRequest("新密码不能与临时密码相同")
	}
	hash := security.HashPassword(validated)
	_, _ = a.Store.UpdateUserFields(user.ID, map[string]any{
		"password_hash": hash, "must_change_password": false, "token_version": user.TokenVersion + 1,
	})
	updated, _ := a.Store.GetUserByID(user.ID)
	token, err := a.CreateUserToken(updated, nil, "")
	if err != nil {
		return nil, err
	}
	return map[string]any{"user": a.SerializeUser(updated, false), "token": token}, nil
}

func (a *App) AdminChangePassword(current, newPassword string) (map[string]any, error) {
	if !a.VerifyAdminPassword(current) {
		return nil, apperr.BadRequest("当前密码不正确")
	}
	validated, err := a.ValidatePassword(newPassword)
	if err != nil {
		return nil, err
	}
	a.ConfigMu.Lock()
	defer a.ConfigMu.Unlock()
	raw, ok, err := a.Store.GetKV("settings")
	if err != nil || !ok {
		return nil, apperr.Internal("系统配置不存在")
	}
	stored := map[string]any{}
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, err
	}
	stored["admin_token"] = security.HashPassword(validated)
	stored["jwt_secret"] = security.GenerateJWTSecret()
	if err := a.WriteSettingsLocked(context.Background(), stored); err != nil {
		return nil, err
	}
	token, err := a.CreateAdminToken(nil)
	if err != nil {
		return nil, err
	}
	return map[string]any{"token": token, "user": a.AdminPublicAccount()}, nil
}

func (a *App) ChangeAdminUsername(currentPassword, newUsername, ip, ua string) (map[string]any, error) {
	if !a.VerifyAdminPassword(currentPassword) {
		return nil, apperr.BadRequest("当前密码不正确")
	}
	username, err := a.ValidateAdminUsername(newUsername)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(username, a.Cfg.AdminUsername()) {
		return map[string]any{"token": nil, "user": a.AdminPublicAccount()}, nil
	}
	if taken, _ := a.Store.UsernameExistsCI(username, 0); taken {
		return nil, apperr.Conflict("该账号名已被普通用户占用")
	}
	a.ConfigMu.Lock()
	raw, ok, err := a.Store.GetKV("settings")
	if err != nil || !ok {
		a.ConfigMu.Unlock()
		return nil, apperr.Internal("系统配置不存在")
	}
	stored := map[string]any{}
	if err := json.Unmarshal(raw, &stored); err != nil {
		a.ConfigMu.Unlock()
		return nil, err
	}
	stored["admin_username"] = username
	stored["jwt_secret"] = security.GenerateJWTSecret()
	if err := a.WriteSettingsLocked(context.Background(), stored); err != nil {
		a.ConfigMu.Unlock()
		return nil, err
	}
	a.ConfigMu.Unlock()
	token, err := a.CreateAdminToken(nil)
	if err != nil {
		return nil, err
	}
	a.WriteLog("admin_username_change", LogInput{Detail: "管理员账号改为 " + username, IP: ip, UserAgent: ua})
	return map[string]any{"token": token, "user": a.AdminPublicAccount()}, nil
}

func (a *App) RenewUser(user *repo.User, days *int, currentPassword, ip, region, ua string) (map[string]any, error) {
	if !a.Cfg.Bool("self_renew_enabled") {
		return nil, apperr.Forbidden("管理员已关闭自助续期，请联系管理员")
	}
	if user == nil {
		return nil, apperr.BadRequest("管理员账号无需续期")
	}
	if user.ExpireAt == nil {
		return nil, apperr.Conflict("账号有效期状态异常，请联系管理员")
	}
	if user.PasswordHash == nil || *user.PasswordHash == "" {
		return nil, apperr.Forbidden("请先设置登录密码后再使用自助续期，或联系管理员续期")
	}
	if !security.VerifyPassword(currentPassword, *user.PasswordHash) {
		return nil, apperr.BadRequest("当前密码不正确，无法续期")
	}
	now := repo.Now()
	windowDays := a.Cfg.RenewWindowDays()
	windowStart := user.ExpireAt.AddDate(0, 0, -windowDays)
	if now.Before(windowStart) && user.ExpireAt.After(now) {
		return nil, apperr.Conflict("尚未进入续期窗口，到期前 " + itoaInt(int64(windowDays)) + " 天内才可自助续期")
	}
	cooldownHours := a.Cfg.RenewCooldownHours()
	if cooldownHours > 0 && user.LastRenewAt != nil {
		nextAllowed := user.LastRenewAt.Add(time.Duration(cooldownHours) * time.Hour)
		if now.Before(nextAllowed) {
			return nil, apperr.Conflict("续期过于频繁，请于 " + nextAllowed.Format("2006-01-02 15:04") + " 后再试")
		}
	}
	requested := a.Cfg.RenewDays()
	if days != nil && *days > 0 {
		// Self-service renewal is bounded by the configured per-renewal days;
		// callers cannot inflate the request arbitrarily.
		if *days < requested {
			requested = *days
		}
	}
	base := now
	if user.ExpireAt.After(now) {
		base = *user.ExpireAt
	}
	maxExpire := a.userMaxExpireAt(user, now)
	newExpire := base.AddDate(0, 0, requested)
	if newExpire.After(maxExpire) {
		newExpire = maxExpire
	}
	if !newExpire.After(now) || !newExpire.After(*user.ExpireAt) {
		return nil, apperr.Conflict("账号已达到最大有效期，无法继续续期")
	}
	var cutoff *time.Time
	if cooldownHours > 0 {
		t := now.Add(-time.Duration(cooldownHours) * time.Hour)
		cutoff = &t
	}
	updated, err := a.Store.UpdateUserRenewal(user.ID, newExpire, now, cutoff)
	if err != nil {
		return nil, err
	}
	if !updated {
		return nil, apperr.Conflict("续期状态已变化，请刷新后重试")
	}
	a.WriteLog("renew", LogInput{
		Actor:  &Actor{UserID: &user.ID, Username: user.Username, IP: ip, Region: region},
		Detail: "有效期延长至 " + newExpire.Format("2006-01-02T15:04:05+08:00"), IP: ip, Region: region, UserAgent: ua,
	})
	daysAdded := int(newExpire.Sub(base).Hours() / 24)
	if daysAdded < 0 {
		daysAdded = 0
	}
	return map[string]any{
		"expire_at": repo.FormatISO(&newExpire), "days_added": daysAdded,
		"max_user_valid_days": a.Cfg.MaxUserValidDays(),
		"max_expire_at":       repo.FormatISO(&maxExpire),
	}, nil
}

var _ = logger.Infof

// LogoutAllSessions invalidates every session token for a regular database user.
func (a *App) LogoutAllSessions(actor *Actor) error {
	if actor == nil || actor.IsGuest {
		return apperr.Unauthorized("请先登录")
	}
	if actor.User == nil {
		return apperr.BadRequest("管理员账号请通过修改密码重置全部会话")
	}
	changed, err := a.Store.IncrementUserTokenVersion(actor.User.ID)
	if err != nil {
		return err
	}
	if !changed {
		return apperr.NotFound("用户不存在")
	}
	a.WriteLog("logout", LogInput{Actor: actor, Detail: "重置登录会话，退出全部设备"})
	return nil
}
