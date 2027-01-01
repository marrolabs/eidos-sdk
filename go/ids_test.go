package eidos

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// idMethods calls every facade method that puts a caller-supplied id in the
// path, with id in the position under test and a valid id elsewhere.
func idMethods(c *Client) map[string]func(id string) error {
	ctx := context.Background()
	drop := func(_ any, err error) error { return err }
	const ok = "iss_1"
	return map[string]func(string) error{
		"Issuers.SMTP":                func(id string) error { return drop(c.Issuers.SMTP(ctx, id)) },
		"Issuers.PutSMTP":             func(id string) error { return drop(c.Issuers.PutSMTP(ctx, id, SMTPSettingsRequest{})) },
		"Issuers.DeleteSMTP":          func(id string) error { return c.Issuers.DeleteSMTP(ctx, id) },
		"Issuers.TestSMTP":            func(id string) error { return drop(c.Issuers.TestSMTP(ctx, id, SMTPTestRequest{})) },
		"Issuers.EmailTemplate":       func(id string) error { return drop(c.Issuers.EmailTemplate(ctx, id)) },
		"Issuers.PutEmailTemplate":    func(id string) error { return drop(c.Issuers.PutEmailTemplate(ctx, id, EmailTemplateRequest{})) },
		"Issuers.DeleteEmailTemplate": func(id string) error { return c.Issuers.DeleteEmailTemplate(ctx, id) },
		"Issuers.Get":                 func(id string) error { return drop(c.Issuers.Get(ctx, id)) },
		"Issuers.Update":              func(id string) error { return drop(c.Issuers.Update(ctx, id, IssuerUpdateRequest{})) },
		"Issuers.CreateEmissionPoint": func(id string) error {
			return drop(c.Issuers.CreateEmissionPoint(ctx, id, EmissionPointCreateRequest{}))
		},
		"Issuers.UpdateEmissionPoint/1": func(id string) error {
			return drop(c.Issuers.UpdateEmissionPoint(ctx, id, "pt_1", EmissionPointUpdateRequest{}))
		},
		"Issuers.UpdateEmissionPoint/2": func(id string) error {
			return drop(c.Issuers.UpdateEmissionPoint(ctx, ok, id, EmissionPointUpdateRequest{}))
		},
		"Issuers.RequestCertificateUpload": func(id string) error { return drop(c.Issuers.RequestCertificateUpload(ctx, id)) },
		"Issuers.DeleteCertificate":        func(id string) error { return c.Issuers.DeleteCertificate(ctx, id) },
		"Issuers.PutLogo":                  func(id string) error { return drop(c.Issuers.PutLogo(ctx, id, []byte{1})) },
		"Issuers.DeleteLogo":               func(id string) error { return c.Issuers.DeleteLogo(ctx, id) },
		"Receipts.Get":                     func(id string) error { return drop(c.Receipts.Get(ctx, id)) },
		"Receipts.Email":                   func(id string) error { return drop(c.Receipts.Email(ctx, id, EmailRequest{})) },
		"Receipts.Reissue":                 func(id string) error { return drop(c.Receipts.Reissue(ctx, id, nil)) },
		"Receipts.Requeue":                 func(id string) error { return drop(c.Receipts.Requeue(ctx, id)) },
		"Receipts.Cancel":                  func(id string) error { return drop(c.Receipts.Cancel(ctx, id)) },
		"Receipts.XML":                     func(id string) error { return drop(c.Receipts.XML(ctx, id)) },
		"Receipts.RIDE":                    func(id string) error { return drop(c.Receipts.RIDE(ctx, id)) },
		"Receipts.Events":                  func(id string) error { return drop(c.Receipts.Events(ctx, id)) },
		"Invoices.Reissue":                 func(id string) error { return drop(c.Invoices.Reissue(ctx, id, nil, nil)) },
		"CreditNotes.Reissue":              func(id string) error { return drop(c.CreditNotes.Reissue(ctx, id, nil, nil)) },
		"DebitNotes.Reissue":               func(id string) error { return drop(c.DebitNotes.Reissue(ctx, id, nil, nil)) },
		"Withholdings.Reissue":             func(id string) error { return drop(c.Withholdings.Reissue(ctx, id, nil, nil)) },
		"DeliveryGuides.Reissue":           func(id string) error { return drop(c.DeliveryGuides.Reissue(ctx, id, nil, nil)) },
		"PurchaseSettlements.Reissue":      func(id string) error { return drop(c.PurchaseSettlements.Reissue(ctx, id, nil, nil)) },
		"Events.Get":                       func(id string) error { return drop(c.Events.Get(ctx, id)) },
		"WebhookEndpoints.Delete":          func(id string) error { return c.WebhookEndpoints.Delete(ctx, id) },
		"WebhookEndpoints.Test":            func(id string) error { return drop(c.WebhookEndpoints.Test(ctx, id)) },
		"WebhookEndpoints.Deliveries":      func(id string) error { return drop(c.WebhookEndpoints.Deliveries(ctx, id, nil)) },
		"WebhookEndpoints.AllDeliveries": func(id string) error {
			for _, err := range c.WebhookEndpoints.AllDeliveries(ctx, id, nil) {
				return err
			}
			return nil
		},
		"WebhookEndpoints.RetryDelivery": func(id string) error { return drop(c.WebhookEndpoints.RetryDelivery(ctx, id)) },
		"SRI.Authorization":              func(id string) error { return drop(c.SRI.Authorization(ctx, id)) },
	}
}

func TestPathIDsAreValidatedBeforeSending(t *testing.T) {
	bad := []string{"", ".", "..", "a/b", "../x", "a?b", "a#b", "a%2e", "a\x00b", "a\nb", "a\x7fb", "a b", `a\b`, "a\u0085b", "a\u2028b", "a\u2029b", "a\u00a0b", "a\u3000b", "a\u2003b"}
	for _, id := range bad {
		rt := &recordingTransport{}
		c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("http://127.0.0.1:9"), WithHTTPClient(&http.Client{Transport: rt}), WithRetryPolicy(RetryPolicy{}))
		require.NoError(t, err)
		for name, call := range idMethods(c) {
			err := call(id)
			assert.ErrorIs(t, err, ErrInvalidArgument, "%s with %q", name, id)
		}
		assert.Zero(t, rt.n, "something was sent for id %q", id)
	}
}

func TestPathIDsOfNormalShapeAreSent(t *testing.T) {
	rt := &recordingTransport{}
	c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("http://127.0.0.1:9"), WithHTTPClient(&http.Client{Transport: rt}), WithRetryPolicy(RetryPolicy{}))
	require.NoError(t, err)
	for name, call := range idMethods(c) {
		before := rt.n
		_ = call("iss_0123456789abcdefghjkmnpqrs")
		assert.Equal(t, before+1, rt.n, name)
	}
}

func TestPathIDErrorNamesTheParameterNotTheValue(t *testing.T) {
	err := pathID("issuer_id", "a/secret-ish")
	require.ErrorIs(t, err, ErrInvalidArgument)
	assert.Contains(t, err.Error(), "issuer_id")
	assert.NotContains(t, err.Error(), "secret-ish")
}

// TestContractPublishesNoPathPatterns pins the assumption behind pathID: if a
// path parameter ever publishes a pattern, this fails and the validator must
// use it. The one published pattern is the upload token's, which UploadCertificate
// checks with uploadLinkTailRE: both must be the same expression.
func TestContractPublishesNoPathPatterns(t *testing.T) {
	raw, err := os.ReadFile("internal/fakeapi/openapi.json")
	require.NoError(t, err)
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	n := 0
	for path, ops := range doc.Paths {
		for method, rawOp := range ops {
			var op struct {
				Parameters []struct {
					In     string `json:"in"`
					Name   string `json:"name"`
					Schema struct {
						Pattern string `json:"pattern"`
					} `json:"schema"`
				} `json:"parameters"`
			}
			if json.Unmarshal(rawOp, &op) != nil {
				continue
			}
			for _, prm := range op.Parameters {
				if prm.In == "path" {
					n++
					if path == "/v1/certificate-uploads/{token}" {
						assert.Equal(t, uploadLinkTailRE.String(), prm.Schema.Pattern, "upload token pattern")
						continue
					}
					assert.Empty(t, prm.Schema.Pattern, "%s %s {%s} now publishes a pattern", method, path, prm.Name)
				}
			}
		}
	}
	assert.Positive(t, n)
}

func TestDoIdempotencyKeyOnlyOnEmissionRoutes(t *testing.T) {
	rt := &recordingTransport{}
	c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("http://127.0.0.1:9"), WithHTTPClient(&http.Client{Transport: rt}), WithRetryPolicy(RetryPolicy{}))
	require.NoError(t, err)
	ctx := context.Background()
	for _, p := range []string{"/v1/webhook-endpoints", "/v1/receipts/rec_1/email", "/v1/receipts/rec_1/requeue", "/v1/status", "/v1/issuers", "/v1/receipts/rec_1/reissue/x"} {
		err := c.Do(ctx, Request{Method: "POST", Path: p, IdempotencyKey: "k1"}, nil)
		assert.ErrorIs(t, err, ErrInvalidArgument, p)
	}
	assert.Zero(t, rt.n, "nothing may be sent")
	for _, p := range []string{"/v1/invoices", "/v1/credit-notes", "/v1/debit-notes", "/v1/withholdings", "/v1/delivery-guides", "/v1/purchase-settlements", "/v1/receipts/rec_1/reissue"} {
		assert.NoError(t, c.Do(ctx, Request{Method: "POST", Path: p, IdempotencyKey: "k1"}, nil), p)
	}
	// Without a key the route does not matter.
	assert.NoError(t, c.Do(ctx, Request{Method: "POST", Path: "/v1/webhook-endpoints"}, nil))
}

// TestIdempotentRoutesMatchContract derives the set from the contract: the
// POST operations that declare an Idempotency-Key header.
func TestIdempotentRoutesMatchContract(t *testing.T) {
	raw, err := os.ReadFile("internal/fakeapi/openapi.json")
	require.NoError(t, err)
	var doc struct {
		Paths map[string]map[string]struct {
			Parameters []struct{ In, Name string } `json:"parameters"`
		} `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	n := 0
	for path, ops := range doc.Paths {
		post, ok := ops["post"]
		if !ok {
			continue
		}
		has := false
		for _, prm := range post.Parameters {
			has = has || (prm.In == "header" && prm.Name == "Idempotency-Key")
		}
		concrete := strings.NewReplacer("{id}", "rec_1").Replace(path)
		assert.Equal(t, has, idempotentRoute(concrete), path)
		if has {
			n++
		}
	}
	assert.Equal(t, 7, n)
}

// TestMaxPageLimitMatchesTheContract pins maxPageLimit to the published
// maximum of every `limit` query parameter.
func TestMaxPageLimitMatchesTheContract(t *testing.T) {
	raw, err := os.ReadFile("internal/fakeapi/openapi.json")
	require.NoError(t, err)
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	n := 0
	for path, ops := range doc.Paths {
		for method, rawOp := range ops {
			var op struct {
				Parameters []struct {
					In     string `json:"in"`
					Name   string `json:"name"`
					Schema struct {
						Maximum *float64 `json:"maximum"`
					} `json:"schema"`
				} `json:"parameters"`
			}
			if json.Unmarshal(rawOp, &op) != nil {
				continue
			}
			for _, prm := range op.Parameters {
				if prm.In == "query" && prm.Name == "limit" {
					n++
					require.NotNil(t, prm.Schema.Maximum, "%s %s limit publishes no maximum", method, path)
					assert.EqualValues(t, maxPageLimit, *prm.Schema.Maximum, "%s %s", method, path)
				}
			}
		}
	}
	assert.Positive(t, n)
}
