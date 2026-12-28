// Package config holds the site configuration model, defaults, and pure
// validation/formatting helpers shared by the HTTP and service layers.
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const (
	AdminSessionExpireDefault = 24 * 60 * 60
	AdminSessionExpireMin     = 24 * 60 * 60
	AdminSessionExpireMax     = 7 * 24 * 60 * 60
	UserSessionExpireDefault  = 3
	UserSessionExpireMaxDays  = 30
	MaxShareDownloads         = 100
	DefaultShareDownloads     = 20
	MaxSaveSecondsHard        = 30 * 24 * 60 * 60
	DefaultMaxSaveSeconds     = 7 * 24 * 60 * 60
	StorageHardDaysDefault    = 60
	StorageHardDaysMax        = 365
	DefaultExpireValueMax     = 100
	FileRenewDaysDefault      = 7
	FileRenewDaysMax          = 365
	ChunkExpireHoursDefault   = 24
	ChunkExpireHoursMax       = 168
	LogRetentionDaysDefault   = 90
	LogRetentionDaysMax       = 3650
	CustomCodeMaxBytes        = 256 * 1024
	CustomLabelMaxRunes       = 120
	CustomURLMaxBytes         = 512
	RateLimitCountMax         = 1000
	RateLimitWindowMax        = 1440
	AuthPolicySavedKey        = "auth_policy_saved"
	LegacyDefaultAdminToken   = "FileCodeBox" + "2023"

	// Cap 自托管求解器的默认 CDN 地址（可在管理后台覆盖）。
	DefaultCapWasmURL   = "https://cdn.jsdelivr.net/npm/@cap.js/wasm@latest/browser/cap_wasm_bg.wasm"
	DefaultCapHashwxURL = "https://cdn.jsdelivr.net/npm/@cap.js/wasm@latest/browser/hashwx.wasm"
)

// DefaultConfig mirrors the Python DEFAULT_CONFIG exactly; the SQLite keyvalue
// row `settings` stores a JSON object of overrides merged over these values.
var DefaultConfig = map[string]any{
	"file_storage":          "local",
	"storage_path":          "",
	"storage_limit":         0,
	"name":                  "清羽分享",
	"description":           "轻量、安全的文件与文本分享服务",
	"site_icon":             "",
	"public_url":            "",
	"custom_css":            "",
	"custom_js":             "",
	"icp_number":            "",
	"gongan_number":         "",
	"personal_homepage_url": "",
	"personal_blog_url":     "",
	"notify_title":          "系统通知",
	"notify_content":        `欢迎使用清羽分享，本程序开源于 <a href="https://github.com/qingyu-org/Share" target="_blank" rel="noopener">GitHub</a>，欢迎 Star 和 Fork。`,
	"page_explain":          "请勿上传或分享违法内容。根据《中华人民共和国网络安全法》、《中华人民共和国刑法》、《中华人民共和国治安管理处罚法》等相关规定。 传播或存储违法、违规内容，会受到相关处罚，严重者将承担刑事责任。本站坚决配合相关部门，确保网络内容的安全，和谐，打造绿色网络环境。",
	"keywords":              "清羽分享, QingyuShare, 文件分享, 文件中转, 口令分享",

	"s3_access_key_id":     "",
	"s3_secret_access_key": "",
	"s3_bucket_name":       "",
	"s3_endpoint_url":      "",
	"s3_region_name":       "auto",
	"s3_signature_version": "s3v2",
	"s3_hostname":          "",
	"s3_addressing_style":  "auto",
	"s3_proxy":             0,
	"max_save_seconds":     DefaultMaxSaveSeconds,
	"storage_hard_days":    StorageHardDaysDefault,
	"aws_session_token":    "",

	"onedrive_domain":    "",
	"onedrive_client_id": "",
	"onedrive_username":  "",
	"onedrive_password":  "",
	"onedrive_root_path": "filebox_storage",
	"onedrive_proxy":     0,

	"webdav_root_path": "filebox_storage",
	"webdav_proxy":     0,
	"webdav_url":       "",
	"webdav_username":  "",
	"webdav_password":  "",

	"admin_token":                  "",
	"admin_username":               "admin",
	"jwt_secret":                   "",
	"admin_session_expire":         AdminSessionExpireDefault,
	"open_upload":                  1,
	"download_require_login":       0,
	"mcp_require_token":            0,
	"mcp_max_body_size":            16 * 1024 * 1024,
	"upload_size":                  1024 * 1024 * 10,
	"max_chunk_count":              1000,
	"max_chunk_size":               16 * 1024 * 1024,
	"max_concurrent_chunk_uploads": 4,
	"allowed_file_types":           []any{"*"},
	"expire_style":                 []any{"day", "hour", "minute", "count"},
	"code_generate_type":           "secret",
	"upload_minute":                1,
	"upload_count":                 10,
	"enable_chunk":                 0,
	"opacity":                      0.9,
	"background":                   "",
	"themes_choices": []any{
		map[string]any{"name": "2024", "key": "themes/2024", "author": "Lan", "version": "1.0"},
	},
	"themes_select":      "themes/2024",
	"error_minute":       1,
	"error_count":        10,
	"login_count":        5,
	"login_minute":       15,
	"register_count":     5,
	"register_minute":    60,
	"server_workers":     1,
	"server_host":        "0.0.0.0",
	"server_port":        12345,
	"show_admin_addr":    0,
	"robots_text":        "User-agent: *\nDisallow: /",
	"trusted_proxies":    []any{},
	"chunk_expire_hours": 24,
	"opendal_scheme":     "s3",

	"register_enabled":             0,
	AuthPolicySavedKey:             0,
	"password_login_enabled":       1,
	"email_login_enabled":          0,
	"email_code_login_enabled":     0,
	"email_register_verify":        0,
	"oauth_login_enabled":          0,
	"oauth_register_enabled":       0,
	"oauth_auto_link_email":        1,
	"user_session_expire_days":     UserSessionExpireDefault,
	"password_min_length":          8,
	"self_renew_enabled":           1,
	"default_daily_upload_bytes":   0,
	"default_daily_download_bytes": 0,
	"default_daily_upload_count":   0,
	"default_daily_download_count": 0,
	"guest_daily_upload_bytes":     0,
	"guest_daily_download_bytes":   0,
	"guest_daily_upload_count":     0,
	"guest_daily_download_count":   0,
	"default_download_bytes_limit": 0,
	"default_storage_bytes_limit":  0,
	"max_expire_count":             MaxShareDownloads,
	"default_download_limit":       DefaultShareDownloads,
	"default_expire_style":         "day",
	"default_expire_value":         1,
	"file_renew_days":              FileRenewDaysDefault,
	"log_retention_days":           LogRetentionDaysDefault,

	"smtp_enabled":                0,
	"smtp_host":                   "",
	"smtp_port":                   587,
	"smtp_username":               "",
	"smtp_password":               "",
	"smtp_from":                   "",
	"smtp_from_name":              "清羽分享",
	"smtp_use_tls":                1,
	"smtp_use_ssl":                0,
	"smtp_verified_sig":           "",
	"email_code_ttl_seconds":      600,
	"email_code_cooldown_seconds": 60,
	"email_code_daily_limit":      10,

	"ip2region_enabled":       1,
	"ip2region_auto_download": 0,
	"ip2region_xdb_path":      "",
	"ip2region_download_url":  "",

	"captcha_enabled":     0,
	"captcha_provider":    "cap",
	"cap_api_endpoint":    "",
	"cap_secret":          "",
	"cap_widget_script":   "https://cdn.jsdelivr.net/npm/cap-widget@0.1.69",
	"cap_wasm_url":        DefaultCapWasmURL,
	"cap_hashwx_url":      DefaultCapHashwxURL,
	"geetest_captcha_id":  "",
	"geetest_captcha_key": "",

	"ip_blacklist_enabled":          1,
	"ip_blacklist_threshold":        10,
	"ip_blacklist_window_minutes":   10,
	"ip_blacklist_duration_minutes": 60,

	"redis_enabled":         0,
	"redis_url":             "",
	"redis_prefix":          "qingyu:share:",
	"redis_timeout_seconds": 2,
}

// InternalConfigKeys are never exposed through the generic config API.
var InternalConfigKeys = map[string]bool{
	"jwt_secret":          true,
	"admin_username":      true,
	"smtp_verified_sig":   true,
	"cap_secret":          true,
	"geetest_captcha_key": true,
	"redis_url":           true,
	AuthPolicySavedKey:    true,
}

// Settings is a concurrency-safe snapshot of defaults overlaid with the DB row.
type Settings struct {
	mu           sync.RWMutex
	user         map[string]any
	values       map[string]any
	envOverrides map[string]any
	generation   uint64
}

func NewSettings(user map[string]any) *Settings {
	s := &Settings{envOverrides: map[string]any{}}
	s.Replace(user)
	return s
}

// SetEnvOverrides installs deployment-level overrides (for example REDIS_URL).
// Overrides apply on every Replace and always win over persisted values.
func (s *Settings) SetEnvOverrides(overrides map[string]any) {
	s.mu.Lock()
	s.envOverrides = cloneMap(overrides)
	user := cloneMap(s.user)
	s.mu.Unlock()
	s.Replace(user)
}

// EnvOverrides returns a copy of deployment-level overrides.
func (s *Settings) EnvOverrides() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneMap(s.envOverrides)
}

func (s *Settings) Replace(user map[string]any) {
	merged := make(map[string]any, len(DefaultConfig)+len(user))
	for k, v := range DefaultConfig {
		merged[k] = cloneValue(v)
	}
	for k, v := range user {
		merged[k] = cloneValue(v)
	}
	// Only the bundled 2024 paper theme is supported; ignore legacy persisted choices.
	merged["themes_select"] = "themes/2024"
	merged["themes_choices"] = cloneValue(DefaultConfig["themes_choices"])
	s.mu.Lock()
	for k, v := range s.envOverrides {
		merged[k] = cloneValue(v)
	}
	s.user = cloneMap(user)
	s.values = merged
	s.generation++
	s.mu.Unlock()
}

// StoredAll returns the persisted/default settings view without deployment
// environment overrides. Use this when writing a full settings row so
// environment-only values (for example Redis URLs) never leak into SQLite.
func (s *Settings) StoredAll() map[string]any {
	s.mu.RLock()
	user := cloneMap(s.user)
	s.mu.RUnlock()
	merged := make(map[string]any, len(DefaultConfig)+len(user))
	for k, v := range DefaultConfig {
		merged[k] = cloneValue(v)
	}
	for k, v := range user {
		merged[k] = cloneValue(v)
	}
	merged["themes_select"] = "themes/2024"
	merged["themes_choices"] = cloneValue(DefaultConfig["themes_choices"])
	return merged
}

// Generation increases whenever the settings snapshot is replaced, letting
// cached storage clients refresh after configuration changes.
func (s *Settings) Generation() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.generation
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return cloneMap(t)
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = cloneValue(item)
		}
		return out
	default:
		return v
	}
}

func (s *Settings) Get(key string) any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.values[key]
}

func (s *Settings) Has(key string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.values[key]
	return ok
}

func (s *Settings) UserMap() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneMap(s.user)
}

func (s *Settings) All() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneMap(s.values)
}

// StoredValue returns the persisted/default value for key without env overrides.
func (s *Settings) StoredValue(key string) (any, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v, ok := s.user[key]; ok {
		return cloneValue(v), true
	}
	if v, ok := DefaultConfig[key]; ok {
		return cloneValue(v), true
	}
	return nil, false
}

func (s *Settings) String(key string) string {
	v := s.Get(key)
	if v == nil {
		return ""
	}
	if str, ok := v.(string); ok {
		return str
	}
	return fmt.Sprint(v)
}

func (s *Settings) Int(key string) int { return int(s.Int64(key)) }

func (s *Settings) Int64(key string) int64 {
	switch v := s.Get(key).(type) {
	case int:
		return int64(v)
	case int64:
		return v
	case int32:
		return int64(v)
	case float64:
		return int64(v)
	case float32:
		return int64(v)
	case json.Number:
		n, _ := v.Int64()
		return n
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err == nil {
			return n
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err == nil {
			return int64(f)
		}
	}
	return 0
}

func (s *Settings) Float64(key string) float64 {
	switch v := s.Get(key).(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case json.Number:
		f, _ := v.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f
	}
	return 0
}

func (s *Settings) Bool(key string) bool { return s.Int(key) != 0 }

func (s *Settings) Strings(key string) []string {
	switch v := s.Get(key).(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			out = append(out, fmt.Sprint(item))
		}
		return out
	case string:
		parts := strings.Split(v, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}
		return out
	default:
		return nil
	}
}

func (s *Settings) UnknownKeys() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var unknown []string
	for k := range s.user {
		if _, ok := DefaultConfig[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	return unknown
}

func (s *Settings) AdminUsername() string {
	if v := strings.TrimSpace(s.String("admin_username")); v != "" {
		return v
	}
	return "admin"
}

func (s *Settings) AdminSessionExpireSeconds() int {
	v := s.Int("admin_session_expire")
	if v < AdminSessionExpireMin || v > AdminSessionExpireMax || v%AdminSessionExpireMin != 0 {
		return AdminSessionExpireDefault
	}
	return v
}

func (s *Settings) UserSessionExpireSeconds() int {
	days := s.Int("user_session_expire_days")
	if days < 1 {
		days = UserSessionExpireDefault
	}
	if days > UserSessionExpireMaxDays {
		days = UserSessionExpireMaxDays
	}
	return days * 24 * 60 * 60
}

func clampInt(v, min, max, def int) int {
	if v < min || v > max {
		return def
	}
	return v
}

// MaxSaveSeconds returns the bounded maximum lifetime allowed for a share.
func (s *Settings) MaxSaveSeconds() int64 {
	v := s.Int64("max_save_seconds")
	if v <= 0 {
		return DefaultMaxSaveSeconds
	}
	if v > MaxSaveSecondsHard {
		return MaxSaveSecondsHard
	}
	return v
}

// StorageHardDays is the absolute lifetime ceiling for stored files, counted
// from creation or the latest renewal, regardless of remaining downloads.
func (s *Settings) StorageHardDays() int64 {
	return int64(clampInt(s.Int("storage_hard_days"), 1, StorageHardDaysMax, StorageHardDaysDefault))
}

// MaxExpireCount returns the hard-bounded maximum number of downloads.
func (s *Settings) MaxExpireCount() int64 {
	v := s.Int64("max_expire_count")
	if v < 1 || v > MaxShareDownloads {
		if v > MaxShareDownloads {
			return MaxShareDownloads
		}
		return MaxShareDownloads
	}
	return v
}

func (s *Settings) DefaultDownloadLimit() int {
	v := s.Int("default_download_limit")
	if v < 1 || v > MaxShareDownloads {
		return DefaultShareDownloads
	}
	return v
}

func (s *Settings) EffectiveExpireStyles() []string {
	allowed := map[string]bool{"day": true, "hour": true, "minute": true, "count": true}
	out := []string{}
	seen := map[string]bool{}
	for _, style := range s.Strings("expire_style") {
		if allowed[style] && !seen[style] {
			out = append(out, style)
			seen[style] = true
		}
	}
	if len(out) == 0 {
		return []string{"day", "hour", "minute", "count"}
	}
	return out
}

// ExpireUnitSeconds maps a time-based expiry style to its unit length.
func ExpireUnitSeconds(style string) int64 {
	switch style {
	case "day":
		return 86400
	case "hour":
		return 3600
	case "minute":
		return 60
	}
	return 0
}

// NormalizeDefaultExpire picks an enabled default expiry mode that can
// actually produce a valid share under the configured holding cap, and clamps
// the default value to that mode's maximum. ok is false when no enabled mode
// can ever produce a valid share.
func NormalizeDefaultExpire(allowed []string, maxSave, maxCount int64, requestedStyle string, requestedValue int64) (string, int64, bool) {
	if maxSave <= 0 {
		maxSave = DefaultMaxSaveSeconds
	}
	if maxSave > MaxSaveSecondsHard {
		maxSave = MaxSaveSecondsHard
	}
	if maxCount < 1 || maxCount > MaxShareDownloads {
		maxCount = MaxShareDownloads
	}
	if requestedValue < 1 {
		requestedValue = 1
	}
	if requestedValue > DefaultExpireValueMax {
		requestedValue = DefaultExpireValueMax
	}
	valid := map[string]bool{"day": true, "hour": true, "minute": true, "count": true}
	seen := map[string]bool{}
	styles := make([]string, 0, len(allowed))
	for _, style := range allowed {
		if valid[style] && !seen[style] {
			styles = append(styles, style)
			seen[style] = true
		}
	}
	if len(styles) == 0 {
		styles = []string{"day", "hour", "minute", "count"}
	}
	viable := func(style string) bool {
		if style == "count" {
			return maxCount >= 1
		}
		unit := ExpireUnitSeconds(style)
		return unit > 0 && maxSave >= unit
	}
	selected := ""
	if seen[requestedStyle] && viable(requestedStyle) {
		selected = requestedStyle
	} else {
		for _, style := range styles {
			if viable(style) {
				selected = style
				break
			}
		}
	}
	if selected == "" {
		return "", 0, false
	}
	var maxValue int64
	if selected == "count" {
		maxValue = maxCount
	} else {
		maxValue = maxSave / ExpireUnitSeconds(selected)
	}
	if maxValue < 1 {
		return "", 0, false
	}
	if requestedValue > maxValue {
		requestedValue = maxValue
	}
	return selected, requestedValue, true
}

// DefaultExpireStyle returns the admin-selected default expiry mode, falling
// back to the first enabled mode that fits within the holding cap.
func (s *Settings) DefaultExpireStyle() string {
	style, _, ok := NormalizeDefaultExpire(s.EffectiveExpireStyles(), s.MaxSaveSeconds(), s.MaxExpireCount(), strings.TrimSpace(s.String("default_expire_style")), s.Int64("default_expire_value"))
	if !ok {
		styles := s.EffectiveExpireStyles()
		return styles[0]
	}
	return style
}

// DefaultExpireValue returns the admin-selected default expiry value, clamped
// to the configured maximum holding period and download-count bounds.
func (s *Settings) DefaultExpireValue() int64 {
	_, value, ok := NormalizeDefaultExpire(s.EffectiveExpireStyles(), s.MaxSaveSeconds(), s.MaxExpireCount(), strings.TrimSpace(s.String("default_expire_style")), s.Int64("default_expire_value"))
	if !ok {
		return 1
	}
	return value
}

// FileRenewDays returns the default number of days filled in when a user
// renews their own share; it never exceeds the storage hard lifetime ceiling.
func (s *Settings) FileRenewDays() int {
	v := s.Int("file_renew_days")
	if v < 1 || v > FileRenewDaysMax {
		v = FileRenewDaysDefault
	}
	maxDays := int(s.StorageHardDays())
	if maxDays < 1 {
		maxDays = 1
	}
	if v > maxDays {
		v = maxDays
	}
	return v
}

// ChunkExpireHours bounds how long unfinished chunk and presign uploads stay
// alive before cleanup.
func (s *Settings) ChunkExpireHours() int {
	return clampInt(s.Int("chunk_expire_hours"), 1, ChunkExpireHoursMax, ChunkExpireHoursDefault)
}

// SMTPSignatureFrom fingerprints SMTP transport settings so a successful test
// only authorizes the exact configuration that was tested. Shared by runtime
// verification and startup migration so both apply the same rule.
func SMTPSignatureFrom(get func(string) any) string {
	str := func(key string) string {
		v := get(key)
		if v == nil {
			return ""
		}
		value := strings.TrimSpace(fmt.Sprint(v))
		if value == "<nil>" {
			return ""
		}
		return value
	}
	raw := strings.Join([]string{
		fmt.Sprint(BoolValue(get("smtp_enabled"))),
		str("smtp_host"), str("smtp_port"), str("smtp_username"), str("smtp_password"),
		str("smtp_from"), str("smtp_from_name"),
		fmt.Sprint(BoolValue(get("smtp_use_tls"))),
		fmt.Sprint(BoolValue(get("smtp_use_ssl"))),
	}, "\x00")
	sum := sha256.Sum256([]byte("qingyushare-smtp-v1\x00" + raw))
	return hex.EncodeToString(sum[:])
}

func (s *Settings) SMTPConfigured() bool {
	return s.Bool("smtp_enabled") && strings.TrimSpace(s.String("smtp_host")) != "" && strings.TrimSpace(s.String("smtp_from")) != ""
}

// IntValue converts arbitrary JSON/string values into int64 (used for config writes).
func IntValue(v any) (int64, bool) {
	switch t := v.(type) {
	case nil:
		return 0, false
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	case int:
		return int64(t), true
	case int64:
		return t, true
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return 0, false
		}
		return int64(t), true
	case json.Number:
		n, err := t.Int64()
		return n, err == nil
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			f, ferr := strconv.ParseFloat(s, 64)
			if ferr != nil {
				return 0, false
			}
			return int64(f), true
		}
		return n, true
	default:
		return 0, false
	}
}

func BoolValue(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "1", "true", "on", "yes":
			return true
		default:
			return false
		}
	default:
		n, _ := IntValue(v)
		return n != 0
	}
}

func NormalizeAllowedFileTypes(v any) []string {
	var raw []string
	switch t := v.(type) {
	case string:
		for _, item := range strings.Split(t, ",") {
			if s := strings.TrimSpace(item); s != "" {
				raw = append(raw, strings.ToLower(s))
			}
		}
	case []string:
		for _, item := range t {
			if s := strings.TrimSpace(item); s != "" {
				raw = append(raw, strings.ToLower(s))
			}
		}
	case []any:
		for _, item := range t {
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
				raw = append(raw, strings.ToLower(s))
			}
		}
	}
	if len(raw) == 0 {
		return []string{"*"}
	}
	return raw
}

var backgroundForbidden = regexp.MustCompile(`['"() ;\\]`)

// ValidateBackgroundURL mirrors Python validate_background_url.
func ValidateBackgroundURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("background 必须是 http(s) 完整 URL 或留空")
	}
	if backgroundForbidden.MatchString(value) {
		return "", fmt.Errorf("background URL 含有不允许的字符")
	}
	return value, nil
}

// NormalizePublicURL validates and normalizes the public root URL.
func NormalizePublicURL(value string) (string, error) {
	raw := strings.TrimSpace(value)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("站点公开地址必须是 http(s) 根地址，例如 https://files.example.com")
	}
	return u.Scheme + "://" + u.Host, nil
}

var adminUsernameRe = regexp.MustCompile(`^[A-Za-z0-9_\-一-龥]{2,32}$`)

func NormalizeAdminUsername(value string) (string, error) {
	username := strings.TrimSpace(value)
	if !adminUsernameRe.MatchString(username) {
		return "", fmt.Errorf("管理员账号需为 2-32 位字母、数字、下划线、连字符或中文")
	}
	return username, nil
}

// NormalizeCodeGenerateType maps legacy aliases to the two public share-code styles.
func NormalizeCodeGenerateType(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "num", "number":
		return "number"
	default:
		return "secret"
	}
}

// CodeGenerateType returns the configured share-code style: number or secret.
func (s *Settings) CodeGenerateType() string {
	return NormalizeCodeGenerateType(s.String("code_generate_type"))
}

// PublicConfig is the legacy public configuration object.
func (s *Settings) PublicConfig() map[string]any {
	flag := func(v any) int {
		if BoolValue(v) {
			return 1
		}
		return 0
	}
	return map[string]any{
		"name":                   s.String("name"),
		"description":            s.String("description"),
		"explain":                s.String("page_explain"),
		"page_explain":           s.String("page_explain"),
		"upload_size":            s.Int64("upload_size"),
		"allowed_file_types":     s.Get("allowed_file_types"),
		"expire_style":           s.EffectiveExpireStyles(),
		"code_generate_type":     s.CodeGenerateType(),
		"enable_chunk":           s.Int("enable_chunk"),
		"open_upload":            flag(s.Get("open_upload")),
		"download_require_login": flag(s.Get("download_require_login")),
		"register_enabled":       flag(s.Get("register_enabled")),
		"icon":                   s.String("site_icon"),
		"console_url":            "/console/",
		"notify_title":           s.String("notify_title"),
		"notify_content":         s.String("notify_content"),
		"show_admin_address":     flag(s.Get("show_admin_addr")),
		"max_save_seconds":       s.MaxSaveSeconds(),
		"max_expire_count":       s.MaxExpireCount(),
		"default_download_limit": s.DefaultDownloadLimit(),
		"default_expire_style":   s.DefaultExpireStyle(),
		"default_expire_value":   s.DefaultExpireValue(),
		"file_renew_days":        s.FileRenewDays(),
		"storage_hard_days":      s.StorageHardDays(),
		"background":             s.String("background"),
		"footer": map[string]any{
			"icp_number":            s.String("icp_number"),
			"gongan_number":         s.String("gongan_number"),
			"personal_homepage_url": s.String("personal_homepage_url"),
			"personal_blog_url":     s.String("personal_blog_url"),
		},
	}
}

func (s *Settings) PublicMeta(appVersion string) map[string]any {
	return map[string]any{
		"version": appVersion,
		"api": map[string]any{
			"legacy_config": "/",
			"public_config": "/api/v1/config",
			"health":        "/health",
		},
		"features": map[string]any{
			"chunk_upload":           s.Bool("enable_chunk"),
			"guest_upload":           s.Bool("open_upload"),
			"download_require_login": s.Bool("download_require_login"),
			"register_enabled":       s.Bool("register_enabled"),
			"admin_address_visible":  s.Bool("show_admin_addr"),
			"expiration_modes":       s.EffectiveExpireStyles(),
		},
		"limits": map[string]any{
			"upload_size":            s.Int64("upload_size"),
			"allowed_file_types":     s.Get("allowed_file_types"),
			"max_save_seconds":       s.MaxSaveSeconds(),
			"max_downloads":          s.MaxExpireCount(),
			"default_download_limit": s.DefaultDownloadLimit(),
			"default_expire_style":   s.DefaultExpireStyle(),
			"default_expire_value":   s.DefaultExpireValue(),
			"file_renew_days":        s.FileRenewDays(),
			"upload_window_minutes":  s.Int64("upload_minute"),
			"upload_window_count":    s.Int64("upload_count"),
		},
	}
}

// ToStringSlice converts generic JSON values into a trimmed string slice.
func ToStringSlice(v any) []string {
	switch t := v.(type) {
	case []string:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		out := []string{}
		for _, item := range strings.Split(t, ",") {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}
