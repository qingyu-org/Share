package httpapi

import (
	"net/http"

	"github.com/qingyu-org/Share/internal/apperr"
)

func (s *Server) handleCaptchaConfig(w http.ResponseWriter, r *http.Request) error {
	return ok(w, s.App.CaptchaPublicConfig())
}

func (s *Server) handleCaptchaVerify(w http.ResponseWriter, r *http.Request) error {
	ip := s.clientIP(r)
	limiter := s.App.Limiter("captcha")
	if !limiter.Check(ip) {
		return apperr.New(423, "验证请求过于频繁，请稍后再试")
	}
	limiter.Add(ip)
	body, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	provider := stringField(body, "provider", "")
	if err := s.App.VerifyCaptcha(r.Context(), provider, body["token"]); err != nil {
		return err
	}
	scope := stringField(body, "scope", "")
	if scope != "" && scope != "captcha" {
		if target, exists := s.App.Limiters[scope]; exists && !target.Check(ip) {
			target.Reset(ip)
		}
	}
	return ok(w, map[string]any{"ok": true})
}
