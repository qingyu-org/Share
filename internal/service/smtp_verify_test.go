package service

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

func smtpTestSettings() map[string]any {
	return map[string]any{
		"smtp_enabled":   1,
		"smtp_host":      "smtp.example.com",
		"smtp_port":      587,
		"smtp_username":  "noreply@example.com",
		"smtp_password":  "smtp-secret-123",
		"smtp_from":      "noreply@example.com",
		"smtp_from_name": "清羽分享",
		"smtp_use_tls":   1,
		"smtp_use_ssl":   0,
		"name":           "清羽分享",
	}
}

func TestSMTPVerificationSignatureGatesEmailFeatures(t *testing.T) {
	ctx := context.Background()
	app := newTaskTestApp(t)
	if err := app.InitializeSystem(ctx, "AdminPass123", "清羽分享", map[string]any{"open_upload": 1}, "admin"); err != nil {
		t.Fatalf("init: %v", err)
	}

	// SMTP configured but never tested: verified must be false.
	if err := app.UpdateAdminConfig(ctx, smtpTestSettings()); err != nil {
		t.Fatalf("configure SMTP: %v", err)
	}
	if !app.SMTPConfigured() || app.SMTPVerified() {
		t.Fatalf("configured=%v verified=%v, want configured and unverified", app.SMTPConfigured(), app.SMTPVerified())
	}
	if err := app.UpdateAdminConfig(ctx, map[string]any{"email_code_login_enabled": 1}); err == nil {
		t.Fatal("enabling email code login without test verification unexpectedly succeeded")
	}
	public := app.AuthPublicConfig()["auth"].(map[string]any)
	if public["smtp_verified"] != false || public["email_register_available"] != false {
		t.Fatalf("public auth before verification = %v", public)
	}

	// A successful test marks exactly the current SMTP configuration verified.
	if err := app.markSMTPVerified(ctx); err != nil {
		t.Fatalf("mark verified: %v", err)
	}
	if !app.SMTPVerified() {
		t.Fatal("SMTPVerified false after successful test marker")
	}
	if err := app.UpdateAdminConfig(ctx, map[string]any{
		"email_code_login_enabled": 1,
		"email_register_verify":    1,
		"register_enabled":         1,
	}); err != nil {
		t.Fatalf("enable email features after verification: %v", err)
	}
	public = app.AuthPublicConfig()["auth"].(map[string]any)
	if public["smtp_verified"] != true || public["email_register_available"] != true {
		t.Fatalf("public auth after verification = %v", public)
	}

	// Updating unrelated auth settings keeps the verification marker.
	if err := app.UpdateAuthSettings(ctx, map[string]any{"description": "updated description"}); err != nil {
		t.Fatalf("update unrelated auth setting: %v", err)
	}
	if !app.SMTPVerified() {
		t.Fatal("unrelated settings update cleared SMTP verification")
	}

	// Changing SMTP transport fields suspends existing email features until the
	// new transport is tested: the old signature no longer matches and public
	// config reports them unavailable instead of verified-looking.
	oldSig := smtpSignatureFrom(app.Cfg.Get)
	if err := app.UpdateAuthSettings(ctx, map[string]any{"smtp_host": "smtp2.example.com"}); err != nil {
		t.Fatalf("change SMTP host: %v", err)
	}
	if app.SMTPVerified() {
		t.Fatal("SMTPVerified true after SMTP host changed")
	}
	// The enabled-but-suspended email flag does not block unrelated auth edits.
	if err := app.UpdateAuthSettings(ctx, map[string]any{"description": "saved while suspended"}); err != nil {
		t.Fatalf("unrelated auth edit while SMTP suspended: %v", err)
	}
	if app.SMTPVerified() {
		t.Fatal("unrelated auth edit restored suspended SMTP verification")
	}
	public = app.AuthPublicConfig()["auth"].(map[string]any)
	if public["smtp_verified"] != false || public["email_register_available"] != false {
		t.Fatalf("public auth after SMTP change = %v", public)
	}
	// A test that started before a concurrent config change must not mark the
	// new configuration verified.
	if err := app.markSMTPVerifiedSig(ctx, oldSig); err == nil {
		t.Fatal("stale SMTP test signature unexpectedly accepted")
	}
	if app.SMTPVerified() {
		t.Fatal("stale SMTP test marked changed configuration verified")
	}
	// Re-testing the new configuration restores verified status.
	if err := app.markSMTPVerified(ctx); err != nil {
		t.Fatalf("remark verified: %v", err)
	}
	if !app.SMTPVerified() {
		t.Fatal("SMTPVerified false after retesting changed configuration")
	}

	// Disabling SMTP while email code login is on suspends it rather than
	// blocking the configuration save; public config and login paths gate it.
	if err := app.UpdateAdminConfig(ctx, map[string]any{"smtp_enabled": 0}); err != nil {
		t.Fatalf("disable SMTP with email login enabled: %v", err)
	}
	if app.SMTPConfigured() || app.SMTPVerified() {
		t.Fatalf("configured=%v verified=%v after disabling SMTP, want false/false", app.SMTPConfigured(), app.SMTPVerified())
	}
	public = app.AuthPublicConfig()["auth"].(map[string]any)
	if public["smtp_verified"] != false || public["smtp_configured"] != false || public["email_register_available"] != false {
		t.Fatalf("public auth after disabling SMTP = %v", public)
	}
	if _, err := app.LoginWithEmailCode("someone@example.com", "123456", "", "", ""); err == nil {
		t.Fatal("email code login succeeded while SMTP disabled")
	}
	if err := app.UpdateAdminConfig(ctx, map[string]any{"smtp_enabled": 1}); err != nil {
		t.Fatalf("re-enable SMTP host config: %v", err)
	}
	if err := app.markSMTPVerified(ctx); err != nil {
		t.Fatalf("verify re-enabled SMTP: %v", err)
	}
	// Clearing host/from through the general config endpoint is also allowed as
	// suspension while email login stays flagged on.
	if err := app.UpdateAdminConfig(ctx, map[string]any{"smtp_host": "", "smtp_from": ""}); err != nil {
		t.Fatalf("clear SMTP host/from with email login enabled: %v", err)
	}
	if app.SMTPConfigured() || app.SMTPVerified() {
		t.Fatal("SMTPConfigured or SMTPVerified true after clearing host/from")
	}
	public = app.AuthPublicConfig()["auth"].(map[string]any)
	if public["smtp_verified"] != false || public["email_register_available"] != false {
		t.Fatalf("public auth after clearing host/from = %v", public)
	}
	// The auth-settings endpoint follows the same suspension behavior.
	if err := app.UpdateAdminConfig(ctx, map[string]any{"smtp_host": "smtp3.example.com", "smtp_from": "noreply@example.com"}); err != nil {
		t.Fatalf("restore SMTP host/from: %v", err)
	}
	if err := app.markSMTPVerified(ctx); err != nil {
		t.Fatalf("verify restored SMTP: %v", err)
	}
	if err := app.UpdateAuthSettings(ctx, map[string]any{"smtp_host": ""}); err != nil {
		t.Fatalf("clear SMTP host through auth settings: %v", err)
	}
	if app.SMTPConfigured() || app.SMTPVerified() {
		t.Fatal("SMTPConfigured or SMTPVerified true after clearing host via auth settings")
	}
}

func TestConcurrentConfigUpdatesSerialize(t *testing.T) {
	ctx := context.Background()
	app := newTaskTestApp(t)
	if err := app.InitializeSystem(ctx, "AdminPass123", "清羽分享", map[string]any{"open_upload": 1}, "admin"); err != nil {
		t.Fatalf("init: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 1; i <= 20; i++ {
			if err := app.UpdateAdminConfig(ctx, map[string]any{"upload_size": 1024 + i}); err != nil {
				t.Errorf("UpdateAdminConfig iteration %d: %v", i, err)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 1; i <= 20; i++ {
			if err := app.UpdateAuthSettings(ctx, map[string]any{"description": fmt.Sprintf("desc-%d", i)}); err != nil {
				t.Errorf("UpdateAuthSettings iteration %d: %v", i, err)
				return
			}
		}
	}()
	wg.Wait()
	if got := app.Cfg.Int("upload_size"); got != 1044 {
		t.Fatalf("upload_size = %d, want 1044 (lost concurrent update)", got)
	}
	if got := app.Cfg.String("description"); got != "desc-20" {
		t.Fatalf("description = %q, want desc-20 (lost concurrent update)", got)
	}
}

func TestEmailSwitchesLockedWithoutVerifiedSMTPAndAutoDisable(t *testing.T) {
	ctx := context.Background()
	app := newTaskTestApp(t)
	if err := app.InitializeSystem(ctx, "AdminPass123", "清羽分享", map[string]any{"open_upload": 1}, "admin"); err != nil {
		t.Fatalf("init: %v", err)
	}
	// Defaults are off.
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled"} {
		if app.Cfg.Bool(key) {
			t.Fatalf("default %s = true, want false", key)
		}
		if err := app.UpdateAdminConfig(ctx, map[string]any{key: 1}); err == nil {
			t.Fatalf("enabling %s without SMTP unexpectedly succeeded", key)
		}
		if err := app.UpdateAuthSettings(ctx, map[string]any{key: 1}); err == nil {
			t.Fatalf("enabling %s via auth settings without SMTP unexpectedly succeeded", key)
		}
	}
	if err := app.UpdateAdminConfig(ctx, smtpTestSettings()); err != nil {
		t.Fatalf("configure SMTP: %v", err)
	}
	// Configured but untested is still locked.
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled"} {
		if err := app.UpdateAuthSettings(ctx, map[string]any{key: 1}); err == nil {
			t.Fatalf("enabling %s with untested SMTP unexpectedly succeeded", key)
		}
	}
	if err := app.markSMTPVerified(ctx); err != nil {
		t.Fatalf("verify SMTP: %v", err)
	}
	if err := app.UpdateAuthSettings(ctx, map[string]any{
		"register_enabled": 1, "email_register_verify": 1,
		"email_login_enabled": 1, "email_code_login_enabled": 1,
	}); err != nil {
		t.Fatalf("enable verified email features: %v", err)
	}
	auth := app.AuthPublicConfig()["auth"].(map[string]any)
	for _, key := range []string{"email_register_verify", "email_register_available", "email_login_enabled", "email_code_login_enabled", "register_enabled"} {
		if auth[key] != true {
			t.Fatalf("public auth[%s] = %v, want true", key, auth[key])
		}
	}
	// Changing SMTP transport invalidates verification and silently turns the
	// dependent switches (and registration) off rather than leaving them on.
	if err := app.UpdateAuthSettings(ctx, map[string]any{"smtp_host": "smtp2.example.com"}); err != nil {
		t.Fatalf("change SMTP host: %v", err)
	}
	if app.SMTPVerified() {
		t.Fatal("SMTPVerified true after changing host")
	}
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled", "register_enabled"} {
		if app.Cfg.Bool(key) {
			t.Fatalf("%s stayed enabled after SMTP verification was lost", key)
		}
	}
	settings := app.GetAuthSettings()["values"].(map[string]any)
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled", "register_enabled"} {
		if fmt.Sprint(settings[key]) != "0" {
			t.Fatalf("auth settings[%s] = %v, want 0", key, settings[key])
		}
	}
	auth = app.AuthPublicConfig()["auth"].(map[string]any)
	for _, key := range []string{"email_register_verify", "email_register_available", "email_login_enabled", "email_code_login_enabled", "register_enabled"} {
		if auth[key] != false {
			t.Fatalf("public auth[%s] = %v after losing verification, want false", key, auth[key])
		}
	}
	// Re-testing SMTP does not silently re-enable the switches; they must be
	// enabled explicitly by the administrator again.
	if err := app.markSMTPVerified(ctx); err != nil {
		t.Fatalf("re-verify SMTP: %v", err)
	}
	for _, key := range []string{"email_login_enabled", "email_register_verify", "email_code_login_enabled"} {
		if app.Cfg.Bool(key) {
			t.Fatalf("%s auto-restored after re-verification", key)
		}
	}
	if err := app.UpdateAuthSettings(ctx, map[string]any{"email_login_enabled": 1}); err != nil {
		t.Fatalf("enable email login after re-verification: %v", err)
	}
}
