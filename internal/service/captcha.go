package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/logger"
)

const (
	CaptchaProviderCap     = "cap"
	CaptchaProviderGeetest = "geetest"
	CaptchaCapAction       = "rate_limit"
	defaultGeetestAPI      = "https://gcaptcha4.geetest.com"
)

// CaptchaProvider returns the configured provider, defaulting to Cap.
func (a *App) CaptchaProvider() string {
	p := strings.ToLower(strings.TrimSpace(a.Cfg.String("captcha_provider")))
	if p == CaptchaProviderGeetest {
		return CaptchaProviderGeetest
	}
	return CaptchaProviderCap
}

func (a *App) captchaConfigured() bool {
	switch a.CaptchaProvider() {
	case CaptchaProviderCap:
		return strings.TrimSpace(a.Cfg.String("cap_api_endpoint")) != "" && strings.TrimSpace(a.Cfg.String("cap_secret")) != ""
	case CaptchaProviderGeetest:
		return strings.TrimSpace(a.Cfg.String("geetest_captcha_id")) != "" && strings.TrimSpace(a.Cfg.String("geetest_captcha_key")) != ""
	default:
		return false
	}
}

// CaptchaEnabled reports whether the rate-limit fallback captcha is active.
func (a *App) CaptchaEnabled() bool {
	return a.Cfg.Bool("captcha_enabled") && a.captchaConfigured()
}

// CaptchaPublicConfig is exposed to browsers through GET /captcha/config.
func (a *App) CaptchaPublicConfig() map[string]any {
	provider := a.CaptchaProvider()
	wasmURL := strings.TrimSpace(a.Cfg.String("cap_wasm_url"))
	if wasmURL == "" {
		wasmURL = config.DefaultCapWasmURL
	}
	hashwxURL := strings.TrimSpace(a.Cfg.String("cap_hashwx_url"))
	if hashwxURL == "" {
		hashwxURL = config.DefaultCapHashwxURL
	}
	capCfg := map[string]any{
		"endpoint":      normalizeCapEndpoint(a.Cfg.String("cap_api_endpoint")),
		"widget_script": strings.TrimSpace(a.Cfg.String("cap_widget_script")),
		"wasm_url":      wasmURL,
		"hashwx_url":    hashwxURL,
	}
	if capCfg["widget_script"] == "" {
		capCfg["widget_script"] = "https://cdn.jsdelivr.net/npm/cap-widget@0.1.69"
	}
	return map[string]any{
		"enabled":  a.CaptchaEnabled(),
		"provider": provider,
		"cap":      capCfg,
		"geetest": map[string]any{
			"captcha_id": strings.TrimSpace(a.Cfg.String("geetest_captcha_id")),
		},
	}
}

// CaptchaStatus is the admin-facing summary shown on the dashboard.
func (a *App) CaptchaStatus() map[string]any {
	return map[string]any{
		"enabled":  a.Cfg.Bool("captcha_enabled"),
		"ready":    a.CaptchaEnabled(),
		"provider": a.CaptchaProvider(),
	}
}

func normalizeCapEndpoint(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	if !strings.HasSuffix(value, "/") {
		value += "/"
	}
	return value
}

func (a *App) captchaHTTP() *http.Client {
	if a.HTTP != nil {
		return a.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (a *App) verifyCapToken(ctx context.Context, token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return apperr.BadRequest("请先完成人机验证")
	}
	endpoint := normalizeCapEndpoint(a.Cfg.String("cap_api_endpoint"))
	secret := strings.TrimSpace(a.Cfg.String("cap_secret"))
	if endpoint == "" || secret == "" {
		return apperr.BadRequest("人机验证尚未配置完成")
	}
	payload := map[string]any{
		"secret":   secret,
		"response": token,
		"action":   CaptchaCapAction,
	}
	body, _ := json.Marshal(payload)
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint+"siteverify", strings.NewReader(string(body)))
	if err != nil {
		return apperr.BadRequest("人机验证配置无效")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.captchaHTTP().Do(req)
	if err != nil {
		logger.Warnf("Cap siteverify 请求失败: %v", err)
		return apperr.New(502, "人机验证服务暂时不可用，请稍后重试")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var result struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		logger.Warnf("Cap siteverify 响应无法解析: %s", string(raw))
		return apperr.New(502, "人机验证服务响应异常，请稍后重试")
	}
	if !result.Success {
		logger.Warnf("Cap 验证未通过: %s", result.Error)
		if strings.Contains(strings.ToLower(result.Error), "expire") {
			return apperr.BadRequest("人机验证已过期，请重新验证")
		}
		return apperr.BadRequest("人机验证未通过，请重试")
	}
	return nil
}

func geetestSignToken(lotNumber, captchaKey string) string {
	mac := hmac.New(sha256.New, []byte(captchaKey))
	mac.Write([]byte(lotNumber))
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *App) verifyGeetestToken(ctx context.Context, fields map[string]any) error {
	str := func(key string) string {
		v, ok := fields[key]
		if !ok || v == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprint(v))
	}
	lotNumber := str("lot_number")
	captchaOutput := str("captcha_output")
	passToken := str("pass_token")
	genTime := str("gen_time")
	if lotNumber == "" || captchaOutput == "" || passToken == "" || genTime == "" {
		return apperr.BadRequest("请先完成人机验证")
	}
	captchaID := strings.TrimSpace(a.Cfg.String("geetest_captcha_id"))
	captchaKey := strings.TrimSpace(a.Cfg.String("geetest_captcha_key"))
	if captchaID == "" || captchaKey == "" {
		return apperr.BadRequest("人机验证尚未配置完成")
	}
	apiServer := strings.TrimRight(strings.TrimSpace(a.Cfg.String("geetest_api_server")), "/")
	if apiServer == "" {
		apiServer = defaultGeetestAPI
	}
	form := url.Values{}
	form.Set("captcha_id", captchaID)
	form.Set("lot_number", lotNumber)
	form.Set("captcha_output", captchaOutput)
	form.Set("pass_token", passToken)
	form.Set("gen_time", genTime)
	form.Set("sign_token", geetestSignToken(lotNumber, captchaKey))
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	verifyURL := apiServer + "/validate?captcha_id=" + url.QueryEscape(captchaID)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, verifyURL, strings.NewReader(form.Encode()))
	if err != nil {
		return apperr.BadRequest("人机验证配置无效")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.captchaHTTP().Do(req)
	if err != nil {
		logger.Warnf("极验验证请求失败: %v", err)
		return apperr.New(502, "人机验证服务暂时不可用，请稍后重试")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var result struct {
		Result string `json:"result"`
		Reason string `json:"reason"`
		Status string `json:"status"`
		Code   string `json:"code"`
		Msg    string `json:"msg"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		logger.Warnf("极验验证响应无法解析: %s", string(raw))
		return apperr.New(502, "人机验证服务响应异常，请稍后重试")
	}
	if result.Result == "success" {
		return nil
	}
	reason := result.Reason
	if reason == "" {
		reason = result.Msg
	}
	logger.Warnf("极验验证未通过: status=%s code=%s reason=%s", result.Status, result.Code, reason)
	if strings.Contains(strings.ToLower(reason), "expire") {
		return apperr.BadRequest("人机验证已过期，请重新验证")
	}
	return apperr.BadRequest("人机验证未通过，请重试")
}

// VerifyCaptcha validates a solve token with the configured provider.
func (a *App) VerifyCaptcha(ctx context.Context, provider string, token any) error {
	if !a.CaptchaEnabled() {
		return apperr.BadRequest("人机验证未启用")
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		provider = a.CaptchaProvider()
	}
	if provider != a.CaptchaProvider() {
		return apperr.BadRequest("人机验证方式不匹配，请刷新页面后重试")
	}
	switch provider {
	case CaptchaProviderCap:
		tokenStr := ""
		if s, ok := token.(string); ok {
			tokenStr = s
		}
		return a.verifyCapToken(ctx, tokenStr)
	case CaptchaProviderGeetest:
		fields, ok := token.(map[string]any)
		if !ok {
			return apperr.BadRequest("请先完成人机验证")
		}
		return a.verifyGeetestToken(ctx, fields)
	default:
		return apperr.BadRequest("不支持的人机验证方式")
	}
}
