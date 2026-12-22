package eidos

import (
	"github.com/marrolabs/eidos-sdk/go/internal/gen"
)

// ReceiptListParams filters a listing of receipts. Zero values are left out:
// an empty Type or Status and a zero Date (Date{}, which IsZero) are unset.
// CreatedFrom and CreatedTo are days of Ecuador, both inclusive. A Type or
// Status this version does not know is sent as given; Eidos answers it with
// ErrValidationFailed.
type ReceiptListParams struct {
	Type                   ReceiptType
	Status                 ReceiptStatus
	IssuerID, Reference    string
	CreatedFrom, CreatedTo Date
	NeedsAttention         *bool
	Limit                  int
	StartingAfter          string
}

// toGen builds the generated query. A nil receiver is an empty query.
func (p *ReceiptListParams) toGen() (*gen.ListReceiptsParams, error) {
	out := &gen.ListReceiptsParams{}
	if p == nil {
		return out, nil
	}
	if p.Type != "" {
		out.Type = &p.Type
	}
	if p.Status != "" {
		out.Status = &p.Status
	}
	out.CreatedFrom = optDate(p.CreatedFrom)
	out.CreatedTo = optDate(p.CreatedTo)
	out.IssuerID = optString(p.IssuerID)
	out.Reference = optString(p.Reference)
	out.StartingAfter = optString(p.StartingAfter)
	if p.NeedsAttention != nil {
		v := gen.ListReceiptsParamsNeedsAttention("false")
		if *p.NeedsAttention {
			v = "true"
		}
		out.NeedsAttention = &v
	}
	if err := checkLimit(p.Limit); err != nil {
		return nil, err
	}
	if p.Limit > 0 {
		l := int64(p.Limit)
		out.Limit = &l
	}
	return out, nil
}

// optDate returns nil for the zero Date, which is no date.
func optDate(d Date) *Date {
	if d.IsZero() {
		return nil
	}
	return &d
}

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// IssuerListParams pages a listing of issuers. Zero values are left out.
type IssuerListParams struct {
	Limit         int
	StartingAfter string
}

// toGen builds the generated query. A nil receiver is an empty query.
func (p *IssuerListParams) toGen() (*gen.ListIssuersParams, error) {
	out := &gen.ListIssuersParams{}
	if p == nil {
		return out, nil
	}
	if err := checkLimit(p.Limit); err != nil {
		return nil, err
	}
	if p.Limit > 0 {
		l := int64(p.Limit)
		out.Limit = &l
	}
	out.StartingAfter = optString(p.StartingAfter)
	return out, nil
}

// EventListParams filters and pages a listing of events, newest first. Zero
// values are left out.
type EventListParams struct {
	Type          string
	Limit         int
	StartingAfter string
}

// EventIterateParams filters a walk over events by sequence. A zero Limit is 100.
type EventIterateParams struct {
	Type  string
	Limit int
}

// maxPageLimit is the published maximum of every `limit` query parameter.
const maxPageLimit = 100

// checkLimit validates a listing Limit locally: 0 is unset, otherwise 1..100.
func checkLimit(n int) error {
	if n < 0 || n > maxPageLimit {
		return invalid("limit debe estar entre 1 y %d (0 lo deja sin fijar)", maxPageLimit)
	}
	return nil
}
