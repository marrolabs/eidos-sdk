package eidos_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// emissionKind is one of the six emission services seen through closures.
type emissionKind struct {
	name        string
	op          string
	body        func() map[string]any
	reissueType string
	issue       func(c *eidos.Client, raw []byte, o *eidos.IssueOptions) (*eidos.Receipt, error)
	preview     func(c *eidos.Client, raw []byte) (*eidos.ReceiptPreview, error)
	// reissue sends no body, or when given is true a full body that claims another type.
	reissue func(c *eidos.Client, id string, given bool, o *eidos.IssueOptions) (*eidos.Receipt, error)
}

func decodeInto[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(raw, &v))
	return v
}

func emissionKinds(t *testing.T) []emissionKind {
	ctx := context.Background()
	return []emissionKind{
		{name: "invoice", op: "issue-invoice", body: fakeapi.InvoiceRequest, reissueType: "invoice",
			issue: func(c *eidos.Client, raw []byte, o *eidos.IssueOptions) (*eidos.Receipt, error) {
				return c.Invoices.Issue(ctx, decodeInto[eidos.InvoiceRequest](t, raw), o)
			},
			preview: func(c *eidos.Client, raw []byte) (*eidos.ReceiptPreview, error) {
				return c.Invoices.Preview(ctx, decodeInto[eidos.InvoiceRequest](t, raw))
			},
			reissue: func(c *eidos.Client, id string, given bool, o *eidos.IssueOptions) (*eidos.Receipt, error) {
				if !given {
					return c.Invoices.Reissue(ctx, id, nil, o)
				}
				body := decodeInto[eidos.ReissueRequest](t, rawJSON(t, fakeapi.InvoiceRequest()))
				body.Type = eidos.ReissueRequestType("credit_note")
				return c.Invoices.Reissue(ctx, id, &body, o)
			}},
		{name: "credit_note", op: "issue-credit-note", body: fakeapi.CreditNoteRequest, reissueType: "credit_note",
			issue: func(c *eidos.Client, raw []byte, o *eidos.IssueOptions) (*eidos.Receipt, error) {
				return c.CreditNotes.Issue(ctx, decodeInto[eidos.CreditNoteRequest](t, raw), o)
			},
			preview: func(c *eidos.Client, raw []byte) (*eidos.ReceiptPreview, error) {
				return c.CreditNotes.Preview(ctx, decodeInto[eidos.CreditNoteRequest](t, raw))
			},
			reissue: func(c *eidos.Client, id string, given bool, o *eidos.IssueOptions) (*eidos.Receipt, error) {
				if !given {
					return c.CreditNotes.Reissue(ctx, id, nil, o)
				}
				body := decodeInto[eidos.CreditNoteReissueRequest](t, rawJSON(t, fakeapi.CreditNoteRequest()))
				body.Type = eidos.CreditNoteReissueRequestType("invoice")
				return c.CreditNotes.Reissue(ctx, id, &body, o)
			}},
		{name: "debit_note", op: "issue-debit-note", body: fakeapi.DebitNoteRequest, reissueType: "debit_note",
			issue: func(c *eidos.Client, raw []byte, o *eidos.IssueOptions) (*eidos.Receipt, error) {
				return c.DebitNotes.Issue(ctx, decodeInto[eidos.DebitNoteRequest](t, raw), o)
			},
			preview: func(c *eidos.Client, raw []byte) (*eidos.ReceiptPreview, error) {
				return c.DebitNotes.Preview(ctx, decodeInto[eidos.DebitNoteRequest](t, raw))
			},
			reissue: func(c *eidos.Client, id string, given bool, o *eidos.IssueOptions) (*eidos.Receipt, error) {
				if !given {
					return c.DebitNotes.Reissue(ctx, id, nil, o)
				}
				body := decodeInto[eidos.DebitNoteReissueRequest](t, rawJSON(t, fakeapi.DebitNoteRequest()))
				body.Type = eidos.DebitNoteReissueRequestType("invoice")
				return c.DebitNotes.Reissue(ctx, id, &body, o)
			}},
		{name: "withholding", op: "issue-withholding", body: fakeapi.WithholdingRequest, reissueType: "withholding",
			issue: func(c *eidos.Client, raw []byte, o *eidos.IssueOptions) (*eidos.Receipt, error) {
				return c.Withholdings.Issue(ctx, decodeInto[eidos.WithholdingRequest](t, raw), o)
			},
			preview: func(c *eidos.Client, raw []byte) (*eidos.ReceiptPreview, error) {
				return c.Withholdings.Preview(ctx, decodeInto[eidos.WithholdingRequest](t, raw))
			},
			reissue: func(c *eidos.Client, id string, given bool, o *eidos.IssueOptions) (*eidos.Receipt, error) {
				if !given {
					return c.Withholdings.Reissue(ctx, id, nil, o)
				}
				body := decodeInto[eidos.WithholdingReissueRequest](t, rawJSON(t, fakeapi.WithholdingRequest()))
				body.Type = eidos.WithholdingReissueRequestType("invoice")
				return c.Withholdings.Reissue(ctx, id, &body, o)
			}},
		{name: "delivery_guide", op: "issue-delivery-guide", body: fakeapi.DeliveryGuideRequest, reissueType: "delivery_guide",
			issue: func(c *eidos.Client, raw []byte, o *eidos.IssueOptions) (*eidos.Receipt, error) {
				return c.DeliveryGuides.Issue(ctx, decodeInto[eidos.DeliveryGuideRequest](t, raw), o)
			},
			preview: func(c *eidos.Client, raw []byte) (*eidos.ReceiptPreview, error) {
				return c.DeliveryGuides.Preview(ctx, decodeInto[eidos.DeliveryGuideRequest](t, raw))
			},
			reissue: func(c *eidos.Client, id string, given bool, o *eidos.IssueOptions) (*eidos.Receipt, error) {
				if !given {
					return c.DeliveryGuides.Reissue(ctx, id, nil, o)
				}
				body := decodeInto[eidos.DeliveryGuideReissueRequest](t, rawJSON(t, fakeapi.DeliveryGuideRequest()))
				body.Type = eidos.DeliveryGuideReissueRequestType("invoice")
				return c.DeliveryGuides.Reissue(ctx, id, &body, o)
			}},
		{name: "purchase_settlement", op: "issue-purchase-settlement", body: fakeapi.PurchaseSettlementRequest, reissueType: "purchase_settlement",
			issue: func(c *eidos.Client, raw []byte, o *eidos.IssueOptions) (*eidos.Receipt, error) {
				return c.PurchaseSettlements.Issue(ctx, decodeInto[eidos.PurchaseSettlementRequest](t, raw), o)
			},
			preview: func(c *eidos.Client, raw []byte) (*eidos.ReceiptPreview, error) {
				return c.PurchaseSettlements.Preview(ctx, decodeInto[eidos.PurchaseSettlementRequest](t, raw))
			},
			reissue: func(c *eidos.Client, id string, given bool, o *eidos.IssueOptions) (*eidos.Receipt, error) {
				if !given {
					return c.PurchaseSettlements.Reissue(ctx, id, nil, o)
				}
				body := decodeInto[eidos.PurchaseSettlementReissueRequest](t, rawJSON(t, fakeapi.PurchaseSettlementRequest()))
				body.Type = eidos.PurchaseSettlementReissueRequestType("invoice")
				return c.PurchaseSettlements.Reissue(ctx, id, &body, o)
			}},
	}
}

func emissionClient(t *testing.T, s *fakeapi.Server) *eidos.Client {
	t.Helper()
	apiKey := "eid_" + "test_" + strings.Repeat("0", 43)
	c, err := eidos.NewClient(eidos.WithAPIKey(apiKey), eidos.WithBaseURL(s.URL()), eidos.WithRetryPolicy(eidos.RetryPolicy{
		MaxRetries: 3, BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond, MaxRetryAfter: time.Second,
	}))
	require.NoError(t, err)
	return c
}

func rawJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

// edgeJSONProblem is an application/problem+json answer the fake does not validate.
func edgeJSONProblem(t *testing.T, status int, code string, extra map[string]any) fakeapi.Response {
	m := map[string]any{
		"type": "https://api.eidos.marrolabs.com/errors/" + code, "title": code, "status": status,
		"code": code, "request_id": "req_edge",
	}
	for k, v := range extra {
		m[k] = v
	}
	return fakeapi.Raw(status, "application/problem+json", rawJSON(t, m), http.Header{})
}

func TestIssueSendsTheKeyAndPrefer(t *testing.T) {
	for _, k := range emissionKinds(t) {
		t.Run(k.name, func(t *testing.T) {
			s := fakeapi.New(t)
			s.Respond(k.op, fakeapi.JSON(201, fakeapi.Receipt()), fakeapi.JSON(202, fakeapi.Receipt()))
			c := emissionClient(t, s)
			given := "pedido-" + k.name
			raw := rawJSON(t, k.body())

			r, err := k.issue(c, raw, &eidos.IssueOptions{IdempotencyKey: given, Wait: 5 * time.Second})
			require.NoError(t, err)
			require.NotNil(t, r)
			assert.NotEmpty(t, r.ID)
			_, err = k.issue(c, raw, &eidos.IssueOptions{IdempotencyKey: given + "-2"})
			require.NoError(t, err)

			reqs := s.Requests(k.op)
			require.Len(t, reqs, 2)
			assert.Equal(t, given, reqs[0].Header.Get("Idempotency-Key"))
			assert.Equal(t, "wait=5", reqs[0].Header.Get("Prefer"))
			assert.Empty(t, reqs[0].Query.Get("dry_run"))
			assert.Equal(t, given+"-2", reqs[1].Header.Get("Idempotency-Key"))
			assert.Empty(t, reqs[1].Header.Values("Prefer"))
		})
	}
}

func TestIssueGeneratesTheKey(t *testing.T) {
	re := `^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`
	for _, k := range emissionKinds(t) {
		t.Run(k.name, func(t *testing.T) {
			s := fakeapi.New(t)
			s.Respond(k.op, fakeapi.JSON(201, fakeapi.Receipt()))
			c := emissionClient(t, s)
			_, err := k.issue(c, rawJSON(t, k.body()), nil)
			require.NoError(t, err)
			reqs := s.Requests(k.op)
			require.Len(t, reqs, 1)
			assert.Regexp(t, re, reqs[0].Header.Get("Idempotency-Key"))
		})
	}
}

func TestPreviewIsADryRun(t *testing.T) {
	for _, k := range emissionKinds(t) {
		t.Run(k.name, func(t *testing.T) {
			s := fakeapi.New(t)
			s.Respond(k.op, fakeapi.Hangup(), fakeapi.JSON(200, fakeapi.ReceiptPreview()))
			c := emissionClient(t, s)
			p, err := k.preview(c, rawJSON(t, k.body()))
			require.NoError(t, err)
			assert.True(t, p.DryRun)

			reqs := s.Requests(k.op)
			require.Len(t, reqs, 2, "a read-class call is repeated after a hangup")
			for _, r := range reqs {
				assert.Equal(t, "true", r.Query.Get("dry_run"))
				assert.Empty(t, r.Header.Values("Idempotency-Key"))
				assert.Empty(t, r.Header.Values("Prefer"))
			}
		})
	}
}

func TestReissueIsTyped(t *testing.T) {
	for _, k := range emissionKinds(t) {
		t.Run(k.name, func(t *testing.T) {
			s := fakeapi.New(t)
			s.Respond("reissue-receipt", fakeapi.JSON(201, fakeapi.Receipt()), fakeapi.JSON(201, fakeapi.Receipt()), edgeJSONProblem(t, 409, "invalid_state", nil))
			c := emissionClient(t, s)
			id := fakeapi.ID("rcp")

			_, err := k.reissue(c, id, false, &eidos.IssueOptions{IdempotencyKey: "re-" + k.name, Wait: time.Second})
			require.NoError(t, err)
			_, err = k.reissue(c, id, true, nil)
			require.NoError(t, err)
			_, err = k.reissue(c, id, false, nil)
			var e *eidos.Error
			require.ErrorAs(t, err, &e)
			assert.Equal(t, 409, e.Status)
			assert.True(t, errors.Is(err, eidos.ErrInvalidState))

			reqs := s.Requests("reissue-receipt")
			require.Len(t, reqs, 3)
			assert.Equal(t, "/v1/receipts/"+id+"/reissue", reqs[0].Path)
			assert.Equal(t, "re-"+k.name, reqs[0].Header.Get("Idempotency-Key"))
			assert.Equal(t, "wait=1", reqs[0].Header.Get("Prefer"))
			assert.NotEmpty(t, reqs[1].Header.Get("Idempotency-Key"))
			var got map[string]any
			require.NoError(t, json.Unmarshal(reqs[1].Body, &got))
			assert.Equal(t, k.reissueType, got["type"], "the service sets the type, not the caller")
			assert.Empty(t, reqs[0].Body, "no body: Eidos re-issues the receipt as stored")
			assert.Empty(t, reqs[0].Header.Values("Content-Type"))
		})
	}
}

func TestIssueReferenceTaken(t *testing.T) {
	s := fakeapi.New(t)
	id := fakeapi.ID("rcp")
	s.Respond("issue-invoice", edgeJSONProblem(t, 409, "reference_taken", map[string]any{"receipt_id": id}))
	c := emissionClient(t, s)
	_, err := c.Invoices.Issue(context.Background(), decodeInto[eidos.InvoiceRequest](t, rawJSON(t, fakeapi.InvoiceRequest())), nil)
	require.ErrorIs(t, err, eidos.ErrReferenceTaken)
	var e *eidos.Error
	require.ErrorAs(t, err, &e)
	assert.Equal(t, id, e.ReceiptID)
}

func TestIssueUndecodableKeepsTheKey(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("issue-invoice", fakeapi.Raw(201, "application/json", []byte("{not json"), http.Header{}))
	c := emissionClient(t, s)
	given := "pedido-roto"
	_, err := c.Invoices.Issue(context.Background(), decodeInto[eidos.InvoiceRequest](t, rawJSON(t, fakeapi.InvoiceRequest())), &eidos.IssueOptions{IdempotencyKey: given})
	var de *eidos.DecodeError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, given, de.IdempotencyKey)
	assert.Equal(t, 201, de.Status)
}
