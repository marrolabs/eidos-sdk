//go:build eidosreal

package eidos_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	eidos "github.com/marrolabs/eidos-sdk/go"
	sdec "github.com/shopspring/decimal"
)

// TestReal walks the SDK against the real Eidos API with a test-mode key and the
// SRI test environment. It never runs by default (build tag eidosreal):
//
//	EIDOS_SDK_TEST_KEY_FILE=<file outside the repository> EIDOS_SDK_TEST_ISSUER=<issuer id> \
//	  go test -tags eidosreal -run TestReal -count=1 -v ./
//
// The file holds the key alone or a line EIDOS_TEST_KEY=<key>. EIDOS_SDK_TEST_POINT
// is the emission point (default 001-001). The test never prints the key nor any
// identifier.
func TestReal(t *testing.T) {
	file := os.Getenv("EIDOS_SDK_TEST_KEY_FILE")
	issuerID := os.Getenv("EIDOS_SDK_TEST_ISSUER")
	if file == "" || issuerID == "" {
		t.Skip("EIDOS_SDK_TEST_KEY_FILE and EIDOS_SDK_TEST_ISSUER are required")
	}
	apiKey := readRealKey(t, file)
	if mode, ok := eidos.ModeOf(apiKey); !ok || mode != eidos.ModeTest {
		t.Fatal("the key must be a test-mode key (live keys are refused)")
	}
	est, pt := "001", "001"
	if p := os.Getenv("EIDOS_SDK_TEST_POINT"); p != "" {
		parts := strings.Split(p, "-")
		if len(parts) != 2 {
			t.Fatal("EIDOS_SDK_TEST_POINT must look like 001-001")
		}
		est, pt = parts[0], parts[1]
	}

	client, err := eidos.NewClient(eidos.WithAPIKey(apiKey))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	status, err := client.Status.Get(ctx)
	if err != nil {
		t.Fatalf("Status.Get: %v", err)
	}
	t.Logf("service environment: %s", status.Environment)

	rates, err := client.Catalogs.TaxRates(ctx)
	if err != nil || len(rates.Data) == 0 {
		t.Fatalf("Catalogs.TaxRates: %v (%d rates)", err, lenRates(rates))
	}
	vat := pickRate(rates.Data)
	for name, fn := range map[string]func(context.Context) (*eidos.CatalogList, error){
		"countries":      client.Catalogs.Countries,
		"identification": client.Catalogs.IdentificationTypes,
		"payment":        client.Catalogs.PaymentMethods,
	} {
		list, err := fn(ctx)
		if err != nil || len(list.Data) == 0 {
			t.Fatalf("catalog %s: %v", name, err)
		}
	}
	if _, err := client.Catalogs.WithholdingCodes(ctx); err != nil {
		t.Fatalf("Catalogs.WithholdingCodes: %v", err)
	}
	if _, err := client.Issuers.List(ctx, nil); err != nil {
		t.Fatalf("Issuers.List: %v", err)
	}

	// The upload link Eidos issues passes the SDK's guard. Nothing is uploaded:
	// the link expires unused, and it is never logged.
	upload, err := client.Issuers.RequestCertificateUpload(ctx, issuerID)
	if err != nil {
		t.Fatalf("Issuers.RequestCertificateUpload: %v", err)
	}
	if err := eidos.UploadLinkAcceptedForTest(client, upload.UploadURL); err != nil {
		t.Fatalf("the SDK refuses the upload link Eidos issued: %v", err)
	}

	reference := "sdk-real-" + time.Now().UTC().Format("20060102T150405") + "-" + randomChars(t, 6)
	req := realInvoice(issuerID, est, pt, reference, vat)

	if _, err := client.Invoices.Preview(ctx, req); err != nil {
		t.Fatalf("Invoices.Preview: %v", err)
	}

	idem := "sdk-real-" + randomChars(t, 12)
	opts := &eidos.IssueOptions{IdempotencyKey: idem, Wait: 20 * time.Second}
	receipt, err := client.Invoices.Issue(ctx, req, opts)
	if err != nil {
		t.Fatalf("Invoices.Issue: %v", err)
	}
	t.Logf("issued, status %s", receipt.Status)

	got, err := client.Receipts.Get(ctx, receipt.ID)
	if err != nil || got.ID != receipt.ID {
		t.Fatalf("Receipts.Get: %v", err)
	}
	found, ok, err := client.Receipts.FindByReference(ctx, issuerID, reference)
	if err != nil || !ok || found.ID != receipt.ID {
		t.Fatalf("FindByReference: found=%v err=%v", ok, err)
	}

	// Idempotent repeat: the same key and body return the same receipt.
	again, err := client.Invoices.Issue(ctx, req, opts)
	if err != nil || again.ID != receipt.ID {
		t.Fatalf("repeat with the same Idempotency-Key: %v", err)
	}

	// Another key with the same reference: reference_taken with the existing receipt.
	other := "sdk-real-" + randomChars(t, 12)
	_, err = client.Invoices.Issue(ctx, req, &eidos.IssueOptions{IdempotencyKey: other})
	var apiErr *eidos.Error
	if !errors.Is(err, eidos.ErrReferenceTaken) || !errors.As(err, &apiErr) || apiErr.ReceiptID != receipt.ID {
		t.Fatalf("a repeated reference must give ErrReferenceTaken with its receipt, got %v", err)
	}

	// Wait for a final state, with pauses (never a tight loop).
	for i := 0; i < 20 && got.Status != eidos.ReceiptStatusAuthorized && got.Status != eidos.ReceiptStatusRejected; i++ {
		time.Sleep(3 * time.Second)
		if got, err = client.Receipts.Get(ctx, receipt.ID); err != nil {
			t.Fatalf("Receipts.Get: %v", err)
		}
	}
	t.Logf("final status %s", got.Status)

	if got.Status == eidos.ReceiptStatusAuthorized {
		if xml, err := client.Receipts.XML(ctx, receipt.ID); err != nil || len(xml) == 0 {
			t.Fatalf("Receipts.XML: %v", err)
		}
		if ride, err := client.Receipts.RIDE(ctx, receipt.ID); err != nil || len(ride) == 0 {
			t.Fatalf("Receipts.RIDE: %v", err)
		}
	} else {
		t.Log("XML and RIDE skipped: the receipt is not authorized yet")
	}
	if _, err := client.Receipts.Events(ctx, receipt.ID); err != nil {
		t.Fatalf("Receipts.Events: %v", err)
	}

	// Cancel. An unknown receipt is not found, and one the SRI already has
	// cannot be cancelled and says why.
	if _, err := client.Receipts.Cancel(ctx, "rcp_"+strings.Repeat("0", 26)); !errors.Is(err, eidos.ErrNotFound) {
		t.Fatalf("Cancel of an unknown receipt must give ErrNotFound, got %v", err)
	}
	if got.Status == eidos.ReceiptStatusAuthorized {
		_, err := client.Receipts.Cancel(ctx, receipt.ID)
		if !errors.Is(err, eidos.ErrInvalidState) || cancelReason(err) != "authorized" {
			t.Fatalf("Cancel of an authorized receipt must give ErrInvalidState with reason authorized, got %v (reason %q)", err, cancelReason(err))
		}
	}
	// Cancelled right after it is issued: either Eidos had not taken it yet (it
	// comes back rejected, with CancelledAt, and repeating is harmless) or it was
	// already on its way and the answer says so. Both are the contract.
	fresh, err := client.Invoices.Issue(ctx, realInvoice(issuerID, est, pt, reference+"-c", vat), &eidos.IssueOptions{IdempotencyKey: "sdk-real-" + randomChars(t, 12)})
	if err != nil {
		t.Fatalf("Invoices.Issue (to cancel): %v", err)
	}
	cancelled, err := client.Receipts.Cancel(ctx, fresh.ID)
	switch {
	case err == nil:
		if cancelled.ID != fresh.ID || cancelled.Status != eidos.ReceiptStatusRejected || cancelled.CancelledAt == nil {
			t.Fatalf("a cancelled receipt must be the same one, rejected and with CancelledAt (status %s)", cancelled.Status)
		}
		again, err := client.Receipts.Cancel(ctx, fresh.ID)
		if err != nil || again.CancelledAt == nil || !again.CancelledAt.Equal(*cancelled.CancelledAt) {
			t.Fatalf("repeating Cancel must return the same cancellation: %v", err)
		}
		t.Log("cancel: cancelled before Eidos sent it")
	case errors.Is(err, eidos.ErrInvalidState):
		reason := cancelReason(err)
		if reason != "sending" && reason != "sent" && reason != "authorized" && reason != "rejected" {
			t.Fatalf("invalid_state with a reason outside the contract: %q", reason)
		}
		t.Logf("cancel: too late, reason %s", reason)
	default:
		t.Fatalf("Receipts.Cancel: %v", err)
	}

	last, err := client.Events.Last(ctx)
	if err != nil {
		t.Fatalf("Events.Last: %v", err)
	}
	n := 0
	for ev, err := range client.Events.Iterate(ctx, max(last-10, 0), nil) {
		if err != nil {
			t.Fatalf("Events.Iterate: %v", err)
		}
		if ev.Sequence <= 0 {
			t.Fatal("an event without sequence")
		}
		if n++; n >= 50 {
			break
		}
	}
	t.Logf("events read: %d", n)

	if got.AccessKey != nil {
		if _, err := client.SRI.Authorization(ctx, *got.AccessKey); err != nil && got.Status == eidos.ReceiptStatusAuthorized {
			t.Fatalf("SRI.Authorization: %v", err)
		}
	}
	if _, err := client.License.Get(ctx); err != nil {
		t.Fatalf("License.Get: %v", err)
	}
	if _, err := client.Usage.Get(ctx, ""); err != nil {
		t.Fatalf("Usage.Get: %v", err)
	}
}

// cancelReason reads the reason member of an invalid_state Problem.
func cancelReason(err error) string {
	var e *eidos.Error
	if !errors.As(err, &e) {
		return ""
	}
	raw, _ := e.Member("reason")
	var reason string
	_ = json.Unmarshal(raw, &reason)
	return reason
}

func lenRates(r *eidos.TaxRateList) int {
	if r == nil {
		return 0
	}
	return len(r.Data)
}

// pickRate takes the highest positive VAT rate of the catalog (the general rate).
func pickRate(rates []eidos.TaxRate) eidos.TaxRate {
	best := rates[0]
	for _, r := range rates {
		if r.Rate > best.Rate {
			best = r
		}
	}
	return best
}

func realInvoice(issuerID, est, pt, reference string, vat eidos.TaxRate) eidos.InvoiceRequest {
	// One unit at 1.00 plus the catalog's VAT, as exact text.
	total := sdec.NewFromInt(100 + vat.Rate).Div(sdec.NewFromInt(100)).StringFixed(2)
	buyerName := "CONSUMIDOR FINAL"
	vatCode := vat.Code
	return eidos.InvoiceRequest{
		IssuerID:      issuerID,
		EmissionPoint: eidos.EmissionPointInput{Establishment: est, Point: pt},
		Reference:     &reference,
		Buyer: eidos.BuyerInput{
			IDType: eidos.IdentificationTypeFinalConsumer,
			ID:     "9999999999999",
			Name:   buyerName,
		},
		Items: []eidos.ItemInput{{
			Description: "Servicio de prueba del SDK",
			Quantity:    eidos.MustDecimal("1"),
			UnitPrice:   eidos.MustDecimal("1.00"),
			VATCode:     &vatCode,
		}},
		Payments: []eidos.PaymentInput{{Method: "01", Amount: eidos.MustDecimal(total)}},
	}
}

func randomChars(t testing.TB, n int) string {
	t.Helper()
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	out := make([]byte, n)
	for i := range out {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			t.Fatal(err)
		}
		out[i] = alphabet[v.Int64()]
	}
	return string(out)
}

// readRealKey reads the key from a file outside the repository.
func readRealKey(t testing.TB, path string) string {
	t.Helper()
	abs, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("key file: %v", err)
	}
	if root := gitRoot(t); root != "" {
		if rel, err := filepath.Rel(root, abs); err == nil && !strings.HasPrefix(rel, "..") {
			t.Fatal("the key file must live outside the repository")
		}
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("key file: %v", err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "EIDOS_TEST_KEY="); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return strings.TrimSpace(string(raw))
}

// gitRoot climbs from the working directory to the directory that holds .git.
func gitRoot(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
