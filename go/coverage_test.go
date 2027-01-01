package eidos_test

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// uncovered are the operations of the contract with no facade method, each with
// its reason. It must stay empty: a new operation gets a method.
var uncovered = map[string]string{}

type facadeCall struct {
	op   string
	resp fakeapi.Response
	call func() error
}

func discard[T any](_ T, err error) error { return err }

func contractOperations(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile("internal/fakeapi/openapi.json")
	require.NoError(t, err)
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	var ops []string
	for _, methods := range doc.Paths {
		for _, o := range methods {
			if o.OperationID != "" {
				ops = append(ops, o.OperationID)
			}
		}
	}
	sort.Strings(ops)
	return ops
}

func TestEveryOperationHasAFacadeMethod(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	iss, rcp := fakeapi.ID("iss"), fakeapi.ID("rcp")
	rec := func(status int) fakeapi.Response { return fakeapi.JSON(status, fakeapi.Receipt()) }
	empty := fakeapi.Bytes(204, "", nil)
	scopes := mailScopes(c)
	k := newUploadKit(t, s)
	name, off := "Otro Nombre S.A.", false
	evID := fakeapi.ID("evt")

	calls := []facadeCall{
		{"issue-invoice", rec(201), func() error {
			return discard(c.Invoices.Issue(ctx, decodeInto[eidos.InvoiceRequest](t, rawJSON(t, fakeapi.InvoiceRequest())), nil))
		}},
		{"issue-credit-note", rec(201), func() error {
			return discard(c.CreditNotes.Issue(ctx, decodeInto[eidos.CreditNoteRequest](t, rawJSON(t, fakeapi.CreditNoteRequest())), nil))
		}},
		{"issue-debit-note", rec(201), func() error {
			return discard(c.DebitNotes.Issue(ctx, decodeInto[eidos.DebitNoteRequest](t, rawJSON(t, fakeapi.DebitNoteRequest())), nil))
		}},
		{"issue-withholding", rec(201), func() error {
			return discard(c.Withholdings.Issue(ctx, decodeInto[eidos.WithholdingRequest](t, rawJSON(t, fakeapi.WithholdingRequest())), nil))
		}},
		{"issue-delivery-guide", rec(201), func() error {
			return discard(c.DeliveryGuides.Issue(ctx, decodeInto[eidos.DeliveryGuideRequest](t, rawJSON(t, fakeapi.DeliveryGuideRequest())), nil))
		}},
		{"issue-purchase-settlement", rec(201), func() error {
			return discard(c.PurchaseSettlements.Issue(ctx, decodeInto[eidos.PurchaseSettlementRequest](t, rawJSON(t, fakeapi.PurchaseSettlementRequest())), nil))
		}},
		{"reissue-receipt", rec(201), func() error { return discard(c.Invoices.Reissue(ctx, rcp, nil, nil)) }},
		{"get-receipt", rec(200), func() error { return discard(c.Receipts.Get(ctx, rcp)) }},
		{"list-receipts", fakeapi.JSON(200, fakeapi.ReceiptList(false)), func() error { return discard(c.Receipts.List(ctx, nil)) }},
		{"email-receipt", fakeapi.JSON(202, fakeapi.EmailAccepted()), func() error {
			return discard(c.Receipts.Email(ctx, rcp, eidos.EmailRequest{}))
		}},
		{"requeue-receipt", rec(202), func() error { return discard(c.Receipts.Requeue(ctx, rcp)) }},
		{"cancel-receipt", fakeapi.JSON(200, fakeapi.CancelledReceipt()), func() error { return discard(c.Receipts.Cancel(ctx, rcp)) }},
		{"get-receipt-xml", fakeapi.Bytes(200, "application/xml", []byte("<a/>")), func() error { return discard(c.Receipts.XML(ctx, rcp)) }},
		{"get-receipt-ride", fakeapi.Bytes(200, "application/pdf", []byte("%PDF")), func() error { return discard(c.Receipts.RIDE(ctx, rcp)) }},
		{"list-receipt-events", fakeapi.JSON(200, fakeapi.ReceiptEventList()), func() error { return discard(c.Receipts.Events(ctx, rcp)) }},

		{"list-issuers", fakeapi.JSON(200, fakeapi.IssuerList(false)), func() error { return discard(c.Issuers.List(ctx, nil)) }},
		{"get-issuer", fakeapi.JSON(200, fakeapi.Issuer()), func() error { return discard(c.Issuers.Get(ctx, iss)) }},
		{"create-issuer", fakeapi.JSON(201, fakeapi.Issuer()), func() error {
			return discard(c.Issuers.Create(ctx, eidos.IssuerCreateRequest{RUC: "1790000002001", BusinessName: name, MainAddress: "Calle 1", EstablishmentAddress: "Calle 1"}))
		}},
		{"update-issuer", fakeapi.JSON(200, fakeapi.Issuer()), func() error {
			return discard(c.Issuers.Update(ctx, iss, eidos.IssuerUpdateRequest{BusinessName: &name}))
		}},
		{"create-emission-point", fakeapi.JSON(201, fakeapi.EmissionPoint()), func() error {
			return discard(c.Issuers.CreateEmissionPoint(ctx, iss, eidos.EmissionPointCreateRequest{Establishment: "001", Point: "002"}))
		}},
		{"update-emission-point", fakeapi.JSON(200, fakeapi.EmissionPoint()), func() error {
			return discard(c.Issuers.UpdateEmissionPoint(ctx, iss, fakeapi.ID("ept"), eidos.EmissionPointUpdateRequest{Active: &off}))
		}},
		{"create-certificate-upload", fakeapi.JSON(201, fakeapi.CertificateUpload(s.URL(), k.id)), func() error {
			return discard(c.Issuers.RequestCertificateUpload(ctx, iss))
		}},
		{"upload-certificate", fakeapi.JSON(200, fakeapi.IssuerCertificate()), func() error {
			return discard(c.Issuers.UploadCertificate(ctx, k.link, k.p12, k.phrase))
		}},
		{"delete-issuer-certificate", empty, func() error { return c.Issuers.DeleteCertificate(ctx, iss) }},
		{"put-issuer-logo", fakeapi.JSON(200, fakeapi.Issuer()), func() error {
			return discard(c.Issuers.PutLogo(ctx, iss, []byte{0x89, 'P', 'N', 'G'}))
		}},
		{"delete-issuer-logo", empty, func() error { return c.Issuers.DeleteLogo(ctx, iss) }},
	}
	for _, sc := range scopes {
		calls = append(calls,
			facadeCall{"get-smtp-" + sc.suffix, fakeapi.JSON(200, fakeapi.SMTPSettings(sc.issuer)), func() error { return discard(sc.smtp(ctx)) }},
			facadeCall{"put-smtp-" + sc.suffix, fakeapi.JSON(200, fakeapi.SMTPSettings(sc.issuer)), func() error {
				cred, host := randomText(t), "smtp.example.com"
				return discard(sc.putSMTP(ctx, eidos.SMTPSettingsRequest{FromEmail: "facturas@example.com", Username: "usuario@example.com", Host: &host, Password: &cred}))
			}},
			facadeCall{"delete-smtp-" + sc.suffix, empty, func() error { return sc.deleteSMTP(ctx) }},
			facadeCall{"test-smtp-" + sc.suffix, fakeapi.JSON(202, fakeapi.SMTPTestAccepted()), func() error {
				return discard(sc.testSMTP(ctx, eidos.SMTPTestRequest{}))
			}},
			facadeCall{"get-email-template-" + sc.suffix, fakeapi.JSON(200, fakeapi.EmailTemplate(sc.issuer)), func() error { return discard(sc.tmpl(ctx)) }},
			facadeCall{"put-email-template-" + sc.suffix, fakeapi.JSON(200, fakeapi.EmailTemplate(sc.issuer)), func() error {
				return discard(sc.putTmpl(ctx, eidos.EmailTemplateRequest{Subject: "Asunto", Body: "Cuerpo"}))
			}},
			facadeCall{"delete-email-template-" + sc.suffix, empty, func() error { return sc.deleteTmpl(ctx) }},
		)
	}
	whe, whd := fakeapi.ID("whe"), fakeapi.ID("whd")
	catalog := fakeapi.JSON(200, fakeapi.CatalogList())
	calls = append(calls,
		facadeCall{"list-webhook-endpoints", fakeapi.JSON(200, fakeapi.WebhookEndpointList()), func() error { return discard(c.WebhookEndpoints.List(ctx)) }},
		facadeCall{"create-webhook-endpoint", fakeapi.JSON(201, fakeapi.WebhookEndpointCreated()), func() error {
			return discard(c.WebhookEndpoints.Create(ctx, eidos.CreateWebhookRequest{URL: "https://example.com/hooks/eidos", Events: []string{"receipt.authorized"}}))
		}},
		facadeCall{"delete-webhook-endpoint", empty, func() error { return c.WebhookEndpoints.Delete(ctx, whe) }},
		facadeCall{"test-webhook-endpoint", fakeapi.JSON(202, fakeapi.WebhookDelivery()), func() error { return discard(c.WebhookEndpoints.Test(ctx, whe)) }},
		facadeCall{"list-webhook-deliveries", fakeapi.JSON(200, fakeapi.WebhookDeliveryList(false)), func() error {
			return discard(c.WebhookEndpoints.Deliveries(ctx, whe, nil))
		}},
		facadeCall{"retry-webhook-delivery", fakeapi.JSON(202, fakeapi.WebhookDelivery()), func() error { return discard(c.WebhookEndpoints.RetryDelivery(ctx, whd)) }},

		facadeCall{"list-countries", catalog, func() error { return discard(c.Catalogs.Countries(ctx)) }},
		facadeCall{"list-identification-types", catalog, func() error { return discard(c.Catalogs.IdentificationTypes(ctx)) }},
		facadeCall{"list-payment-methods", catalog, func() error { return discard(c.Catalogs.PaymentMethods(ctx)) }},
		facadeCall{"list-tax-rates", fakeapi.JSON(200, fakeapi.TaxRateList()), func() error { return discard(c.Catalogs.TaxRates(ctx)) }},
		facadeCall{"list-withholding-codes", fakeapi.JSON(200, fakeapi.WithholdingCatalog()), func() error { return discard(c.Catalogs.WithholdingCodes(ctx)) }},
		facadeCall{"validate-identification", fakeapi.JSON(200, fakeapi.IdentificationResult(true)), func() error {
			return discard(c.Identifications.Validate(ctx, eidos.IdentificationRequest{IDType: eidos.IdentificationTypeRUC, ID: "1790000002001"}))
		}},
		facadeCall{"get-sri-authorization", fakeapi.JSON(200, fakeapi.SRIAuthorizationLookup(strings.Repeat("1", 49))), func() error {
			return discard(c.SRI.Authorization(ctx, strings.Repeat("1", 49)))
		}},
		facadeCall{"get-license", fakeapi.JSON(200, fakeapi.License()), func() error { return discard(c.License.Get(ctx)) }},
		facadeCall{"get-usage", fakeapi.JSON(200, fakeapi.Usage("2026-11")), func() error { return discard(c.Usage.Get(ctx, "2026-11")) }},
		facadeCall{"get-status", fakeapi.JSON(200, fakeapi.ServiceStatus()), func() error { return discard(c.Status.Get(ctx)) }},
		facadeCall{"get-event", fakeapi.JSON(200, fakeapi.Event("webhook.test")), func() error { return discard(c.Events.Get(ctx, evID)) }},
		facadeCall{"list-events", fakeapi.JSON(200, fakeapi.EventList(false)), func() error { return discard(c.Events.List(ctx, nil)) }},
	)

	for _, fc := range calls {
		s.Respond(fc.op, fc.resp)
		require.NoError(t, fc.call(), fc.op)
	}

	want := contractOperations(t)
	require.Len(t, want, 58)
	for op := range uncovered {
		want = slicesDelete(want, op)
	}
	got := map[string]bool{}
	for _, op := range s.Operations() {
		got[op] = true
	}
	var gotList []string
	for op := range got {
		gotList = append(gotList, op)
	}
	sort.Strings(gotList)
	assert.Equal(t, want, gotList, "the operations the facade reached are exactly the contract's")
	assert.Empty(t, uncovered, "the exceptions list stays empty")
}

func slicesDelete(list []string, v string) []string {
	var out []string
	for _, x := range list {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}
