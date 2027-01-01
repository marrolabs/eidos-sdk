package eidos_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func receiptWithID(id string) map[string]any {
	r := fakeapi.Receipt()
	r["id"] = id
	return r
}

func TestReceiptsGetListAll(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)

	one := fakeapi.Receipt()
	s.Respond("get-receipt", fakeapi.JSON(200, one))
	got, err := c.Receipts.Get(ctx, one["id"].(string))
	require.NoError(t, err)
	assert.Equal(t, one["id"], got.ID)

	a, b, d := fakeapi.ID("rcp"), fakeapi.ID("rcp"), fakeapi.ID("rcp")
	s.Respond("list-receipts", fakeapi.JSON(200, fakeapi.ReceiptList(true, receiptWithID(a))))
	yes := true
	page, err := c.Receipts.List(ctx, &eidos.ReceiptListParams{
		Type: eidos.ReceiptTypeInvoice, Status: eidos.ReceiptStatusRejected, IssuerID: fakeapi.ID("iss"), Reference: "pedido-1",
		CreatedFrom: mustDate(t, 2026, time.December, 1), CreatedTo: mustDate(t, 2026, time.December, 31),
		NeedsAttention: &yes, Limit: 5, StartingAfter: fakeapi.ID("rcp"),
	})
	require.NoError(t, err)
	assert.True(t, page.HasMore)
	require.Len(t, page.Data, 1)
	assert.Equal(t, a, page.Data[0].ID)
	q := s.Requests("list-receipts")[0].Query
	assert.Equal(t, "invoice", q.Get("type"))
	assert.Equal(t, "rejected", q.Get("status"))
	assert.Equal(t, "pedido-1", q.Get("reference"))
	assert.Equal(t, "2026-12-01", q.Get("created_from"))
	assert.Equal(t, "2026-12-31", q.Get("created_to"))
	assert.Equal(t, "true", q.Get("needs_attention"))
	assert.Equal(t, "5", q.Get("limit"))
	assert.NotEmpty(t, q.Get("starting_after"))

	// No params: nothing in the query.
	s.Respond("list-receipts", fakeapi.JSON(200, fakeapi.ReceiptList(false)))
	_, err = c.Receipts.List(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, s.Requests("list-receipts")[1].Query)

	// Zero Dates are unset: only the date given goes in the query.
	s.Respond("list-receipts", fakeapi.JSON(200, fakeapi.ReceiptList(false)))
	_, err = c.Receipts.List(ctx, &eidos.ReceiptListParams{CreatedTo: mustDate(t, 2026, time.December, 31)})
	require.NoError(t, err)
	q = s.Requests("list-receipts")[2].Query
	assert.False(t, q.Has("created_from"))
	assert.Equal(t, "2026-12-31", q.Get("created_to"))

	// All walks the pages with the last id as cursor.
	s.Respond("list-receipts",
		fakeapi.JSON(200, fakeapi.ReceiptList(true, receiptWithID(a), receiptWithID(b))),
		fakeapi.JSON(200, fakeapi.ReceiptList(false, receiptWithID(d))))
	var ids []string
	for r, err := range c.Receipts.All(ctx, &eidos.ReceiptListParams{Status: eidos.ReceiptStatusAuthorized}) {
		require.NoError(t, err)
		ids = append(ids, r.ID)
	}
	assert.Equal(t, []string{a, b, d}, ids)
	reqs := s.Requests("list-receipts")
	require.Len(t, reqs, 5)
	assert.Empty(t, reqs[3].Query.Get("starting_after"))
	assert.Equal(t, b, reqs[4].Query.Get("starting_after"))
	assert.Equal(t, "authorized", reqs[4].Query.Get("status"))
}

func TestFindByReference(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	iss := fakeapi.ID("iss")
	rec := fakeapi.Receipt()
	rec["issuer_id"], rec["reference"] = iss, "pedido-9"
	s.Respond("list-receipts", fakeapi.JSON(200, fakeapi.ReceiptList(false, rec)), fakeapi.JSON(200, fakeapi.ReceiptList(false)))

	r, found, err := c.Receipts.FindByReference(ctx, iss, "pedido-9")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, rec["id"], r.ID)
	q := s.Requests("list-receipts")[0].Query
	assert.Equal(t, iss, q.Get("issuer_id"))
	assert.Equal(t, "pedido-9", q.Get("reference"))
	assert.Equal(t, "1", q.Get("limit"))

	r, found, err = c.Receipts.FindByReference(ctx, iss, "otro")
	require.NoError(t, err)
	assert.False(t, found)
	assert.Nil(t, r)

	// A receipt that does not match what was asked (another reference, no
	// reference, another issuer) is never reported as found.
	for name, mutate := range map[string]func(m map[string]any){
		"other reference": func(m map[string]any) { m["reference"] = "pedido-90" },
		"no reference":    func(m map[string]any) { m["reference"] = nil },
		"other issuer":    func(m map[string]any) { m["issuer_id"] = fakeapi.ID("iss") },
	} {
		other := fakeapi.Receipt()
		other["issuer_id"], other["reference"] = iss, "pedido-9"
		mutate(other)
		s.Respond("list-receipts", fakeapi.JSON(200, fakeapi.ReceiptList(false, other)))
		r, found, err = c.Receipts.FindByReference(ctx, iss, "pedido-9")
		require.NoError(t, err, name)
		assert.False(t, found, name)
		assert.Nil(t, r, name)
	}

	_, _, err = c.Receipts.FindByReference(ctx, "", "x")
	assert.ErrorIs(t, err, eidos.ErrInvalidArgument)
	_, _, err = c.Receipts.FindByReference(ctx, iss, "")
	assert.ErrorIs(t, err, eidos.ErrInvalidArgument)
}

func TestReceiptsDownloads(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	id := fakeapi.ID("rcp")
	xml := []byte("<factura id=\"comprobante\"><x/></factura>")
	pdf := []byte("%PDF-1.4\n\x00\x01\xff binary")

	s.Respond("get-receipt-xml", fakeapi.Bytes(200, "application/xml", xml), fakeapi.Problem(409, "invalid_state", nil))
	s.Respond("get-receipt-ride", fakeapi.Bytes(200, "application/pdf", pdf), fakeapi.Problem(409, "invalid_state", nil))

	got, err := c.Receipts.XML(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, xml, got)
	got, err = c.Receipts.RIDE(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, pdf, got)

	var e *eidos.Error
	_, err = c.Receipts.XML(ctx, id)
	require.True(t, errors.As(err, &e))
	assert.Equal(t, 409, e.Status)
	_, err = c.Receipts.RIDE(ctx, id)
	require.True(t, errors.As(err, &e))
	assert.Equal(t, 409, e.Status)

	// A 200 with the wrong content type is not what was asked for.
	s.Respond("get-receipt-xml", fakeapi.Raw(200, "text/html", []byte("<html/>"), http.Header{}))
	_, err = c.Receipts.XML(ctx, id)
	var de *eidos.DecodeError
	assert.True(t, errors.As(err, &de))
}

func TestReceiptsReissueWithoutBody(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	id := fakeapi.ID("rcp")
	s.Respond("reissue-receipt", fakeapi.Hangup(), fakeapi.JSON(201, fakeapi.Receipt()))

	r, err := c.Receipts.Reissue(ctx, id, &eidos.IssueOptions{IdempotencyKey: "reemision-1"})
	require.NoError(t, err)
	assert.NotEmpty(t, r.ID)
	reqs := s.Requests("reissue-receipt")
	require.Len(t, reqs, 2)
	for _, q := range reqs {
		assert.Empty(t, q.Body)
		assert.Empty(t, q.Header.Get("Content-Type"))
		assert.Equal(t, "reemision-1", q.Header.Get("Idempotency-Key"))
	}

	s.Respond("reissue-receipt", fakeapi.JSON(202, fakeapi.Receipt()))
	_, err = c.Receipts.Reissue(ctx, id, nil)
	require.NoError(t, err)
	assert.NotEmpty(t, s.Requests("reissue-receipt")[2].Header.Get("Idempotency-Key"))
}

func TestEmailAndRequeueAreNotRetriedOnNetworkErrors(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	id := fakeapi.ID("rcp")

	s.Respond("email-receipt", fakeapi.Hangup())
	_, err := c.Receipts.Email(ctx, id, eidos.EmailRequest{})
	var ce *eidos.ConnectionError
	assert.True(t, errors.As(err, &ce))
	assert.Len(t, s.Requests("email-receipt"), 1)

	s.Respond("requeue-receipt", fakeapi.Hangup())
	_, err = c.Receipts.Requeue(ctx, id)
	assert.True(t, errors.As(err, &ce))
	assert.Len(t, s.Requests("requeue-receipt"), 1)

	s.Respond("requeue-receipt", fakeapi.Raw(429, "application/problem+json",
		rawJSON(t, map[string]any{"type": "https://api.eidos.marrolabs.com/errors/rate_limited", "title": "rate_limited", "status": 429, "code": "rate_limited", "request_id": "req_edge"}),
		http.Header{"Retry-After": {"3600"}}))
	_, err = c.Receipts.Requeue(ctx, id)
	var e *eidos.Error
	require.True(t, errors.As(err, &e))
	assert.Equal(t, time.Hour, e.RetryAfter)
	assert.Len(t, s.Requests("requeue-receipt"), 2)

	// Success paths.
	to := "cliente@example.com"
	s.Respond("email-receipt", fakeapi.JSON(202, fakeapi.EmailAccepted()))
	acc, err := c.Receipts.Email(ctx, id, eidos.EmailRequest{To: &to})
	require.NoError(t, err)
	assert.Equal(t, "cliente@example.com", acc.To)
	assert.JSONEq(t, `{"to":"cliente@example.com"}`, string(s.Requests("email-receipt")[1].Body))
	s.Respond("requeue-receipt", fakeapi.JSON(202, fakeapi.Receipt()))
	_, err = c.Receipts.Requeue(ctx, id)
	require.NoError(t, err)
}

func TestCancelReturnsTheCancelledReceiptAndIsRepeatedLikeARead(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	id := fakeapi.ID("rcp")

	// The contract says repeating the request is harmless: an answer that was
	// lost is asked for again, and the cancellation is not left unknown.
	s.Respond("cancel-receipt", fakeapi.Hangup(), fakeapi.JSON(200, fakeapi.CancelledReceipt()))
	r, err := c.Receipts.Cancel(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, eidos.ReceiptStatusRejected, r.Status)
	require.NotNil(t, r.CancelledAt)
	assert.True(t, r.CancelledAt.Equal(time.Date(2026, 12, 1, 15, 5, 0, 0, time.UTC)))
	reqs := s.Requests("cancel-receipt")
	require.Len(t, reqs, 2)
	for _, q := range reqs {
		assert.Equal(t, "POST", q.Method)
		assert.Equal(t, "/v1/receipts/"+id+"/cancel", q.Path)
		assert.Empty(t, q.Body)
		assert.Empty(t, q.Header.Get("Idempotency-Key"), "it is not an emission")
	}

	// What cannot be cancelled says why, and is not asked again.
	s.Respond("cancel-receipt", fakeapi.Problem(409, "invalid_state", map[string]any{"reason": "authorized"}))
	_, err = c.Receipts.Cancel(ctx, id)
	require.ErrorIs(t, err, eidos.ErrInvalidState)
	var e *eidos.Error
	require.True(t, errors.As(err, &e))
	reason, ok := e.Member("reason")
	require.True(t, ok)
	assert.JSONEq(t, `"authorized"`, string(reason))
	assert.Len(t, s.Requests("cancel-receipt"), 3)

	// With the retries off the lost answer is the caller's to handle.
	off, err := eidos.NewClient(eidos.WithAPIKey("eid_"+"test_"+strings.Repeat("0", 43)), eidos.WithBaseURL(s.URL()), eidos.WithRetryPolicy(eidos.RetryPolicy{}))
	require.NoError(t, err)
	s.Respond("cancel-receipt", fakeapi.Hangup())
	_, err = off.Receipts.Cancel(ctx, id)
	var ce *eidos.ConnectionError
	assert.True(t, errors.As(err, &ce))
	assert.Len(t, s.Requests("cancel-receipt"), 4)
}

func TestReceiptEvents(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	s.Respond("list-receipt-events", fakeapi.JSON(200, fakeapi.ReceiptEventList()))
	l, err := c.Receipts.Events(context.Background(), fakeapi.ID("rcp"))
	require.NoError(t, err)
	require.Len(t, l.Data, 2)
	assert.Equal(t, "accepted", l.Data[0].Step)
	assert.Equal(t, "built", l.Data[1].Step)
}

func mustDate(t *testing.T, y int, m time.Month, d int) eidos.Date {
	t.Helper()
	v, err := eidos.NewDate(y, m, d)
	require.NoError(t, err)
	return v
}
