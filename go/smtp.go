package eidos

import (
	"context"
	"net/http"
)

// SMTP returns the issuer's own SMTP configuration. The password and the OAuth2
// secrets are never returned, only whether they are set.
func (s *IssuersService) SMTP(ctx context.Context, issuerID string) (*SMTPSettings, error) {
	return callJSON[SMTPSettings](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.GetSMTPIssuer(ctx, issuerID)
	})
}

// PutSMTP sets the issuer's SMTP configuration (a PUT: repeating it is harmless).
func (s *IssuersService) PutSMTP(ctx context.Context, issuerID string, req SMTPSettingsRequest) (*SMTPSettings, error) {
	return callJSON[SMTPSettings](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.PutSMTPIssuer(ctx, issuerID, req)
	})
}

// DeleteSMTP removes the issuer's SMTP configuration.
func (s *IssuersService) DeleteSMTP(ctx context.Context, issuerID string) error {
	return callNoContent(ctx, classRead, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.DeleteSMTPIssuer(ctx, issuerID)
	})
}

// TestSMTP sends a test message with the issuer's SMTP configuration. It is not
// repeated after a network failure; read the result with SMTP (last_test).
func (s *IssuersService) TestSMTP(ctx context.Context, issuerID string, req SMTPTestRequest) (*SMTPTestAccepted, error) {
	return callJSON[SMTPTestAccepted](ctx, classUnsafe, http.StatusAccepted, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.TestSMTPIssuer(ctx, issuerID, req)
	})
}

// EmailTemplate returns the issuer's own email template.
func (s *IssuersService) EmailTemplate(ctx context.Context, issuerID string) (*EmailTemplate, error) {
	return callJSON[EmailTemplate](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.GetEmailTemplateIssuer(ctx, issuerID)
	})
}

// PutEmailTemplate sets the issuer's email template.
func (s *IssuersService) PutEmailTemplate(ctx context.Context, issuerID string, req EmailTemplateRequest) (*EmailTemplate, error) {
	return callJSON[EmailTemplate](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.PutEmailTemplateIssuer(ctx, issuerID, req)
	})
}

// DeleteEmailTemplate removes the issuer's email template.
func (s *IssuersService) DeleteEmailTemplate(ctx context.Context, issuerID string) error {
	return callNoContent(ctx, classRead, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.DeleteEmailTemplateIssuer(ctx, issuerID)
	})
}
