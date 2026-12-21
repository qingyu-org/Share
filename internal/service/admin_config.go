package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/security"
)

var configIntFields = map[string]bool{
	"admin_session_expire": true, "enable_chunk": true, "error_count": true, "error_minute": true,
	"login_count": true, "login_minute": true, "max_save_seconds": true, "onedrive_proxy": true,
	"open_upload": true, "mcp_require_token": true, "port": true, "s3_proxy": true,
	"server_port": true, "server_workers": true, "show_admin_addr": true, "storage_limit": true,
	"upload_count": true, "upload_minute": true, "upload_size": true, "max_chunk_count": true,
	"max_chunk_size": true, "max_concurrent_chunk_uploads": true, "mcp_max_body_size": true,
	"webdav_proxy": true, "register_enabled": true, "password_login_enabled": true,
	"email_login_enabled": true, "email_code_login_enabled": true, "email_register_verify": true,
	"oauth_login_enabled": true, "oauth_register_enabled": true, "oauth_auto_link_email": true,
	"download_require_login": true, "user_session_expire_days": true, "password_min_length": true,
	"default_user_valid_days": true, "self_renew_enabled": true, "renew_days": true,
	"max_user_valid_days": true, "default_daily_upload_bytes": true, "default_daily_download_bytes": true,
	"default_daily_upload_count": true, "default_daily_download_count": true,
	"default_download_bytes_limit": true, "default_storage_bytes_limit": true,
	"max_expire_count": true, "log_retention_days": true, "smtp_enabled": true, "smtp_port": true,
	"smtp_use_tls": true, "smtp_use_ssl": true, "email_code_ttl_seconds": true,
	"email_code_cooldown_seconds": true, "email_code_daily_limit": true,
	"ip2region_enabled": true, "ip2region_auto_download": true,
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

// UpdateAdminConfig implements PATCH /admin/config/update validation + write.
func (a *App) UpdateAdminConfig(ctx context.Context, data map[string]any) error {
	current := a.Cfg.All()
	next := make(map[string]any, len(current))
	for k, v := range current {
		next[k] = v
	}
	updateData := map[string]any{}
	for k, v := range data {
		if k == "themes_choices" {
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
			updateData["admin_token"] = security.HashPassword(tokenStr)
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
	for _, policyKey := range []string{"register_enabled", "oauth_login_enabled", "oauth_register_enabled"} {
		if _, ok := updateData[policyKey]; ok {
			next[config.AuthPolicySavedKey] = 1
			break
		}
	}
	sessionExpire, ok := config.IntValue(next["admin_session_expire"])
	if !ok || sessionExpire < config.AdminSessionExpireMin || sessionExpire > config.AdminSessionExpireMax || sessionExpire%config.AdminSessionExpireMin != 0 {
		return apperr.BadRequest("admin_session_expire 必须是 1 到 365 个整天")
	}
	next["admin_session_expire"] = sessionExpire
	if _, changed := updateData["public_url"]; changed {
		normalized, err := config.NormalizePublicURL(fmt.Sprint(next["public_url"]))
		if err != nil {
			return apperr.BadRequest(err.Error())
		}
		next["public_url"] = normalized
	}
	intAt := func(key string) int64 {
		v, _ := config.IntValue(next[key])
		return v
	}
	if intAt("storage_limit") < 0 {
		return apperr.BadRequest("storage_limit 不能小于 0")
	}
	if intAt("max_expire_count") < 1 {
		return apperr.BadRequest("max_expire_count 必须大于 0")
	}
	for _, key := range []string{"max_chunk_count", "max_chunk_size", "max_concurrent_chunk_uploads", "mcp_max_body_size", "default_download_bytes_limit", "default_storage_bytes_limit"} {
		if intAt(key) < 0 {
			return apperr.BadRequest(key + " 不能小于 0")
		}
	}
	if intAt("smtp_enabled") != 0 {
		if strings.TrimSpace(fmt.Sprint(next["smtp_host"])) == "" {
			return apperr.BadRequest("启用 SMTP 时必须填写 SMTP 主机")
		}
		if strings.TrimSpace(fmt.Sprint(next["smtp_from"])) == "" {
			return apperr.BadRequest("启用 SMTP 时必须填写发件地址")
		}
		if intAt("smtp_use_tls") != 0 && intAt("smtp_use_ssl") != 0 {
			return apperr.BadRequest("STARTTLS 与 SSL 直连只能选择一种")
		}
	}
	smtpReady := intAt("smtp_enabled") != 0 && strings.TrimSpace(fmt.Sprint(next["smtp_host"])) != "" && strings.TrimSpace(fmt.Sprint(next["smtp_from"])) != ""
	oauthEnabled, _ := a.Store.HasEnabledOAuthProvider(0)
	if intAt("email_code_login_enabled") != 0 && !smtpReady {
		return apperr.BadRequest("开启邮箱验证码登录前必须先启用并完整配置 SMTP")
	}
	if intAt("register_enabled") != 0 {
		emailReady := smtpReady && intAt("email_register_verify") != 0
		oauthReady := intAt("oauth_register_enabled") != 0 && oauthEnabled
		if !emailReady && !oauthReady {
			return apperr.BadRequest("开启注册前必须配置 SMTP 邮箱验证或启用 OAuth 注册服务商")
		}
	}
	passwordLogin := intAt("password_login_enabled") != 0
	emailCodeLogin := intAt("email_code_login_enabled") != 0 && smtpReady
	oauthLogin := intAt("oauth_login_enabled") != 0 && oauthEnabled
	if !passwordLogin && !emailCodeLogin && !oauthLogin {
		return apperr.BadRequest("至少保留一种可用的普通用户登录方式")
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
	a.ConfigMu.Lock()
	defer a.ConfigMu.Unlock()
	if err := a.WriteSettingsLocked(ctx, next); err != nil {
		return err
	}
	return nil
}

// Auth settings --------------------------------------------------------------

var authSettingKeys = []string{
	"name", "description", "site_icon", "public_url", "page_explain", "upload_size",
	"max_chunk_count", "max_chunk_size", "max_concurrent_chunk_uploads", "mcp_max_body_size",
	"storage_limit", "allowed_file_types", "expire_style", "enable_chunk", "register_enabled",
	"password_login_enabled", "email_login_enabled", "email_code_login_enabled",
	"email_register_verify", "oauth_login_enabled", "oauth_register_enabled", "oauth_auto_link_email",
	"download_require_login", "open_upload", "user_session_expire_days", "password_min_length",
	"default_user_valid_days", "self_renew_enabled", "renew_days", "max_user_valid_days",
	"default_daily_upload_bytes", "default_daily_download_bytes", "default_daily_upload_count",
	"default_daily_download_count", "default_download_bytes_limit", "default_storage_bytes_limit",
	"max_expire_count", "log_retention_days", "smtp_enabled", "smtp_host", "smtp_port",
	"smtp_username", "smtp_password", "smtp_from", "smtp_from_name", "smtp_use_tls",
	"smtp_use_ssl", "email_code_ttl_seconds", "email_code_cooldown_seconds",
	"email_code_daily_limit", "ip2region_enabled", "ip2region_auto_download",
	"ip2region_xdb_path", "ip2region_download_url",
}

var authIntKeys = map[string]bool{
	"register_enabled": true, "password_login_enabled": true, "email_login_enabled": true,
	"email_code_login_enabled": true, "email_register_verify": true, "oauth_login_enabled": true,
	"oauth_register_enabled": true, "oauth_auto_link_email": true, "download_require_login": true,
	"open_upload": true, "user_session_expire_days": true, "password_min_length": true,
	"default_user_valid_days": true, "self_renew_enabled": true, "renew_days": true,
	"max_user_valid_days": true, "default_daily_upload_bytes": true, "default_daily_download_bytes": true,
	"default_daily_upload_count": true, "default_daily_download_count": true,
	"default_download_bytes_limit": true, "default_storage_bytes_limit": true,
	"max_expire_count": true, "upload_size": true, "max_chunk_count": true, "max_chunk_size": true,
	"max_concurrent_chunk_uploads": true, "mcp_max_body_size": true, "storage_limit": true,
	"enable_chunk": true, "log_retention_days": true, "smtp_enabled": true, "smtp_port": true,
	"smtp_use_tls": true, "smtp_use_ssl": true, "email_code_ttl_seconds": true,
	"email_code_cooldown_seconds": true, "email_code_daily_limit": true,
	"ip2region_enabled": true, "ip2region_auto_download": true,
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
	if v, _ := values["smtp_password"].(string); v != "" {
		values["smtp_password"] = "••••••••"
	}
	oauthReady, _ := a.Store.HasEnabledOAuthProvider(0)
	return map[string]any{
		"values":             values,
		"smtp_configured":    a.SMTPConfigured(),
		"oauth_ready":        oauthReady,
		"oauth_callback_url": "/auth/oauth/callback",
	}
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
	if v, ok := next["expire_style"]; ok {
		items := v.([]string)
		if len(items) == 0 {
			return nil, apperr.BadRequest("至少需要保留一种过期方式")
		}
		valid := map[string]bool{"day": true, "hour": true, "minute": true, "forever": true, "count": true}
		for _, item := range items {
			if !valid[item] {
				return nil, apperr.BadRequest("存在无效的过期方式")
			}
		}
	}
	if v, ok := next["allowed_file_types"]; ok && len(v.([]string)) == 0 {
		next["allowed_file_types"] = []string{"*"}
	}
	if v, ok := next["upload_size"]; ok && v.(int64) < 1 {
		return nil, apperr.BadRequest("单文件大小上限必须大于 0")
	}
	checks := map[string][2]int64{
		"password_min_length": {6, 64}, "user_session_expire_days": {1, 365},
		"default_user_valid_days": {0, 3650}, "renew_days": {1, 3650}, "max_user_valid_days": {0, 3650},
		"log_retention_days": {1, 365}, "smtp_port": {1, 65535}, "email_code_ttl_seconds": {60, 3600},
		"email_code_cooldown_seconds": {0, 3600}, "email_code_daily_limit": {1, 1000},
		"max_expire_count": {1, 100000}, "max_chunk_count": {0, 100000},
		"max_chunk_size": {0, 1024 * 1024 * 1024}, "max_concurrent_chunk_uploads": {0, 256},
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
	for _, key := range []string{"default_daily_upload_bytes", "default_daily_download_bytes", "default_daily_upload_count", "default_daily_download_count", "default_download_bytes_limit", "default_storage_bytes_limit"} {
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

func (a *App) UpdateAuthSettings(ctx context.Context, values map[string]any) error {
	nextValues, err := coerceAuthSettings(values)
	if err != nil {
		return err
	}
	merged := map[string]any{}
	for _, key := range authSettingKeys {
		merged[key] = a.Cfg.Get(key)
	}
	for k, v := range nextValues {
		merged[k] = v
	}
	smtpReady := config.BoolValue(merged["smtp_enabled"]) && strings.TrimSpace(fmt.Sprint(merged["smtp_host"])) != "" && strings.TrimSpace(fmt.Sprint(merged["smtp_from"])) != ""
	if smtpReady && config.BoolValue(merged["smtp_use_tls"]) && config.BoolValue(merged["smtp_use_ssl"]) {
		return apperr.BadRequest("STARTTLS 与 SSL 直连只能选择一种")
	}
	oauthReady, _ := a.Store.HasEnabledOAuthProvider(0)
	if config.BoolValue(merged["email_code_login_enabled"]) && !smtpReady {
		return apperr.BadRequest("开启邮箱验证码登录前必须先启用并完整配置 SMTP")
	}
	if config.BoolValue(merged["register_enabled"]) {
		emailReady := smtpReady && config.BoolValue(merged["email_register_verify"])
		oauthReg := config.BoolValue(merged["oauth_register_enabled"]) && oauthReady
		if !emailReady && !oauthReg {
			return apperr.BadRequest("开启注册前必须至少配置一种有效认证：启用 SMTP 并开启邮箱验证码，或启用 OAuth 注册并至少启用一个服务商")
		}
	}
	passwordLogin := config.BoolValue(merged["password_login_enabled"])
	emailCodeLogin := config.BoolValue(merged["email_code_login_enabled"]) && smtpReady
	oauthLogin := config.BoolValue(merged["oauth_login_enabled"]) && oauthReady
	if !passwordLogin && !emailCodeLogin && !oauthLogin {
		return apperr.BadRequest("至少保留一种可用的普通用户登录方式：密码登录、已配置 SMTP 的邮箱验证码登录，或已启用服务商的 OAuth 登录")
	}
	a.ConfigMu.Lock()
	defer a.ConfigMu.Unlock()
	raw, _, err := a.Store.GetKV("settings")
	if err != nil {
		return err
	}
	stored := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &stored)
	}
	for key, value := range nextValues {
		if key == "smtp_password" {
			if s, ok := value.(string); ok && (s == "" || s == "••••••••") {
				continue
			}
		}
		stored[key] = value
	}
	stored[config.AuthPolicySavedKey] = 1
	return a.WriteSettingsLocked(ctx, stored)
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
		smtpReady := a.Cfg.Bool("smtp_enabled") && strings.TrimSpace(a.Cfg.String("smtp_host")) != "" && strings.TrimSpace(a.Cfg.String("smtp_from")) != "" && a.Cfg.Bool("email_register_verify")
		if !otherEnabled && !smtpReady {
			return apperr.BadRequest("删除后注册将没有可用认证方式，请先关闭注册或配置 SMTP")
		}
	}
	return a.Store.DeleteOAuthProvider(id)
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
