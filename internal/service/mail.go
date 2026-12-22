package service

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/config"
)

func (a *App) SMTPConfigured() bool { return a.Cfg.SMTPConfigured() }

// smtpSignatureFrom fingerprints the current SMTP transport settings so a
// successful test only authorizes the exact configuration that was tested.
func smtpSignatureFrom(get func(string) any) string {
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
		fmt.Sprint(config.BoolValue(get("smtp_enabled"))),
		str("smtp_host"), str("smtp_port"), str("smtp_username"), str("smtp_password"),
		str("smtp_from"), str("smtp_from_name"),
		fmt.Sprint(config.BoolValue(get("smtp_use_tls"))),
		fmt.Sprint(config.BoolValue(get("smtp_use_ssl"))),
	}, "\x00")
	sum := sha256.Sum256([]byte("qingyushare-smtp-v1\x00" + raw))
	return hexEncode(sum[:])
}

func (a *App) SMTPVerified() bool {
	if !a.SMTPConfigured() {
		return false
	}
	saved := strings.TrimSpace(a.Cfg.String("smtp_verified_sig"))
	if saved == "" {
		return false
	}
	return saved == smtpSignatureFrom(a.Cfg.Get)
}

func (a *App) sendEmailSync(to, subject, textBody, htmlBody string) error {
	host := strings.TrimSpace(a.Cfg.String("smtp_host"))
	port := a.Cfg.Int("smtp_port")
	if port == 0 {
		port = 587
	}
	username := a.Cfg.String("smtp_username")
	password := a.Cfg.String("smtp_password")
	fromAddr := strings.TrimSpace(a.Cfg.String("smtp_from"))
	if fromAddr == "" {
		fromAddr = username
	}
	fromName := a.Cfg.String("smtp_from_name")
	if fromName == "" {
		fromName = "清羽分享"
	}
	useTLS := a.Cfg.Bool("smtp_use_tls")
	useSSL := a.Cfg.Bool("smtp_use_ssl")
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	fromHeader := fmt.Sprintf("%s <%s>", mimeEncodeWord(fromName), fromAddr)
	body := textBody
	contentType := "text/plain; charset=UTF-8"
	if htmlBody != "" {
		body = htmlBody
		contentType = "text/html; charset=UTF-8"
	}
	msg := "From: " + fromHeader + "\r\n" +
		"To: " + to + "\r\n" +
		"Subject: " + mimeEncodeWord(subject) + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: " + contentType + "\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n\r\n" +
		body
	if useSSL {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 20 * time.Second}, "tcp", addr, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
		if err != nil {
			return err
		}
		c, err := smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return err
		}
		defer c.Close()
		if username != "" {
			if err := c.Auth(smtp.PlainAuth("", username, password, host)); err != nil {
				return err
			}
		}
		if err := c.Mail(fromAddr); err != nil {
			return err
		}
		if err := c.Rcpt(to); err != nil {
			return err
		}
		w, err := c.Data()
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(msg)); err != nil {
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		return c.Quit()
	}
	c, err := smtp.Dial(addr)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.Hello("localhost")
	if useTLS {
		if err := c.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
		_ = c.Hello("localhost")
	}
	if username != "" {
		if err := c.Auth(smtp.PlainAuth("", username, password, host)); err != nil {
			return err
		}
	}
	if err := c.Mail(fromAddr); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func mimeEncodeWord(s string) string {
	for _, r := range s {
		if r > 127 {
			return "=?UTF-8?B?" + base64Std([]byte(s)) + "?="
		}
	}
	return s
}

func base64Std(b []byte) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	var out strings.Builder
	for i := 0; i < len(b); i += 3 {
		var n uint32
		rem := len(b) - i
		n = uint32(b[i]) << 16
		if rem > 1 {
			n |= uint32(b[i+1]) << 8
		}
		if rem > 2 {
			n |= uint32(b[i+2])
		}
		out.WriteByte(alphabet[(n>>18)&63])
		out.WriteByte(alphabet[(n>>12)&63])
		if rem > 1 {
			out.WriteByte(alphabet[(n>>6)&63])
		} else {
			out.WriteByte('=')
		}
		if rem > 2 {
			out.WriteByte(alphabet[n&63])
		} else {
			out.WriteByte('=')
		}
	}
	return out.String()
}

// SendEmail sends mail in a goroutine-bounded synchronous call; callers run in
// their own request goroutine so the network timeout is bounded.
func (a *App) SendEmail(ctx context.Context, to, subject, textBody, htmlBody string) error {
	if !a.SMTPConfigured() {
		return errors.New("SMTP 尚未配置")
	}
	done := make(chan error, 1)
	go func() { done <- a.sendEmailSync(to, subject, textBody, htmlBody) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *App) BuildCodeMail(siteName, code, purpose string) (subject, text, htmlBody string) {
	action := map[string]string{"register": "注册账号", "login": "登录账号", "reset": "重置密码"}[purpose]
	if action == "" {
		action = "验证身份"
	}
	minutes := a.Cfg.Int("email_code_ttl_seconds") / 60
	if minutes < 1 {
		minutes = 1
	}
	subject = fmt.Sprintf("【%s】%s验证码", siteName, action)
	safeSite := html.EscapeString(siteName)
	text = fmt.Sprintf("您正在%s，验证码为：%s\n\n验证码 %d 分钟内有效，请勿泄露给他人。\n如果这不是您本人的操作，请忽略本邮件。", action, code, minutes)
	htmlBody = fmt.Sprintf(`<div style="font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',sans-serif;max-width:480px;margin:0 auto;padding:24px;color:#18181b">`+
		`<h2 style="font-size:18px;margin:0 0 12px">%s</h2>`+
		`<p style="color:#52525b;margin:0 0 18px">您正在%s，请输入以下验证码：</p>`+
		`<div style="font-size:30px;font-weight:700;letter-spacing:8px;padding:14px 18px;border-radius:12px;background:#f4f4f5;text-align:center">%s</div>`+
		`<p style="color:#71717a;font-size:13px;margin:18px 0 0">验证码 %d 分钟内有效，请勿泄露给他人。若非本人操作请忽略本邮件。</p></div>`,
		safeSite, action, code, minutes)
	return
}

var _ = config.NormalizeAllowedFileTypes
