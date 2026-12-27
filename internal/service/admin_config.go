package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/cache"
	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/security"
)

var configIntFields = map[string]bool{
	"admin_session_expire": true, "enable_chunk": true, "error_count": true, "error_minute": true,
	"login_count": true, "login_minute": true, "register_count": true, "register_minute": true, "max_save_seconds": true, "storage_hard_days": true, "onedrive_proxy": true,
	"open_upload": true, "mcp_require_token": true, "port": true, "s3_proxy": true,
	"server_port": true, "server_workers": true, "show_admin_addr": true, "storage_limit": true,
	"upload_count": true, "upload_minute": true, "upload_size": true, "max_chunk_count": true,
	"max_chunk_size": true, "max_concurrent_chunk_uploads": true, "mcp_max_body_size": true,
	"webdav_proxy": true, "register_enabled": true, "password_login_enabled": true,
	"email_login_enabled": true, "email_code_login_enabled": true, "email_register_verify": true,
	"oauth_login_enabled": true, "oauth_register_enabled": true, "oauth_auto_link_email": true,
	"download_require_login": true, "user_session_expire_days": true, "password_min_length": true,
	"self_renew_enabled": true, "default_daily_upload_bytes": true, "default_daily_download_bytes": true,
	"default_daily_upload_count": true, "default_daily_download_count": true,
	"default_download_bytes_limit": true, "default_storage_bytes_limit": true,
	"guest_daily_upload_bytes": true, "guest_daily_download_bytes": true,
	"guest_daily_upload_count": true, "guest_daily_download_count": true,
	"max_expire_count": true, "default_download_limit": true, "default_expire_value": true,
	"file_renew_days": true, "chunk_expire_hours": true, "log_retention_days": true,
	"smtp_enabled": true, "smtp_port": true,
	"smtp_use_tls": true, "smtp_use_ssl": true, "email_code_ttl_seconds": true,
	"email_code_cooldown_seconds": true, "email_code_daily_limit": true,
	"ip2region_enabled": true, "ip2region_auto_download": true,
	"captcha_enabled": true,
	"redis_enabled":   true, "redis_timeout_seconds": true,
	"ip_blacklist_enabled": true, "ip_blacklist_threshold": true,
	"ip_blacklist_window_minutes": true, "ip_blacklist_duration_minutes": true,
}

var configFloatFields = map[string]bool{"opacity": true}

// GetAdminConfig returns the sanitized config for /admin/config/get.
func (a *App) GetAdminConfig() map[string]any {
	out := a.Cfg.All()
	out["admin_token"] = ""
	for k := range config.InternalConfigKeys {
		delete(out, k)
	}
	return out
}

var emailAuthSwitchFields = []struct {
	Key, Label string
}{
	{"email_login_enabled", "邮箱密码登录"},
	{"email_register_verify", "邮箱注册"},
	{"email_code_login_enabled", "邮箱验证码登录"},
}

func smtpFieldStringFrom(get func(string) any, key string) string {
	v := get(key)
	if v == nil {
		return ""
	}
	s := strings.TrimSpace(fmt.Sprint(v))
	if s == "<nil>" {
		return ""
	}
	return s
}

func smtpReadyFrom(get func(string) any) bool {
	return config.BoolValue(get("smtp_enabled")) && smtpFieldStringFrom(get, "smtp_host") != "" && smtpFieldStringFrom(get, "smtp_from") != ""
}

func (a *App) smtpVerifiedFrom(get func(string) any) bool {
	if !smtpReadyFrom(get) {
		return false
	}
	saved := strings.TrimSpace(a.Cfg.String("smtp_verified_sig"))
	return saved != "" && saved == smtpSignatureFrom(get)
}

// enforceEmailAuthSwitches forces the three email-dependent switches off
// whenever SMTP is not configured and verified. Explicitly trying to enable
// one without verified SMTP is rejected; carried-over legacy values are
// silently disabled so unrelated settings updates still succeed.
func (a *App) enforceEmailAuthSwitches(next, explicit map[string]any, get func(string) any) (bool, error) {
	ready := smtpReadyFrom(get)
	verified := a.smtpVerifiedFrom(get)
	for _, field := range emailAuthSwitchFields {
		if !config.BoolValue(next[field.Key]) {
			continue
		}
		if verified {
			continue
		}
		if _, sent := explicit[field.Key]; sent && config.BoolValue(explicit[field.Key]) {
			if !ready {
				return false, apperr.BadRequest("开启" + field.Label + "前必须先启用并完整配置 SMTP")
			}
			return false, apperr.BadRequest("开启" + field.Label + "前必须先发送 SMTP 测试邮件并确认测试成功")
		}
		next[field.Key] = int64(0)
	}
	return verified, nil
}

// enforceAuthDependencies keeps registration and login policies internally
// consistent after SMTP/provider availability changes.
func (a *App) enforceAuthDependencies(next, explicit map[string]any, smtpVerified, oauthReady bool) error {
	if !oauthReady {
		oauthFields := []struct {
			Key, Label string
		}{
			{"oauth_login_enabled", "OAuth 登录"},
			{"oauth_register_enabled", "OAuth 自动注册"},
			{"oauth_auto_link_email", "按邮箱自动绑定"},
		}
		for _, field := range oauthFields {
			if !config.BoolValue(next[field.Key]) {
				continue
			}
			if _, sent := explicit[field.Key]; sent && config.BoolValue(explicit[field.Key]) {
				return apperr.BadRequest("开启「" + field.Label + "」前必须先在「三方接入」中启用至少一个 OAuth 服务商")
			}
			next[field.Key] = int64(0)
		}
	}
	if config.BoolValue(next["register_enabled"]) {
		emailReady := smtpVerified && config.BoolValue(next["email_register_verify"])
		oauthReg := config.BoolValue(next["oauth_register_enabled"]) && oauthReady
		if !emailReady && !oauthReg {
			if _, sent := explicit["register_enabled"]; sent && config.BoolValue(explicit["register_enabled"]) {
				return apperr.BadRequest("开启注册前必须至少配置一种有效认证：完成 SMTP 配置并通过测试后开启邮箱注册，或启用 OAuth 注册并至少启用一个服务商")
			}
			next["register_enabled"] = int64(0)
		}
	}
	passwordLogin := config.BoolValue(next["password_login_enabled"])
	emailCodeLogin := config.BoolValue(next["email_code_login_enabled"]) && smtpVerified
	oauthLogin := config.BoolValue(next["oauth_login_enabled"]) && oauthReady
	if !passwordLogin && !emailCodeLogin && !oauthLogin {
		return apperr.BadRequest("至少保留一种可用的普通用户登录方式：密码登录、已配置 SMTP 的邮箱验证码登录，或已启用服务商的 OAuth 登录")
	}
	return nil
}

// UpdateAdminConfig implements PATCH /admin/config/update validation + write.
func (a *App) UpdateAdminConfig(ctx context.Context, data map[string]any) error {
	a.ConfigMu.Lock()
	defer a.ConfigMu.Unlock()
	current := a.Cfg.StoredAll()
	next := make(map[string]any, len(current))
	for k, v := range current {
		next[k] = v
	}
	updateData := map[string]any{}
	for k, v := range data {
		if k == "themes_choices" || k == "themes_select" {
			continue
		}
		if _, ok := config.DefaultConfig[k]; !ok || config.InternalConfigKeys[k] {
			continue
		}
		updateData[k] = v
	}
	adminPasswordChanged := false
	if token, exists := updateData["admin_token"]; exists {
		tokenStr := ""
		if token != nil {
			tokenStr = fmt.Sprint(token)
		}
		if tokenStr == "" {
			delete(updateData, "admin_token")
		} else if !security.IsPasswordHashed(tokenStr) {
			validated, verr := a.ValidatePassword(tokenStr)
			if verr != nil {
				return verr
			}
			updateData["admin_token"] = security.HashPassword(validated)
			adminPasswordChanged = true
		} else {
			updateData["admin_token"] = tokenStr
			adminPasswordChanged = true
		}
	}
	for key, value := range updateData {
		if str, ok := value.(string); ok && str == "" && (configIntFields[key] || configFloatFields[key]) {
			continue
		}
		if configIntFields[key] {
			n, ok := config.IntValue(value)
			if !ok {
				return apperr.BadRequest(key + " 配置值格式错误")
			}
			next[key] = n
		} else if configFloatFields[key] {
			switch v := value.(type) {
			case float64:
				next[key] = v
			case float32:
				next[key] = float64(v)
			case int:
				next[key] = float64(v)
			case int64:
				next[key] = float64(v)
			case string:
				var f float64
				if _, err := fmt.Sscanf(strings.TrimSpace(v), "%g", &f); err != nil {
					return apperr.BadRequest(key + " 配置值格式错误")
				}
				next[key] = f
			default:
				return apperr.BadRequest(key + " 配置值格式错误")
			}
		} else {
			next[key] = value
		}
	}
	if v, ok := updateData["code_generate_type"]; ok {
		codeType := strings.ToLower(strings.TrimSpace(fmt.Sprint(v)))
		if codeType != "number" && codeType != "secret" {
			return apperr.BadRequest("code_generate_type 仅支持 number（纯数字）或 secret（数字 + 字母）")
		}
		next["code_generate_type"] = codeType
	}
	if v, ok := updateData["redis_prefix"]; ok {
		prefix, perr := normalizeRedisPrefix(fmt.Sprint(v))
		if perr != nil {
			return perr
		}
		next["redis_prefix"] = prefix
	}
	if v, ok := updateData["redis_timeout_seconds"]; ok {
		n, _ := config.IntValue(v)
		if n < 1 || n > 30 {
			return apperr.BadRequest("redis_timeout_seconds 必须在 1-30 之间")
		}
		next["redis_timeout_seconds"] = n
	}
	// The bundled 2024 theme is the only supported public theme.
	next["themes_select"] = "themes/2024"
	next["themes_choices"] = config.DefaultConfig["themes_choices"]
	for _, policyKey := range []string{"register_enabled", "oauth_login_enabled", "oauth_register_enabled"} {
		if _, ok := updateData[policyKey]; ok {
			next[config.AuthPolicySavedKey] = 1
			break
		}
	}
	sessionExpire, ok := config.IntValue(next["admin_session_expire"])
	if !ok || sessionExpire < config.AdminSessionExpireMin || sessionExpire > config.AdminSessionExpireMax || sessionExpire%config.AdminSessionExpireMin != 0 {
		return apperr.BadRequest("admin_session_expire 必须是 1 到 7 个整天")
	}
	next["admin_session_expire"] = sessionExpire
	if v, ok := next["expire_style"]; ok {
		list := config.ToStringSlice(v)
		allowed := map[string]bool{"day": true, "hour": true, "minute": true, "count": true}
		if len(list) == 0 {
			return apperr.BadRequest("至少需要保留一种过期方式")
		}
		for _, item := range list {
			if item == "forever" {
				return apperr.BadRequest("已禁用永久分享，请移除 forever")
			}
			if !allowed[item] {
				return apperr.BadRequest("存在无效的过期方式")
			}
		}
		next["expire_style"] = list
	}
	allowedDefaultStyles := config.ToStringSlice(next["expire_style"])
	if _, explicit := updateData["default_expire_style"]; explicit {
		style := strings.TrimSpace(fmt.Sprint(next["default_expire_style"]))
		if !containsString(allowedDefaultStyles, style) {
			return apperr.BadRequest("默认过期方式必须属于已启用的过期方式")
		}
		next["default_expire_style"] = style
	}
	if _, changed := updateData["public_url"]; changed {
		normalized, err := config.NormalizePublicURL(fmt.Sprint(next["public_url"]))
		if err != nil {
			return apperr.BadRequest(err.Error())
		}
		next["public_url"] = normalized
	}
	for _, key := range []string{"personal_homepage_url", "personal_blog_url"} {
		if _, changed := updateData[key]; !changed {
			continue
		}
		raw := strings.TrimSpace(fmt.Sprint(next[key]))
		if next[key] == nil {
			raw = ""
		}
		if raw != "" {
			if len(raw) > config.CustomURLMaxBytes || !isHTTPURL(raw) {
				label := "个人主页链接"
				if key == "personal_blog_url" {
					label = "个人博客链接"
				}
				return apperr.BadRequest(label + "必须是 http(s) 完整 URL，且不超过 512 字节")
			}
		}
		next[key] = raw
	}
	for _, key := range []string{"icp_number", "gongan_number"} {
		if _, changed := updateData[key]; !changed {
			continue
		}
		raw := ""
		if next[key] != nil {
			raw = strings.Join(strings.Fields(fmt.Sprint(next[key])), " ")
		}
		if utf8.RuneCountInString(raw) > config.CustomLabelMaxRunes {
			return apperr.BadRequest("备案信息不能超过 120 个字符")
		}
		next[key] = raw
	}
	for _, key := range []string{"custom_css", "custom_js"} {
		if _, changed := updateData[key]; !changed {
			continue
		}
		raw := ""
		if next[key] != nil {
			raw = fmt.Sprint(next[key])
		}
		if len(raw) > config.CustomCodeMaxBytes {
			label := "自定义 CSS"
			if key == "custom_js" {
				label = "自定义 JS"
			}
			return apperr.BadRequest(label + "不能超过 256 KB")
		}
		next[key] = raw
	}
	intAt := func(key string) int64 {
		v, _ := config.IntValue(next[key])
		return v
	}
	if intAt("storage_limit") < 0 {
		return apperr.BadRequest("storage_limit 不能小于 0")
	}
	for _, key := range []string{"default_daily_upload_bytes", "default_daily_download_bytes", "default_daily_upload_count", "default_daily_download_count", "default_download_bytes_limit", "default_storage_bytes_limit", "guest_daily_upload_bytes", "guest_daily_download_bytes", "guest_daily_upload_count", "guest_daily_download_count"} {
		if intAt(key) < 0 {
			return apperr.BadRequest(key + " 不能小于 0")
		}
	}
	if n := intAt("max_expire_count"); n < 1 || n > config.MaxShareDownloads {
		return apperr.BadRequest(fmt.Sprintf("max_expire_count 必须在 1-%d 之间", config.MaxShareDownloads))
	}
	if n := intAt("default_download_limit"); n < 1 || n > config.MaxShareDownloads {
		return apperr.BadRequest(fmt.Sprintf("default_download_limit 必须在 1-%d 之间", config.MaxShareDownloads))
	}
	if n := intAt("max_save_seconds"); n < 3600 || n > config.MaxSaveSecondsHard {
		return apperr.BadRequest(fmt.Sprintf("max_save_seconds 必须在 1 小时到 %d 天之间", config.MaxSaveSecondsHard/86400))
	}
	if n := intAt("storage_hard_days"); n < 1 || n > config.StorageHardDaysMax {
		return apperr.BadRequest(fmt.Sprintf("storage_hard_days 必须在 1-%d 天之间", config.StorageHardDaysMax))
	}
	hardSeconds := intAt("storage_hard_days") * 86400
	if intAt("max_save_seconds") > hardSeconds {
		return apperr.BadRequest("单次分享时间上限不能超过存储时间硬上限")
	}
	if n := intAt("default_expire_value"); n < 1 || n > config.DefaultExpireValueMax {
		return apperr.BadRequest(fmt.Sprintf("default_expire_value 必须在 1-%d 之间", config.DefaultExpireValueMax))
	}
	if n := intAt("file_renew_days"); n < 1 || n > config.FileRenewDaysMax {
		return apperr.BadRequest(fmt.Sprintf("file_renew_days 必须在 1-%d 之间", config.FileRenewDaysMax))
	}
	if intAt("file_renew_days") > intAt("storage_hard_days") {
		return apperr.BadRequest("文件续期默认天数不能超过存储时间硬上限")
	}
	if n := intAt("chunk_expire_hours"); n < 1 || n > config.ChunkExpireHoursMax {
		return apperr.BadRequest(fmt.Sprintf("chunk_expire_hours 必须在 1-%d 之间", config.ChunkExpireHoursMax))
	}
	if n := intAt("log_retention_days"); n < 1 || n > config.LogRetentionDaysMax {
		return apperr.BadRequest(fmt.Sprintf("log_retention_days 必须在 1-%d 之间", config.LogRetentionDaysMax))
	}
	for _, key := range []string{"error_count", "error_minute", "login_count", "login_minute", "register_count", "register_minute", "upload_count", "upload_minute"} {
		max := int64(config.RateLimitWindowMax)
		if strings.HasSuffix(key, "_count") {
			max = config.RateLimitCountMax
		}
		if n := intAt(key); n < 1 || n > max {
			return apperr.BadRequest(fmt.Sprintf("%s 必须在 1-%d 之间", key, max))
		}
	}
	if err := normalizeDefaultExpireInConfig(next); err != nil {
		return err
	}
	if n := intAt("user_session_expire_days"); n < 1 || n > config.UserSessionExpireMaxDays {
		return apperr.BadRequest(fmt.Sprintf("user_session_expire_days 必须在 1-%d 之间", config.UserSessionExpireMaxDays))
	}
	if n := intAt("ip_blacklist_threshold"); n < 3 || n > 100 {
		return apperr.BadRequest("ip_blacklist_threshold 必须在 3-100 之间")
	}
	if n := intAt("ip_blacklist_window_minutes"); n < 1 || n > 1440 {
		return apperr.BadRequest("ip_blacklist_window_minutes 必须在 1-1440 之间")
	}
	if n := intAt("ip_blacklist_duration_minutes"); n < 1 || n > 10080 {
		return apperr.BadRequest("ip_blacklist_duration_minutes 必须在 1-10080 之间")
	}
	for _, key := range []string{"max_chunk_count", "max_chunk_size", "max_concurrent_chunk_uploads", "mcp_max_body_size", "default_download_bytes_limit", "default_storage_bytes_limit"} {
		if intAt(key) < 0 {
			return apperr.BadRequest(key + " 不能小于 0")
		}
	}
	if intAt("smtp_enabled") != 0 {
		// Require complete connection fields when turning SMTP on. Clearing
		// host/from on an already-enabled configuration is allowed and simply
		// suspends email features until a complete, tested config is saved.
		if !a.Cfg.Bool("smtp_enabled") {
			if strings.TrimSpace(fmt.Sprint(next["smtp_host"])) == "" {
				return apperr.BadRequest("启用 SMTP 时必须填写 SMTP 主机")
			}
			if strings.TrimSpace(fmt.Sprint(next["smtp_from"])) == "" {
				return apperr.BadRequest("启用 SMTP 时必须填写发件地址")
			}
		}
		if intAt("smtp_use_tls") != 0 && intAt("smtp_use_ssl") != 0 {
			return apperr.BadRequest("STARTTLS 与 SSL 直连只能选择一种")
		}
	}
	oldSMTP := smtpSignatureFrom(a.Cfg.Get)
	newSMTP := smtpSignatureFrom(func(k string) any { return next[k] })
	getNext := func(k string) any { return next[k] }
	smtpVerified, verr := a.enforceEmailAuthSwitches(next, updateData, getNext)
	if verr != nil {
		return verr
	}
	oauthEnabled, _ := a.Store.HasEnabledOAuthProvider(0)
	if err := a.enforceAuthDependencies(next, updateData, smtpVerified, oauthEnabled); err != nil {
		return err
	}
	currentBackground := a.Cfg.String("background")
	candidateBackground := fmt.Sprint(next["background"])
	if candidateBackground != currentBackground {
		if _, err := config.ValidateBackgroundURL(candidateBackground); err != nil {
			return apperr.BadRequest(err.Error())
		}
	}
	for _, key := range []string{"s3_endpoint_url", "s3_hostname", "webdav_url"} {
		candidate := fmt.Sprint(next[key])
		if candidate == a.Cfg.String(key) {
			continue
		}
		var normalized string
		var err error
		if key == "s3_hostname" {
			normalized, err = security.ValidateOutboundHostname(candidate)
		} else {
			normalized, err = security.ValidateOutboundEndpoint(candidate)
		}
		if err != nil {
			return apperr.BadRequest(err.Error())
		}
		next[key] = normalized
	}
	if adminPasswordChanged {
		next["jwt_secret"] = security.GenerateJWTSecret()
	}
	if oldSMTP != newSMTP {
		next["smtp_verified_sig"] = ""
	}
	if err := a.WriteSettingsLocked(ctx, next); err != nil {
		return err
	}
	return nil
}

// Auth settings --------------------------------------------------------------

var authSettingKeys = []string{
	"name", "description", "site_icon", "public_url", "page_explain", "upload_size",
	"max_chunk_count", "max_chunk_size", "max_concurrent_chunk_uploads", "mcp_max_body_size",
	"storage_limit", "allowed_file_types", "expire_style", "code_generate_type", "enable_chunk", "register_enabled",
	"password_login_enabled", "email_login_enabled", "email_code_login_enabled",
	"email_register_verify", "oauth_login_enabled", "oauth_register_enabled", "oauth_auto_link_email",
	"download_require_login", "open_upload", "user_session_expire_days", "admin_session_expire", "password_min_length",
	"self_renew_enabled",
	"default_daily_upload_bytes", "default_daily_download_bytes", "default_daily_upload_count",
	"default_daily_download_count", "default_download_bytes_limit", "default_storage_bytes_limit",
	"guest_daily_upload_bytes", "guest_daily_download_bytes", "guest_daily_upload_count", "guest_daily_download_count",
	"max_expire_count", "default_download_limit", "default_expire_style", "default_expire_value",
	"file_renew_days", "max_save_seconds", "storage_hard_days", "chunk_expire_hours", "log_retention_days",
	"error_count", "error_minute", "login_count", "login_minute", "register_count", "register_minute",
	"upload_count", "upload_minute",
	"smtp_enabled", "smtp_host", "smtp_port",
	"smtp_username", "smtp_password", "smtp_from", "smtp_from_name", "smtp_use_tls",
	"smtp_use_ssl", "email_code_ttl_seconds", "email_code_cooldown_seconds",
	"email_code_daily_limit", "ip2region_enabled", "ip2region_auto_download",
	"ip2region_xdb_path", "ip2region_download_url",
	"ip_blacklist_enabled", "ip_blacklist_threshold",
	"ip_blacklist_window_minutes", "ip_blacklist_duration_minutes",
	"captcha_enabled", "captcha_provider", "cap_api_endpoint", "cap_secret",
	"cap_widget_script", "cap_wasm_url", "cap_hashwx_url",
	"geetest_captcha_id", "geetest_captcha_key",
	"redis_enabled", "redis_url", "redis_prefix", "redis_timeout_seconds",
}

var authIntKeys = map[string]bool{
	"register_enabled": true, "password_login_enabled": true, "email_login_enabled": true,
	"email_code_login_enabled": true, "email_register_verify": true, "oauth_login_enabled": true,
	"oauth_register_enabled": true, "oauth_auto_link_email": true, "download_require_login": true,
	"open_upload": true, "user_session_expire_days": true, "admin_session_expire": true, "password_min_length": true,
	"self_renew_enabled": true, "default_daily_upload_bytes": true, "default_daily_download_bytes": true,
	"default_daily_upload_count": true, "default_daily_download_count": true,
	"default_download_bytes_limit": true, "default_storage_bytes_limit": true,
	"guest_daily_upload_bytes": true, "guest_daily_download_bytes": true,
	"guest_daily_upload_count": true, "guest_daily_download_count": true,
	"max_expire_count": true, "default_download_limit": true, "default_expire_value": true,
	"file_renew_days": true, "max_save_seconds": true, "storage_hard_days": true, "chunk_expire_hours": true,
	"error_count": true, "error_minute": true, "login_count": true, "login_minute": true,
	"register_count": true, "register_minute": true,
	"upload_count": true, "upload_minute": true,
	"upload_size": true, "max_chunk_count": true, "max_chunk_size": true,
	"max_concurrent_chunk_uploads": true, "mcp_max_body_size": true, "storage_limit": true,
	"enable_chunk": true, "log_retention_days": true, "smtp_enabled": true, "smtp_port": true,
	"smtp_use_tls": true, "smtp_use_ssl": true, "email_code_ttl_seconds": true,
	"email_code_cooldown_seconds": true, "email_code_daily_limit": true,
	"ip2region_enabled": true, "ip2region_auto_download": true,
	"captcha_enabled": true,
	"redis_enabled":   true, "redis_timeout_seconds": true,
	"ip_blacklist_enabled": true, "ip_blacklist_threshold": true,
	"ip_blacklist_window_minutes": true, "ip_blacklist_duration_minutes": true,
}

var authSettingKeySet = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range authSettingKeys {
		m[k] = true
	}
	return m
}()

func (a *App) GetAuthSettings() map[string]any {
	values := map[string]any{}
	for _, key := range authSettingKeys {
		values[key] = a.Cfg.Get(key)
	}
	smtpVerified := a.SMTPVerified()
	if !smtpVerified {
		for _, field := range emailAuthSwitchFields {
			values[field.Key] = int64(0)
		}
	}
	oauthReady, _ := a.Store.HasEnabledOAuthProvider(0)
	if !oauthReady {
		for _, key := range []string{"oauth_login_enabled", "oauth_register_enabled", "oauth_auto_link_email"} {
			values[key] = int64(0)
		}
	}
	emailReady := smtpVerified && config.BoolValue(values["email_register_verify"])
	if config.BoolValue(values["register_enabled"]) && !emailReady && (!config.BoolValue(values["oauth_register_enabled"]) || !oauthReady) {
		values["register_enabled"] = int64(0)
	}
	for _, key := range []string{"smtp_password", "cap_secret", "geetest_captcha_key", "redis_url"} {
		if v, _ := values[key].(string); v != "" {
			values[key] = "••••••••"
		}
	}
	env := a.Cfg.EnvOverrides()
	redisEnv := map[string]any{}
	for _, key := range []string{"redis_enabled", "redis_url", "redis_prefix", "redis_timeout_seconds"} {
		_, redisEnv[key] = env[key]
	}
	return map[string]any{
		"values":             values,
		"smtp_configured":    a.SMTPConfigured(),
		"smtp_verified":      smtpVerified,
		"oauth_ready":        oauthReady,
		"oauth_callback_url": "/auth/oauth/callback",
		"captcha_ready":      a.CaptchaEnabled(),
		"redis_env":          redisEnv,
	}
}

func normalizeDefaultExpireInConfig(values map[string]any) error {
	allowed := config.ToStringSlice(values["expire_style"])
	maxSave, _ := config.IntValue(values["max_save_seconds"])
	maxCount, _ := config.IntValue(values["max_expire_count"])
	requestedValue, _ := config.IntValue(values["default_expire_value"])
	requestedStyle := strings.TrimSpace(fmt.Sprint(values["default_expire_style"]))
	style, value, ok := config.NormalizeDefaultExpire(allowed, maxSave, maxCount, requestedStyle, requestedValue)
	if !ok {
		return apperr.BadRequest("至少保留一种与最长保存时间匹配的过期方式")
	}
	values["default_expire_style"] = style
	values["default_expire_value"] = value
	return nil
}

func (a *App) markSMTPVerified(ctx context.Context) error {
	return a.markSMTPVerifiedSig(ctx, smtpSignatureFrom(a.Cfg.Get))
}

func (a *App) markSMTPVerifiedSig(ctx context.Context, sig string) error {
	a.ConfigMu.Lock()
	defer a.ConfigMu.Unlock()
	if current := smtpSignatureFrom(a.Cfg.Get); current != sig || sig == "" {
		return apperr.BadRequest("SMTP 配置在测试期间已变更，请重新测试")
	}
	if !a.SMTPConfigured() {
		return apperr.BadRequest("SMTP 未启用或配置不完整")
	}
	raw, ok, err := a.Store.GetKV("settings")
	if err != nil {
		return err
	}
	stored := map[string]any{}
	if ok && len(raw) > 0 {
		if err := json.Unmarshal(raw, &stored); err != nil {
			return err
		}
	}
	stored["smtp_verified_sig"] = sig
	return a.WriteSettingsLocked(ctx, stored)
}

func coerceAuthSettings(values map[string]any) (map[string]any, error) {
	next := map[string]any{}
	for key, value := range values {
		if !authSettingKeySet[key] {
			continue
		}
		if key == "allowed_file_types" || key == "expire_style" {
			var items []string
			switch v := value.(type) {
			case string:
				for _, item := range strings.Split(v, ",") {
					if s := strings.TrimSpace(item); s != "" {
						items = append(items, s)
					}
				}
			case []any:
				for _, item := range v {
					if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
						items = append(items, s)
					}
				}
			case []string:
				for _, item := range v {
					if s := strings.TrimSpace(item); s != "" {
						items = append(items, s)
					}
				}
			}
			if items == nil {
				items = []string{}
			}
			next[key] = items
			continue
		}
		if authIntKeys[key] {
			if value == nil || value == "" {
				continue
			}
			n, ok := config.IntValue(value)
			if !ok {
				return nil, apperr.BadRequest(key + " 必须是整数")
			}
			next[key] = n
			continue
		}
		if value == nil {
			next[key] = ""
		} else {
			next[key] = fmt.Sprint(value)
		}
	}
	if v, ok := next["public_url"]; ok {
		normalized, err := config.NormalizePublicURL(fmt.Sprint(v))
		if err != nil {
			return nil, apperr.BadRequest(err.Error())
		}
		next["public_url"] = normalized
	}
	if v, ok := next["captcha_provider"]; ok {
		provider := strings.ToLower(strings.TrimSpace(fmt.Sprint(v)))
		if provider != CaptchaProviderCap && provider != CaptchaProviderGeetest {
			return nil, apperr.BadRequest("人机验证方式仅支持 Cap 或极验")
		}
		next["captcha_provider"] = provider
	}
	for _, key := range []string{"cap_api_endpoint", "cap_widget_script", "cap_wasm_url", "cap_hashwx_url"} {
		if v, ok := next[key]; ok {
			value := strings.TrimSpace(fmt.Sprint(v))
			if value != "" && !isHTTPURL(value) {
				return nil, apperr.BadRequest(key + " 必须是 http(s) 完整 URL")
			}
			if key == "cap_api_endpoint" && value != "" && !strings.HasSuffix(value, "/") {
				value += "/"
			}
			next[key] = value
		}
	}
	if v, ok := next["code_generate_type"]; ok {
		codeType := strings.ToLower(strings.TrimSpace(fmt.Sprint(v)))
		if codeType != "number" && codeType != "secret" {
			return nil, apperr.BadRequest("取件码类型仅支持纯数字（number）或数字 + 字母（secret）")
		}
		next["code_generate_type"] = codeType
	}
	if v, ok := next["redis_prefix"]; ok {
		prefix, err := normalizeRedisPrefix(fmt.Sprint(v))
		if err != nil {
			return nil, err
		}
		next["redis_prefix"] = prefix
	}
	if v, ok := next["redis_url"]; ok {
		rawURL := strings.TrimSpace(fmt.Sprint(v))
		if rawURL != "" && rawURL != "••••••••" {
			if err := cache.ValidateURL(rawURL); err != nil {
				return nil, apperr.BadRequest(err.Error())
			}
		}
		next["redis_url"] = rawURL
	}
	if v, ok := next["expire_style"]; ok {
		items := v.([]string)
		if len(items) == 0 {
			return nil, apperr.BadRequest("至少需要保留一种过期方式")
		}
		valid := map[string]bool{"day": true, "hour": true, "minute": true, "count": true}
		for _, item := range items {
			if item == "forever" {
				return nil, apperr.BadRequest("已禁用永久分享，请移除 forever")
			}
			if !valid[item] {
				return nil, apperr.BadRequest("存在无效的过期方式")
			}
		}
	}
	if v, ok := next["default_expire_style"]; ok {
		style := strings.TrimSpace(fmt.Sprint(v))
		valid := map[string]bool{"day": true, "hour": true, "minute": true, "count": true}
		if !valid[style] {
			return nil, apperr.BadRequest("default_expire_style 必须是有效的过期方式")
		}
		next["default_expire_style"] = style
	}
	if v, ok := next["allowed_file_types"]; ok && len(v.([]string)) == 0 {
		next["allowed_file_types"] = []string{"*"}
	}
	if v, ok := next["upload_size"]; ok && v.(int64) < 1 {
		return nil, apperr.BadRequest("单文件大小上限必须大于 0")
	}
	checks := map[string][2]int64{
		"password_min_length": {6, 64}, "user_session_expire_days": {1, config.UserSessionExpireMaxDays},
		"admin_session_expire": {config.AdminSessionExpireMin, config.AdminSessionExpireMax},
		"log_retention_days":   {1, config.LogRetentionDaysMax}, "smtp_port": {1, 65535}, "email_code_ttl_seconds": {60, 3600},
		"redis_timeout_seconds":       {1, 30},
		"email_code_cooldown_seconds": {0, 3600}, "email_code_daily_limit": {1, 1000},
		"max_expire_count": {1, config.MaxShareDownloads}, "default_download_limit": {1, config.MaxShareDownloads},
		"default_expire_value": {1, config.DefaultExpireValueMax},
		"file_renew_days":      {1, config.FileRenewDaysMax},
		"chunk_expire_hours":   {1, config.ChunkExpireHoursMax},
		"error_count":          {1, config.RateLimitCountMax}, "error_minute": {1, config.RateLimitWindowMax},
		"login_count": {1, config.RateLimitCountMax}, "login_minute": {1, config.RateLimitWindowMax},
		"register_count": {1, config.RateLimitCountMax}, "register_minute": {1, config.RateLimitWindowMax},
		"upload_count": {1, config.RateLimitCountMax}, "upload_minute": {1, config.RateLimitWindowMax},
		"max_save_seconds":       {3600, config.MaxSaveSecondsHard},
		"storage_hard_days":      {1, config.StorageHardDaysMax},
		"ip_blacklist_threshold": {3, 100}, "ip_blacklist_window_minutes": {1, 1440},
		"ip_blacklist_duration_minutes": {1, 10080},
		"max_chunk_count":               {0, 100000},
		"max_chunk_size":                {0, 1024 * 1024 * 1024}, "max_concurrent_chunk_uploads": {0, 256},
		"mcp_max_body_size": {0, 64 * 1024 * 1024},
	}
	for key, bounds := range checks {
		if v, ok := next[key]; ok {
			n := v.(int64)
			if n < bounds[0] || n > bounds[1] {
				return nil, apperr.BadRequest(fmt.Sprintf("%s 必须在 %d-%d 之间", key, bounds[0], bounds[1]))
			}
		}
	}
	if v, ok := next["admin_session_expire"]; ok {
		if n := v.(int64); n%config.AdminSessionExpireMin != 0 {
			return nil, apperr.BadRequest("admin_session_expire 必须是整天")
		}
	}
	for _, key := range []string{"default_daily_upload_bytes", "default_daily_download_bytes", "default_daily_upload_count", "default_daily_download_count", "default_download_bytes_limit", "default_storage_bytes_limit", "guest_daily_upload_bytes", "guest_daily_download_bytes", "guest_daily_upload_count", "guest_daily_download_count"} {
		if v, ok := next[key]; ok && v.(int64) < 0 {
			return nil, apperr.BadRequest(key + " 不能小于 0")
		}
	}
	merged := map[string]any{}
	for _, key := range authSettingKeys {
		merged[key] = nil
	}
	_ = merged
	return next, nil
}

func normalizeRedisPrefix(raw string) (string, error) {
	prefix := strings.TrimSpace(raw)
	if prefix == "" {
		prefix = cache.DefaultPrefix
	}
	if len(prefix) > 64 {
		return "", apperr.BadRequest("Redis 键前缀不能超过 64 个字符")
	}
	for _, r := range prefix {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == ':' || r == '_' || r == '-' || r == '.' {
			continue
		}
		return "", apperr.BadRequest("Redis 键前缀只能包含字母、数字、冒号、下划线、连字符与点")
	}
	if !strings.HasSuffix(prefix, ":") {
		prefix += ":"
	}
	return prefix, nil
}

func (a *App) UpdateAuthSettings(ctx context.Context, values map[string]any) error {
	nextValues, err := coerceAuthSettings(values)
	if err != nil {
		return err
	}
	a.ConfigMu.Lock()
	defer a.ConfigMu.Unlock()
	merged := map[string]any{}
	for _, key := range authSettingKeys {
		merged[key] = a.Cfg.Get(key)
	}
	for k, v := range nextValues {
		merged[k] = v
	}
	for _, key := range []string{"smtp_password", "cap_secret", "geetest_captcha_key"} {
		if v, _ := merged[key].(string); v == "••••••••" {
			merged[key] = a.Cfg.Get(key)
		}
	}
	if v, _ := merged["redis_url"].(string); v == "" || v == "••••••••" {
		merged["redis_url"] = a.Cfg.Get("redis_url")
	}
	if err := normalizeDefaultExpireInConfig(merged); err != nil {
		return err
	}
	if maxSave, _ := config.IntValue(merged["max_save_seconds"]); maxSave > 0 {
		if hardDays, _ := config.IntValue(merged["storage_hard_days"]); hardDays > 0 && maxSave > hardDays*86400 {
			return apperr.BadRequest("单次分享时间上限不能超过存储时间硬上限")
		}
	}
	if renewDays, _ := config.IntValue(merged["file_renew_days"]); renewDays > 0 {
		if hardDays, _ := config.IntValue(merged["storage_hard_days"]); hardDays > 0 && renewDays > hardDays {
			return apperr.BadRequest("文件续期默认天数不能超过存储时间硬上限")
		}
	}
	if config.BoolValue(merged["redis_enabled"]) && strings.TrimSpace(fmt.Sprint(merged["redis_url"])) == "" {
		return apperr.BadRequest("开启 Redis 前必须填写连接地址")
	}
	captchaProvider := strings.ToLower(strings.TrimSpace(fmt.Sprint(merged["captcha_provider"])))
	if captchaProvider != CaptchaProviderCap && captchaProvider != CaptchaProviderGeetest {
		return apperr.BadRequest("人机验证方式仅支持 Cap 或极验")
	}
	if config.BoolValue(merged["captcha_enabled"]) {
		if captchaProvider == CaptchaProviderCap {
			if strings.TrimSpace(fmt.Sprint(merged["cap_api_endpoint"])) == "" || strings.TrimSpace(fmt.Sprint(merged["cap_secret"])) == "" {
				return apperr.BadRequest("启用 Cap 人机验证前必须填写验证端点与 Secret Key")
			}
		} else if strings.TrimSpace(fmt.Sprint(merged["geetest_captcha_id"])) == "" || strings.TrimSpace(fmt.Sprint(merged["geetest_captcha_key"])) == "" {
			return apperr.BadRequest("启用极验人机验证前必须填写 Captcha ID 与 Captcha Key")
		}
	}
	getMerged := func(k string) any { return merged[k] }
	if smtpReadyFrom(getMerged) && config.BoolValue(merged["smtp_use_tls"]) && config.BoolValue(merged["smtp_use_ssl"]) {
		return apperr.BadRequest("STARTTLS 与 SSL 直连只能选择一种")
	}
	oldSMTP := smtpSignatureFrom(a.Cfg.Get)
	newSMTP := smtpSignatureFrom(getMerged)
	smtpVerified, verr := a.enforceEmailAuthSwitches(merged, nextValues, getMerged)
	if verr != nil {
		return verr
	}
	oauthReady, _ := a.Store.HasEnabledOAuthProvider(0)
	if err := a.enforceAuthDependencies(merged, nextValues, smtpVerified, oauthReady); err != nil {
		return err
	}
	raw, _, err := a.Store.GetKV("settings")
	if err != nil {
		return err
	}
	stored := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &stored)
	}
	for key, value := range nextValues {
		if key == "smtp_password" || key == "cap_secret" || key == "geetest_captcha_key" || key == "redis_url" {
			if s, ok := value.(string); ok && (s == "" || s == "••••••••") {
				continue
			}
		}
		stored[key] = value
	}
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled", "register_enabled",
		"oauth_login_enabled", "oauth_register_enabled", "oauth_auto_link_email"} {
		stored[key] = merged[key]
	}
	if oldSMTP != newSMTP {
		stored["smtp_verified_sig"] = ""
	}
	stored[config.AuthPolicySavedKey] = 1
	if err := a.WriteSettingsLocked(ctx, stored); err != nil {
		return err
	}
	a.RunLogCleanup()
	return nil
}

// OAuth provider admin CRUD --------------------------------------------------

type ProviderInput struct {
	ID           int64
	Slug         string
	Name         string
	Enabled      bool
	ClientID     string
	ClientSecret string
	AuthURL      string
	TokenURL     string
	UserinfoURL  string
	Scopes       string
	IDField      string
	EmailField   string
	NameField    string
}

var providerSlugRe = regexpMustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)

func validateProvider(p ProviderInput) error {
	if !providerSlugRe.MatchString(p.Slug) {
		return apperr.BadRequest("服务商标识仅允许小写字母、数字、下划线和连字符（2-32 位）")
	}
	if strings.TrimSpace(p.Name) == "" {
		return apperr.BadRequest("服务商名称不能为空")
	}
	for _, pair := range [][2]string{{"授权地址", p.AuthURL}, {"令牌地址", p.TokenURL}, {"用户信息地址", p.UserinfoURL}} {
		value := strings.TrimSpace(pair[1])
		if value == "" {
			return apperr.BadRequest(pair[0] + "不能为空")
		}
		if !isHTTPURL(value) {
			return apperr.BadRequest(pair[0] + "必须是 http(s) 完整 URL")
		}
	}
	if p.Enabled && (p.ClientID == "" || p.ClientSecret == "") {
		return apperr.BadRequest("启用服务商前必须填写 Client ID 和 Client Secret")
	}
	return nil
}

func (a *App) CreateOAuthProvider(ctx context.Context, in ProviderInput) (*repo.OAuthProvider, error) {
	if err := validateProvider(in); err != nil {
		return nil, err
	}
	exists, _ := a.Store.OAuthProviderSlugExists(in.Slug, 0)
	if exists {
		return nil, apperr.Conflict("服务商标识已存在")
	}
	p := &repo.OAuthProvider{
		Slug: in.Slug, Name: strings.TrimSpace(in.Name), Enabled: in.Enabled, ClientID: in.ClientID,
		ClientSecret: in.ClientSecret, AuthURL: in.AuthURL, TokenURL: in.TokenURL, UserinfoURL: in.UserinfoURL,
		Scopes: orDefault(in.Scopes, "openid profile email"), IDField: orDefault(in.IDField, "sub"),
		EmailField: orDefault(in.EmailField, "email"), NameField: orDefault(in.NameField, "name"),
	}
	if err := a.Store.CreateOAuthProvider(p); err != nil {
		return nil, err
	}
	a.InvalidatePublicConfigCache()
	return p, nil
}

func (a *App) UpdateOAuthProvider(ctx context.Context, id int64, in ProviderInput) (*repo.OAuthProvider, error) {
	p, err := a.Store.GetOAuthProviderByID(id)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, apperr.NotFound("服务商不存在")
	}
	secret := in.ClientSecret
	if secret == "" || secret == "••••••••" {
		secret = p.ClientSecret
	}
	in.ClientSecret = secret
	if err := validateProvider(in); err != nil {
		return nil, err
	}
	exists, _ := a.Store.OAuthProviderSlugExists(in.Slug, id)
	if exists {
		return nil, apperr.Conflict("服务商标识已存在")
	}
	p.Slug = in.Slug
	p.Name = strings.TrimSpace(in.Name)
	p.Enabled = in.Enabled
	p.ClientID = in.ClientID
	p.ClientSecret = secret
	p.AuthURL = in.AuthURL
	p.TokenURL = in.TokenURL
	p.UserinfoURL = in.UserinfoURL
	p.Scopes = orDefault(in.Scopes, "openid profile email")
	p.IDField = orDefault(in.IDField, "sub")
	p.EmailField = orDefault(in.EmailField, "email")
	p.NameField = orDefault(in.NameField, "name")
	if err := a.Store.UpdateOAuthProvider(p); err != nil {
		return nil, err
	}
	a.InvalidatePublicConfigCache()
	return a.Store.GetOAuthProviderByID(id)
}

func (a *App) DeleteOAuthProvider(ctx context.Context, id int64) error {
	p, err := a.Store.GetOAuthProviderByID(id)
	if err != nil {
		return err
	}
	if p == nil {
		return apperr.NotFound("服务商不存在")
	}
	if a.Cfg.Bool("register_enabled") {
		otherEnabled, _ := a.Store.HasEnabledOAuthProvider(id)
		smtpReady := a.SMTPVerified() && a.Cfg.Bool("email_register_verify")
		if !otherEnabled && !smtpReady {
			return apperr.BadRequest("删除后注册将没有可用认证方式，请先关闭注册或配置 SMTP")
		}
	}
	if err := a.Store.DeleteOAuthProvider(id); err != nil {
		return err
	}
	a.InvalidatePublicConfigCache()
	return nil
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
