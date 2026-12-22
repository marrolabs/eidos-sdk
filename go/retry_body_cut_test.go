package eidos

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func jsonOf(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

// cutOf turns a class's success into the same answer cut halfway through its body.
func cutOf(t *testing.T, cc classCase) fakeapi.Response {
	t.Helper()
	switch cc.class {
	case classEmission:
		return fakeapi.CutBody(201, "application/json", jsonOf(t, fakeapi.Receipt()), 20)
	case classRead:
		return fakeapi.CutBody(200, "application/json", jsonOf(t, fakeapi.ServiceStatus()), 20)
	case classUnsafe:
		return fakeapi.CutBody(202, "application/json", jsonOf(t, fakeapi.EmailAccepted()), 5)
	}
	return fakeapi.CutBody(200, "application/json", jsonOf(t, fakeapi.IssuerCertificate()), 20)
}

// A cut while reading a 2xx body is a network error of that attempt: reads and
// emissions repeat it (an emission with the same key and bytes), the other
// classes report it as a ConnectionError and send nothing again.
func TestBodyCutOnSuccessFollowsTheClassPolicy(t *testing.T) {
	for _, cc := range classCases() {
		t.Run(cc.name, func(t *testing.T) {
			s := fakeapi.New(t)
			s.Respond(cc.op, cutOf(t, cc))
			retried := cc.class == classRead || cc.class == classEmission
			if retried {
				s.Respond(cc.op, cc.ok)
			}
			c := newTestClient(t, s)
			rec := instrument(c)
			key := ""
			if cc.class == classEmission {
				key = genKey(t, 1)
			}
			body := cc.body(t)
			resp, err := cc.call(withPolicy(context.Background(), callPolicy{class: cc.class, idempotencyKey: key}), c, body)
			if retried {
				require.NoError(t, err)
				_, rerr := io.ReadAll(resp.Body)
				require.NoError(t, rerr)
				reqs := s.Requests(cc.op)
				require.Len(t, reqs, 2)
				assert.Equal(t, reqs[0].Body, reqs[1].Body)
				assert.Equal(t, reqs[0].Header.Get("Idempotency-Key"), reqs[1].Header.Get("Idempotency-Key"))
				assert.Equal(t, key, reqs[1].Header.Get("Idempotency-Key"))
				assert.Equal(t, []time.Duration{500 * time.Millisecond}, rec.sleeps)
				return
			}
			// Unsafe and upload: the cut surfaces while the body is decoded, once.
			require.NoError(t, err)
			_, derr := decodeJSON[map[string]any](resp, callPolicy{class: cc.class}, resp.StatusCode)
			assert.Equal(t, "conn", kind(derr))
			assert.Len(t, s.Requests(cc.op), 1)
			assert.Empty(t, rec.sleeps)
		})
	}
}

func TestBodyCutExhaustsRetriesAsConnectionError(t *testing.T) {
	s := fakeapi.New(t)
	cut := fakeapi.CutBody(200, "application/json", jsonOf(t, fakeapi.ServiceStatus()), 10)
	s.Respond("get-status", cut, cut, cut, cut)
	c := newTestClient(t, s, WithRetryPolicy(RetryPolicy{MaxRetries: 3}))
	instrument(c)
	_, err := c.gen.GetStatus(withPolicy(context.Background(), callPolicy{class: classRead}))
	assert.Equal(t, "conn", kind(err))
	assert.Len(t, s.Requests("get-status"), 4)
}

func TestDownloadsRetryACutBody(t *testing.T) {
	xml := []byte("<factura id=\"comprobante\"><x/></factura>")
	pdf := []byte("%PDF-1.4\n\x00\x01\xff binary")
	for _, d := range []struct {
		op, ct string
		body   []byte
		get    func(c *Client, id string) ([]byte, error)
	}{
		{"get-receipt-xml", "application/xml", xml, func(c *Client, id string) ([]byte, error) { return c.Receipts.XML(context.Background(), id) }},
		{"get-receipt-ride", "application/pdf", pdf, func(c *Client, id string) ([]byte, error) { return c.Receipts.RIDE(context.Background(), id) }},
	} {
		t.Run(d.op, func(t *testing.T) {
			s := fakeapi.New(t)
			s.Respond(d.op, fakeapi.CutBody(200, d.ct, d.body, 7), fakeapi.Bytes(200, d.ct, d.body))
			c := newTestClient(t, s)
			instrument(c)
			got, err := d.get(c, fakeapi.ID("rcp"))
			require.NoError(t, err)
			assert.Equal(t, d.body, got)
			assert.Len(t, s.Requests(d.op), 2)
		})
	}
}

// A body over the cap is still a DecodeError, never a retry.
func TestOversizedBodyIsNotRetried(t *testing.T) {
	old := maxResponseBytes
	t.Cleanup(func() { maxResponseBytes = old })
	maxResponseBytes = 64
	s := fakeapi.New(t)
	s.Respond("get-receipt-xml", fakeapi.Bytes(200, "application/xml", append([]byte("<a>"), make([]byte, 200)...)))
	c := newTestClient(t, s)
	_, err := c.Receipts.XML(context.Background(), fakeapi.ID("rcp"))
	var de *DecodeError
	require.ErrorAs(t, err, &de)
	assert.Len(t, s.Requests("get-receipt-xml"), 1)
}
