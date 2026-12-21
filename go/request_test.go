package eidos

import (
	"context"
	"encoding/json"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoRejectsBadPaths(t *testing.T) {
	s := fakeapi.New(t)
	c := newTestClient(t, s)
	for _, p := range []string{"/v2/x", "v1/x", "/v1/../admin", "/v1/x/../../y", "/v1//x", "/v1/x?y=1", "/v1/x#f", "/v1/%2e%2e/x", "/v1/x/%2E%2E", "/v1/a%2Fb", "/v1/receipts/a%20b", "/v1/status%41", "/v1/%", "", "/v1/"} {
		err := c.Do(context.Background(), Request{Method: "GET", Path: p}, nil)
		require.ErrorIs(t, err, ErrInvalidArgument, p)
	}
	require.ErrorIs(t, c.Do(context.Background(), Request{Method: "TRACE", Path: "/v1/status"}, nil), ErrInvalidArgument)
	require.ErrorIs(t, c.Do(context.Background(), Request{Method: "POST", Path: "/v1/status", IdempotencyKey: "a b"}, nil), ErrInvalidArgument)
	require.ErrorIs(t, c.Do(context.Background(), Request{Method: "GET", Path: "/v1/status", IdempotencyKey: "pedido-" + "1"}, nil), ErrInvalidArgument)
	assert.Empty(t, s.Operations())
}

func TestDoClasses(t *testing.T) {
	t.Run("GET with Query repeats", func(t *testing.T) {
		s := fakeapi.New(t)
		s.Respond("get-status", fakeapi.Hangup(), fakeapi.JSON(200, fakeapi.ServiceStatus()))
		c := newTestClient(t, s)
		instrument(c)
		var out ServiceStatus
		require.NoError(t, c.Do(context.Background(), Request{Method: "GET", Path: "/v1/status", Query: url.Values{"x": {"1"}}}, &out))
		reqs := s.Requests("get-status")
		require.Len(t, reqs, 2)
		assert.Equal(t, "1", reqs[1].Query.Get("x"))
	})
	t.Run("POST with key repeats with it", func(t *testing.T) {
		s := fakeapi.New(t)
		s.Respond("issue-invoice", fakeapi.Hangup(), fakeapi.JSON(201, fakeapi.Receipt()))
		c := newTestClient(t, s)
		instrument(c)
		key := "pedido-" + "0003"
		var out map[string]any
		require.NoError(t, c.Do(context.Background(), Request{Method: "POST", Path: "/v1/invoices", Body: fakeapi.InvoiceRequest(), IdempotencyKey: key}, &out))
		reqs := s.Requests("issue-invoice")
		require.Len(t, reqs, 2)
		for _, r := range reqs {
			assert.Equal(t, key, r.Header.Get("Idempotency-Key"))
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		}
		assert.NotEmpty(t, out["id"])
	})
	t.Run("POST without key does not repeat", func(t *testing.T) {
		s := fakeapi.New(t)
		s.Respond("email-receipt", fakeapi.Hangup())
		c := newTestClient(t, s)
		instrument(c)
		err := c.Do(context.Background(), Request{Method: "POST", Path: "/v1/receipts/" + fakeapi.ID("rcp") + "/email", Body: map[string]any{}}, nil)
		var ce *ConnectionError
		require.ErrorAs(t, err, &ce)
		assert.Len(t, s.Requests("email-receipt"), 1)
	})
	t.Run("PATCH is like POST without key", func(t *testing.T) {
		s := fakeapi.New(t)
		s.Respond("update-issuer", fakeapi.Hangup())
		c := newTestClient(t, s)
		instrument(c)
		err := c.Do(context.Background(), Request{Method: "PATCH", Path: "/v1/issuers/" + fakeapi.ID("iss"), Body: map[string]any{"active": true}}, nil)
		var ce *ConnectionError
		require.ErrorAs(t, err, &ce)
		assert.Len(t, s.Requests("update-issuer"), 1)
	})
}

type countingBody struct{ n *atomic.Int32 }

func (b countingBody) MarshalJSON() ([]byte, error) {
	b.n.Add(1)
	return json.Marshal(map[string]any{})
}

func TestDoDecodes(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("get-status", fakeapi.JSON(200, fakeapi.ServiceStatus()))
	s.Respond("delete-issuer-certificate", fakeapi.Bytes(204, "", nil))
	s.Respond("email-receipt", fakeapi.Hangup())
	c := newTestClient(t, s)
	instrument(c)
	var out ServiceStatus
	require.NoError(t, c.Do(context.Background(), Request{Method: "GET", Path: "/v1/status"}, &out))
	assert.Equal(t, "pruebas", string(out.Environment))
	require.NoError(t, c.Do(context.Background(), Request{Method: "DELETE", Path: "/v1/issuers/" + fakeapi.ID("iss") + "/certificate"}, nil))

	var n atomic.Int32
	_ = c.Do(context.Background(), Request{Method: "POST", Path: "/v1/receipts/" + fakeapi.ID("rcp") + "/email", Body: countingBody{&n}}, nil)
	assert.EqualValues(t, 1, n.Load())

	s.Respond("get-status", fakeapi.Raw(200, "application/json", []byte("{"), nil))
	err := c.Do(context.Background(), Request{Method: "GET", Path: "/v1/status"}, &out)
	var de *DecodeError
	require.ErrorAs(t, err, &de)
}

func TestDoNeverReachesTheUploadRoute(t *testing.T) {
	s := fakeapi.New(t)
	c := newTestClient(t, s)
	for _, p := range []string{
		"/v1/certificate-uploads/eup_abc", "/v1/certificate-uploads", "/v1/Certificate-Uploads/eup_abc",
		"/v1/%63ertificate-uploads/eup_abc", "/v1/CERTIFICATE-UPLOADS/x",
	} {
		for _, m := range []string{"PUT", "POST", "GET", "DELETE", "PATCH"} {
			err := c.Do(context.Background(), Request{Method: m, Path: p, Body: map[string]string{"a": "b"}}, nil)
			require.ErrorIs(t, err, ErrInvalidArgument, m+" "+p)
			assert.NotContains(t, err.Error(), "eup_abc")
		}
	}
	assert.Empty(t, s.Operations())
}
