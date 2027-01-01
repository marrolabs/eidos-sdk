package eidos

import (
	"context"
	"iter"
	"mime"
	"net/http"
	"strings"

	"github.com/marrolabs/eidos-sdk/go/internal/gen"
)

// ReceiptsService reads and manages issued receipts.
type ReceiptsService struct{ c *Client }

// readCall runs a read-class call and decodes its 200 JSON answer.
func readCall[T any](ctx context.Context, call func(ctx context.Context) (*http.Response, error)) (*T, error) {
	p := callPolicy{class: classRead}
	resp, err := call(withPolicy(ctx, p))
	if err != nil {
		return nil, err
	}
	return decodeJSON[T](resp, p, http.StatusOK)
}

// Get returns one receipt.
func (s *ReceiptsService) Get(ctx context.Context, id string) (*Receipt, error) {
	if err := pathID("id", id); err != nil {
		return nil, err
	}
	return readCall[Receipt](ctx, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.GetReceipt(ctx, id)
	})
}

// List returns one page of receipts, newest first, filtered by p (nil for none).
func (s *ReceiptsService) List(ctx context.Context, p *ReceiptListParams) (*Page[Receipt], error) {
	params, err := p.toGen()
	if err != nil {
		return nil, err
	}
	l, err := readCall[gen.ReceiptList](ctx, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.ListReceipts(ctx, params)
	})
	if err != nil {
		return nil, err
	}
	return &Page[Receipt]{Data: l.Data, HasMore: l.HasMore}, nil
}

// All iterates over every receipt that matches p, fetching pages as needed. A
// StartingAfter in p is where the walk begins.
func (s *ReceiptsService) All(ctx context.Context, p *ReceiptListParams) iter.Seq2[Receipt, error] {
	var q ReceiptListParams
	if p != nil {
		q = *p
	}
	return paginate(ctx, q.StartingAfter, func(ctx context.Context, after string) (*Page[Receipt], error) {
		q.StartingAfter = after
		return s.List(ctx, &q)
	}, func(r Receipt) string { return r.ID })
}

// FindByReference returns the receipt of the issuer with that exact reference, and
// whether there is one (a listed receipt with another issuer or reference is not
// one). Use it to learn what happened to an issuance whose answer
// was lost.
func (s *ReceiptsService) FindByReference(ctx context.Context, issuerID, reference string) (*Receipt, bool, error) {
	if issuerID == "" || reference == "" {
		return nil, false, invalid("el emisor y la referencia son obligatorios")
	}
	page, err := s.List(ctx, &ReceiptListParams{IssuerID: issuerID, Reference: reference, Limit: 1})
	if err != nil {
		return nil, false, err
	}
	if len(page.Data) == 0 {
		return nil, false, nil
	}
	// Only a receipt that matches what was asked counts as found, whatever the
	// server's filter did.
	r := &page.Data[0]
	if r.IssuerID != issuerID || r.Reference == nil || *r.Reference != reference {
		return nil, false, nil
	}
	return r, true, nil
}

// Email queues the receipt's email, to req.To or the buyer's address. It is not
// repeated after a network failure: the first attempt may have been accepted.
func (s *ReceiptsService) Email(ctx context.Context, id string, req EmailRequest) (*EmailAccepted, error) {
	if err := pathID("id", id); err != nil {
		return nil, err
	}
	p := callPolicy{class: classUnsafe}
	resp, err := s.c.gen.EmailReceipt(withPolicy(ctx, p), id, req)
	if err != nil {
		return nil, err
	}
	return decodeJSON[EmailAccepted](resp, p, http.StatusAccepted)
}

// Reissue re-issues a rejected receipt as it was stored, with no body. Give
// opts.IdempotencyKey to repeat it safely; nil opts generate one for the call.
func (s *ReceiptsService) Reissue(ctx context.Context, id string, opts *IssueOptions) (*Receipt, error) {
	if err := pathID("id", id); err != nil {
		return nil, err
	}
	return reissueReceipt[struct{}](ctx, s.c, id, nil, nil, opts)
}

// Requeue puts a receipt that needs attention back in the queue. It is not
// repeated after a network failure.
func (s *ReceiptsService) Requeue(ctx context.Context, id string) (*Receipt, error) {
	if err := pathID("id", id); err != nil {
		return nil, err
	}
	p := callPolicy{class: classUnsafe}
	resp, err := s.c.gen.RequeueReceipt(withPolicy(ctx, p), id)
	if err != nil {
		return nil, err
	}
	return decodeJSON[Receipt](resp, p, http.StatusAccepted)
}

// Cancel cancels a receipt that Eidos is not sending to the SRI, so that it is
// not sent afterwards. It returns the receipt, rejected and with CancelledAt,
// which can be corrected and re-issued with Reissue. A receipt that can no
// longer be cancelled gives ErrInvalidState, and Member("reason") of the *Error
// says why: sending, sent, authorized or rejected.
//
// Repeating it is harmless (the API says so), so it is repeated after a
// transient failure like a read: a cancellation whose answer was lost is not
// left unknown while the receipt may be on its way to the SRI.
func (s *ReceiptsService) Cancel(ctx context.Context, id string) (*Receipt, error) {
	if err := pathID("id", id); err != nil {
		return nil, err
	}
	return readCall[Receipt](ctx, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.CancelReceipt(ctx, id)
	})
}

// XML returns the receipt's signed XML.
func (s *ReceiptsService) XML(ctx context.Context, id string) ([]byte, error) {
	if err := pathID("id", id); err != nil {
		return nil, err
	}
	return download(ctx, "application/xml", func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.GetReceiptXML(ctx, id)
	})
}

// RIDE returns the receipt's printable PDF.
func (s *ReceiptsService) RIDE(ctx context.Context, id string) ([]byte, error) {
	if err := pathID("id", id); err != nil {
		return nil, err
	}
	return download(ctx, "application/pdf", func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.GetReceiptRIDE(ctx, id)
	})
}

// Events returns the receipt's timeline, oldest first.
func (s *ReceiptsService) Events(ctx context.Context, id string) (*ReceiptEventList, error) {
	if err := pathID("id", id); err != nil {
		return nil, err
	}
	return readCall[ReceiptEventList](ctx, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.ListReceiptEvents(ctx, id)
	})
}

// download reads a 200 answer of the given media type.
func download(ctx context.Context, mediaType string, call func(ctx context.Context) (*http.Response, error)) ([]byte, error) {
	p := callPolicy{class: classRead}
	resp, err := call(withPolicy(ctx, p))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	fail := &DecodeError{Status: resp.StatusCode, RequestID: headerRequestID(resp.Header)}
	got, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || !strings.EqualFold(got, mediaType) {
		return nil, fail
	}
	body, truncated, err := readBody(resp, maxResponseBytes)
	if err != nil {
		return nil, newConnectionError(err, "")
	}
	if truncated {
		return nil, fail
	}
	return body, nil
}
