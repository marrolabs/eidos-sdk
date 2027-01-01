package fakeapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"sort"
	"sync"
)

// ServiceStatus is a valid body for get-status.
func ServiceStatus() map[string]any {
	return map[string]any{
		"environment": "pruebas",
		"eidos":       map[string]any{"signing": "operational"},
		"sri":         map[string]any{"reception": "operational", "authorization": "operational", "known": true},
		"queued":      0,
	}
}

const (
	idAlphabet     = "0123456789abcdefghjkmnpqrstvwxyz"
	base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var (
	idMu   sync.Mutex
	idSeen = map[string]bool{}
)

// ID returns a fresh identifier with the contract's shape: the prefix, "_", a
// first character in 0-3 and 25 more of the lowercase Crockford alphabet. An
// upload link ("eup") has the shape Eidos issues instead: 43 base62 characters.
func ID(prefix string) string {
	idMu.Lock()
	defer idMu.Unlock()
	alphabet, size := idAlphabet, 26
	if prefix == "eup" {
		alphabet, size = base62Alphabet, 43
	}
	for {
		b := make([]byte, size)
		for i := range b {
			n := int64(len(alphabet))
			if i == 0 && prefix != "eup" {
				n = 4
			}
			v, err := rand.Int(rand.Reader, big.NewInt(n))
			if err != nil {
				panic("fakeapi: " + err.Error())
			}
			b[i] = alphabet[v.Int64()]
		}
		id := prefix + "_" + string(b)
		if !idSeen[id] {
			idSeen[id] = true
			return id
		}
	}
}

// InvoiceRequest is a valid body for issue-invoice and preview-invoice.
func InvoiceRequest() map[string]any {
	return map[string]any{
		"issuer_id":      ID("iss"),
		"emission_point": map[string]any{"establishment": "001", "point": "001"},
		"buyer":          map[string]any{"id_type": "final_consumer", "id": "9999999999999", "name": "CONSUMIDOR FINAL"},
		"items":          []any{map[string]any{"description": "Servicio", "quantity": "1.000000", "unit_price": "1.00"}},
		"payments":       []any{map[string]any{"method": "20", "amount": "1.00"}},
	}
}

// Receipt is a valid pending invoice, the body of a successful issuance.
func Receipt() map[string]any {
	id := ID("rcp")
	return map[string]any{
		"id": id, "type": "invoice", "mode": "test", "environment": "pruebas", "status": "pending",
		"needs_attention": false, "number": "001-001-000000001", "access_key": nil, "issue_date": nil,
		"issuer_id": ID("iss"),
		"buyer":     map[string]any{"id_type": "final_consumer", "id": "9999999999999", "name": "CONSUMIDOR FINAL"},
		"totals": map[string]any{
			"subtotal_0": "1.00", "subtotal_15": "0.00", "subtotal": "1.00", "vat": []any{}, "discount": "0.00",
			"iva": "0.00", "other_taxes": []any{}, "ice": "0.00", "irbpnr": "0.00", "tip": "0.00", "total": "1.00",
		},
		"authorization": nil, "wait": nil, "attention": nil, "sri_messages": []any{}, "reissue": nil,
		"reference": nil, "metadata": map[string]any{},
		"links": map[string]any{
			"self": "/v1/receipts/" + id, "xml": "/v1/receipts/" + id + "/xml",
			"ride": "/v1/receipts/" + id + "/ride", "events": "/v1/receipts/" + id + "/events",
		},
		"created_at":  "2026-12-01T10:00:00-05:00",
		"credit_note": nil, "withholding": nil, "email": nil, "debit_note": nil,
	}
}

// CancelledReceipt is a valid body for cancel-receipt: rejected, with the time
// of the cancellation.
func CancelledReceipt() map[string]any {
	r := Receipt()
	r["status"], r["cancelled_at"] = "rejected", "2026-12-01T10:05:00-05:00"
	return r
}

// EmailAccepted is a valid body for email-receipt.
func EmailAccepted() map[string]any {
	return map[string]any{"status": "pending", "to": "cliente@example.com"}
}

// IssuerCertificate is a valid body for upload-certificate.
func IssuerCertificate() map[string]any { return map[string]any{"configured": true} }

// ReceiptPreview is a valid dry-run answer for an invoice.
func ReceiptPreview() map[string]any {
	r := Receipt()
	return map[string]any{
		"dry_run": true, "type": "invoice", "mode": "test", "environment": "pruebas", "issue_date": "2026-12-01",
		"issuer_id": ID("iss"), "buyer": r["buyer"], "totals": r["totals"], "additional_fields": []any{},
		"reference": nil, "metadata": map[string]any{}, "credit_note": nil, "withholding": nil, "debit_note": nil,
	}
}

// EmissionPoint is a valid body for create-emission-point and update-emission-point.
func EmissionPoint() map[string]any {
	return map[string]any{
		"id": ID("ept"), "establishment": "001", "point": "001", "active": true,
		"next_numbers": map[string]any{
			"invoice": 1, "purchase_settlement": 1, "credit_note": 1, "withholding": 1, "debit_note": 1, "delivery_guide": 1,
		},
	}
}

// Issuer is a valid body for get-issuer, create-issuer and update-issuer.
func Issuer() map[string]any {
	return map[string]any{
		"id": ID("iss"), "ruc": "1790000002001", "business_name": "Empresa de Prueba S.A.", "trade_name": "",
		"main_address": "Calle 1", "establishment_address": "Calle 1", "keeps_accounting": false,
		"special_taxpayer_number": "", "withholding_agent_resolution": "", "reply_to_email": "",
		"has_logo": false, "active": true, "certificate": IssuerCertificate(), "smtp_source": "none",
		"production_enabled": false, "production_valid_until": nil,
		"emission_points": []any{EmissionPoint()}, "created_at": "2026-12-01T10:00:00-05:00",
	}
}

// IssuerList is a valid body for list-issuers.
func IssuerList(hasMore bool, issuers ...map[string]any) map[string]any {
	data := make([]any, len(issuers))
	for i, v := range issuers {
		data[i] = v
	}
	return map[string]any{"data": data, "has_more": hasMore}
}

// CertificateUpload is a valid body for create-certificate-upload. The link is built
// on base (the fake's URL) so the SDK's guard accepts it.
func CertificateUpload(base, token string) map[string]any {
	return map[string]any{"upload_url": base + "/v1/certificate-uploads/" + token, "expires_at": "2026-12-01T10:05:00-05:00"}
}

func emissionPoint() map[string]any { return map[string]any{"establishment": "001", "point": "001"} }

// CreditNoteRequest is a valid body for issue-credit-note.
func CreditNoteRequest() map[string]any {
	return map[string]any{"issuer_id": ID("iss"), "emission_point": emissionPoint(), "reason": "Devolución"}
}

// DebitNoteRequest is a valid body for issue-debit-note.
func DebitNoteRequest() map[string]any {
	return map[string]any{
		"issuer_id": ID("iss"), "emission_point": emissionPoint(),
		"reasons":  []any{map[string]any{"reason": "Intereses", "amount": "1.00"}},
		"payments": []any{map[string]any{"method": "20", "amount": "1.00"}},
	}
}

// WithholdingRequest is a valid body for issue-withholding.
func WithholdingRequest() map[string]any {
	return map[string]any{
		"issuer_id": ID("iss"), "emission_point": emissionPoint(), "fiscal_period": "12/2026",
		"supplier": map[string]any{"id_type": "ruc", "id": "1790000002001", "name": "Empresa de Prueba S.A."},
	}
}

// DeliveryGuideRequest is a valid body for issue-delivery-guide.
func DeliveryGuideRequest() map[string]any {
	return map[string]any{
		"issuer_id": ID("iss"), "emission_point": emissionPoint(),
		"carrier": map[string]any{"id_type": "ruc", "id": "1790000002001", "name": "Empresa de Prueba S.A."},
		"plate":   "ABC-1234", "origin": "Latacunga", "transport_start": "2026-12-02", "transport_end": "2026-12-03",
		"recipients": []any{map[string]any{
			"id": "9999999999999", "name": "CONSUMIDOR FINAL", "address": "Latacunga", "reason": "Venta",
			"items": []any{map[string]any{"description": "Servicio", "quantity": "1.000000"}},
		}},
	}
}

// PurchaseSettlementRequest is a valid body for issue-purchase-settlement.
func PurchaseSettlementRequest() map[string]any {
	return map[string]any{
		"issuer_id": ID("iss"), "emission_point": emissionPoint(),
		"supplier": map[string]any{"id_type": "ruc", "id": "1790000002001", "name": "Empresa de Prueba S.A."},
		"items":    []any{map[string]any{"description": "Servicio", "quantity": "1.000000", "unit_price": "1.00"}},
		"payments": []any{map[string]any{"method": "20", "amount": "1.00"}},
	}
}

// ReceiptList is a valid body for list-receipts.
func ReceiptList(hasMore bool, receipts ...map[string]any) map[string]any {
	data := make([]any, len(receipts))
	for i, r := range receipts {
		data[i] = r
	}
	return map[string]any{"data": data, "has_more": hasMore}
}

// ReceiptEventList is a valid body for list-receipt-events.
func ReceiptEventList() map[string]any {
	return map[string]any{"data": []any{
		map[string]any{"created_at": "2026-12-01T10:00:00-05:00", "outcome": "ok", "step": "accepted"},
		map[string]any{"created_at": "2026-12-01T10:00:05-05:00", "outcome": "ok", "step": "built", "detail": map[string]any{"attempt": 1}},
	}}
}

// SMTPSettings is a valid body for get-smtp-* and put-smtp-*; an empty issuerID
// is the account-level configuration.
func SMTPSettings(issuerID string) map[string]any {
	scope, issuer := "account", any(nil)
	if issuerID != "" {
		scope, issuer = "issuer", issuerID
	}
	return map[string]any{
		"scope": scope, "issuer_id": issuer, "mode": "test", "host": "smtp.example.com", "port": 587,
		"security": "starttls", "username": "usuario@example.com", "auth": "password", "provider": nil,
		"tenant": nil, "client_id": nil, "password_set": true, "client_secret_set": false,
		"refresh_token_set": false, "from_email": "facturas@example.com", "from_name": "Empresa de Prueba S.A.",
		"created_at": "2026-12-01T10:00:00-05:00", "updated_at": "2026-12-01T10:00:00-05:00",
		"last_test":     map[string]any{"status": "sent", "reason": nil, "requested_at": "2026-12-01T10:01:00-05:00", "finished_at": "2026-12-01T10:01:02-05:00"},
		"paused_at":     nil,
		"paused_reason": nil,
	}
}

// SMTPTestAccepted is a valid body for test-smtp-*.
func SMTPTestAccepted() map[string]any { return map[string]any{"status": "pending"} }

// EmailTemplate is a valid body for get-email-template-* and put-email-template-*;
// an empty issuerID is the account-level template.
func EmailTemplate(issuerID string) map[string]any {
	scope, issuer := "account", any(nil)
	if issuerID != "" {
		scope, issuer = "issuer", issuerID
	}
	return map[string]any{
		"scope": scope, "issuer_id": issuer, "mode": "test", "subject": "Su {{document_type}} {{number}}",
		"body": "Hola {{buyer_name}}", "created_at": "2026-12-01T10:00:00-05:00", "updated_at": "2026-12-01T10:00:00-05:00",
		"preview": map[string]any{"subject": "Su Factura 001-001-000000001", "text": "Hola Cliente", "html": "<p>Hola Cliente</p>"},
	}
}

// WebhookEndpoint is a valid body for the elements of list-webhook-endpoints.
func WebhookEndpoint() map[string]any {
	return map[string]any{
		"id": ID("whe"), "url": "https://example.com/hooks/eidos", "events": []any{"receipt.authorized"},
		"mode": "test", "active": true, "created_at": "2026-12-01T10:00:00-05:00",
	}
}

// WebhookEndpointList is a valid body for list-webhook-endpoints.
func WebhookEndpointList(endpoints ...map[string]any) map[string]any {
	data := make([]any, len(endpoints))
	for i, e := range endpoints {
		data[i] = e
	}
	return map[string]any{"data": data}
}

// WebhookEndpointCreated is a valid body for create-webhook-endpoint. Its signing
// value is random and built from parts, so no literal with that shape is in the repo.
func WebhookEndpointCreated() map[string]any {
	e := WebhookEndpoint()
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic("fakeapi: " + err.Error())
	}
	e["secret"] = "whsec" + "_" + hex.EncodeToString(b)
	return e
}

// WebhookDelivery is a valid body for the deliveries of a webhook endpoint.
func WebhookDelivery() map[string]any {
	return map[string]any{
		"id": ID("whd"), "event_id": ID("evt"), "event_type": "receipt.authorized", "endpoint_id": ID("whe"),
		"status": "delivered", "attempts": 1, "max_attempts": 8, "last_status_code": 200, "last_error": "",
		"attempt_log":     []any{map[string]any{"at": "2026-12-01T10:00:01-05:00", "status_code": 200, "error": "", "duration_ms": 12}},
		"next_attempt_at": nil, "delivered_at": "2026-12-01T10:00:01-05:00", "created_at": "2026-12-01T10:00:00-05:00",
	}
}

// WebhookDeliveryList is a valid body for list-webhook-deliveries.
func WebhookDeliveryList(hasMore bool, deliveries ...map[string]any) map[string]any {
	data := make([]any, len(deliveries))
	for i, d := range deliveries {
		data[i] = d
	}
	return map[string]any{"data": data, "has_more": hasMore}
}

// CatalogList is a valid body for the code/name catalogs.
func CatalogList() map[string]any {
	return map[string]any{"data": []any{
		map[string]any{"code": "EC", "name": "Ecuador"},
		map[string]any{"code": "CO", "name": "Colombia"},
	}}
}

// TaxRateList is a valid body for list-tax-rates.
func TaxRateList() map[string]any {
	return map[string]any{"data": []any{
		map[string]any{"code": "0", "rate": 0, "name": "IVA 0%"},
		map[string]any{"code": "4", "rate": 15, "name": "IVA 15%"},
	}}
}

// WithholdingCatalog is a valid body for list-withholding-codes.
func WithholdingCatalog() map[string]any {
	return map[string]any{
		"renta": []any{map[string]any{"code": "303", "concept": "Honorarios profesionales", "percentages": []any{"10.00"}, "range": false, "any": false}},
		"iva":   []any{map[string]any{"code": "1", "percentage": "30.00"}},
	}
}

// IdentificationResult is a valid body for validate-identification.
func IdentificationResult(valid bool) map[string]any {
	if valid {
		return map[string]any{"valid": true}
	}
	return map[string]any{"valid": false, "code": "party_ruc_invalid"}
}

// SRIAuthorizationLookup is a valid body for get-sri-authorization.
func SRIAuthorizationLookup(accessKey string) map[string]any {
	return map[string]any{
		"access_key":    accessKey,
		"status":        "authorized",
		"authorization": map[string]any{"number": accessKey, "date": "2026-11-20T10:00:00-05:00"},
		"sri_messages":  []any{},
	}
}

// License is a valid body for get-license.
func License() map[string]any {
	return map[string]any{
		"tier": "trial", "status": "active", "live_emission_allowed": false,
		"starts_at": nil, "expires_at": nil, "last_day": nil, "grace_ends_at": nil,
		"issuers": map[string]any{"maximum": 1, "current": 1},
		"usage":   nil, "renewal": nil,
	}
}

// Usage is a valid body for get-usage.
func Usage(month string) map[string]any {
	return map[string]any{
		"month": month, "environment": "pruebas",
		"data": []any{map[string]any{"type": "invoice", "issued": 3, "authorized": 2}},
	}
}

// EventTypes lists the event types of the contract's webhooks section, sorted.
func EventTypes() []string {
	var doc struct {
		Webhooks map[string]json.RawMessage `json:"webhooks"`
	}
	if err := json.Unmarshal(specJSON, &doc); err != nil {
		panic("fakeapi: " + err.Error())
	}
	types := make([]string, 0, len(doc.Webhooks))
	for t := range doc.Webhooks {
		types = append(types, t)
	}
	sort.Strings(types)
	return types
}

// Event is a valid event of the given type (the example of the contract's
// webhooks section) with a fresh id. It panics for a type the contract lacks.
func Event(eventType string) map[string]any {
	var doc struct {
		Webhooks map[string]struct {
			Post struct {
				RequestBody struct {
					Content map[string]struct {
						Example map[string]any `json:"example"`
					} `json:"content"`
				} `json:"requestBody"`
			} `json:"post"`
		} `json:"webhooks"`
	}
	if err := json.Unmarshal(specJSON, &doc); err != nil {
		panic("fakeapi: " + err.Error())
	}
	w, ok := doc.Webhooks[eventType]
	if !ok {
		panic("fakeapi: the contract has no event " + eventType)
	}
	ev := w.Post.RequestBody.Content["application/json"].Example
	if ev == nil {
		panic("fakeapi: the contract has no example for " + eventType)
	}
	ev["id"] = ID("evt")
	return ev
}

// EventList is a valid body for list-events.
func EventList(hasMore bool, events ...map[string]any) map[string]any {
	data := make([]any, len(events))
	for i, e := range events {
		data[i] = e
	}
	return map[string]any{"data": data, "has_more": hasMore}
}
