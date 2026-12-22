package eidos

import (
	"context"
	"net/http"

	"github.com/marrolabs/eidos-sdk/go/internal/gen"
)

// InvoicesService issues an invoice.
type InvoicesService struct{ c *Client }

// Issue issues an invoice. Give opts.IdempotencyKey, derived from your document and
// saved before the call, to repeat it safely; nil opts generate one for the call.
func (s *InvoicesService) Issue(ctx context.Context, req InvoiceRequest, opts *IssueOptions) (*Receipt, error) {
	return issueReceipt(ctx, opts, func(ctx context.Context, key string, prefer *string, _ ...gen.RequestEditorFn) (*http.Response, error) {
		return s.c.gen.IssueInvoice(ctx, &gen.IssueInvoiceParams{IdempotencyKey: &key, Prefer: prefer}, req)
	})
}

// Preview validates the request and returns an invoice as it would be, without saving
// anything or taking a sequential number.
func (s *InvoicesService) Preview(ctx context.Context, req InvoiceRequest) (*ReceiptPreview, error) {
	return previewReceipt(ctx, func(ctx context.Context, edit ...gen.RequestEditorFn) (*http.Response, error) {
		return s.c.gen.IssueInvoice(ctx, &gen.IssueInvoiceParams{DryRun: boolPtr(true)}, req, edit...)
	})
}

// Reissue re-issues a rejected receipt of this type. A nil req re-issues it as
// stored; otherwise req carries the corrected document and the SDK sets its type.
func (s *InvoicesService) Reissue(ctx context.Context, receiptID string, req *ReissueRequest, opts *IssueOptions) (*Receipt, error) {
	if err := pathID("receipt_id", receiptID); err != nil {
		return nil, err
	}
	return reissueReceipt(ctx, s.c, receiptID, req, (*gen.ReissueReceiptJSONBody).FromReissueRequest, opts)
}
