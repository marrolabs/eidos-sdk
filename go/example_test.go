package eidos_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/webhooks"
)

// loadAPIKey stands for your own configuration (a secret manager, a keychain);
// the SDK never reads environment variables.
func loadAPIKey() string { return "" }

// loadWebhookSecret stands for your own configuration, like loadAPIKey.
func loadWebhookSecret() string { return "" }

// loadCursor and saveCursor stand for your own storage of the event cursor; a
// missing cursor (stored == false) is not the same as a stored 0.
func loadCursor() (cursor int64, stored bool) { return 0, false }

func saveCursor(cursor int64) { _ = cursor }

func ExampleNewClient() {
	client, err := eidos.NewClient(eidos.WithAPIKey(loadAPIKey()))
	if err != nil {
		log.Fatal(err)
	}
	st, err := client.Status.Get(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(st.Environment)
}

func ExampleInvoicesService_Issue() {
	client, err := eidos.NewClient(eidos.WithAPIKey(loadAPIKey()))
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	// Derive both from your own document and store them BEFORE calling.
	orderID := "pedido-0001"
	reference := orderID

	vat := "4"
	req := eidos.InvoiceRequest{
		IssuerID:      "iss_...", // your issuer
		EmissionPoint: eidos.EmissionPointInput{Establishment: "001", Point: "001"},
		Reference:     &reference,
		Buyer: eidos.BuyerInput{
			IDType: eidos.IdentificationTypeFinalConsumer,
			ID:     "9999999999999",
			Name:   "CONSUMIDOR FINAL",
		},
		Items: []eidos.ItemInput{{
			Description: "Servicio de prueba",
			Quantity:    eidos.MustDecimal("1"),
			UnitPrice:   eidos.MustDecimal("10.00"),
			VATCode:     &vat,
		}},
		Payments: []eidos.PaymentInput{{Method: "01", Amount: eidos.MustDecimal("11.50")}},
	}

	receipt, err := client.Invoices.Issue(ctx, req, &eidos.IssueOptions{
		IdempotencyKey: orderID,
		Wait:           10 * time.Second, // optional: Eidos holds the answer up to 10 s
	})
	switch {
	case errors.Is(err, eidos.ErrReferenceTaken):
		// The reference already has a receipt: fetch it instead of issuing again.
		var apiErr *eidos.Error
		if errors.As(err, &apiErr) {
			receipt, err = client.Receipts.Get(ctx, apiErr.ReceiptID)
		}
	}
	if err != nil {
		log.Fatal(err)
	}
	// The status is usually still pending: follow it with Receipts.Get, Events.Iterate or a webhook.
	fmt.Println(receipt.Status)
}

func ExampleError() {
	client, err := eidos.NewClient(eidos.WithAPIKey(loadAPIKey()))
	if err != nil {
		log.Fatal(err)
	}
	_, err = client.Receipts.Get(context.Background(), "rec_...")

	var apiErr *eidos.Error
	switch {
	case errors.Is(err, eidos.ErrNotFound):
		fmt.Println("no such receipt")
	case errors.As(err, &apiErr):
		// Quote RequestID when you ask support about a failure.
		fmt.Println(apiErr.Status, apiErr.Code, apiErr.RequestID)
	case err != nil:
		var conn *eidos.ConnectionError
		if errors.As(err, &conn) {
			fmt.Println("unknown outcome; repeat with the same key:", conn.IdempotencyKey)
		}
	}
}

func ExampleEventsService_Iterate() {
	client, err := eidos.NewClient(eidos.WithAPIKey(loadAPIKey()))
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	cursor, stored := loadCursor() // the cursor you stored for this mode (test or live)
	if !stored {
		// First run, no history: start from the newest event (0 when there is
		// none) and store it now, even when it is 0, or the next run would call
		// Last again and skip whatever happened in between.
		if cursor, err = client.Events.Last(ctx); err != nil {
			log.Fatal(err)
		}
		saveCursor(cursor)
	}
	for ev, err := range client.Events.Iterate(ctx, cursor, nil) {
		if err != nil {
			log.Fatal(err)
		}
		// Process the event (idempotently), then store its sequence.
		saveCursor(ev.Sequence)
	}
}

func ExampleReceiptsService_All() {
	client, err := eidos.NewClient(eidos.WithAPIKey(loadAPIKey()))
	if err != nil {
		log.Fatal(err)
	}
	for r, err := range client.Receipts.All(context.Background(), &eidos.ReceiptListParams{Status: eidos.ReceiptStatusAuthorized}) {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(r.Totals.Total)
	}
}

func ExampleClient_Do() {
	client, err := eidos.NewClient(eidos.WithAPIKey(loadAPIKey()))
	if err != nil {
		log.Fatal(err)
	}
	// An operation the typed services do not cover yet.
	var out map[string]any
	err = client.Do(context.Background(), eidos.Request{Method: http.MethodGet, Path: "/v1/status"}, &out)
	if err != nil {
		log.Fatal(err)
	}
}

func ExampleWithRetryPolicy() {
	// A zero RetryPolicy turns every retry off (for callers with their own outbox).
	client, err := eidos.NewClient(
		eidos.WithAPIKey(loadAPIKey()),
		eidos.WithRetryPolicy(eidos.RetryPolicy{}),
	)
	if err != nil {
		log.Fatal(err)
	}
	_ = client
}

func ExampleParseDecimal() {
	d, err := eidos.ParseDecimal("12.50")
	if err != nil {
		log.Fatal(err)
	}
	sum := d.Shopspring().Add(eidos.MustDecimal("0.50").Shopspring())
	fmt.Println(d, sum.StringFixed(2), d.Equal(eidos.MustDecimal("12.5"))) // the text is kept exactly; Equal compares numbers
	// Output: 12.50 13.00 true
}

// A webhook handler: raw body first, then Verify, then answer 2xx quickly.
func Example_webhookHandler() {
	secret := loadWebhookSecret()
	http.HandleFunc("/webhooks/eidos", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 5<<20))
		if err != nil {
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		ev, err := webhooks.Verify(secret, r.Header.Get(webhooks.SignatureHeader), body, time.Now())
		if err != nil {
			http.Error(w, "invalid signature", http.StatusBadRequest)
			return
		}
		// Deliveries are at-least-once: drop repeats by ev.ID, queue the work, answer now.
		_ = ev
		w.WriteHeader(http.StatusNoContent)
	})
}
