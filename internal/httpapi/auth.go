package httpapi

import (
	"crypto/hmac"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/security"
	"github.com/qingyu-org/Share/internal/service"
)

func (s *Server) registerAuth(r chi.Router) {
	r.Get("/auth/config", s.wrap(s.handleAuthConfig))
	r.Get("/captcha/config", s.wrap(s.handleCaptchaConfig))
	r.Post("/captcha/verify", s.wrap(s.handleCaptchaVerify))
	r.Post("/auth/login", s.wrap(s.handleAuthLogin))
	r.Post("/auth/register", s.wrap(s.handleAuthRegister))
	r.Post("/auth/email-code", s.wrap(s.handleAuthEmailCode))
	r.Post("/auth/email-login", s.wrap(s.handleAuthEmailLogin))
	r.Post("/auth/reset-password", s.wrap(s.handleAuthResetPassword))
	r.Get("/auth/me", s.wrap(s.handleAuthMe))
	r.Post("/auth/logout", s.wrap(s.handleAuthLogout))
	r.Post("/auth/password", s.wrap(s.handleAuthChangePassword))
	r.Get("/auth/oauth/{slug}/start", s.wrap(s.handleOAuthStart))
	r.Get("/auth/oauth/callback", s.wrap(s.handleOAuthCallback))
	r.Post("/auth/oauth/exchange", s.wrap(s.handleOAuthExchange))
}

func (s *Server) registerUser(r chi.Router) {
	r.Get("/user/overview", s.wrap(s.handleUserOverview))
	r.Get("/user/files", s.wrap(s.handleUserFiles))
	r.Delete("/user/files/{file_id}", s.wrap(s.handleUserDeleteFile))
	r.Patch("/user/files/{file_id}", s.wrap(s.handleUserFileRename))
	r.Post("/user/files/{file_id}/renew", s.wrap(s.handleUserFileRenew))
	r.Post("/user/logout-all", s.wrap(s.handleUserLogoutAll))
	r.Patch("/user/avatar", s.wrap(s.handleUserAvatar))
	r.Get("/user/records", s.wrap(s.handleUserRecords))
	r.Post("/user/renew", s.wrap(s.handleUserRenew))
	r.Get("/user/oauth-accounts", s.wrap(s.handleUserOAuthAccounts))
	r.Delete("/user/oauth-accounts/{provider_id}", s.wrap(s.handleUserUnbindOAuth))
}

func intFromAny(v any) (int, bool) {
	switch t := v.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	case float64:
		return int(t), true
	}
	return 0, false
}

func (s *Server) handleAuthConfig(w http.ResponseWriter, r *http.Request) error {
	return ok(w, s.App.AuthPublicConfig())
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) error {
	data, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	ip, err := s.checkLimit(r, "login")
	if err != nil {
		return err
	}
	account := stringField(data, "account", "")
	if account == "" {
		account = stringField(data, "username", "")
	}
	password := stringField(data, "password", "")
	_, region, ua := s.requestMeta(r)
	result, err := s.App.LoginWithPassword(account, password, ip, region, ua)
	if err != nil {
		var ae *apperr.Error
		if asAppErr(err, &ae) && (ae.Status == 400 || ae.Status == 401 || ae.Status == 403) {
			s.App.Limiter("login").Add(ip)
			s.recordIPFailure(r, "登录失败", "账号或密码错误")
		}
		return err
	}
	maxAge := s.App.Cfg.UserSessionExpireSeconds()
	if v, ok := intFromAny(result["expires_in"]); ok && v > 0 {
		maxAge = v
	}
	if token, _ := result["token"].(string); token != "" {
		setSessionCookie(w, r, token, maxAge)
	}
	return ok(w, result)
}

func (s *Server) handleAuthRegister(w http.ResponseWriter, r *http.Request) error {
	ip, err := s.hitLimit(r, "register")
	if err != nil {
		return err
	}
	data, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	username, err := requireString(data, "username")
	if err != nil {
		return err
	}
	email, err := requireString(data, "email")
	if err != nil {
		return err
	}
	password, err := requireString(data, "password")
	if err != nil {
		return err
	}
	code := stringField(data, "code", "")
	_, region, ua := s.requestMeta(r)
	result, err := s.App.RegisterUser(username, email, password, code, ip, region, ua)
	if err != nil {
		return err
	}
	maxAge := s.App.Cfg.UserSessionExpireSeconds()
	if v, ok := intFromAny(result["expires_in"]); ok && v > 0 {
		maxAge = v
	}
	if token, _ := result["token"].(string); token != "" {
		setSessionCookie(w, r, token, maxAge)
	}
	return ok(w, result)
}

func (s *Server) handleAuthEmailCode(w http.ResponseWriter, r *http.Request) error {
	ip, err := s.hitLimit(r, "email_code")
	if err != nil {
		return err
	}
	data, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	email, err := requireString(data, "email")
	if err != nil {
		return err
	}
	purpose := stringField(data, "purpose", "register")
	if purpose == "reset" {
		normalized := strings.ToLower(strings.TrimSpace(email))
		user, _ := s.App.Store.GetUserByEmail(normalized)
		if user == nil {
			return ok(w, map[string]any{"ok": true, "expires_in": 600, "cooldown": 60})
		}
	}
	result, err := s.App.CreateAndSendEmailCode(r.Context(), email, purpose, ip)
	if err != nil {
		return err
	}
	return ok(w, result)
}

func (s *Server) handleAuthEmailLogin(w http.ResponseWriter, r *http.Request) error {
	data, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	email, err := requireString(data, "email")
	if err != nil {
		return err
	}
	code, err := requireString(data, "code")
	if err != nil {
		return err
	}
	ip, err := s.checkLimit(r, "login")
	if err != nil {
		return err
	}
	_, region, ua := s.requestMeta(r)
	result, err := s.App.LoginWithEmailCode(email, code, ip, region, ua)
	if err != nil {
		var ae *apperr.Error
		if asAppErr(err, &ae) && (ae.Status == 400 || ae.Status == 401 || ae.Status == 403 || ae.Status == 404) {
			s.App.Limiter("login").Add(ip)
			s.recordIPFailure(r, "登录失败", "邮箱验证码登录失败")
		}
		return err
	}
	maxAge := s.App.Cfg.UserSessionExpireSeconds()
	if v, ok := intFromAny(result["expires_in"]); ok && v > 0 {
		maxAge = v
	}
	if token, _ := result["token"].(string); token != "" {
		setSessionCookie(w, r, token, maxAge)
	}
	return ok(w, result)
}

func (s *Server) handleAuthResetPassword(w http.ResponseWriter, r *http.Request) error {
	ip, err := s.hitLimit(r, "password_reset")
	if err != nil {
		return err
	}
	data, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	email, err := requireString(data, "email")
	if err != nil {
		return err
	}
	code, err := requireString(data, "code")
	if err != nil {
		return err
	}
	newPassword, err := requireString(data, "new_password")
	if err != nil {
		return err
	}
	_, region, ua := s.requestMeta(r)
	result, err := s.App.ResetPasswordByEmail(r.Context(), email, code, newPassword, ip, region, ua)
	if err != nil {
		return err
	}
	if token, _ := result["token"].(string); token != "" {
		setSessionCookie(w, r, token, s.App.Cfg.UserSessionExpireSeconds())
	}
	return ok(w, result)
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.requiredActor(r)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{
		"user": s.App.SerializeUser(actor.User, false), "is_admin": actor.IsAdmin, "is_guest": false,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) error {
	clearSessionCookie(w, r)
	return ok(w, map[string]any{"ok": true})
}

func (s *Server) handleAuthChangePassword(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.requiredActor(r)
	if err != nil {
		return err
	}
	data, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	current := stringField(data, "current_password", "")
	newPassword, err := requireString(data, "new_password")
	if err != nil {
		return err
	}
	ip, err := s.checkLimit(r, "login")
	if err != nil {
		return err
	}
	var result map[string]any
	expiresIn := s.App.Cfg.UserSessionExpireSeconds()
	if actor.IsAdmin && actor.User == nil {
		result, err = s.App.AdminChangePassword(current, newPassword)
		expiresIn = s.App.Cfg.AdminSessionExpireSeconds()
	} else {
		if actor.User == nil {
			return apperr.Unauthorized("未授权或登录已过期")
		}
		result, err = s.App.ChangeUserPassword(actor.User, current, newPassword)
		if err == nil {
			result["is_admin"] = actor.User.Role == service.RoleAdmin
		}
	}
	if err != nil {
		var ae *apperr.Error
		if asAppErr(err, &ae) && ae.Status == 400 {
			if msg, ok := ae.Detail.(string); ok && msg == "当前密码不正确" {
				s.App.Limiter("login").Add(ip)
				s.recordIPFailure(r, "安全验证失败", "修改密码时当前密码错误")
			}
		}
		return err
	}
	if token, _ := result["token"].(string); token != "" {
		setSessionCookie(w, r, token, expiresIn)
	}
	return ok(w, result)
}

// ---- OAuth -----------------------------------------------------------------

func (s *Server) consoleRedirect(w http.ResponseWriter, params map[string]string, path string) {
	if path == "" {
		path = "login"
	}
	values := url.Values{}
	for k, v := range params {
		if v != "" {
			values.Set(k, v)
		}
	}
	query := values.Encode()
	suffix := ""
	if query != "" {
		suffix = "?" + query
	}
	clearOAuthStateCookie(w)
	w.Header().Set("Location", "/console/#/"+path+suffix)
	w.WriteHeader(http.StatusSeeOther)
}

func (s *Server) oauthRedirectURI(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return s.App.OAuthRedirectURI(scheme, r.Host, r.Header.Get("X-Forwarded-Proto"), r.Header.Get("X-Forwarded-Host"))
}

func (s *Server) handleOAuthStart(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.hitLimit(r, "oauth"); err != nil {
		return err
	}
	slug := chi.URLParam(r, "slug")
	mode := r.URL.Query().Get("mode")
	if mode == "" {
		mode = "login"
	}
	actor, err := s.resolveActor(r, false)
	if err != nil {
		return err
	}
	if mode != "login" && mode != "register" && mode != "bind" {
		return apperr.BadRequest("OAuth 模式不正确")
	}
	if actor != nil && actor.PasswordSetupRequired() {
		return service.PasswordSetupError()
	}
	if mode == "bind" {
		if actor == nil {
			return apperr.Unauthorized("请先登录后再绑定第三方账号")
		}
		if actor.IsAdmin && actor.User == nil {
			return apperr.BadRequest("管理员账号不支持绑定第三方登录")
		}
	}
	if mode == "login" && !s.App.Cfg.Bool("oauth_login_enabled") {
		return apperr.Forbidden("OAuth 登录未开启")
	}
	if mode == "register" {
		if !s.App.Cfg.Bool("register_enabled") {
			return apperr.Forbidden("本站未开放注册")
		}
		if !s.App.Cfg.Bool("oauth_register_enabled") {
			return apperr.Forbidden("OAuth 注册未开启")
		}
	}
	provider, err := s.App.Store.GetOAuthProviderBySlug(slug)
	if err != nil {
		return err
	}
	if provider == nil || !provider.Enabled {
		return apperr.NotFound("OAuth 服务商不存在或已停用")
	}
	if provider.ClientID == "" || provider.ClientSecret == "" {
		return apperr.BadRequest("OAuth 服务商未配置 Client ID/Secret")
	}
	if provider.AuthURL == "" || provider.TokenURL == "" || provider.UserinfoURL == "" {
		return apperr.BadRequest("OAuth 服务商端点配置不完整")
	}
	var userID *int64
	if actor != nil {
		uid := actor.ID
		userID = &uid
	}
	state, err := s.App.CreateOAuthState(provider.ID, mode, userID)
	if err != nil {
		return err
	}
	scope := provider.Scopes
	if scope == "" {
		scope = "openid profile email"
	}
	params := url.Values{}
	params.Set("response_type", "code")
	params.Set("client_id", provider.ClientID)
	params.Set("redirect_uri", s.oauthRedirectURI(r))
	params.Set("scope", scope)
	params.Set("state", state)
	sep := "?"
	if strings.Contains(provider.AuthURL, "?") {
		sep = "&"
	}
	setOAuthStateCookie(w, r, state)
	w.Header().Set("Location", provider.AuthURL+sep+params.Encode())
	w.WriteHeader(http.StatusFound)
	return nil
}

func oauthErrorText(err error) string {
	var ae *apperr.Error
	if asAppErr(err, &ae) {
		switch d := ae.Detail.(type) {
		case string:
			return d
		case map[string]any:
			if msg, ok := d["message"].(string); ok && msg != "" {
				return msg
			}
		}
	}
	return "OAuth 登录失败"
}

func (s *Server) handleOAuthCallback(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	code := q.Get("code")
	state := q.Get("state")
	if code == "" || state == "" {
		s.consoleRedirect(w, map[string]string{"oauth_error": "OAuth 回调缺少参数"}, "login")
		return nil
	}
	cookie, err := r.Cookie(service.OAuthStateCookie)
	cookieState := ""
	if err == nil {
		cookieState = cookie.Value
	}
	if cookieState == "" || !hmac.Equal([]byte(cookieState), []byte(state)) {
		s.consoleRedirect(w, map[string]string{"oauth_error": "OAuth 状态校验失败，请重新发起登录"}, "login")
		return nil
	}
	ip, region, ua := s.requestMeta(r)
	stateRow, err := s.App.TakeOAuthState(state)
	if err != nil {
		s.consoleRedirect(w, map[string]string{"oauth_error": oauthErrorText(err)}, "login")
		return nil
	}
	provider, err := s.App.Store.GetOAuthProviderByID(stateRow.ProviderID)
	if err != nil {
		s.consoleRedirect(w, map[string]string{"oauth_error": oauthErrorText(err)}, "login")
		return nil
	}
	if provider == nil || !provider.Enabled {
		s.consoleRedirect(w, map[string]string{"oauth_error": "OAuth 服务商不存在或已停用"}, "login")
		return nil
	}
	tokenData, err := s.App.ExchangeOAuthToken(r.Context(), provider, code, s.oauthRedirectURI(r))
	if err != nil {
		s.consoleRedirect(w, map[string]string{"oauth_error": oauthErrorText(err)}, "login")
		return nil
	}
	accessToken := ""
	if v, ok := tokenData["access_token"]; ok && v != nil {
		accessToken = fmt.Sprint(v)
	}
	if accessToken == "" {
		s.consoleRedirect(w, map[string]string{"oauth_error": "OAuth 未返回 access_token"}, "login")
		return nil
	}
	info, err := s.App.FetchOAuthUserinfo(r.Context(), provider, accessToken)
	if err != nil {
		s.consoleRedirect(w, map[string]string{"oauth_error": oauthErrorText(err)}, "login")
		return nil
	}
	subject := service.PickPath(info, provider.IDField)
	if subject == "" {
		subject = service.PickPath(info, "id")
	}
	if subject == "" {
		subject = service.PickPath(info, "sub")
	}
	email := service.PickPath(info, provider.EmailField)
	if email == "" {
		email = service.PickPath(info, "email")
	}
	linkEmail := ""
	if verified, ok := info["email_verified"].(bool); ok && verified {
		linkEmail = email
	}
	name := service.PickPath(info, provider.NameField)
	if name == "" {
		name = service.PickPath(info, "preferred_username")
	}
	if name == "" {
		name = service.PickPath(info, "login")
	}
	if name == "" {
		name = service.PickPath(info, "name")
	}
	if subject == "" {
		s.consoleRedirect(w, map[string]string{"oauth_error": "OAuth 服务商未返回用户唯一标识"}, "login")
		return nil
	}
	if stateRow.Mode == "bind" {
		bindActor, berr := s.resolveActor(r, false)
		if berr != nil {
			s.consoleRedirect(w, map[string]string{"oauth_error": oauthErrorText(berr)}, "login")
			return nil
		}
		if bindActor != nil && bindActor.PasswordSetupRequired() {
			s.consoleRedirect(w, map[string]string{"oauth_error": oauthErrorText(service.PasswordSetupError())}, "login")
			return nil
		}
		var bindUID *int64
		if bindActor != nil {
			bindUID = bindActor.EffectiveUserID()
		}
		if bindUID == nil || stateRow.UserID == nil || *bindUID != *stateRow.UserID {
			s.consoleRedirect(w, map[string]string{"oauth_error": "请先登录后再绑定第三方账号"}, "login")
			return nil
		}
		user, uerr := s.App.Store.GetUserByID(*stateRow.UserID)
		if uerr != nil || user == nil {
			s.consoleRedirect(w, map[string]string{"oauth_error": "待绑定账号不存在"}, "login")
			return nil
		}
		existing, eerr := s.App.Store.GetOAuthAccount(provider.ID, subject)
		if eerr != nil {
			s.consoleRedirect(w, map[string]string{"oauth_error": oauthErrorText(eerr)}, "login")
			return nil
		}
		if existing != nil && existing.UserID != user.ID {
			s.consoleRedirect(w, map[string]string{"oauth_error": "该第三方账号已绑定其他用户"}, "login")
			return nil
		}
		if existing == nil {
			var emailPtr *string
			if email != "" {
				emailPtr = &email
			}
			if cerr := s.App.Store.CreateOAuthAccount(&repo.OAuthAccount{
				ProviderID: provider.ID, Subject: subject, UserID: user.ID, Email: emailPtr,
			}); cerr != nil {
				s.consoleRedirect(w, map[string]string{"oauth_error": oauthErrorText(cerr)}, "login")
				return nil
			}
		}
		s.App.WriteLog("oauth_bind", service.LogInput{
			Actor:  &service.Actor{UserID: &user.ID, Username: user.Username, IP: ip, Region: region},
			Detail: provider.Name, IP: ip, Region: region, UserAgent: ua,
		})
		ticket, terr := s.App.CreateAuthTicket(user.ID)
		if terr != nil {
			s.consoleRedirect(w, map[string]string{"oauth_error": oauthErrorText(terr)}, "login")
			return nil
		}
		s.consoleRedirect(w, map[string]string{"ticket": ticket, "bound": "1"}, "oauth")
		return nil
	}
	if stateRow.Mode == "register" && !s.App.Cfg.Bool("register_enabled") {
		s.consoleRedirect(w, map[string]string{"ticket": s.App.CreateOAuthRegistrationClosedTicket()}, "oauth")
		return nil
	}
	display := name
	if email != "" {
		if display == "" {
			display = strings.Split(email, "@")[0]
		}
	}
	user, _, ferr := s.App.FindOrCreateOAuthUser(provider, subject, email, display, true, linkEmail, stateRow.Mode, ip, region, ua)
	if ferr != nil {
		if msg := oauthErrorText(ferr); msg == "本站未开放注册" {
			s.consoleRedirect(w, map[string]string{"ticket": s.App.CreateOAuthRegistrationClosedTicket()}, "oauth")
			return nil
		}
		s.consoleRedirect(w, map[string]string{"oauth_error": oauthErrorText(ferr)}, "login")
		return nil
	}
	s.App.WriteLog("login", service.LogInput{
		Actor:  &service.Actor{UserID: &user.ID, Username: user.Username, IP: ip, Region: region},
		Detail: "OAuth 登录: " + provider.Name, IP: ip, Region: region, UserAgent: ua,
	})
	ticket, terr := s.App.CreateAuthTicket(user.ID)
	if terr != nil {
		s.consoleRedirect(w, map[string]string{"oauth_error": oauthErrorText(terr)}, "login")
		return nil
	}
	s.consoleRedirect(w, map[string]string{"ticket": ticket}, "oauth")
	return nil
}

func (s *Server) handleOAuthExchange(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.hitLimit(r, "oauth"); err != nil {
		return err
	}
	data, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	ticket, err := requireString(data, "ticket")
	if err != nil {
		return err
	}
	user, isAdmin, err := s.App.ConsumeAuthTicket(ticket)
	if err != nil {
		return err
	}
	if isAdmin {
		token, terr := s.App.CreateAdminToken(nil)
		if terr != nil {
			return terr
		}
		setSessionCookie(w, r, token, s.App.Cfg.AdminSessionExpireSeconds())
		return ok(w, map[string]any{"token": token, "user": s.App.AdminPublicAccount(), "is_admin": true})
	}
	token, terr := s.App.CreateUserToken(user, nil, "")
	if terr != nil {
		return terr
	}
	setSessionCookie(w, r, token, s.App.Cfg.UserSessionExpireSeconds())
	return ok(w, map[string]any{
		"token": token, "user": s.App.SerializeUser(user, false), "is_admin": user.Role == service.RoleAdmin,
	})
}

// ---- user center -----------------------------------------------------------

func queryInt(r *http.Request, key string, def int) (int, error) {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, validationError(key, "Input should be a valid integer", "int_parsing")
	}
	return n, nil
}

func pathInt(r *http.Request, key string) (int64, error) {
	raw := chi.URLParam(r, key)
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, apperr.New(422, []map[string]any{{"loc": []string{"path", key}, "msg": "Input should be a valid integer", "type": "int_parsing"}})
	}
	return n, nil
}

func (s *Server) handleUserOverview(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.requiredActor(r)
	if err != nil {
		return err
	}
	return ok(w, s.App.UserOverview(actor))
}

func (s *Server) handleUserFiles(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.requiredActor(r)
	if err != nil {
		return err
	}
	page, err := queryInt(r, "page", 1)
	if err != nil {
		return err
	}
	size, err := queryInt(r, "size", 20)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	return ok(w, s.App.UserFiles(actor, page, size, q.Get("keyword"), q.Get("status")))
}

func (s *Server) handleUserDeleteFile(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.requiredActor(r)
	if err != nil {
		return err
	}
	id, err := pathInt(r, "file_id")
	if err != nil {
		return err
	}
	if err := s.App.DeleteUserFile(actor, id); err != nil {
		return err
	}
	return ok(w, map[string]any{"ok": true})
}

func (s *Server) handleUserRecords(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.requiredActor(r)
	if err != nil {
		return err
	}
	page, err := queryInt(r, "page", 1)
	if err != nil {
		return err
	}
	size, err := queryInt(r, "size", 20)
	if err != nil {
		return err
	}
	return ok(w, s.App.UserRecords(actor, page, size, r.URL.Query().Get("kind")))
}

func (s *Server) handleUserRenew(w http.ResponseWriter, r *http.Request) error {
	ip, err := s.checkLimit(r, "login")
	if err != nil {
		return err
	}
	actor, err := s.requiredActor(r)
	if err != nil {
		return err
	}
	if actor.User == nil {
		return apperr.BadRequest("管理员账号无需续期")
	}
	data := map[string]any{}
	if r.Body != nil && r.ContentLength != 0 {
		parsed, perr := parseBodyModel(r)
		if perr != nil {
			return perr
		}
		data = parsed
	}
	currentPassword := stringField(data, "password", "")
	if currentPassword == "" {
		currentPassword = stringField(data, "current_password", "")
	}
	_, region, ua := s.requestMeta(r)
	result, err := s.App.RenewUser(actor.User, nil, currentPassword, ip, region, ua)
	if err != nil {
		var ae *apperr.Error
		if asAppErr(err, &ae) && ae.Status == 400 {
			if strings.Contains(fmt.Sprint(ae.Detail), "当前密码不正确") {
				s.App.Limiter("login").Add(ip)
				s.recordIPFailure(r, "续期验证失败", "续期密码错误")
			}
		}
		return err
	}
	return ok(w, result)
}

func (s *Server) handleUserFileRenew(w http.ResponseWriter, r *http.Request) error {
	ip, err := s.checkLimit(r, "login")
	if err != nil {
		return err
	}
	actor, err := s.requiredActor(r)
	if err != nil {
		return err
	}
	id, err := pathInt(r, "file_id")
	if err != nil {
		return err
	}
	var days *int
	currentPassword := ""
	if r.Body != nil && r.ContentLength != 0 {
		body, berr := parseBodyModel(r)
		if berr != nil {
			return berr
		}
		currentPassword = stringField(body, "password", "")
		if currentPassword == "" {
			currentPassword = stringField(body, "current_password", "")
		}
		if raw, ok := body["days"]; ok && raw != nil {
			n, nerr := requireInt64(map[string]any{"days": raw}, "days")
			if nerr != nil {
				return nerr
			}
			v := int(n)
			days = &v
		}
	}
	_, region, ua := s.requestMeta(r)
	result, err := s.App.RenewUserFile(actor, id, days, currentPassword, ip, region, ua)
	if err != nil {
		var ae *apperr.Error
		if asAppErr(err, &ae) && ae.Status == 400 && strings.Contains(fmt.Sprint(ae.Detail), "当前password不正确") {
			s.App.Limiter("login").Add(ip)
			s.recordIPFailure(r, "分享续期验证失败", "续期password错误")
		}
		return err
	}
	return ok(w, result)
}

func (s *Server) handleUserFileRename(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.requiredActor(r)
	if err != nil {
		return err
	}
	id, err := pathInt(r, "file_id")
	if err != nil {
		return err
	}
	body, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	name, err := requireString(body, "name")
	if err != nil {
		return err
	}
	item, err := s.App.RenameUserFile(actor, id, name)
	if err != nil {
		return err
	}
	return ok(w, item)
}

func (s *Server) handleUserLogoutAll(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.requiredActor(r)
	if err != nil {
		return err
	}
	if err := s.App.LogoutAllSessions(actor); err != nil {
		return err
	}
	clearSessionCookie(w, r)
	return ok(w, map[string]any{"ok": true})
}

func (s *Server) handleUserAvatar(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.requiredActor(r)
	if err != nil {
		return err
	}
	body, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	avatar, err := requireString(body, "avatar")
	if err != nil {
		return err
	}
	result, err := s.App.UpdateUserAvatar(actor, avatar)
	if err != nil {
		return err
	}
	return ok(w, result)
}

func (s *Server) handleUserOAuthAccounts(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.requiredActor(r)
	if err != nil {
		return err
	}
	return ok(w, s.App.UserOAuthAccounts(actor))
}

func (s *Server) handleUserUnbindOAuth(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.requiredActor(r)
	if err != nil {
		return err
	}
	providerID, err := pathInt(r, "provider_id")
	if err != nil {
		return err
	}
	if err := s.App.UnbindOAuth(actor, providerID); err != nil {
		return err
	}
	return ok(w, map[string]any{"ok": true})
}

var _ = security.NormalizeEmail
