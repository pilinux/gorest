package config

import "testing"

func TestSequenzyEmailConfig(t *testing.T) {
	t.Setenv("ACTIVATE_EMAIL_SERVICE", Activated)
	t.Setenv("EMAIL_SERVICE_PROVIDER", "sequenzy")
	t.Setenv("EMAIL_API_TOKEN", "seq_live_test")
	t.Setenv("EMAIL_FROM", "noreply@example.com")
	t.Setenv("EMAIL_VERIFY_TEMPLATE_SLUG", "verify-email")
	t.Setenv("EMAIL_PASS_RECOVER_TEMPLATE_SLUG", "password-reset")
	t.Setenv("EMAIL_UPDATE_VERIFY_TEMPLATE_SLUG", "update-email")
	t.Setenv("EMAIL_VERIFY_USE_UUIDv4", Activated)
	t.Setenv("EMAIL_PASS_RECOVER_USE_UUIDv4", Activated)
	t.Setenv("EMAIL_VERIFY_VALIDITY_PERIOD", "86400")
	t.Setenv("EMAIL_PASS_RECOVER_VALIDITY_PERIOD", "1800")

	cfg, err := email()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Provider != "sequenzy" {
		t.Fatalf("expected provider sequenzy, got %q", cfg.Provider)
	}
	if cfg.EmailVerificationTemplateSlug != "verify-email" ||
		cfg.PasswordRecoverTemplateSlug != "password-reset" ||
		cfg.EmailUpdateVerifyTemplateSlug != "update-email" {
		t.Fatalf("unexpected template slugs: %+v", cfg)
	}
}
