package fakeapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingTB collects the Errorf calls of the fake instead of failing the test.
type recordingTB struct {
	testing.TB
	mu   sync.Mutex
	errs []string
}

func (r *recordingTB) Errorf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.errs = append(r.errs, strings.TrimSpace(sprintf(format, args...)))
}

func (r *recordingTB) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.errs...)
}

func sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }

func bearer() string { return "Bearer " + strings.Repeat("a", 12) }

func do(t *testing.T, method, url, body string, h map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	require.NoError(t, err)
	for k, v := range h {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func invoiceBody(quantity any) string {
	b, _ := json.Marshal(map[string]any{
		"issuer_id":      ID("iss"),
		"emission_point": map[string]any{"establishment": "001", "point": "001"},
		"buyer":          map[string]any{"id_type": "final_consumer", "id": "9999999999999", "name": "CONSUMIDOR FINAL"},
		"items":          []any{map[string]any{"description": "Servicio", "quantity": quantity, "unit_price": "1.00"}},
		"payments":       []any{map[string]any{"method": "20", "amount": "1.00"}},
	})
	return string(b)
}

func TestRejectsARequestOutsideTheContract(t *testing.T) {
	cases := map[string]func(base string) *http.Response{
		"unknown route": func(base string) *http.Response {
			return do(t, "GET", base+"/v1/nope", "", map[string]string{"Authorization": bearer()})
		},
		"number where text goes": func(base string) *http.Response {
			return do(t, "POST", base+"/v1/invoices", invoiceBody(3), map[string]string{
				"Authorization": bearer(), "Idempotency-Key": "k1", "Content-Type": "application/json"})
		},
		"missing Authorization": func(base string) *http.Response {
			return do(t, "GET", base+"/v1/status", "", nil)
		},
		"exponent decimal": func(base string) *http.Response {
			return do(t, "POST", base+"/v1/invoices", invoiceBody("1e3"), map[string]string{
				"Authorization": bearer(), "Idempotency-Key": "k1", "Content-Type": "application/json"})
		},
	}
	want := map[string]string{
		"unknown route":          "not found",
		"number where text goes": "quantity",
		"missing Authorization":  "Authorization",
		"exponent decimal":       "not valid decimal",
	}
	for name, call := range cases {
		t.Run(name, func(t *testing.T) {
			rec := &recordingTB{TB: t}
			s := New(rec)
			resp := call(s.URL())
			assert.Equal(t, 599, resp.StatusCode)
			require.Len(t, rec.all(), 1)
			assert.Contains(t, rec.all()[0], want[name])
		})
	}
}

func TestValidatesCannedResponses(t *testing.T) {
	rec := &recordingTB{TB: t}
	s := New(rec)
	s.Respond("get-status", JSON(200, map[string]any{"environment": "mars"}), Raw(200, "application/json", []byte(`{"environment":"mars"}`), nil))
	h := map[string]string{"Authorization": bearer()}
	do(t, "GET", s.URL()+"/v1/status", "", h)
	require.Len(t, rec.all(), 1)
	assert.Contains(t, rec.all()[0], "response outside the contract")

	do(t, "GET", s.URL()+"/v1/status", "", h)
	assert.Len(t, rec.all(), 1, "Raw is not validated")
}

func TestExhaustedQueueIsReported(t *testing.T) {
	rec := &recordingTB{TB: t}
	s := New(rec)
	resp := do(t, "GET", s.URL()+"/v1/status", "", map[string]string{"Authorization": bearer()})
	assert.Equal(t, 599, resp.StatusCode)
	require.Len(t, rec.all(), 1)
	assert.Contains(t, rec.all()[0], "nothing queued")
}

func TestRecordsOperations(t *testing.T) {
	s := New(t)
	s.Respond("get-status", JSON(200, ServiceStatus()), Problem(401, "invalid_api_key", nil))
	h := map[string]string{"Authorization": bearer()}
	r1 := do(t, "GET", s.URL()+"/v1/status?x=1", "", h)
	r2 := do(t, "GET", s.URL()+"/v1/status", "", h)
	assert.Equal(t, "req_fake1", r1.Header.Get("Eidos-Request-Id"))
	assert.Equal(t, "req_fake2", r2.Header.Get("Eidos-Request-Id"))
	assert.Equal(t, 401, r2.StatusCode)
	var p map[string]any
	b, _ := io.ReadAll(r2.Body)
	require.NoError(t, json.Unmarshal(b, &p))
	assert.Equal(t, "req_fake2", p["request_id"])
	assert.Equal(t, "https://api.eidos.marrolabs.com/errors/invalid_api_key", p["type"])
	assert.NotEqual(t, "invalid_api_key", p["title"])

	assert.Equal(t, []string{"get-status", "get-status"}, s.Operations())
	reqs := s.Requests("get-status")
	require.Len(t, reqs, 2)
	assert.Equal(t, "GET", reqs[0].Method)
	assert.Equal(t, "/v1/status", reqs[0].Path)
	assert.Equal(t, "1", reqs[0].Query.Get("x"))
	assert.Equal(t, bearer(), reqs[0].Header.Get("Authorization"))
	assert.True(t, bytes.Equal(nil, reqs[0].Body) || len(reqs[0].Body) == 0)
}

func TestRecordsTheBody(t *testing.T) {
	s := New(t)
	s.Respond("issue-invoice", Raw(500, "application/json", []byte(`{}`), nil))
	body := invoiceBody("1.000000")
	do(t, "POST", s.URL()+"/v1/invoices", body, map[string]string{"Authorization": bearer(), "Idempotency-Key": "k1", "Content-Type": "application/json"})
	require.Len(t, s.Requests("issue-invoice"), 1)
	assert.JSONEq(t, body, string(s.Requests("issue-invoice")[0].Body))
}

func TestHangupClosesTheConnection(t *testing.T) {
	s := New(t)
	s.Respond("get-status", Hangup())
	req, _ := http.NewRequest("GET", s.URL()+"/v1/status", nil)
	req.Header.Set("Authorization", bearer())
	_, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	assert.Error(t, err)
}

func TestDelay(t *testing.T) {
	s := New(t)
	s.Respond("get-status", Delay(150*time.Millisecond, JSON(200, ServiceStatus())))
	start := time.Now()
	resp := do(t, "GET", s.URL()+"/v1/status", "", map[string]string{"Authorization": bearer()})
	assert.Equal(t, 200, resp.StatusCode)
	assert.GreaterOrEqual(t, time.Since(start), 150*time.Millisecond)
}

func TestFixturesValidate(t *testing.T) {
	s := New(t) // an invalid fixture makes the fake report it
	s.Respond("get-status", JSON(200, ServiceStatus()))
	resp := do(t, "GET", s.URL()+"/v1/status", "", map[string]string{"Authorization": bearer()})
	assert.Equal(t, 200, resp.StatusCode)
}

func TestBodyFixturesValidate(t *testing.T) {
	s := New(t)
	s.Respond("issue-invoice", JSON(201, Receipt()), JSON(200, ReceiptPreview()))
	for _, op := range []string{"issue-credit-note", "issue-debit-note", "issue-withholding", "issue-delivery-guide", "issue-purchase-settlement"} {
		s.Respond(op, JSON(201, Receipt()))
	}
	s.Respond("email-receipt", JSON(202, EmailAccepted()))
	s.Respond("list-receipts", JSON(200, ReceiptList(true, Receipt())))
	s.Respond("list-receipt-events", JSON(200, ReceiptEventList()))
	s.Respond("upload-certificate", JSON(200, IssuerCertificate()))
	s.Respond("list-issuers", JSON(200, IssuerList(true, Issuer())))
	s.Respond("get-issuer", JSON(200, Issuer()))
	s.Respond("create-emission-point", JSON(201, EmissionPoint()))
	s.Respond("get-smtp-issuer", JSON(200, SMTPSettings(ID("iss"))))
	s.Respond("get-smtp-account", JSON(200, SMTPSettings("")))
	s.Respond("test-smtp-account", JSON(202, SMTPTestAccepted()))
	s.Respond("get-email-template-issuer", JSON(200, EmailTemplate(ID("iss"))))
	s.Respond("get-email-template-account", JSON(200, EmailTemplate("")))
	s.Respond("list-webhook-endpoints", JSON(200, WebhookEndpointList(WebhookEndpoint())))
	s.Respond("create-webhook-endpoint", JSON(201, WebhookEndpointCreated()))
	s.Respond("list-webhook-deliveries", JSON(200, WebhookDeliveryList(true, WebhookDelivery())))
	s.Respond("test-webhook-endpoint", JSON(202, WebhookDelivery()))
	s.Respond("create-certificate-upload", JSON(201, CertificateUpload(s.URL(), ID("eup"))))
	for op, body := range map[string]map[string]any{
		"list-countries": CatalogList(), "list-identification-types": CatalogList(), "list-payment-methods": CatalogList(),
		"list-tax-rates": TaxRateList(), "list-withholding-codes": WithholdingCatalog(), "get-license": License(),
		"get-usage": Usage("2026-11"), "get-sri-authorization": SRIAuthorizationLookup(strings.Repeat("1", 49)),
	} {
		s.Respond(op, JSON(200, body))
	}
	s.Respond("validate-identification", JSON(200, IdentificationResult(true)), JSON(200, IdentificationResult(false)))
	b, err := json.Marshal(InvoiceRequest())
	require.NoError(t, err)
	h := map[string]string{"Authorization": bearer(), "Idempotency-Key": "k1", "Content-Type": "application/json"}
	assert.Equal(t, 201, do(t, "POST", s.URL()+"/v1/invoices", string(b), h).StatusCode)
	assert.Equal(t, 200, do(t, "POST", s.URL()+"/v1/invoices?dry_run=true", string(b), map[string]string{"Authorization": bearer(), "Content-Type": "application/json"}).StatusCode)
	for path, body := range map[string]map[string]any{
		"credit-notes": CreditNoteRequest(), "debit-notes": DebitNoteRequest(), "withholdings": WithholdingRequest(),
		"delivery-guides": DeliveryGuideRequest(), "purchase-settlements": PurchaseSettlementRequest(),
	} {
		bb, err := json.Marshal(body)
		require.NoError(t, err)
		assert.Equal(t, 201, do(t, "POST", s.URL()+"/v1/"+path, string(bb), h).StatusCode, path)
	}
	assert.Equal(t, 202, do(t, "POST", s.URL()+"/v1/receipts/"+ID("rcp")+"/email", "{}", h).StatusCode)
	ah := map[string]string{"Authorization": bearer()}
	assert.Equal(t, 200, do(t, "GET", s.URL()+"/v1/receipts", "", ah).StatusCode)
	assert.Equal(t, 200, do(t, "GET", s.URL()+"/v1/receipts/"+ID("rcp")+"/events", "", ah).StatusCode)
	assert.Equal(t, 200, do(t, "GET", s.URL()+"/v1/issuers", "", ah).StatusCode)
	assert.Equal(t, 200, do(t, "GET", s.URL()+"/v1/issuers/"+ID("iss"), "", ah).StatusCode)
	assert.Equal(t, 201, do(t, "POST", s.URL()+"/v1/issuers/"+ID("iss")+"/emission-points", `{"establishment":"001","point":"002"}`, h).StatusCode)
	assert.Equal(t, 201, do(t, "POST", s.URL()+"/v1/issuers/"+ID("iss")+"/certificate-uploads", "", ah).StatusCode)
	assert.Equal(t, 200, do(t, "GET", s.URL()+"/v1/issuers/"+ID("iss")+"/smtp", "", ah).StatusCode)
	assert.Equal(t, 200, do(t, "GET", s.URL()+"/v1/smtp", "", ah).StatusCode)
	assert.Equal(t, 202, do(t, "POST", s.URL()+"/v1/smtp/test", "{}", h).StatusCode)
	assert.Equal(t, 200, do(t, "GET", s.URL()+"/v1/issuers/"+ID("iss")+"/email-template", "", ah).StatusCode)
	assert.Equal(t, 200, do(t, "GET", s.URL()+"/v1/email-template", "", ah).StatusCode)
	assert.Equal(t, 200, do(t, "GET", s.URL()+"/v1/webhook-endpoints", "", ah).StatusCode)
	wb, err := json.Marshal(map[string]any{"url": "https://example.com/hooks/eidos", "events": []string{"receipt.authorized"}})
	require.NoError(t, err)
	assert.Equal(t, 201, do(t, "POST", s.URL()+"/v1/webhook-endpoints", string(wb), h).StatusCode)
	assert.Equal(t, 200, do(t, "GET", s.URL()+"/v1/webhook-endpoints/"+ID("whe")+"/deliveries", "", ah).StatusCode)
	assert.Equal(t, 202, do(t, "POST", s.URL()+"/v1/webhook-endpoints/"+ID("whe")+"/test", "", h).StatusCode)
	for _, path := range []string{"catalogs/countries", "catalogs/identification-types", "catalogs/payment-methods", "catalogs/tax-rates", "catalogs/withholding-codes", "license", "usage?month=2026-11", "sri/authorizations/" + strings.Repeat("1", 49)} {
		assert.Equal(t, 200, do(t, "GET", s.URL()+"/v1/"+path, "", ah).StatusCode, path)
	}
	idb := `{"id_type":"ruc","id":"1790000002001"}`
	assert.Equal(t, 200, do(t, "POST", s.URL()+"/v1/identifications/validate", idb, h).StatusCode)
	assert.Equal(t, 200, do(t, "POST", s.URL()+"/v1/identifications/validate", idb, h).StatusCode)
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("p12", "f.p12")
	_, _ = fw.Write([]byte("x"))
	_ = mw.WriteField("pass"+"word", strings.Repeat("a", 8))
	require.NoError(t, mw.Close())
	assert.Equal(t, 200, do(t, "PUT", s.URL()+"/v1/certificate-uploads/"+ID("eup"), mp.String(), map[string]string{"Content-Type": mw.FormDataContentType()}).StatusCode)
}

func TestIDsMatchThePatterns(t *testing.T) {
	re := regexp.MustCompile(`^(iss|rcp|evt|whe|whd)_[0-3][0-9a-hjkmnp-tv-z]{25}$`)
	seen := map[string]bool{}
	// An upload link is "eup_" and 43 base62 characters, as Eidos issues it.
	upper := false
	for range 50 {
		id := ID("eup")
		assert.Regexp(t, `^eup_[0-9A-Za-z]{43}$`, id)
		upper = upper || strings.ToLower(id) != id
		assert.False(t, seen[id], "repeated id")
		seen[id] = true
	}
	assert.True(t, upper, "no upload link with uppercase in 50 draws")
	for _, p := range []string{"iss", "rcp", "evt", "whe", "whd"} {
		for range 50 {
			id := ID(p)
			assert.Regexp(t, re, id)
			assert.True(t, strings.HasPrefix(id, p+"_"))
			assert.False(t, seen[id], "repeated id")
			seen[id] = true
		}
	}
}

func TestUnconsumedResponsesAreReported(t *testing.T) {
	rec := &recordingTB{TB: t}
	s := New(rec)
	s.Respond("get-status", JSON(200, ServiceStatus()), JSON(200, ServiceStatus()), JSON(200, ServiceStatus()))
	do(t, "GET", s.URL()+"/v1/status", "", map[string]string{"Authorization": bearer()})
	s.checkQueues()
	require.Len(t, rec.all(), 1)
	assert.Contains(t, rec.all()[0], "get-status")
	assert.Contains(t, rec.all()[0], "2")
}

func TestEventFixturesValidate(t *testing.T) {
	types := EventTypes()
	require.Len(t, types, 15)
	s := New(t)
	ah := map[string]string{"Authorization": bearer()}
	var evs []map[string]any
	for _, typ := range types {
		ev := Event(typ)
		assert.Equal(t, typ, ev["type"])
		s.Respond("get-event", JSON(200, ev))
		assert.Equal(t, 200, do(t, "GET", s.URL()+"/v1/events/"+ev["id"].(string), "", ah).StatusCode, typ)
		evs = append(evs, ev)
	}
	s.Respond("list-events", JSON(200, EventList(true, evs...)))
	assert.Equal(t, 200, do(t, "GET", s.URL()+"/v1/events", "", ah).StatusCode)
	assert.NotEqual(t, Event(types[0])["id"], Event(types[0])["id"], "fresh ids")
}
