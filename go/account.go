package eidos

import (
	"context"
	"net/http"
)

// AccountService manages the account-level SMTP configuration and email
// template, used by the issuers that have none of their own.
type AccountService struct{ c *Client }

// SMTP returns the account's SMTP configuration. Secrets are never returned.
func (s *AccountService) SMTP(ctx context.Context) (*SMTPSettings, error) {
	return callJSON[SMTPSettings](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.GetSMTPAccount(ctx)
	})
}

// PutSMTP sets the account's SMTP configuration (a PUT: repeating it is harmless).
func (s *AccountService) PutSMTP(ctx context.Context, req SMTPSettingsRequest) (*SMTPSettings, error) {
	return callJSON[SMTPSettings](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.PutSMTPAccount(ctx, req)
	})
}

// DeleteSMTP removes the account's SMTP configuration.
func (s *AccountService) DeleteSMTP(ctx context.Context) error {
	return callNoContent(ctx, classRead, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.DeleteSMTPAccount(ctx)
	})
}

// TestSMTP sends a test message with the account's SMTP configuration. It is not
// repeated after a network failure.
func (s *AccountService) TestSMTP(ctx context.Context, req SMTPTestRequest) (*SMTPTestAccepted, error) {
	return callJSON[SMTPTestAccepted](ctx, classUnsafe, http.StatusAccepted, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.TestSMTPAccount(ctx, req)
	})
}

// EmailTemplate returns the account's email template.
func (s *AccountService) EmailTemplate(ctx context.Context) (*EmailTemplate, error) {
	return callJSON[EmailTemplate](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.GetEmailTemplateAccount(ctx)
	})
}

// PutEmailTemplate sets the account's email template.
func (s *AccountService) PutEmailTemplate(ctx context.Context, req EmailTemplateRequest) (*EmailTemplate, error) {
	return callJSON[EmailTemplate](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.PutEmailTemplateAccount(ctx, req)
	})
}

// DeleteEmailTemplate removes the account's email template.
func (s *AccountService) DeleteEmailTemplate(ctx context.Context) error {
	return callNoContent(ctx, classRead, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.DeleteEmailTemplateAccount(ctx)
	})
}
