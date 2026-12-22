package eidos

import (
	"bytes"
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListLimitIsValidatedLocally(t *testing.T) {
	ctx := context.Background()
	calls := map[string]func(c *Client, limit int) error{
		"Issuers.List": func(c *Client, n int) error { _, err := c.Issuers.List(ctx, &IssuerListParams{Limit: n}); return err },
		"Issuers.All": func(c *Client, n int) error {
			for _, err := range c.Issuers.All(ctx, &IssuerListParams{Limit: n}) {
				return err
			}
			return nil
		},
		"Receipts.List": func(c *Client, n int) error { _, err := c.Receipts.List(ctx, &ReceiptListParams{Limit: n}); return err },
		"Receipts.All": func(c *Client, n int) error {
			for _, err := range c.Receipts.All(ctx, &ReceiptListParams{Limit: n}) {
				return err
			}
			return nil
		},
		"Events.List": func(c *Client, n int) error { _, err := c.Events.List(ctx, &EventListParams{Limit: n}); return err },
		"Events.Iterate": func(c *Client, n int) error {
			for _, err := range c.Events.Iterate(ctx, 0, &EventIterateParams{Limit: n}) {
				return err
			}
			return nil
		},
		"WebhookEndpoints.Deliveries": func(c *Client, n int) error {
			_, err := c.WebhookEndpoints.Deliveries(ctx, "we_1", &DeliveryListParams{Limit: n})
			return err
		},
		"WebhookEndpoints.AllDeliveries": func(c *Client, n int) error {
			for _, err := range c.WebhookEndpoints.AllDeliveries(ctx, "we_1", &DeliveryListParams{Limit: n}) {
				return err
			}
			return nil
		},
	}
	for name, call := range calls {
		for _, bad := range []int{-1, 101, 500} {
			rt := &recordingTransport{}
			c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("http://127.0.0.1:9"), WithHTTPClient(&http.Client{Transport: rt}), WithRetryPolicy(RetryPolicy{}))
			require.NoError(t, err)
			assert.ErrorIs(t, call(c, bad), ErrInvalidArgument, "%s limit %d", name, bad)
			assert.Zero(t, rt.n, "%s limit %d sent something", name, bad)
		}
		rt := &recordingTransport{}
		c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("http://127.0.0.1:9"), WithHTTPClient(&http.Client{Transport: rt}), WithRetryPolicy(RetryPolicy{}))
		require.NoError(t, err)
		for _, ok := range []int{0, 1, 100} {
			rt.n = 0
			_ = call(c, ok)
			assert.Equal(t, 1, rt.n, "%s limit %d must be sent", name, ok)
		}
	}
}

func TestPutLogoRefusesMoreThan200000Bytes(t *testing.T) {
	rt := &recordingTransport{}
	c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("http://127.0.0.1:9"), WithHTTPClient(&http.Client{Transport: rt}), WithRetryPolicy(RetryPolicy{}))
	require.NoError(t, err)
	_, err = c.Issuers.PutLogo(context.Background(), "iss_1", bytes.Repeat([]byte{1}, 200000+1))
	assert.ErrorIs(t, err, ErrInvalidArgument)
	assert.Zero(t, rt.n)
	_, _ = c.Issuers.PutLogo(context.Background(), "iss_1", bytes.Repeat([]byte{1}, 200000))
	assert.Equal(t, 1, rt.n)
}
