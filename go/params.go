package eidos

import (
	"time"

	"github.com/marrolabs/eidos-sdk/go/internal/gen"
)

// ReceiptListParams filters a listing of receipts. Zero values are left out.
type ReceiptListParams struct {
	Type, Status, IssuerID, Reference string
	CreatedFrom, CreatedTo            string
	NeedsAttention                    *bool
	Limit                             int
	StartingAfter                     string
}

// toGen builds the generated query. A nil receiver is an empty query.
func (p *ReceiptListParams) toGen() (*gen.ListReceiptsParams, error) {
	out := &gen.ListReceiptsParams{}
	if p == nil {
		return out, nil
	}
	if p.Type != "" {
		v := gen.ListReceiptsParamsType(p.Type)
		out.Type = &v
	}
	if p.Status != "" {
		v := gen.ListReceiptsParamsStatus(p.Status)
		out.Status = &v
	}
	out.IssuerID = optString(p.IssuerID)
	out.Reference = optString(p.Reference)
	out.StartingAfter = optString(p.StartingAfter)
	for _, d := range []struct {
		name string
		in   string
		to   **Date
	}{{"created_from", p.CreatedFrom, &out.CreatedFrom}, {"created_to", p.CreatedTo, &out.CreatedTo}} {
		if d.in == "" {
			continue
		}
		t, err := time.Parse("2006-01-02", d.in)
		if err != nil {
			return nil, invalid("%s debe ser una fecha AAAA-MM-DD", d.name)
		}
		*d.to = &Date{Time: t}
	}
	if p.NeedsAttention != nil {
		v := gen.ListReceiptsParamsNeedsAttention("false")
		if *p.NeedsAttention {
			v = "true"
		}
		out.NeedsAttention = &v
	}
	if p.Limit < 0 {
		return nil, invalid("limit no puede ser negativo")
	}
	if p.Limit > 0 {
		l := int64(p.Limit)
		out.Limit = &l
	}
	return out, nil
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
	if p.Limit < 0 {
		return nil, invalid("limit no puede ser negativo")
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
