package httpapi

import (
	"net/http"
	"strings"

	"github.com/qingyu-org/Share/internal/apperr"
)

func (s *Server) handleCaptchaConfig(w http.ResponseWriter, r *http.Request) error {
	return ok(w, s.App.CaptchaPublicConfig())
}

// handleCaptchaPrecheck lets the browser ask whether a scoped limiter would
// demand a captcha before it starts a heavy request (for example an upload),
// avoiding a full upload attempt that is only rejected afterwards. It never
// consumes limiter quota and never resets anything.
func (s *Server) handleCaptchaPrecheck(w http.ResponseWriter, r *http.Request) error {
	notRequired := map[string]any{"required": false}
	if !s.App.CaptchaEnabled() {
		return ok(w, notRequired)
	}
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	if scope == "" || scope == "captcha" {
		return ok(w, notRequired)
	}
	limiter, exists := s.App.Limiters[scope]
	if !exists {
		return ok(w, notRequired)
	}
	if limiter.Check(s.clientIP(r)) {
		return ok(w, notRequired)
	}
	return ok(w, map[string]any{
		"required": true,
		"provider": s.App.CaptchaProvider(),
		"scope":    scope,
	})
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
