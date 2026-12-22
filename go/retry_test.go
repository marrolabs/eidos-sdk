package eidos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/marrolabs/eidos-sdk/go/internal/gen"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recorder replaces the client's sleep and jitter: waits are noted, never slept.
type recorder struct {
	mu            sync.Mutex
	sleeps, jmaxs []time.Duration
}

func instrument(c *Client) *recorder {
	r := &recorder{}
	c.sleep = func(ctx context.Context, d time.Duration) error {
		r.mu.Lock()
		r.sleeps = append(r.sleeps, d)
		r.mu.Unlock()
		return ctx.Err()
	}
	c.jitter = func(m time.Duration) time.Duration {
		r.mu.Lock()
		r.jmaxs = append(r.jmaxs, m)
		r.mu.Unlock()
		return m
	}
	return r
}

type classCase struct {
	name  string
	class retryClass
	op    string
	ok    fakeapi.Response
	call  func(ctx context.Context, c *Client, body []byte) (*http.Response, error)
}

func multipartUpload(t testing.TB) (contentType string, body []byte) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	fw, err := w.CreateFormFile("p12", "f.p12")
	require.NoError(t, err)
	_, _ = fw.Write([]byte("x"))
	require.NoError(t, w.WriteField("pass"+"word", strings.Repeat("a", 8)))
	require.NoError(t, w.Close())
	return w.FormDataContentType(), b.Bytes()
}

func classCases() []classCase {
	return []classCase{
		{"read", classRead, "get-status", fakeapi.JSON(200, fakeapi.ServiceStatus()),
			func(ctx context.Context, c *Client, _ []byte) (*http.Response, error) { return c.gen.GetStatus(ctx) }},
		{"emission", classEmission, "issue-invoice", fakeapi.JSON(201, fakeapi.Receipt()),
			func(ctx context.Context, c *Client, body []byte) (*http.Response, error) {
				k := policyOf(ctx).idempotencyKey
				return c.gen.IssueInvoiceWithBody(ctx, &gen.IssueInvoiceParams{IdempotencyKey: &k}, "application/json", bytes.NewReader(body))
			}},
		{"unsafe", classUnsafe, "email-receipt", fakeapi.JSON(202, fakeapi.EmailAccepted()),
			func(ctx context.Context, c *Client, body []byte) (*http.Response, error) {
				return c.gen.EmailReceiptWithBody(ctx, fakeapi.ID("rcp"), "application/json", bytes.NewReader(body))
			}},
		{"upload", classUpload, "upload-certificate", fakeapi.JSON(200, fakeapi.IssuerCertificate()),
			func(ctx context.Context, c *Client, body []byte) (*http.Response, error) {
				ct, mp := multipartUpload(nil)
				_ = body
				return c.gen.UploadCertificateWithBody(ctx, fakeapi.ID("eup"), ct, bytes.NewReader(mp))
			}},
	}
}

func (cc classCase) body(t testing.TB) []byte {
	switch cc.class {
	case classEmission:
		b, err := json.Marshal(fakeapi.InvoiceRequest())
		require.NoError(t, err)
		return b
	case classUnsafe:
		return []byte(`{}`)
	}
	return nil
}

func genKey(t testing.TB, i int) string {
	return fmt.Sprintf("call-%s-%d", t.Name()[:min(len(t.Name()), 6)], i)
}

type outcome struct {
	err  error
	reqs []fakeapi.Request
	rec  *recorder
	key  string
}

// run queues the responses (the placeholder okMark stands for the class's success),
// makes one logical call and checks the invariants every row shares.
func (cc classCase) run(t *testing.T, queue []fakeapi.Response, opts ...Option) outcome {
	t.Helper()
	s := fakeapi.New(t)
	s.Respond(cc.op, queue...)
	c := newTestClient(t, s, opts...)
	rec := instrument(c)
	key := ""
	if cc.class == classEmission {
		key = genKey(t, 1)
	}
	body := cc.body(t)
	resp, err := cc.call(withPolicy(context.Background(), callPolicy{class: cc.class, idempotencyKey: key}), c, body)
	if err == nil {
		_ = resp.Body.Close()
	}
	reqs := s.Requests(cc.op)
	for _, r := range reqs {
		if cc.class == classEmission {
			assert.Equal(t, key, r.Header.Get("Idempotency-Key"), "same key on every attempt")
			assert.Equal(t, body, r.Body, "same bytes on every attempt")
		}
		if cc.class == classUnsafe {
			assert.Equal(t, body, r.Body, "same bytes on every attempt")
		}
		assert.Equal(t, reqs[0].Body, r.Body, "same bytes on every attempt")
	}
	return outcome{err: err, reqs: reqs, rec: rec, key: key}
}

func kind(err error) string {
	var e *Error
	var ce *ConnectionError
	switch {
	case err == nil:
		return "ok"
	case errors.As(err, &e):
		return fmt.Sprintf("err%d", e.Status)
	case errors.As(err, &ce):
		return "conn"
	}
	return "other:" + err.Error()
}

type want struct {
	n     int
	out   string
	waits []time.Duration // nil: not checked
}

var none = []time.Duration{}

func w(n int, out string, waits ...time.Duration) want {
	if waits == nil {
		waits = none
	}
	return want{n, out, waits}
}

// sequence is what the fake answers in order; ok stands for the class's success.
type sequence func(ok fakeapi.Response) []fakeapi.Response

func edgeProblem(status int, code string, h http.Header) fakeapi.Response {
	b, _ := json.Marshal(map[string]any{
		"type": "https://api.eidos.marrolabs.com/errors/" + code, "title": code, "status": status,
		"code": code, "request_id": "req_edge",
	})
	return fakeapi.Raw(status, "application/problem+json", b, h)
}

func html(status int, h http.Header) fakeapi.Response {
	return fakeapi.Raw(status, "text/html", []byte("<html>edge</html>"), h)
}

func ra(v string) http.Header { return http.Header{"Retry-After": {v}} }

func TestRetryTable(t *testing.T) {
	all := func(x want) map[string]want {
		return map[string]want{"read": x, "emission": x, "unsafe": x, "upload": x}
	}
	rows := []struct {
		name string
		seq  sequence
		want map[string]want
	}{
		{"network error then 200",
			func(ok fakeapi.Response) []fakeapi.Response { return []fakeapi.Response{fakeapi.Hangup(), ok} },
			map[string]want{"read": w(2, "ok", 500*time.Millisecond), "emission": w(2, "ok", 500*time.Millisecond), "unsafe": w(1, "conn"), "upload": w(1, "conn")}},
		{"409 idempotency_in_progress twice then success",
			func(ok fakeapi.Response) []fakeapi.Response {
				p := edgeProblem(409, "idempotency_in_progress", nil)
				return []fakeapi.Response{p, p, ok}
			},
			map[string]want{"read": w(1, "err409"), "emission": w(3, "ok", time.Second, time.Second), "unsafe": w(1, "err409"), "upload": w(1, "err409")}},
		{"429 Retry-After 2",
			func(ok fakeapi.Response) []fakeapi.Response {
				return []fakeapi.Response{edgeProblem(429, "rate_limited", ra("2")), ok}
			}, all(w(2, "ok", 2*time.Second))},
		{"429 edge HTML Retry-After 1",
			func(ok fakeapi.Response) []fakeapi.Response { return []fakeapi.Response{html(429, ra("1")), ok} },
			all(w(2, "ok", time.Second))},
		{"429 without Retry-After",
			func(ok fakeapi.Response) []fakeapi.Response {
				return []fakeapi.Response{edgeProblem(429, "rate_limited", nil), ok}
			}, all(w(2, "ok", 500*time.Millisecond))},
		{"429 Retry-After above the cap",
			func(ok fakeapi.Response) []fakeapi.Response {
				return []fakeapi.Response{edgeProblem(429, "rate_limited", ra("3600"))}
			}, all(w(1, "err429"))},
		{"503 with Problem",
			func(ok fakeapi.Response) []fakeapi.Response {
				return []fakeapi.Response{edgeProblem(503, "service_unavailable", nil), ok}
			},
			map[string]want{"read": w(2, "ok", 500*time.Millisecond), "emission": w(2, "ok", 500*time.Millisecond), "unsafe": w(2, "ok", 500*time.Millisecond), "upload": w(1, "err503")}},
		{"503 edge HTML with Retry-After",
			func(ok fakeapi.Response) []fakeapi.Response { return []fakeapi.Response{html(503, ra("3")), ok} },
			map[string]want{"read": w(2, "ok", 3*time.Second), "emission": w(2, "ok", 3*time.Second), "unsafe": w(2, "ok", 3*time.Second), "upload": w(1, "err503")}},
		{"503 upload_busy",
			func(ok fakeapi.Response) []fakeapi.Response {
				return []fakeapi.Response{edgeProblem(503, "upload_busy", nil), ok}
			},
			all(w(2, "ok", 500*time.Millisecond))},
		{"500",
			func(ok fakeapi.Response) []fakeapi.Response {
				return []fakeapi.Response{edgeProblem(500, "internal_error", nil)}
			}, all(w(1, "err500"))},
		{"502 edge HTML",
			func(ok fakeapi.Response) []fakeapi.Response { return []fakeapi.Response{html(502, nil), ok} },
			map[string]want{"read": w(2, "ok", 500*time.Millisecond), "emission": w(2, "ok", 500*time.Millisecond), "unsafe": w(1, "err502"), "upload": w(1, "err502")}},
		{"504 edge HTML",
			func(ok fakeapi.Response) []fakeapi.Response { return []fakeapi.Response{html(504, nil), ok} },
			map[string]want{"read": w(2, "ok", 500*time.Millisecond), "emission": w(2, "ok", 500*time.Millisecond), "unsafe": w(1, "err504"), "upload": w(1, "err504")}},
		{"3xx is not followed",
			func(ok fakeapi.Response) []fakeapi.Response {
				return []fakeapi.Response{fakeapi.Raw(302, "text/html", []byte("x"), http.Header{"Location": {"https://elsewhere.invalid/"}})}
			}, all(w(1, "err302"))},
		{"413 without body",
			func(ok fakeapi.Response) []fakeapi.Response {
				return []fakeapi.Response{fakeapi.Raw(413, "", nil, nil)}
			},
			all(w(1, "err413"))},
	}
	for _, status := range []int{400, 401, 402, 403, 404, 410, 422} {
		rows = append(rows, struct {
			name string
			seq  sequence
			want map[string]want
		}{fmt.Sprintf("%d is final", status),
			func(ok fakeapi.Response) []fakeapi.Response {
				return []fakeapi.Response{edgeProblem(status, "invalid_request", nil)}
			}, all(w(1, fmt.Sprintf("err%d", status)))})
	}
	rows = append(rows, struct {
		name string
		seq  sequence
		want map[string]want
	}{"409 with another code is final",
		func(ok fakeapi.Response) []fakeapi.Response {
			return []fakeapi.Response{edgeProblem(409, "reference_taken", nil)}
		},
		all(w(1, "err409"))})

	for _, row := range rows {
		for _, cc := range classCases() {
			t.Run(row.name+"/"+cc.name, func(t *testing.T) {
				wt := row.want[cc.name]
				got := cc.run(t, row.seq(cc.ok)[:wt.n])
				assert.Len(t, got.reqs, wt.n)
				assert.Equal(t, wt.out, kind(got.err))
				if wt.waits != nil {
					assert.Equal(t, wt.waits, append([]time.Duration{}, got.rec.sleeps...))
				}
				var e *Error
				if errors.As(got.err, &e) {
					assert.Equal(t, got.key, e.IdempotencyKey)
				}
				var ce *ConnectionError
				if errors.As(got.err, &ce) {
					assert.Equal(t, got.key, ce.IdempotencyKey)
				}
			})
		}
	}
}

func TestRetryAfterAboveTheCapIsReported(t *testing.T) {
	for _, cc := range classCases() {
		t.Run(cc.name, func(t *testing.T) {
			got := cc.run(t, []fakeapi.Response{edgeProblem(429, "rate_limited", ra("3600"))})
			var e *Error
			require.ErrorAs(t, got.err, &e)
			assert.Equal(t, time.Hour, e.RetryAfter)
			assert.Len(t, got.reqs, 1)
			assert.Empty(t, got.rec.sleeps)
		})
	}
}

func TestIdempotencyInProgressExhausted(t *testing.T) {
	cc := classCases()[1]
	p := edgeProblem(409, "idempotency_in_progress", nil)
	got := cc.run(t, []fakeapi.Response{p, p, p, p})
	var e *Error
	require.ErrorAs(t, got.err, &e)
	assert.Equal(t, got.key, e.IdempotencyKey)
	assert.Equal(t, CodeIdempotencyInProgress, e.Code)
	assert.Len(t, got.reqs, 4)
}

func TestMaxRetriesExhaustedGivesTheLastError(t *testing.T) {
	cc := classCases()[0]
	p := edgeProblem(503, "service_unavailable", nil)
	got := cc.run(t, []fakeapi.Response{p, p, p}, WithRetryPolicy(RetryPolicy{MaxRetries: 2, BaseDelay: time.Second, MaxDelay: time.Second}))
	assert.Equal(t, "err503", kind(got.err))
	assert.Len(t, got.reqs, 3)
}

func TestEmptyRetryPolicyNeverRetries(t *testing.T) {
	for _, cc := range classCases()[:2] {
		t.Run(cc.name, func(t *testing.T) {
			got := cc.run(t, []fakeapi.Response{fakeapi.Hangup()}, WithRetryPolicy(RetryPolicy{}))
			assert.Equal(t, "conn", kind(got.err))
			assert.Len(t, got.reqs, 1)
			got = cc.run(t, []fakeapi.Response{edgeProblem(429, "rate_limited", ra("1"))}, WithRetryPolicy(RetryPolicy{}))
			assert.Equal(t, "err429", kind(got.err))
			assert.Len(t, got.reqs, 1)
		})
	}
}

func TestBackoffIsExponentialWithFullJitter(t *testing.T) {
	cc := classCases()[0]
	p := edgeProblem(503, "service_unavailable", nil)
	pol := DefaultRetryPolicy()
	pol.MaxRetries = 6
	got := cc.run(t, []fakeapi.Response{p, p, p, p, p, p, p}, WithRetryPolicy(pol))
	assert.Equal(t, "err503", kind(got.err))
	assert.Equal(t, []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second}, got.rec.jmaxs)
}

func TestDefaultRetryPolicy(t *testing.T) {
	assert.Equal(t, RetryPolicy{MaxRetries: 3, BaseDelay: 500 * time.Millisecond, MaxDelay: 8 * time.Second, MaxRetryAfter: 30 * time.Second}, DefaultRetryPolicy())
}

func TestCancelDuringTheWaitReturnsAtOnce(t *testing.T) {
	for _, cc := range classCases()[:2] {
		t.Run(cc.name, func(t *testing.T) {
			s := fakeapi.New(t)
			s.Respond(cc.op, fakeapi.Hangup())
			c := newTestClient(t, s)
			ctx, cancel := context.WithCancel(context.Background())
			c.sleep = func(ctx context.Context, d time.Duration) error { cancel(); return ctx.Err() }
			c.jitter = func(m time.Duration) time.Duration { return m }
			key := ""
			if cc.class == classEmission {
				key = genKey(t, 1)
			}
			_, err := cc.call(withPolicy(ctx, callPolicy{class: cc.class, idempotencyKey: key}), c, cc.body(t))
			require.ErrorIs(t, err, context.Canceled)
			var ce *ConnectionError
			require.ErrorAs(t, err, &ce)
			assert.Equal(t, key, ce.IdempotencyKey)
			assert.Len(t, s.Requests(cc.op), 1)
		})
	}
}

func TestCallerCancellationIsNotRetried(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("get-status", fakeapi.Delay(5*time.Second, fakeapi.JSON(200, fakeapi.ServiceStatus())))
	c := newTestClient(t, s)
	rec := instrument(c)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err := c.gen.GetStatus(withPolicy(ctx, callPolicy{class: classRead}))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Empty(t, rec.sleeps)
	assert.Len(t, s.Requests("get-status"), 1)
}

func TestAttemptTimeoutIsANetworkError(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("get-status", fakeapi.Delay(2*time.Second, fakeapi.JSON(200, fakeapi.ServiceStatus())), fakeapi.JSON(200, fakeapi.ServiceStatus()))
	c := newTestClient(t, s, WithTimeout(200*time.Millisecond))
	instrument(c)
	resp, err := c.gen.GetStatus(withPolicy(context.Background(), callPolicy{class: classRead}))
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Len(t, s.Requests("get-status"), 2)
}

func TestKeyFunctionIsCalledOncePerCall(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("get-status", fakeapi.Hangup(), fakeapi.Hangup(), fakeapi.JSON(200, fakeapi.ServiceStatus()))
	var n int
	c, err := NewClient(WithBaseURL(s.URL()), WithAPIKeyFunc(func(context.Context) (string, error) { n++; return testKey("test"), nil }))
	require.NoError(t, err)
	instrument(c)
	resp, err := c.gen.GetStatus(withPolicy(context.Background(), callPolicy{class: classRead}))
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, 1, n)
	assert.Len(t, s.Requests("get-status"), 3)
}
