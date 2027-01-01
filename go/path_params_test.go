package eidos

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"testing"

	"net/http"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pathParamsOf reads, for every operation of the contract with path parameters,
// the parameter names in path order.
func pathParamsOf(t *testing.T) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile("internal/fakeapi/openapi.json")
	require.NoError(t, err)
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	re := regexp.MustCompile(`\{([a-z_]+)\}`)
	out := map[string][]string{}
	for path, ops := range doc.Paths {
		var names []string
		for _, m := range re.FindAllStringSubmatch(path, -1) {
			names = append(names, m[1])
		}
		if len(names) == 0 {
			continue
		}
		for _, rawOp := range ops {
			var op struct {
				ID string `json:"operationId"`
			}
			if json.Unmarshal(rawOp, &op) == nil && op.ID != "" {
				out[op.ID] = names
			}
		}
	}
	return out
}

// TestEveryContractPathParameterIsValidated walks the contract: each operation
// with path parameters must have its facade methods listed here, and each of
// them, given ".." or "" in any path parameter, fails with ErrInvalidArgument
// before anything is sent. The upload operation has its own link guard and is
// checked with a bad link.
func TestEveryContractPathParameterIsValidated(t *testing.T) {
	rt := &recordingTransport{}
	c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("http://127.0.0.1:9"), WithHTTPClient(&http.Client{Transport: rt}), WithRetryPolicy(RetryPolicy{}))
	require.NoError(t, err)
	ctx := context.Background()
	drop := func(_ any, err error) error { return err }

	// Facade calls by operation; a is the path parameters in path order.
	calls := map[string][]func(a []string) error{
		"get-event":                    {func(a []string) error { return drop(c.Events.Get(ctx, a[0])) }},
		"get-issuer":                   {func(a []string) error { return drop(c.Issuers.Get(ctx, a[0])) }},
		"update-issuer":                {func(a []string) error { return drop(c.Issuers.Update(ctx, a[0], IssuerUpdateRequest{})) }},
		"delete-issuer-certificate":    {func(a []string) error { return c.Issuers.DeleteCertificate(ctx, a[0]) }},
		"create-certificate-upload":    {func(a []string) error { return drop(c.Issuers.RequestCertificateUpload(ctx, a[0])) }},
		"delete-email-template-issuer": {func(a []string) error { return c.Issuers.DeleteEmailTemplate(ctx, a[0]) }},
		"get-email-template-issuer":    {func(a []string) error { return drop(c.Issuers.EmailTemplate(ctx, a[0])) }},
		"put-email-template-issuer": {func(a []string) error {
			return drop(c.Issuers.PutEmailTemplate(ctx, a[0], EmailTemplateRequest{}))
		}},
		"create-emission-point": {func(a []string) error {
			return drop(c.Issuers.CreateEmissionPoint(ctx, a[0], EmissionPointCreateRequest{}))
		}},
		"update-emission-point": {func(a []string) error {
			return drop(c.Issuers.UpdateEmissionPoint(ctx, a[0], a[1], EmissionPointUpdateRequest{}))
		}},
		"delete-issuer-logo":  {func(a []string) error { return c.Issuers.DeleteLogo(ctx, a[0]) }},
		"put-issuer-logo":     {func(a []string) error { return drop(c.Issuers.PutLogo(ctx, a[0], []byte{1})) }},
		"delete-smtp-issuer":  {func(a []string) error { return c.Issuers.DeleteSMTP(ctx, a[0]) }},
		"get-smtp-issuer":     {func(a []string) error { return drop(c.Issuers.SMTP(ctx, a[0])) }},
		"put-smtp-issuer":     {func(a []string) error { return drop(c.Issuers.PutSMTP(ctx, a[0], SMTPSettingsRequest{})) }},
		"test-smtp-issuer":    {func(a []string) error { return drop(c.Issuers.TestSMTP(ctx, a[0], SMTPTestRequest{})) }},
		"get-receipt":         {func(a []string) error { return drop(c.Receipts.Get(ctx, a[0])) }},
		"email-receipt":       {func(a []string) error { return drop(c.Receipts.Email(ctx, a[0], EmailRequest{})) }},
		"list-receipt-events": {func(a []string) error { return drop(c.Receipts.Events(ctx, a[0])) }},
		"reissue-receipt": {
			func(a []string) error { return drop(c.Receipts.Reissue(ctx, a[0], nil)) },
			func(a []string) error { return drop(c.Invoices.Reissue(ctx, a[0], nil, nil)) },
			func(a []string) error { return drop(c.CreditNotes.Reissue(ctx, a[0], nil, nil)) },
			func(a []string) error { return drop(c.DebitNotes.Reissue(ctx, a[0], nil, nil)) },
			func(a []string) error { return drop(c.Withholdings.Reissue(ctx, a[0], nil, nil)) },
			func(a []string) error { return drop(c.DeliveryGuides.Reissue(ctx, a[0], nil, nil)) },
			func(a []string) error { return drop(c.PurchaseSettlements.Reissue(ctx, a[0], nil, nil)) },
		},
		"requeue-receipt":         {func(a []string) error { return drop(c.Receipts.Requeue(ctx, a[0])) }},
		"cancel-receipt":          {func(a []string) error { return drop(c.Receipts.Cancel(ctx, a[0])) }},
		"get-receipt-ride":        {func(a []string) error { return drop(c.Receipts.RIDE(ctx, a[0])) }},
		"get-receipt-xml":         {func(a []string) error { return drop(c.Receipts.XML(ctx, a[0])) }},
		"get-sri-authorization":   {func(a []string) error { return drop(c.SRI.Authorization(ctx, a[0])) }},
		"retry-webhook-delivery":  {func(a []string) error { return drop(c.WebhookEndpoints.RetryDelivery(ctx, a[0])) }},
		"delete-webhook-endpoint": {func(a []string) error { return c.WebhookEndpoints.Delete(ctx, a[0]) }},
		"list-webhook-deliveries": {
			func(a []string) error { return drop(c.WebhookEndpoints.Deliveries(ctx, a[0], nil)) },
			func(a []string) error {
				for _, err := range c.WebhookEndpoints.AllDeliveries(ctx, a[0], nil) {
					return err
				}
				return nil
			},
		},
		"test-webhook-endpoint": {func(a []string) error { return drop(c.WebhookEndpoints.Test(ctx, a[0])) }},
	}

	params := pathParamsOf(t)
	var ops []string
	for op := range params {
		ops = append(ops, op)
	}
	sort.Strings(ops)
	checked := 0
	for _, op := range ops {
		if op == "upload-certificate" {
			continue // its own link guard, below
		}
		fns, ok := calls[op]
		require.True(t, ok, "%s has path parameters %v and no facade call in this table", op, params[op])
		for _, fn := range fns {
			for i, name := range params[op] {
				for _, bad := range []string{"..", ""} {
					args := make([]string, len(params[op]))
					for j := range args {
						args[j] = "iss_1"
					}
					args[i] = bad
					assert.ErrorIs(t, fn(args), ErrInvalidArgument, "%s {%s}=%q", op, name, bad)
					checked++
				}
			}
		}
	}
	for op := range calls {
		_, ok := params[op]
		assert.True(t, ok, "%s is in the table but has no path parameters in the contract", op)
	}
	assert.Zero(t, rt.n, "nothing may be sent for an invalid id")
	assert.Positive(t, checked)

	// The upload link is the path parameter of upload-certificate: a link that is
	// not this client's, or whose token is empty or "..", never leaves.
	require.Contains(t, params, "upload-certificate")
	for _, link := range []string{"", "http://127.0.0.1:9/v1/certificate-uploads/", "http://127.0.0.1:9/v1/certificate-uploads/.."} {
		_, err := c.Issuers.UploadCertificate(ctx, link, []byte{1}, "x")
		assert.ErrorIs(t, err, ErrInvalidArgument, "link %q", link)
	}
	assert.Zero(t, rt.n, "nothing may be sent for an invalid link")
}
