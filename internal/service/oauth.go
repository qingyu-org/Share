package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/security"
)

func (a *App) SerializeProvider(p *repo.OAuthProvider) map[string]any {
	secret := ""
	if p.ClientSecret != "" {
		secret = "••••••••"
	}
	return map[string]any{
		"id":                p.ID,
		"slug":              p.Slug,
		"name":              p.Name,
		"enabled":           p.Enabled,
		"client_id":         p.ClientID,
		"client_secret":     secret,
		"has_client_secret": p.ClientSecret != "",
		"auth_url":          p.AuthURL,
		"token_url":         p.TokenURL,
		"userinfo_url":      p.UserinfoURL,
		"scopes":            p.Scopes,
		"id_field":          p.IDField,
		"email_field":       p.EmailField,
		"name_field":        p.NameField,
		"created_at":        repo.FormatISOValue(p.CreatedAt),
		"updated_at":        repo.FormatISOValue(p.UpdatedAt),
	}
}

// OAuthBaseURL prefers the configured public_url over request headers.
func (a *App) OAuthBaseURL(requestScheme, host, forwardedProto, forwardedHost string) string {
	if configured := strings.TrimRight(strings.TrimSpace(a.Cfg.String("public_url")), "/"); configured != "" {
		return configured
	}
	proto := requestScheme
	if forwardedProto != "" {
		proto = strings.TrimSpace(strings.Split(forwardedProto, ",")[0])
	}
	h := host
	if forwardedHost != "" {
		h = strings.TrimSpace(strings.Split(forwardedHost, ",")[0])
	}
	return proto + "://" + h
}

func (a *App) OAuthRedirectURI(scheme, host, forwardedProto, forwardedHost string) string {
	return a.OAuthBaseURL(scheme, host, forwardedProto, forwardedHost) + "/auth/oauth/callback"
}

func (a *App) CreateOAuthState(providerID int64, mode string, userID *int64) (string, error) {
	state := security.RandomToken(32)
	now := repo.Now()
	if err := a.Store.CreateOAuthState(&repo.OAuthState{
		State: state, ProviderID: providerID, Mode: mode, UserID: userID,
		ExpiresAt: now.Add(15 * time.Minute), CreatedAt: now,
	}); err != nil {
		return "", err
	}
	return state, nil
}

func (a *App) TakeOAuthState(state string) (*repo.OAuthState, error) {
	row, err := a.Store.TakeOAuthState(state)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, apperr.BadRequest("OAuth 状态无效或已过期")
	}
	if row.ExpiresAt.Before(repo.Now()) {
		return nil, apperr.BadRequest("OAuth 状态已过期，请重试")
	}
	return row, nil
}

func (a *App) CreateAuthTicket(userID int64) (string, error) {
	ticket := security.RandomToken(32)
	digest := sha256Hex(ticket)
	if err := a.Store.CreateAuthTicket(digest, userID, repo.Now().Add(2*time.Minute)); err != nil {
		return "", err
	}
	return ticket, nil
}

func (a *App) CreateOAuthRegistrationClosedTicket() string {
	return "oauth-closed." + security.RandomToken(24)
}

// ConsumeAuthTicket validates a one-time OAuth exchange ticket. isAdmin is
// true only for the legacy admin user_id 0 ticket.
func (a *App) ConsumeAuthTicket(ticket string) (user *repo.User, isAdmin bool, err error) {
	if strings.HasPrefix(ticket, "oauth-closed.") {
		return nil, false, apperr.Forbidden("本站未开放注册")
	}
	digest := sha256Hex(ticket)
	uid, err := a.Store.ConsumeAuthTicket(digest, repo.Now())
	if errors.Is(err, repo.ErrAuthTicketExpired) {
		return nil, false, apperr.BadRequest("登录票据已过期")
	}
	if err != nil {
		return nil, false, err
	}
	if uid == nil {
		return nil, false, apperr.BadRequest("登录票据无效或已使用")
	}
	if *uid == AdminUserID {
		return nil, true, nil
	}
	u, err := a.Store.GetUserByID(*uid)
	if err != nil {
		return nil, false, err
	}
	if u == nil || u.Status != StatusActive {
		return nil, false, apperr.Forbidden("账号不存在或已被禁用")
	}
	return u, false, nil
}

func (a *App) ExchangeOAuthToken(ctx context.Context, provider *repo.OAuthProvider, code, redirectURI string) (map[string]any, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", provider.ClientID)
	form.Set("client_secret", provider.ClientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, provider.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, apperr.New(502, "OAuth 换取令牌失败")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	client := a.HTTP
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, apperr.New(502, "OAuth 换取令牌失败: "+err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return nil, apperr.New(502, fmt.Sprintf("OAuth 换取令牌失败: HTTP %d", resp.StatusCode))
	}
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") {
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, apperr.New(502, "OAuth 令牌响应不是合法 JSON")
		}
		return out, nil
	}
	out := map[string]any{}
	values, _ := url.ParseQuery(string(raw))
	for k, vals := range values {
		if len(vals) > 0 {
			out[k] = vals[0]
		}
	}
	return out, nil
}

func (a *App) FetchOAuthUserinfo(ctx context.Context, provider *repo.OAuthProvider, accessToken string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, provider.UserinfoURL, nil)
	if err != nil {
		return nil, apperr.New(502, "OAuth 获取用户信息失败")
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "FileCodeBox")
	client := a.HTTP
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, apperr.New(502, "OAuth 获取用户信息失败: "+err.Error())
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, apperr.New(502, fmt.Sprintf("OAuth 获取用户信息失败: HTTP %d", resp.StatusCode))
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, apperr.New(502, "OAuth 用户信息不是合法 JSON")
	}
	if data == nil {
		return nil, apperr.New(502, "OAuth 用户信息格式不正确")
	}
	return data, nil
}

func PickPath(data map[string]any, path string) string {
	var current any = data
	for _, part := range strings.Split(path, ".") {
		if part == "" {
			continue
		}
		m, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current = m[part]
	}
	if current == nil {
		return ""
	}
	switch v := current.(type) {
	case string:
		return v
	case float64:
		if v == float64(int64(v)) {
			return fmt.Sprintf("%d", int64(v))
		}
		return fmt.Sprintf("%v", v)
	default:
		return fmt.Sprint(v)
	}
}

var oauthDisplayClean = regexp.MustCompile(`[^A-Za-z0-9_\-一-龥]`)

func (a *App) FindOrCreateOAuthUser(provider *repo.OAuthProvider, subject, email, display string, allowRegister bool, linkEmail, intent, ip, region, ua string) (*repo.User, bool, error) {
	account, err := a.Store.GetOAuthAccount(provider.ID, subject)
	if err != nil {
		return nil, false, err
	}
	if account != nil {
		user, err := a.Store.GetUserByID(account.UserID)
		if err != nil {
			return nil, false, err
		}
		if user == nil || user.Status != StatusActive {
			return nil, false, apperr.Forbidden("绑定的账号不存在或已被禁用")
		}
		if !a.Cfg.Bool("oauth_login_enabled") {
			return nil, false, apperr.Forbidden("OAuth 登录未开启")
		}
		return user, false, nil
	}
	normalizedEmail := security.NormalizeEmail(email)
	verifiedEmail := security.NormalizeEmail(linkEmail)
	if verifiedEmail != "" && a.Cfg.Bool("oauth_auto_link_email") {
		user, err := a.Store.GetUserByEmail(verifiedEmail)
		if err != nil {
			return nil, false, err
		}
		if user != nil {
			if user.Status != StatusActive {
				return nil, false, apperr.Forbidden("该邮箱绑定的账号已被禁用")
			}
			if !a.Cfg.Bool("oauth_login_enabled") {
				return nil, false, apperr.Forbidden("OAuth 登录未开启")
			}
			if err := a.Store.CreateOAuthAccount(&repo.OAuthAccount{ProviderID: provider.ID, Subject: subject, UserID: user.ID, Email: &verifiedEmail}); err != nil {
				return nil, false, err
			}
			return user, false, nil
		}
	}
	if !allowRegister || !a.Cfg.Bool("oauth_register_enabled") {
		return nil, false, apperr.Forbidden("该第三方账号尚未绑定本站账号，请联系管理员或先注册后绑定")
	}
	if a.Cfg.Bool(config.AuthPolicySavedKey) && !a.Cfg.Bool("register_enabled") {
		return nil, false, apperr.Forbidden("本站未开放注册")
	}
	if intent != "register" && !a.Cfg.Bool("oauth_login_enabled") {
		return nil, false, apperr.Forbidden("OAuth 登录未开启")
	}
	base := oauthDisplayClean.ReplaceAllString(display, "")
	baseRunes := []rune(base)
	if len(baseRunes) > 24 {
		base = string(baseRunes[:24])
	}
	if base == "" {
		base = "oauth"
	}
	if len([]rune(base)) < 2 {
		base = "oauth_" + base
	}
	username := base
	for suffix := 0; ; suffix++ {
		taken, _ := a.Store.UsernameExistsCI(username, 0)
		if !taken && !reservedUsernames[strings.ToLower(username)] && !strings.EqualFold(username, a.Cfg.AdminUsername()) {
			break
		}
		if suffix == 0 {
			username = base + "_1"
		} else {
			username = fmt.Sprintf("%s_%d", base, suffix+1)
		}
	}
	if normalizedEmail != "" {
		if exists, _ := a.Store.EmailExists(normalizedEmail, 0); exists {
			return nil, false, apperr.Conflict("无法使用该邮箱创建账号，请直接登录或在账户设置中绑定第三方账号")
		}
	}
	now := repo.Now()
	validDays := a.Cfg.Int("default_user_valid_days")
	var expireAt *time.Time
	if validDays > 0 {
		t := now.AddDate(0, 0, validDays)
		expireAt = &t
	}
	regIP := truncateRunes(ip, 64)
	regRegion := truncateRunes(region, 255)
	var emailPtr *string
	if normalizedEmail != "" {
		emailPtr = &normalizedEmail
	}
	user := &repo.User{
		Username: username, Email: emailPtr, PasswordHash: nil, MustChangepassword: true,
		Role: RoleUser, Status: StatusActive, ExpireAt: expireAt,
		RegisterIP: &regIP, RegisterRegion: nullableStr(regRegion),
		LastLoginAt: &now, LastLoginIP: &regIP, LastLoginRegion: nullableStr(regRegion),
	}
	if err := a.Store.CreateUser(user); err != nil {
		return nil, false, err
	}
	if err := a.Store.CreateOAuthAccount(&repo.OAuthAccount{ProviderID: provider.ID, Subject: subject, UserID: user.ID, Email: emailPtr}); err != nil {
		return nil, false, err
	}
	a.WriteLog("register", LogInput{Actor: &Actor{UserID: &user.ID, Username: user.Username, IP: ip, Region: region}, Detail: "OAuth 注册: " + provider.Name, IP: ip, Region: region, UserAgent: ua})
	return user, true, nil
}

var _ = security.RandomToken
