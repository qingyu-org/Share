package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/logger"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/security"
)

// Actor is the authenticated (or guest) identity for one request.
type Actor struct {
	ID        int64
	UserID    *int64
	Username  string
	Role      string
	IsAdmin   bool
	IsGuest   bool
	IsExpired bool
	Scope     string
	User      *repo.User
	IP        string
	Region    string
}

func (a *Actor) PasswordSetupRequired() bool {
	return a != nil && a.Scope == ScopePasswordSetup
}

func (a *Actor) EffectiveUserID() *int64 {
	if a == nil || a.IsGuest {
		return nil
	}
	if a.UserID != nil {
		return a.UserID
	}
	if a.IsAdmin || a.ID == AdminUserID {
		v := AdminUserID
		return &v
	}
	v := a.ID
	return &v
}

func (a *Actor) IsAdminActor() bool {
	return a != nil && (a.IsAdmin || (a.User != nil && a.User.Role == RoleAdmin))
}

func PasswordSetupError() *apperr.Error {
	return apperr.New(403, map[string]any{
		"code":    "PASSWORD_SETUP_REQUIRED",
		"message": "请先设置登录密码或修改临时密码后再使用其他功能",
	})
}

func LoginRequiredError(message string) *apperr.Error {
	return apperr.New(403, map[string]any{"code": "LOGIN_REQUIRED", "message": message})
}

func AccountExpiredError() *apperr.Error {
	return apperr.New(403, map[string]any{"code": "ACCOUNT_EXPIRED", "message": "账号已到期，请续期后再操作"})
}

func (a *App) CreateToken(data map[string]any, expiresIn int64) (string, error) {
	secret := a.Cfg.String("jwt_secret")
	if secret == "" {
		return "", errors.New("JWT签名密钥未初始化")
	}
	return security.CreateToken(secret, data, expiresIn, time.Now())
}

func (a *App) VerifyToken(token string) (map[string]any, error) {
	secret := a.Cfg.String("jwt_secret")
	if secret == "" {
		return nil, errors.New("JWT签名密钥未初始化")
	}
	now := time.Now()
	payload, err := security.VerifyToken(secret, token, now)
	if err != nil {
		return nil, err
	}
	// Tokens issued before iat existed (or with an iat older than the current
	// configured lifetime) must not outlive a shortened session policy.
	iat, ok := claimUnix(payload["iat"])
	if !ok {
		return nil, errors.New("登录状态已过期，请重新登录")
	}
	maxAge := int64(a.Cfg.UserSessionExpireSeconds())
	if fmt.Sprint(payload["typ"]) == "admin" {
		maxAge = int64(a.Cfg.AdminSessionExpireSeconds())
	}
	if maxAge > 0 && now.Unix()-iat > maxAge {
		return nil, errors.New("登录状态已超过有效期，请重新登录")
	}
	return payload, nil
}

func claimUnix(v any) (int64, bool) {
	switch t := v.(type) {
	case float64:
		return int64(t), true
	case int64:
		return t, true
	case int:
		return int64(t), true
	case json.Number:
		n, err := t.Int64()
		return n, err == nil
	case string:
		var n int64
		if _, err := fmt.Sscanf(strings.TrimSpace(t), "%d", &n); err == nil {
			return n, true
		}
	}
	return 0, false
}

func (a *App) CreateUserToken(user *repo.User, expiresIn *int64, scope string) (string, error) {
	if scope == "" {
		if user.MustChangepassword {
			scope = ScopePasswordSetup
		} else {
			scope = ScopeFull
		}
	}
	claims := map[string]any{
		"sub":      fmt.Sprintf("%d", user.ID),
		"uid":      user.ID,
		"role":     user.Role,
		"ver":      user.TokenVersion,
		"is_admin": user.Role == RoleAdmin,
		"typ":      "user",
	}
	if scope != ScopeFull {
		claims["scope"] = scope
	}
	ttl := int64(a.Cfg.UserSessionExpireSeconds())
	if expiresIn != nil && *expiresIn > 0 {
		ttl = *expiresIn
	}
	if scope == ScopePasswordSetup && ttl > PasswordSetupTTL {
		ttl = PasswordSetupTTL
	}
	return a.CreateToken(claims, ttl)
}

func (a *App) CreateAdminToken(expiresIn *int64) (string, error) {
	ttl := int64(a.Cfg.AdminSessionExpireSeconds())
	if expiresIn != nil && *expiresIn > 0 {
		ttl = *expiresIn
	}
	return a.CreateToken(map[string]any{
		"sub":      a.Cfg.AdminUsername(),
		"uid":      AdminUserID,
		"role":     RoleAdmin,
		"ver":      0,
		"is_admin": true,
		"typ":      "admin",
	}, ttl)
}

func (a *App) AdminUsername() string { return a.Cfg.AdminUsername() }

func (a *App) LookupRegion(ip string) string {
	if ip == "" {
		return ""
	}
	return a.IP.Lookup(ip)
}

func (a *App) isUserExpired(user *repo.User, now time.Time) bool {
	if user == nil || user.ExpireAt == nil {
		return false
	}
	return !user.ExpireAt.After(now)
}

func (a *App) actorFromPayload(payload map[string]any, ip, region string) (*Actor, error) {
	uidVal, hasUID := payload["uid"]
	scope := ScopeFull
	if s, ok := payload["scope"].(string); ok && s != "" {
		scope = s
	}
	isAdminClaim, _ := payload["is_admin"].(bool)
	if isAdminClaim && (!hasUID || fmt.Sprint(uidVal) == "0" || uidVal == nil) {
		return &Actor{
			ID:       AdminUserID,
			UserID:   nil,
			Username: a.Cfg.AdminUsername(),
			Role:     RoleAdmin,
			IsAdmin:  true,
			Scope:    ScopeFull,
			IP:       ip,
			Region:   region,
		}, nil
	}
	if !hasUID || uidVal == nil {
		return nil, apperr.Unauthorized("未授权或登录已过期")
	}
	uid := int64(0)
	switch v := uidVal.(type) {
	case float64:
		uid = int64(v)
	case int64:
		uid = v
	case int:
		uid = int64(v)
	case string:
		if _, err := fmt.Sscanf(v, "%d", &uid); err != nil {
			return nil, apperr.Unauthorized("未授权或登录已过期")
		}
	default:
		return nil, apperr.Unauthorized("未授权或登录已过期")
	}
	user, err := a.Store.GetUserByID(uid)
	if err != nil {
		return nil, err
	}
	if user == nil || user.Status != StatusActive {
		return nil, apperr.Unauthorized("账号不存在或已被禁用")
	}
	ver, _ := payload["ver"].(float64)
	if int64(ver) != user.TokenVersion {
		return nil, apperr.Unauthorized("登录状态已失效，请重新登录")
	}
	if a.isUserExpired(user, repo.Now()) {
		return nil, AccountExpiredError()
	}
	if user.MustChangepassword {
		scope = ScopePasswordSetup
	}
	return &Actor{
		ID:       user.ID,
		UserID:   &user.ID,
		Username: user.Username,
		Role:     user.Role,
		IsAdmin:  user.Role == RoleAdmin,
		Scope:    scope,
		User:     user,
		IP:       ip,
		Region:   region,
	}, nil
}

// ResolveActor resolves an optional token; empty token yields (nil, nil).
func (a *App) ResolveActor(token, ip, region string, allowExpired bool) (*Actor, error) {
	if token == "" {
		return nil, nil
	}
	payload, err := a.VerifyToken(token)
	if err != nil {
		return nil, apperr.Unauthorized(err.Error())
	}
	actor, err := a.actorFromPayload(payload, ip, region)
	if err != nil && allowExpired {
		var ae *apperr.Error
		if errors.As(err, &ae) && ae.Status == 403 {
			if m, ok := ae.Detail.(map[string]any); ok && m["code"] == "ACCOUNT_EXPIRED" {
				var uid int64
				if v, ok := payload["uid"]; ok {
					switch t := v.(type) {
					case float64:
						uid = int64(t)
					case string:
						if _, serr := fmt.Sscanf(t, "%d", &uid); serr != nil {
							uid = 0
						}
					}
				}
				var user *repo.User
				if uid > 0 {
					user, _ = a.Store.GetUserByID(uid)
				}
				scope := ScopeFull
				if s, ok := payload["scope"].(string); ok && s != "" {
					scope = s
				}
				if user != nil && user.MustChangepassword {
					scope = ScopePasswordSetup
				}
				return &Actor{
					ID: uid, UserID: &uid, Username: func() string {
						if user != nil {
							return user.Username
						}
						return ""
					}(), Role: func() string {
						if user != nil {
							return user.Role
						}
						return RoleUser
					}(), IsAdmin: user != nil && user.Role == RoleAdmin, IsExpired: true, Scope: scope,
					User: user, IP: ip, Region: region,
				}, nil
			}
		}
	}
	return actor, err
}

func (a *App) GuestActor(ip, region string) *Actor {
	return &Actor{ID: 0, Username: "游客", Role: "guest", IsGuest: true, IP: ip, Region: region}
}

var passwordSetupAllowedPaths = map[string]bool{
	"/auth/me": true, "/auth/password": true, "/auth/logout": true,
}

func (a *App) RequiredActor(token, ip, region, path string) (*Actor, error) {
	actor, err := a.ResolveActor(token, ip, region, true)
	if err != nil {
		return nil, err
	}
	if actor == nil {
		return nil, apperr.Unauthorized("未授权或登录已过期")
	}
	if actor.PasswordSetupRequired() {
		clean := strings.TrimRight(path, "/")
		if clean == "" {
			clean = "/"
		}
		if !passwordSetupAllowedPaths[clean] {
			return nil, PasswordSetupError()
		}
	}
	return actor, nil
}

func (a *App) ShareRequiredLogin(token, ip, region string) (*Actor, error) {
	actor, err := a.ResolveActor(token, ip, region, false)
	if err != nil {
		open := a.Cfg.Bool("open_upload")
		if !open {
			return nil, err
		}
		var ae *apperr.Error
		if errors.As(err, &ae) && (ae.Status == 401 || ae.Status == 403) {
			actor = nil
		} else {
			return nil, err
		}
	}
	if actor != nil {
		if actor.PasswordSetupRequired() {
			return nil, PasswordSetupError()
		}
		return actor, nil
	}
	if a.Cfg.Bool("open_upload") {
		return a.GuestActor(ip, a.LookupRegion(ip)), nil
	}
	return nil, LoginRequiredError("本站已关闭游客上传，请登录后再上传")
}

func (a *App) DownloadActor(token, ip, region string) (*Actor, error) {
	actor, err := a.ResolveActor(token, ip, region, false)
	if err != nil {
		if a.Cfg.Bool("download_require_login") {
			return nil, err
		}
		var ae *apperr.Error
		if errors.As(err, &ae) && (ae.Status == 401 || ae.Status == 403) {
			actor = nil
		} else {
			return nil, err
		}
	}
	if actor != nil {
		if actor.PasswordSetupRequired() {
			return nil, PasswordSetupError()
		}
		return actor, nil
	}
	if a.Cfg.Bool("download_require_login") {
		return nil, LoginRequiredError("本站已开启取件登录验证，请先登录")
	}
	return a.GuestActor(ip, a.LookupRegion(ip)), nil
}

func (a *App) VerifyAdminPassword(password string) bool {
	return security.VerifyPassword(password, a.Cfg.String("admin_token"))
}

func (a *App) TokenResponse(user *repo.User, token string, expiresIn int) map[string]any {
	claims, _ := a.VerifyToken(token)
	expiresAt := claims["exp"]
	account := a.SerializeUser(user, false)
	isAdmin := true
	if user != nil {
		isAdmin = user.Role == RoleAdmin
	} else {
		account = a.AdminPublicAccount()
	}
	return map[string]any{
		"token":      token,
		"token_type": "Bearer",
		"expires_at": expiresAt,
		"expires_in": expiresIn,
		"user":       account,
		"is_admin":   isAdmin,
	}
}

var _ = context.Background
var _ = logger.Infof
