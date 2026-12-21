package eidos_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func deliveryWithID(id string) map[string]any {
	d := fakeapi.WebhookDelivery()
	d["id"] = id
	return d
}

func TestWebhookEndpointsListAndDelete(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)

	s.Respond("list-webhook-endpoints", fakeapi.JSON(200, fakeapi.WebhookEndpointList(fakeapi.WebhookEndpoint(), fakeapi.WebhookEndpoint())))
	l, err := c.WebhookEndpoints.List(ctx)
	require.NoError(t, err)
	require.NotNil(t, l)
	assert.Len(t, l.Data, 2)
	assert.Equal(t, "/v1/webhook-endpoints", s.Requests("list-webhook-endpoints")[0].Path)

	id := fakeapi.ID("whe")
	s.Respond("delete-webhook-endpoint", fakeapi.Hangup(), fakeapi.Bytes(204, "", nil))
	require.NoError(t, c.WebhookEndpoints.Delete(ctx, id))
	reqs := s.Requests("delete-webhook-endpoint")
	require.Len(t, reqs, 2)
	assert.Equal(t, "DELETE", reqs[1].Method)
	assert.Equal(t, "/v1/webhook-endpoints/"+id, reqs[1].Path)
}

func TestWebhookEndpointCreateIsNotRepeated(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	req := eidos.CreateWebhookRequest{URL: "https://example.com/hooks/eidos", Events: []string{"receipt.authorized"}}

	s.Respond("create-webhook-endpoint", fakeapi.Hangup())
	_, err := c.WebhookEndpoints.Create(ctx, req)
	var ce *eidos.ConnectionError
	assert.True(t, errors.As(err, &ce))
	assert.Len(t, s.Requests("create-webhook-endpoint"), 1)

	s.Respond("create-webhook-endpoint", fakeapi.Problem(409, "webhook_limit_reached", nil))
	_, err = c.WebhookEndpoints.Create(ctx, req)
	assert.ErrorIs(t, err, eidos.ErrWebhookLimitReached)
	assert.Len(t, s.Requests("create-webhook-endpoint"), 2)

	created := fakeapi.WebhookEndpointCreated()
	s.Respond("create-webhook-endpoint", fakeapi.JSON(201, created))
	got, err := c.WebhookEndpoints.Create(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, created["id"], got.ID)
	assert.Equal(t, created["secret"], got.Secret)
	r := s.Requests("create-webhook-endpoint")[2]
	assert.Equal(t, "POST", r.Method)
	assert.JSONEq(t, `{"url":"https://example.com/hooks/eidos","events":["receipt.authorized"]}`, string(r.Body))
}

func TestWebhookTestAndRetryDelivery(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	whe, whd := fakeapi.ID("whe"), fakeapi.ID("whd")
	calls := []struct {
		op, path string
		call     func() (*eidos.WebhookDelivery, error)
	}{
		{"test-webhook-endpoint", "/v1/webhook-endpoints/" + whe + "/test", func() (*eidos.WebhookDelivery, error) { return c.WebhookEndpoints.Test(ctx, whe) }},
		{"retry-webhook-delivery", "/v1/webhook-deliveries/" + whd + "/retry", func() (*eidos.WebhookDelivery, error) { return c.WebhookEndpoints.RetryDelivery(ctx, whd) }},
	}
	for _, k := range calls {
		t.Run(k.op, func(t *testing.T) {
			s.Respond(k.op, fakeapi.Hangup())
			_, err := k.call()
			var ce *eidos.ConnectionError
			assert.True(t, errors.As(err, &ce))
			assert.Len(t, s.Requests(k.op), 1)

			// A 429 with a Retry-After inside the cap is repeated by every class.
			s.Respond(k.op,
				fakeapi.Raw(429, "application/problem+json",
					rawJSON(t, map[string]any{"type": "https://api.eidos.marrolabs.com/errors/rate_limited", "title": "rate_limited", "status": 429, "code": "rate_limited", "request_id": "req_edge"}),
					http.Header{"Retry-After": {"1"}}),
				fakeapi.JSON(202, fakeapi.WebhookDelivery()))
			start := time.Now()
			d, err := k.call()
			require.NoError(t, err)
			require.NotNil(t, d)
			assert.GreaterOrEqual(t, time.Since(start), time.Second)
			reqs := s.Requests(k.op)
			require.Len(t, reqs, 3)
			assert.Equal(t, "POST", reqs[2].Method)
			assert.Equal(t, k.path, reqs[2].Path)
		})
	}
}

func TestWebhookDeliveriesAndAll(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	whe := fakeapi.ID("whe")
	a, b, d := fakeapi.ID("whd"), fakeapi.ID("whd"), fakeapi.ID("whd")

	s.Respond("list-webhook-deliveries", fakeapi.JSON(200, fakeapi.WebhookDeliveryList(true, deliveryWithID(a))))
	page, err := c.WebhookEndpoints.Deliveries(ctx, whe, &eidos.DeliveryListParams{Limit: 5, StartingAfter: fakeapi.ID("whd")})
	require.NoError(t, err)
	require.NotNil(t, page)
	assert.True(t, page.HasMore)
	require.Len(t, page.Data, 1)
	assert.Equal(t, a, page.Data[0].ID)
	r := s.Requests("list-webhook-deliveries")[0]
	assert.Equal(t, "/v1/webhook-endpoints/"+whe+"/deliveries", r.Path)
	assert.Equal(t, "5", r.Query.Get("limit"))
	assert.NotEmpty(t, r.Query.Get("starting_after"))

	_, err = c.WebhookEndpoints.Deliveries(ctx, whe, &eidos.DeliveryListParams{Limit: -1})
	assert.ErrorIs(t, err, eidos.ErrInvalidArgument)
	assert.Len(t, s.Requests("list-webhook-deliveries"), 1)

	s.Respond("list-webhook-deliveries",
		fakeapi.JSON(200, fakeapi.WebhookDeliveryList(true, deliveryWithID(a), deliveryWithID(b))),
		fakeapi.JSON(200, fakeapi.WebhookDeliveryList(false, deliveryWithID(d))))
	var ids []string
	for it, err := range c.WebhookEndpoints.AllDeliveries(ctx, whe, nil) {
		require.NoError(t, err)
		ids = append(ids, it.ID)
	}
	assert.Equal(t, []string{a, b, d}, ids)
	reqs := s.Requests("list-webhook-deliveries")
	require.Len(t, reqs, 3)
	assert.Empty(t, reqs[1].Query.Get("starting_after"))
	assert.Equal(t, b, reqs[2].Query.Get("starting_after"))
}

func TestCreatedSecretNeverPrinted(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	created := fakeapi.WebhookEndpointCreated()
	sig := created["sec"+"ret"].(string)
	require.True(t, strings.HasPrefix(sig, "whsec"+"_"))

	s.Respond("create-webhook-endpoint", fakeapi.JSON(201, created))
	got, err := c.WebhookEndpoints.Create(ctx, eidos.CreateWebhookRequest{URL: "https://example.com/hooks/eidos", Events: []string{"receipt.authorized"}})
	require.NoError(t, err)
	assert.Equal(t, sig, got.Secret)

	// Everything the test would show (the value, its formatting, an error) stays free of the signing value.
	var out bytes.Buffer
	fmt.Fprintf(&out, "%v %+v", got.ID, got.Mode)
	s.Respond("create-webhook-endpoint", fakeapi.Problem(409, "webhook_limit_reached", nil))
	_, err = c.WebhookEndpoints.Create(ctx, eidos.CreateWebhookRequest{URL: "https://example.com/hooks/eidos", Events: []string{"receipt.authorized"}})
	require.Error(t, err)
	fmt.Fprintf(&out, " %v %+v", err, err)
	assert.NotContains(t, out.String(), sig)
}
