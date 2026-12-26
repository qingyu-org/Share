// Package service contains the business logic shared by HTTP handlers, the
// MCP endpoint and background maintenance tasks.
package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/cache"
	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/logger"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/security"
	"github.com/qingyu-org/Share/internal/storage"
)

const (
	SessionCookie         = "fcb_session"
	OAuthStateCookie      = "fcb_oauth_state"
	AdminUserID           = int64(0)
	RoleAdmin             = "admin"
	RoleUser              = "user"
	StatusActive          = "active"
	StatusDisabled        = "disabled"
	ScopeFull             = "full"
	ScopePasswordSetup    = "password_setup"
	PasswordSetupTTL      = 15 * 60
	LoginMaxFailures      = 5
	LoginLockMinutes      = 15
	PresignSessionExpires = 900
)

type App struct {
	Cfg      *config.Settings
	Store    *repo.Store
	Version  string
	BaseDir  string
	DataRoot string

	ConfigMu sync.Mutex
	Limiters map[string]*security.IPRateLimiter
	Upload   *UploadCoordinator
	IP       *IPRegion
	Cache    *cache.Redis
	HTTP     *http.Client
	Location *time.Location

	logCleanupMu      sync.Mutex
	logCleanupRunMu   sync.Mutex
	lastLogCleanupAt  time.Time
	lastLogCleanupDel int64

	updateMu       sync.Mutex
	updateCache    map[string]any
	updateCacheAt  time.Time
	updateInflight *updateFlight

	storageMu      sync.Mutex
	storageCache   storage.Storage
	storageGen     uint64
	retiredStorage []storage.Storage

	presignClaimMu sync.Mutex
	presignClaims  map[string]int
}

// NewApp wires the application services around an open database.
func NewApp(db *sql.DB, cfg *config.Settings, version, baseDir, dataRoot string) *App {
	absData, err := filepath.Abs(dataRoot)
	if err != nil {
		absData = dataRoot
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		absBase = baseDir
	}
	app := &App{
		Cfg:      cfg,
		Store:    repo.New(db),
		Version:  version,
		BaseDir:  absBase,
		DataRoot: absData,
		Limiters: map[string]*security.IPRateLimiter{
			"error":          security.NewIPRateLimiter(10, 1),
			"metadata":       security.NewIPRateLimiter(10, 1),
			"upload":         security.NewIPRateLimiter(10, 1),
			"login":          security.NewIPRateLimiter(5, 15),
			"register":       security.NewIPRateLimiter(5, 60),
			"email_code":     security.NewIPRateLimiter(10, 60),
			"password_reset": security.NewIPRateLimiter(5, 60),
			"oauth":          security.NewIPRateLimiter(20, 10),
			"captcha":        security.NewIPRateLimiter(30, 10),
		},
		Upload:        NewUploadCoordinator(),
		Cache:         cache.NewRedis(),
		HTTP:          &http.Client{Timeout: 120 * time.Second},
		Location:      repo.CST,
		presignClaims: map[string]int{},
	}
	app.IP = NewIPRegion(cfg, absData, app.HTTP)
	app.syncRateLimits()
	app.syncRedis()
	return app
}

func (a *App) Limiter(name string) *security.IPRateLimiter { return a.Limiters[name] }

func (a *App) syncRateLimits() {
	a.Limiters["error"].SetLimit(a.Cfg.Int("error_count"), a.Cfg.Int("error_minute"))
	a.Limiters["metadata"].SetLimit(a.Cfg.Int("error_count"), a.Cfg.Int("error_minute"))
	a.Limiters["upload"].SetLimit(a.Cfg.Int("upload_count"), a.Cfg.Int("upload_minute"))
	a.Limiters["login"].SetLimit(a.Cfg.Int("login_count"), a.Cfg.Int("login_minute"))
	a.Limiters["register"].SetLimit(a.Cfg.Int("register_count"), a.Cfg.Int("register_minute"))
}

func (a *App) syncRedis() {
	timeout := time.Duration(a.Cfg.Int("redis_timeout_seconds")) * time.Second
	if timeout <= 0 {
		timeout = cache.DefaultTimeout
	}
	a.Cache.Configure(cache.Config{
		Enabled: a.Cfg.Bool("redis_enabled"),
		URL:     a.Cfg.String("redis_url"),
		Prefix:  a.Cfg.String("redis_prefix"),
		Timeout: timeout,
	})
	if a.Cache.Enabled() {
		for name, limiter := range a.Limiters {
			limiter.BindRedis(a.Cache, name)
		}
	} else {
		for _, limiter := range a.Limiters {
			limiter.BindRedis(nil, "")
		}
	}
}

func (a *App) InvalidatePublicConfigCache() {
	a.Cache.Del("config:auth", "config:public")
}

// EnsureSettingsRow creates the settings row with secure defaults if missing.
func (a *App) EnsureSettingsRow(ctx context.Context) error {
	_, ok, err := a.Store.GetKV("settings")
	if err != nil {
		return err
	}
	if ok {
		return nil
	}
	initial := a.prepareSecurityConfig(a.Cfg.StoredAll())
	payload, err := json.Marshal(initial.Config)
	if err != nil {
		return err
	}
	if err := a.Store.SetKV("settings", json.RawMessage(payload)); err != nil {
		return err
	}
	logger.Warnf("系统尚未初始化，请在浏览器中打开站点并完成管理员密码设置")
	return nil
}

type securityConfigResult struct {
	Config           map[string]any
	Changed          bool
	PasswordHashed   bool
	JWTSecretRotated bool
	SetupRequired    bool
}

func (a *App) prepareSecurityConfig(configMap map[string]any) securityConfigResult {
	next := make(map[string]any, len(configMap))
	for k, v := range configMap {
		next[k] = v
	}
	res := securityConfigResult{Config: next}
	adminToken, _ := next["admin_token"].(string)
	if adminToken == "" {
		res.SetupRequired = true
	} else if security.VerifyPassword(config.LegacyDefaultAdminToken, adminToken) {
		next["admin_token"] = ""
		res.SetupRequired = true
		res.Changed = true
	} else if !security.IsPasswordHashed(adminToken) {
		next["admin_token"] = security.HashPassword(adminToken)
		res.PasswordHashed = true
		res.Changed = true
	}
	jwtSecret, _ := next["jwt_secret"].(string)
	if !security.IsValidJWTSecret(jwtSecret) {
		next["jwt_secret"] = security.GenerateJWTSecret()
		res.JWTSecretRotated = true
		res.Changed = true
	}
	return res
}

// EnsureSecuritySettings upgrades legacy admin tokens / JWT secrets in place.
func (a *App) EnsureSecuritySettings(ctx context.Context) error {
	raw, ok, err := a.Store.GetKV("settings")
	if err != nil || !ok {
		return err
	}
	stored := map[string]any{}
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil
	}
	merged := a.Cfg.StoredAll()
	for k, v := range stored {
		merged[k] = v
	}
	res := a.prepareSecurityConfig(merged)
	if !res.Changed {
		return nil
	}
	payload, err := json.Marshal(res.Config)
	if err != nil {
		return err
	}
	if err := a.Store.SetKV("settings", json.RawMessage(payload)); err != nil {
		return err
	}
	if res.SetupRequired {
		logger.Warnf("检测到空密码或旧版默认管理员密码，请通过初始化页面重新设置")
	} else if res.PasswordHashed {
		logger.Infof("已将管理员密码迁移为哈希存储")
	}
	if res.JWTSecretRotated {
		logger.Infof("已生成独立 JWT 签名密钥")
	}
	return a.RefreshSettings(ctx, true)
}

// EnsureAuthPolicyMarker upgrades old OAuth-enabled deployments.
func (a *App) EnsureAuthPolicyMarker(ctx context.Context) error {
	raw, ok, err := a.Store.GetKV("settings")
	if err != nil || !ok {
		return err
	}
	stored := map[string]any{}
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil
	}
	if config.BoolValue(stored[config.AuthPolicySavedKey]) {
		return nil
	}
	if !config.BoolValue(stored["oauth_login_enabled"]) && !config.BoolValue(stored["oauth_register_enabled"]) {
		return nil
	}
	stored[config.AuthPolicySavedKey] = 1
	payload, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	if err := a.Store.SetKV("settings", json.RawMessage(payload)); err != nil {
		return err
	}
	logger.Infof("已为启用 OAuth 的旧配置补写认证策略标记")
	return a.RefreshSettings(ctx, true)
}

// RefreshSettings loads the settings row and applies it to the runtime.
func (a *App) RefreshSettings(ctx context.Context, force bool) error {
	raw, ok, err := a.Store.GetKV("settings")
	if err != nil {
		return err
	}
	user := map[string]any{}
	if ok && len(raw) > 0 {
		if err := json.Unmarshal(raw, &user); err != nil {
			logger.Warnf("解析系统配置失败: %v", err)
			user = map[string]any{}
		}
	}
	a.Cfg.Replace(user)
	if unknown := a.Cfg.UnknownKeys(); len(unknown) > 0 {
		logger.Warnf("配置中存在未登记的键（将被忽略其类型语义，仅透传）: %v", unknown)
	}
	a.syncRateLimits()
	a.syncRedis()
	a.InvalidatePublicConfigCache()
	return nil
}

func (a *App) IsRuntimeInitialized() bool {
	return security.IsConfigInitialized(a.Cfg.String("admin_token"))
}

func (a *App) Startup(ctx context.Context) error {
	if err := a.EnsureSettingsRow(ctx); err != nil {
		return err
	}
	if err := a.Store.SetKV("sys_start", time.Now().UnixMilli()); err != nil {
		return err
	}
	if err := a.RefreshSettings(ctx, true); err != nil {
		return err
	}
	a.loadLogCleanupState()
	if err := a.EnsureSecuritySettings(ctx); err != nil {
		return err
	}
	if err := a.EnsureAuthPolicyMarker(ctx); err != nil {
		return err
	}
	if workers := a.Cfg.Int("server_workers"); workers > 1 {
		logger.Warnf("server_workers=%d：进程内限流在多 worker 下各自独立，阈值将按 worker 数放大；如需完整限流请使用单 worker", workers)
	}
	return nil
}

// InitializeSystem completes the first-run setup wizard.
func (a *App) InitializeSystem(ctx context.Context, adminPassword, siteName string, setupOptions map[string]any, adminUsername string) error {
	if containsPasswordWhitespace(adminPassword) {
		return apperr.BadRequest("管理员密码不能包含空格或其他空白字符")
	}
	if len([]rune(adminPassword)) < 8 {
		return apperr.BadRequest("管理员密码至少需要 8 位")
	}
	normalizedAdmin, err := config.NormalizeAdminUsername(adminUsername)
	if err != nil {
		return apperr.BadRequest(err.Error())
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
	current := a.Cfg.StoredAll()
	for k, v := range stored {
		current[k] = v
	}
	if security.IsConfigInitialized(fmt.Sprint(current["admin_token"])) {
		return apperr.BadRequest("系统已经初始化，请直接登录后台")
	}
	if taken, _ := a.Store.UsernameExistsCI(normalizedAdmin, 0); taken {
		return apperr.BadRequest("该账号名已被普通用户占用")
	}
	next := make(map[string]any, len(current))
	for k, v := range current {
		next[k] = v
	}
	allowedSetupFields := map[string]bool{
		"allowed_file_types": true, "code_generate_type": true, "enable_chunk": true,
		"error_count": true, "error_minute": true, "login_count": true, "login_minute": true,
		"expire_style": true, "max_save_seconds": true, "name": true, "open_upload": true,
		"upload_count": true, "upload_minute": true, "upload_size": true,
	}
	for k, v := range setupOptions {
		if allowedSetupFields[k] {
			next[k] = v
		}
	}
	if name := strings.TrimSpace(siteName); name != "" {
		runes := []rune(name)
		if len(runes) > 80 {
			runes = runes[:80]
		}
		next["name"] = string(runes)
	}
	next["admin_username"] = normalizedAdmin
	next["admin_token"] = security.HashPassword(adminPassword)
	if secret, _ := next["jwt_secret"].(string); !security.IsValidJWTSecret(secret) {
		next["jwt_secret"] = security.GenerateJWTSecret()
	}
	payload, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := a.Store.SetKV("settings", json.RawMessage(payload)); err != nil {
		return err
	}
	return a.RefreshSettings(ctx, true)
}

// WriteSettings replaces the persisted settings row (caller holds ConfigMu).
func (a *App) WriteSettingsLocked(ctx context.Context, values map[string]any) error {
	for key := range a.Cfg.EnvOverrides() {
		if stored, ok := a.Cfg.StoredValue(key); ok {
			values[key] = stored
		} else {
			delete(values, key)
		}
	}
	payload, err := json.Marshal(values)
	if err != nil {
		return err
	}
	if err := a.Store.SetKV("settings", json.RawMessage(payload)); err != nil {
		return err
	}
	return a.RefreshSettings(ctx, true)
}

// Storage returns the currently configured storage backend, reusing it until
// the settings snapshot changes.
func (a *App) Storage() (storage.Storage, error) {
	generation := a.Cfg.Generation()
	a.storageMu.Lock()
	defer a.storageMu.Unlock()
	if a.storageCache != nil && a.storageGen == generation {
		return a.storageCache, nil
	}
	built, err := storage.Factory(a.Cfg, a.DataRoot, a.ProxyDownloadURL)
	if err != nil {
		return nil, err
	}
	if a.storageCache != nil {
		a.retiredStorage = append(a.retiredStorage, a.storageCache)
	}
	a.storageCache = built
	a.storageGen = generation
	return built, nil
}

// CloseStorage releases cached backend resources such as native OpenDAL
// operators. In-flight requests finish before the caller stops the server.
func (a *App) CloseStorage() {
	if a.Cache != nil {
		a.Cache.Close()
	}
	a.storageMu.Lock()
	defer a.storageMu.Unlock()
	closeStorage := func(s storage.Storage) {
		if s == nil {
			return
		}
		if closer, ok := s.(interface{ Close() error }); ok {
			_ = closer.Close()
		}
	}
	closeStorage(a.storageCache)
	a.storageCache = nil
	for _, s := range a.retiredStorage {
		closeStorage(s)
	}
	a.retiredStorage = nil
}

// ProxyDownloadURL builds /share/download?key=...&code=... using jwt_secret.
func (a *App) ProxyDownloadURL(code string) string {
	key, err := a.SelectToken(code, 0)
	if err != nil {
		return "/share/download?code=" + code
	}
	return "/share/download?key=" + key + "&code=" + code
}

func (a *App) SelectToken(code string, offset int) (string, error) {
	secret := a.Cfg.String("jwt_secret")
	if secret == "" {
		return "", errors.New("应用签名密钥未初始化")
	}
	factor := time.Now().Unix()/1000 - int64(offset)
	if factor < 0 {
		factor = 0
	}
	sum := sha256Hex(fmt.Sprintf("%s%d000%s", code, factor, secret))
	return sum, nil
}

func (a *App) LogAccess(kind string, l *repo.AccessLog) {
	if l == nil {
		return
	}
	l.Kind = kind
	if l.CreatedAt.IsZero() {
		l.CreatedAt = repo.Now()
	}
	if err := a.Store.InsertLog(l); err != nil {
		logger.Warnf("写入审计日志失败 kind=%s: %v", kind, err)
	}
}

var _ = os.Stdout
var _ = log.Writer
