package eidos

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/marrolabs/eidos-sdk/go/internal/date"
	"github.com/marrolabs/eidos-sdk/go/internal/gen"
)

// localBodyError marks the failure to write a request body because of an empty
// or invalid Date (a required date left at its zero value) as a local invalid
// argument: nothing was sent. Any other error passes through.
func localBodyError(err error) error {
	if err != nil && errors.Is(err, date.ErrSyntax) && !errors.Is(err, ErrInvalidArgument) {
		return fmt.Errorf("%w: el cuerpo tiene una fecha vacía o inválida: %w", ErrInvalidArgument, err)
	}
	return err
}

// issueCall makes one generated issue call with the Idempotency-Key and Prefer
// the helper prepared.
type issueCall func(ctx context.Context, key string, prefer *string, edit ...gen.RequestEditorFn) (*http.Response, error)

// issueReceipt runs one logical issuance: one key for every attempt, the policy of an
// emission, and the 201 or 202 receipt decoded.
func issueReceipt(ctx context.Context, opts *IssueOptions, call issueCall) (*Receipt, error) {
	key, wait, err := prepareIssue(opts)
	if err != nil {
		return nil, err
	}
	p := callPolicy{class: classEmission, idempotencyKey: key, wait: wait}
	resp, err := call(withPolicy(ctx, p), key, preferHeader(wait))
	if err != nil {
		return nil, localBodyError(err)
	}
	return decodeJSON[Receipt](resp, p, http.StatusCreated, http.StatusAccepted)
}

// previewReceipt runs a dry run: a read-class call, so a network failure is repeated. A
// dry run takes no Idempotency-Key and its params leave that header unset.
func previewReceipt(ctx context.Context, call func(ctx context.Context, edit ...gen.RequestEditorFn) (*http.Response, error)) (*ReceiptPreview, error) {
	p := callPolicy{class: classRead}
	resp, err := call(withPolicy(ctx, p))
	if err != nil {
		return nil, localBodyError(err)
	}
	return decodeJSON[ReceiptPreview](resp, p, http.StatusOK)
}

func dropContentType(_ context.Context, req *http.Request) error {
	req.Header.Del("Content-Type")
	return nil
}

// reissueReceipt re-issues a rejected receipt. A nil request sends no body: Eidos
// re-issues it as stored. Otherwise the union is built with the service's own
// type, whatever the request carries.
func reissueReceipt[R any](ctx context.Context, c *Client, id string, req *R, from func(*gen.ReissueReceiptJSONBody, R) error, opts *IssueOptions) (*Receipt, error) {
	return issueReceipt(ctx, opts, func(ctx context.Context, key string, prefer *string, _ ...gen.RequestEditorFn) (*http.Response, error) {
		params := &gen.ReissueReceiptParams{IdempotencyKey: key, Prefer: prefer}
		if req == nil {
			return c.gen.ReissueReceiptWithBody(ctx, id, params, "application/json", nil, dropContentType)
		}
		var body gen.ReissueReceiptJSONBody
		if err := from(&body, *req); err != nil {
			if lerr := localBodyError(err); lerr != err {
				return nil, lerr
			}
			return nil, invalid("no se pudo armar el cuerpo de la re-emisión")
		}
		return c.gen.ReissueReceipt(ctx, id, params, gen.ReissueReceiptJSONRequestBody(body))
	})
}

func (c *Client) initServices() {
	c.Receipts = &ReceiptsService{c}
	c.Invoices = &InvoicesService{c}
	c.CreditNotes = &CreditNotesService{c}
	c.DebitNotes = &DebitNotesService{c}
	c.Withholdings = &WithholdingsService{c}
	c.DeliveryGuides = &DeliveryGuidesService{c}
	c.PurchaseSettlements = &PurchaseSettlementsService{c}
	c.Issuers = &IssuersService{c}
	c.Account = &AccountService{c}
	c.WebhookEndpoints = &WebhookEndpointsService{c}
	c.Catalogs = &CatalogsService{c}
	c.Identifications = &IdentificationsService{c}
	c.SRI = &SRIService{c}
	c.License = &LicenseService{c}
	c.Usage = &UsageService{c}
	c.Status = &StatusService{c}
	c.Events = &EventsService{c}
}

func boolPtr(b bool) *bool { return &b }
