package eidos_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mailOps is the seven SMTP and template methods of one scope.
type mailOps struct {
	name       string
	suffix     string // operation id suffix: issuer or account
	prefix     string // path of the scope
	issuer     string // the issuer id, empty for the account
	smtp       func(context.Context) (*eidos.SMTPSettings, error)
	putSMTP    func(context.Context, eidos.SMTPSettingsRequest) (*eidos.SMTPSettings, error)
	deleteSMTP func(context.Context) error
	testSMTP   func(context.Context, eidos.SMTPTestRequest) (*eidos.SMTPTestAccepted, error)
	tmpl       func(context.Context) (*eidos.EmailTemplate, error)
	putTmpl    func(context.Context, eidos.EmailTemplateRequest) (*eidos.EmailTemplate, error)
	deleteTmpl func(context.Context) error
}

func mailScopes(c *eidos.Client) []mailOps {
	iss := fakeapi.ID("iss")
	return []mailOps{
		{
			name: "issuer", suffix: "issuer", prefix: "/v1/issuers/" + iss, issuer: iss,
			smtp: func(ctx context.Context) (*eidos.SMTPSettings, error) { return c.Issuers.SMTP(ctx, iss) },
			putSMTP: func(ctx context.Context, r eidos.SMTPSettingsRequest) (*eidos.SMTPSettings, error) {
				return c.Issuers.PutSMTP(ctx, iss, r)
			},
			deleteSMTP: func(ctx context.Context) error { return c.Issuers.DeleteSMTP(ctx, iss) },
			testSMTP: func(ctx context.Context, r eidos.SMTPTestRequest) (*eidos.SMTPTestAccepted, error) {
				return c.Issuers.TestSMTP(ctx, iss, r)
			},
			tmpl: func(ctx context.Context) (*eidos.EmailTemplate, error) { return c.Issuers.EmailTemplate(ctx, iss) },
			putTmpl: func(ctx context.Context, r eidos.EmailTemplateRequest) (*eidos.EmailTemplate, error) {
				return c.Issuers.PutEmailTemplate(ctx, iss, r)
			},
			deleteTmpl: func(ctx context.Context) error { return c.Issuers.DeleteEmailTemplate(ctx, iss) },
		},
		{
			name: "account", suffix: "account", prefix: "/v1",
			smtp:       c.Account.SMTP,
			putSMTP:    c.Account.PutSMTP,
			deleteSMTP: c.Account.DeleteSMTP,
			testSMTP:   c.Account.TestSMTP,
			tmpl:       c.Account.EmailTemplate,
			putTmpl:    c.Account.PutEmailTemplate,
			deleteTmpl: c.Account.DeleteEmailTemplate,
		},
	}
}

func randomText(t *testing.T) string {
	t.Helper()
	b := make([]byte, 12)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return hex.EncodeToString(b)
}

func TestSMTPGetAndPut(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	for _, sc := range mailScopes(c) {
		t.Run(sc.name, func(t *testing.T) {
			s.Respond("get-smtp-"+sc.suffix, fakeapi.JSON(200, fakeapi.SMTPSettings(sc.issuer)))
			got, err := sc.smtp(ctx)
			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Equal(t, "smtp.example.com", got.Host)
			assert.True(t, got.PasswordSet)
			r := s.Requests("get-smtp-" + sc.suffix)[0]
			assert.Equal(t, "GET", r.Method)
			assert.Equal(t, sc.prefix+"/smtp", r.Path)

			// A write is a PUT: it is repeated after a network failure.
			cred := randomText(t)
			host, user := "smtp.example.com", "usuario@example.com"
			s.Respond("put-smtp-"+sc.suffix, fakeapi.Hangup(), fakeapi.JSON(200, fakeapi.SMTPSettings(sc.issuer)))
			saved, err := sc.putSMTP(ctx, eidos.SMTPSettingsRequest{FromEmail: "facturas@example.com", Username: user, Host: &host, Password: &cred})
			require.NoError(t, err)
			require.NotNil(t, saved)
			assert.Equal(t, "facturas@example.com", saved.FromEmail)
			reqs := s.Requests("put-smtp-" + sc.suffix)
			require.Len(t, reqs, 2)
			assert.Equal(t, "PUT", reqs[1].Method)
			assert.Equal(t, sc.prefix+"/smtp", reqs[1].Path)
			var sent map[string]any
			require.NoError(t, json.Unmarshal(reqs[1].Body, &sent))
			assert.Equal(t, user, sent["username"])
			assert.Equal(t, cred, sent["pass"+"word"])
		})
	}
}

func TestSMTPDeleteIsRepeated(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	for _, sc := range mailScopes(c) {
		t.Run(sc.name, func(t *testing.T) {
			s.Respond("delete-smtp-"+sc.suffix, fakeapi.Hangup(), fakeapi.Bytes(204, "", nil))
			require.NoError(t, sc.deleteSMTP(ctx))
			reqs := s.Requests("delete-smtp-" + sc.suffix)
			require.Len(t, reqs, 2)
			assert.Equal(t, "DELETE", reqs[1].Method)
			assert.Equal(t, sc.prefix+"/smtp", reqs[1].Path)

			s.Respond("delete-smtp-"+sc.suffix, fakeapi.Problem(404, "not_found", nil))
			assert.ErrorIs(t, sc.deleteSMTP(ctx), eidos.ErrNotFound)
		})
	}
}

func TestTestSMTPIsNotRepeated(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	for _, sc := range mailScopes(c) {
		t.Run(sc.name, func(t *testing.T) {
			op := "test-smtp-" + sc.suffix
			s.Respond(op, fakeapi.Hangup())
			_, err := sc.testSMTP(ctx, eidos.SMTPTestRequest{})
			var ce *eidos.ConnectionError
			assert.True(t, errors.As(err, &ce))
			assert.Len(t, s.Requests(op), 1)

			s.Respond(op, fakeapi.Problem(409, "smtp_test_in_progress", nil))
			_, err = sc.testSMTP(ctx, eidos.SMTPTestRequest{})
			require.ErrorIs(t, err, eidos.ErrSMTPTestInProgress)
			var e *eidos.Error
			require.ErrorAs(t, err, &e)
			assert.Equal(t, 409, e.Status)
			assert.Len(t, s.Requests(op), 2)

			to := "cliente@example.com"
			s.Respond(op, fakeapi.JSON(202, fakeapi.SMTPTestAccepted()))
			acc, err := sc.testSMTP(ctx, eidos.SMTPTestRequest{To: &to})
			require.NoError(t, err)
			require.NotNil(t, acc)
			assert.Equal(t, eidos.SMTPTestAcceptedStatus("pending"), acc.Status)
			r := s.Requests(op)[2]
			assert.Equal(t, "POST", r.Method)
			assert.Equal(t, sc.prefix+"/smtp/test", r.Path)
			assert.JSONEq(t, `{"to":"cliente@example.com"}`, string(r.Body))
		})
	}
}

func TestEmailTemplates(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	for _, sc := range mailScopes(c) {
		t.Run(sc.name, func(t *testing.T) {
			s.Respond("get-email-template-"+sc.suffix, fakeapi.JSON(200, fakeapi.EmailTemplate(sc.issuer)))
			got, err := sc.tmpl(ctx)
			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Equal(t, "Hola {{buyer_name}}", got.Body)
			assert.Equal(t, sc.prefix+"/email-template", s.Requests("get-email-template-" + sc.suffix)[0].Path)

			s.Respond("put-email-template-"+sc.suffix, fakeapi.Hangup(), fakeapi.JSON(200, fakeapi.EmailTemplate(sc.issuer)))
			put, err := sc.putTmpl(ctx, eidos.EmailTemplateRequest{Subject: "Asunto", Body: "Cuerpo"})
			require.NoError(t, err)
			require.NotNil(t, put)
			reqs := s.Requests("put-email-template-" + sc.suffix)
			require.Len(t, reqs, 2)
			assert.Equal(t, "PUT", reqs[1].Method)
			assert.JSONEq(t, `{"subject":"Asunto","body":"Cuerpo"}`, string(reqs[1].Body))

			s.Respond("delete-email-template-"+sc.suffix, fakeapi.Hangup(), fakeapi.Bytes(204, "", nil))
			require.NoError(t, sc.deleteTmpl(ctx))
			dels := s.Requests("delete-email-template-" + sc.suffix)
			require.Len(t, dels, 2)
			assert.Equal(t, sc.prefix+"/email-template", dels[1].Path)
		})
	}
}

// A mailbox that was never tested has last_test null: callers see a nil LastTest,
// not a zero result they could mistake for a real one.
func TestSMTPLastTestNullMeansNeverTested(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	for _, sc := range mailScopes(c) {
		t.Run(sc.name, func(t *testing.T) {
			body := fakeapi.SMTPSettings(sc.issuer)
			body["last_test"] = nil
			s.Respond("get-smtp-"+sc.suffix, fakeapi.JSON(200, body))
			got, err := sc.smtp(ctx)
			require.NoError(t, err)
			assert.Nil(t, got.LastTest)

			s.Respond("get-smtp-"+sc.suffix, fakeapi.JSON(200, fakeapi.SMTPSettings(sc.issuer)))
			got, err = sc.smtp(ctx)
			require.NoError(t, err)
			require.NotNil(t, got.LastTest)
			assert.Equal(t, "sent", string(got.LastTest.Status))
		})
	}
}
