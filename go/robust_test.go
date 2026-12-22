package eidos

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- helpers ---------------------------------------------------------------

// countingRT counts the response bodies the transport hands out and the ones
// that get closed.
type countingRT struct {
	base           http.RoundTripper
	opened, closed atomic.Int64
}

type countedBody struct {
	io.ReadCloser
	once sync.Once
	rt   *countingRT
}

func (b *countedBody) Close() error {
	b.once.Do(func() { b.rt.closed.Add(1) })
	return b.ReadCloser.Close()
}

func (c *countingRT) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := c.base.RoundTrip(req)
	if err == nil && resp != nil && resp.Body != nil {
		c.opened.Add(1)
		resp.Body = &countedBody{ReadCloser: resp.Body, rt: c}
	}
	return resp, err
}

func jsonBytes(t testing.TB, v any) []byte {
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

// leakGuard records the goroutines now and, when the returned function runs,
// waits for them to come back down (the caller has released handlers, closed
// idle connections and the server by then).
func leakGuard(t *testing.T) func() {
	t.Helper()
	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	base := runtime.NumGoroutine()
	return func() {
		t.Helper()
		var n int
		for i := 0; i < 100; i++ {
			runtime.GC()
			n = runtime.NumGoroutine()
			if n <= base {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		var buf bytes.Buffer
		_ = pprof.Lookup("goroutine").WriteTo(&buf, 1)
		t.Fatalf("goroutines: %d before, %d after\n%.6000s", base, n, buf.String())
	}
}

type env struct {
	srv     *httptest.Server
	tr      *http.Transport
	rt      *countingRT
	release chan struct{}
	c       *Client
	once    sync.Once
}

func (e *env) stop() {
	e.once.Do(func() {
		close(e.release)
		e.tr.CloseIdleConnections()
		e.srv.Close()
		e.tr.CloseIdleConnections()
	})
}

func newEnv(t *testing.T, h func(w http.ResponseWriter, r *http.Request, release <-chan struct{}), opts ...Option) *env {
	t.Helper()
	e := &env{release: make(chan struct{})}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r, e.release) }))
	e.tr = newTransport()
	e.rt = &countingRT{base: e.tr}
	all := append([]Option{WithAPIKey(testKey("test")), WithBaseURL(e.srv.URL), WithHTTPClient(&http.Client{Transport: e.rt}),
		WithRetryPolicy(RetryPolicy{MaxRetries: 2, BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond, MaxRetryAfter: time.Second})}, opts...)
	c, err := NewClient(all...)
	require.NoError(t, err)
	e.c = c
	t.Cleanup(e.stop)
	return e
}

func writeJSON(w http.ResponseWriter, status int, b []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

// ---- 2. concurrency ---------------------------------------------------------

func TestSharedClientConcurrentMixedCalls(t *testing.T) {
	status := jsonBytes(t, fakeapi.ServiceStatus())
	rec := jsonBytes(t, fakeapi.Receipt())
	var flaky atomic.Int64
	keys := map[string]string{"A": testKey("test"), "B": otherKey("test")}
	var bad atomic.Int64
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
		who := r.URL.Query().Get("who")
		if who != "" && r.Header.Get("Authorization") != "Bearer "+keys[who] {
			bad.Add(1) // a call went out with another client's key
		}
		switch {
		case r.URL.Path == "/v1/status":
			if flaky.Add(1)%7 == 0 {
				w.Header().Set("Retry-After", "0")
				writeJSON(w, 429, []byte(`{}`))
				return
			}
			writeJSON(w, 200, status)
		case strings.HasPrefix(r.URL.Path, "/v1/receipts/"):
			writeJSON(w, 200, rec)
		case r.URL.Path == "/v1/receipts":
			writeJSON(w, 200, jsonBytes(t, fakeapi.ReceiptList(false, fakeapi.Receipt(), fakeapi.Receipt())))
		case r.URL.Path == "/v1/events":
			writeJSON(w, 200, jsonBytes(t, fakeapi.EventList(false, fakeapi.Event("webhook.test"))))
		default:
			writeJSON(w, 404, []byte(`{}`))
		}
	}, WithRetryPolicy(RetryPolicy{MaxRetries: 10, BaseDelay: time.Millisecond, MaxDelay: 2 * time.Millisecond, MaxRetryAfter: time.Second}))
	cb, err := e.c.WithAPIKey(otherKey("test"))
	require.NoError(t, err)

	var wg sync.WaitGroup
	errs := make(chan error, 4000)
	for g := 0; g < 100; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			c, who := e.c, "A"
			if g%2 == 1 {
				c, who = cb, "B"
			}
			ctx := context.Background()
			for i := 0; i < 10; i++ {
				var err error
				switch (g + i) % 6 {
				case 0:
					_, err = c.Status.Get(ctx)
				case 1:
					_, err = c.Receipts.Get(ctx, fakeapi.ID("rec"))
				case 2:
					n := 0
					for _, ierr := range c.Receipts.All(ctx, nil) {
						if ierr != nil {
							err = ierr
							break
						}
						n++
					}
					if err == nil && n != 2 {
						err = fmt.Errorf("All yielded %d", n)
					}
				case 3:
					for ev, ierr := range c.Events.Iterate(ctx, 0, nil) {
						if ierr != nil {
							err = ierr
						}
						_ = ev
					}
				case 4:
					var out map[string]any
					err = c.Do(ctx, Request{Method: "GET", Path: "/v1/status", Query: map[string][]string{"who": {who}}}, &out)
				case 5:
					cctx, cancel := context.WithTimeout(ctx, time.Millisecond)
					_, err = c.Status.Get(cctx)
					cancel()
					var se *Error // a 429 that lands as the deadline expires is returned as is
					if err != nil && !errors.Is(err, context.DeadlineExceeded) && !errors.As(err, &se) {
						errs <- err
					}
					err = nil
				}
				if err != nil {
					errs <- err
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("call failed: %v", err)
		break
	}
	assert.Zero(t, bad.Load(), "a request carried another client's key")
	// derived client leaves the parent's key alone
	_, err = e.c.Status.Get(context.Background())
	require.NoError(t, err)
}

// The Client value is copied by WithAPIKey: the copy must not share the
// parent's services (a parent's service would call with the parent's key).
func TestWithAPIKeyDoesNotShareServices(t *testing.T) {
	var seen sync.Map
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
		seen.Store(r.Header.Get("Authorization"), true)
		writeJSON(w, 200, jsonBytes(t, fakeapi.ServiceStatus()))
	})
	c2, err := e.c.WithAPIKey(otherKey("live"))
	require.NoError(t, err)
	_, err = c2.Status.Get(context.Background())
	require.NoError(t, err)
	_, ok := seen.Load("Bearer " + testKey("test"))
	assert.False(t, ok, "derived client used the parent's key")
	_, ok = seen.Load("Bearer " + otherKey("live"))
	assert.True(t, ok)
}

// ---- body close accounting ---------------------------------------------------

func TestEveryResponseBodyIsClosed(t *testing.T) {
	oldR, oldE := maxResponseBytes, maxErrorBytes
	t.Cleanup(func() { maxResponseBytes, maxErrorBytes = oldR, oldE })
	maxResponseBytes, maxErrorBytes = 4096, 1024
	rec := jsonBytes(t, fakeapi.Receipt())
	var n429 atomic.Int64
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
		id := strings.TrimPrefix(r.URL.Path, "/v1/receipts/")
		switch {
		case strings.HasSuffix(id, "/xml"):
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte("<a/>"))
			return
		case strings.HasSuffix(id, "/ride"):
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("nope"))
			return
		}
		switch id {
		case "ok":
			writeJSON(w, 200, rec)
		case "nf":
			w.Header().Set("Content-Type", "application/problem+json")
			writeJSON(w, 404, []byte(`{"title":"x","code":"receipt_not_found","status":404}`))
		case "big500":
			w.WriteHeader(500)
			_, _ = w.Write(bytes.Repeat([]byte("x"), 1<<20))
		case "r429":
			if n429.Add(1)%2 == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(429)
				return
			}
			writeJSON(w, 200, rec)
		case "toolarge":
			writeJSON(w, 200, append(append([]byte{}, rec...), bytes.Repeat([]byte(" "), 8192)...))
		case "garbage":
			writeJSON(w, 200, []byte("not json"))
		case "empty":
			w.WriteHeader(200)
		case "nocontent":
			w.WriteHeader(204)
		default:
			w.WriteHeader(302)
		}
	})
	ctx := context.Background()
	for _, id := range []string{"ok", "nf", "big500", "r429", "toolarge", "garbage", "empty", "nocontent", "redirect", "ok/xml", "ok/ride"} {
		_, _ = e.c.Receipts.Get(ctx, id)
		var out map[string]any
		_ = e.c.Do(ctx, Request{Method: "GET", Path: "/v1/receipts/" + id}, &out)
		_ = e.c.Do(ctx, Request{Method: "GET", Path: "/v1/receipts/" + id}, nil)
	}
	_, _ = e.c.Receipts.XML(ctx, "ok")
	_, _ = e.c.Receipts.RIDE(ctx, "ok")
	_, _ = e.c.Receipts.XML(ctx, "ok/ride")
	for range e.c.Receipts.All(ctx, nil) {
		break
	}
	require.Greater(t, e.rt.opened.Load(), int64(20))
	assert.Equal(t, e.rt.opened.Load(), e.rt.closed.Load(), "every response body the transport returned must be closed")
}

// ---- goroutine leaks --------------------------------------------------------

func TestNoGoroutineLeaks(t *testing.T) {
	list := jsonBytes(t, fakeapi.ReceiptList(true, fakeapi.Receipt(), fakeapi.Receipt(), fakeapi.Receipt()))
	events := jsonBytes(t, fakeapi.EventList(true, fakeapi.Event("webhook.test"), fakeapi.Event("webhook.test")))
	rec := jsonBytes(t, fakeapi.Receipt())
	cases := []struct {
		name string
		h    func(w http.ResponseWriter, r *http.Request, release <-chan struct{})
		run  func(t *testing.T, c *Client)
	}{
		{"cancelled in flight",
			func(w http.ResponseWriter, r *http.Request, rel <-chan struct{}) {
				select {
				case <-rel:
				case <-r.Context().Done():
				}
			},
			func(t *testing.T, c *Client) {
				for i := 0; i < 20; i++ {
					ctx, cancel := context.WithCancel(context.Background())
					time.AfterFunc(20*time.Millisecond, cancel)
					_, err := c.Status.Get(ctx)
					require.ErrorIs(t, err, context.Canceled)
				}
			}},
		{"hangup",
			func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
				conn, _, _ := w.(http.Hijacker).Hijack()
				_ = conn.Close()
			},
			func(t *testing.T, c *Client) {
				for i := 0; i < 20; i++ {
					_, err := c.Status.Get(context.Background())
					var ce *ConnectionError
					require.ErrorAs(t, err, &ce)
				}
			}},
		{"stalled body",
			func(w http.ResponseWriter, r *http.Request, rel <-chan struct{}) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Content-Length", "100000")
				w.WriteHeader(200)
				_, _ = w.Write([]byte(`{"a":`))
				w.(http.Flusher).Flush()
				select {
				case <-rel:
				case <-r.Context().Done():
				}
			},
			func(t *testing.T, c *Client) {
				for i := 0; i < 10; i++ {
					start := time.Now()
					_, err := c.Status.Get(context.Background())
					require.Error(t, err)
					require.Less(t, time.Since(start), 5*time.Second)
				}
			}},
		{"iterators broken early",
			func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
				if r.URL.Path == "/v1/events" {
					writeJSON(w, 200, events)
					return
				}
				writeJSON(w, 200, list)
			},
			func(t *testing.T, c *Client) {
				for i := 0; i < 20; i++ {
					for range c.Receipts.All(context.Background(), nil) {
						break
					}
					for range c.Events.Iterate(context.Background(), 0, nil) {
						break
					}
					next, stop := iterPull(c)
					_, _ = next()
					stop()
				}
			}},
		{"huge error body never drained",
			func(w http.ResponseWriter, r *http.Request, rel <-chan struct{}) {
				w.WriteHeader(500)
				chunk := bytes.Repeat([]byte("x"), 64<<10)
				for i := 0; i < 200; i++ {
					if _, err := w.Write(chunk); err != nil {
						return
					}
				}
			},
			func(t *testing.T, c *Client) {
				for i := 0; i < 10; i++ {
					_, err := c.Receipts.Get(context.Background(), "x")
					var e *Error
					require.ErrorAs(t, err, &e)
				}
			}},
		{"retry wait cancelled",
			func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(503)
			},
			func(t *testing.T, c *Client) {
				for i := 0; i < 10; i++ {
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
					_, err := c.Receipts.Get(ctx, "x")
					cancel()
					require.Error(t, err)
				}
			}},
		{"abandoned success body (typed call returns after reading)",
			func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) { writeJSON(w, 200, rec) },
			func(t *testing.T, c *Client) {
				for i := 0; i < 20; i++ {
					_, err := c.Receipts.Get(context.Background(), "x")
					require.NoError(t, err)
				}
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			check := leakGuard(t)
			e := newEnv(t, tc.h, WithTimeout(400*time.Millisecond))
			tc.run(t, e.c)
			e.stop()
			check()
			assert.Equal(t, e.rt.opened.Load(), e.rt.closed.Load())
		})
	}
}

// iterPull exercises the iterator through iter.Pull as well (stop mid-walk).
func iterPull(c *Client) (func() (Receipt, bool), func()) {
	next, stop := pullReceipts(c)
	return func() (Receipt, bool) { return next() }, stop
}

// ---- 3. edge behaviour ------------------------------------------------------

func TestDeadlineShorterThanRetryWait(t *testing.T) {
	var calls atomic.Int64
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
		calls.Add(1)
		w.Header().Set("Retry-After", "20")
		w.WriteHeader(503)
	}, WithRetryPolicy(RetryPolicy{MaxRetries: 3, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetryAfter: 30 * time.Second}))
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := e.c.Status.Get(ctx)
	el := time.Since(start)
	require.Error(t, err)
	assert.Equal(t, int64(1), calls.Load())
	assert.Less(t, el, 2*time.Second)
	t.Logf("returned after %v with %T: %v", el, err, err)
	var se *Error
	require.ErrorAs(t, err, &se, "the server's 503 is returned, not the deadline")
	assert.Equal(t, 20*time.Second, se.RetryAfter)
}

func TestRetryAfterFormats(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	future := now.Add(7 * time.Second).UTC().Format(http.TimeFormat)
	past := now.Add(-time.Hour).UTC().Format(http.TimeFormat)
	rows := []struct {
		v    string
		want time.Duration
		ok   bool
	}{
		{"3", 3 * time.Second, true}, {" 3 ", 3 * time.Second, true}, {"0", 0, true}, {"-1", 0, false},
		{future, 7 * time.Second, true}, {past, 0, true},
		{"9223372036854775807", maxRetryAfter, true}, {"99999999999999999999", maxRetryAfter, true},
		{"abc", 0, false}, {"1.5", 0, false}, {"1e3", 0, false}, {"", 0, false}, {"+5", 0, false},
		{"Mon, 02 Jan 2006 15:04:05 GMT", 0, true}, {"Wed, 31 Dec 9999 23:59:59 GMT", maxRetryAfter, true},
		{"0x10", 0, false}, {"٣", 0, false},
	}
	for _, r := range rows {
		h := http.Header{}
		h.Set("Retry-After", r.v)
		d, ok := retryAfterHeader(h, now)
		assert.Equal(t, r.ok, ok, r.v)
		if ok {
			assert.Equal(t, r.want, d, r.v)
		}
	}
}

// A Retry-After too large for int64 is read as "absent" (backoff of a few ms),
// while one that fits is "too long to wait" (give up). Both mean "very long".
func TestHugeRetryAfterIsTreatedAsLongNotAsAbsent(t *testing.T) {
	var calls atomic.Int64
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
		calls.Add(1)
		w.Header().Set("Retry-After", "99999999999999999999")
		w.WriteHeader(429)
	}, WithRetryPolicy(RetryPolicy{MaxRetries: 3, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetryAfter: time.Minute}))
	_, err := e.c.Status.Get(context.Background())
	require.Error(t, err)
	assert.Equal(t, int64(1), calls.Load(), "a Retry-After over int64 is over the cap")
}

func TestStatusesThatAreNotSuccess(t *testing.T) {
	var second atomic.Int64
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
		if r.URL.Path == "/v1/landing" {
			second.Add(1)
			w.WriteHeader(200)
			return
		}
		code := 0
		fmt.Sscanf(r.URL.Query().Get("s"), "%d", &code)
		if code >= 300 && code < 400 {
			w.Header().Set("Location", "/v1/landing")
		}
		w.WriteHeader(code)
	}, WithRetryPolicy(RetryPolicy{}))
	for _, code := range []int{300, 301, 302, 303, 304, 307, 308, 400, 401, 418, 499, 500, 501, 505, 599} {
		var out map[string]any
		err := e.c.Do(context.Background(), Request{Method: "GET", Path: "/v1/status", Query: map[string][]string{"s": {fmt.Sprint(code)}}}, &out)
		var se *Error
		require.ErrorAs(t, err, &se, "status %d", code)
		assert.Equal(t, code, se.Status)
	}
	assert.Zero(t, second.Load(), "a redirect was followed")
	for _, code := range []int{200, 201, 202, 203, 204, 205, 206} {
		var out map[string]any
		err := e.c.Do(context.Background(), Request{Method: "GET", Path: "/v1/status", Query: map[string][]string{"s": {fmt.Sprint(code)}}}, &out)
		require.NoError(t, err, "status %d with an empty body and out != nil", code)
		assert.Empty(t, out)
		require.NoError(t, e.c.Do(context.Background(), Request{Method: "GET", Path: "/v1/status", Query: map[string][]string{"s": {fmt.Sprint(code)}}}, nil))
	}
}

type stubRT func(*http.Request) (*http.Response, error)

func (f stubRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A transport that returns an informational or unknown status must not make the
// SDK treat it as success (a custom transport can; net/http does not).
func TestInformationalAndUnknownStatuses(t *testing.T) {
	for _, code := range []int{100, 101, 102, 199, 600, 999, 0, -1} {
		rt := stubRT(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}, nil
		})
		c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("http://127.0.0.1:9"), WithHTTPClient(&http.Client{Transport: rt}), WithRetryPolicy(RetryPolicy{}))
		require.NoError(t, err)
		_, err = c.Status.Get(context.Background())
		var se *Error
		require.ErrorAs(t, err, &se, "status %d", code)
		assert.Equal(t, code, se.Status)
	}
}

func TestWrongContentTypesAndEmptyBodies(t *testing.T) {
	st := jsonBytes(t, fakeapi.ServiceStatus())
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
		switch r.URL.Query().Get("k") {
		case "text":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write(st)
		case "none":
			_, _ = w.Write(st) // sniffed by net/http
		case "empty":
		case "null":
			writeJSON(w, 200, []byte("null"))
		case "array":
			writeJSON(w, 200, []byte("[]"))
		case "bom":
			writeJSON(w, 200, append([]byte("\xef\xbb\xbf"), st...))
		case "problem-as-json":
			writeJSON(w, 409, []byte(`{"title":"t","code":"idempotency_in_progress","status":409}`))
		case "problem-with-bom":
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(404)
			_, _ = w.Write(append([]byte("\xef\xbb\xbf"), []byte(`{"title":"t","code":"receipt_not_found"}`)...))
		}
	}, WithRetryPolicy(RetryPolicy{}))
	get := func(k string) (any, error) {
		var out map[string]any
		err := e.c.Do(context.Background(), Request{Method: "GET", Path: "/v1/status", Query: map[string][]string{"k": {k}}}, &out)
		return out, err
	}
	var de *DecodeError
	_, err := get("text")
	t.Logf("text/plain with a JSON body: err=%v (the content type is ignored)", err)
	_, err = get("none")
	t.Logf("no content type: err=%v", err)
	_, err = get("empty")
	require.NoError(t, err, "an empty 2xx body leaves out untouched")
	v, err := get("null")
	t.Logf("null body into map: %v %v", v, err)
	_, err = get("array")
	require.ErrorAs(t, err, &de)
	_, err = get("bom")
	t.Logf("BOM-prefixed JSON: err=%v", err)
	_, err = c409(get)
	var se *Error
	require.ErrorAs(t, err, &se)
	t.Logf("409 as application/json: code=%q (problem recognised only with application/problem+json)", se.Code)
	_, err = get("problem-with-bom")
	require.ErrorAs(t, err, &se)
	t.Logf("problem with BOM: code=%q", se.Code)
	assert.Equal(t, 404, se.Status)
}

func c409(get func(string) (any, error)) (any, error) { return get("problem-as-json") }

func gz(t testing.TB, b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, err := w.Write(b)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func TestGzipBodies(t *testing.T) {
	st := jsonBytes(t, fakeapi.ServiceStatus())
	oldR, oldE := maxResponseBytes, maxErrorBytes
	t.Cleanup(func() { maxResponseBytes, maxErrorBytes = oldR, oldE })
	maxResponseBytes, maxErrorBytes = 1<<20, 4096
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("k") {
		case "ok":
			_, _ = w.Write(gz(t, st))
		case "bomb": // 8 MiB of spaces after a valid document: ~250 KB on the wire
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			_, _ = zw.Write(st)
			zeros := bytes.Repeat([]byte(" "), 1<<20)
			for i := 0; i < 8; i++ {
				_, _ = zw.Write(zeros)
			}
			_ = zw.Close()
			_, _ = w.Write(buf.Bytes())
		case "errbomb":
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(500)
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			zeros := bytes.Repeat([]byte(" "), 1<<20)
			for i := 0; i < 8; i++ {
				_, _ = zw.Write(zeros)
			}
			_ = zw.Close()
			_, _ = w.Write(buf.Bytes())
		case "corrupt":
			b := gz(t, st)
			_, _ = w.Write(b[:len(b)/2])
		case "lie": // says gzip, sends plain
			_, _ = w.Write(st)
		}
	}, WithRetryPolicy(RetryPolicy{}))
	get := func(k string) error {
		var out map[string]any
		return e.c.Do(context.Background(), Request{Method: "GET", Path: "/v1/status", Query: map[string][]string{"k": {k}}}, &out)
	}
	var ms0, ms1 runtime.MemStats
	require.NoError(t, get("ok"))
	runtime.GC()
	runtime.ReadMemStats(&ms0)
	var de *DecodeError
	require.ErrorAs(t, get("bomb"), &de)
	var se *Error
	require.ErrorAs(t, get("errbomb"), &se)
	runtime.ReadMemStats(&ms1)
	assert.Less(t, ms1.TotalAlloc-ms0.TotalAlloc, uint64(64<<20), "a decompression bomb allocated far beyond the cap")
	err := get("corrupt")
	require.Error(t, err)
	t.Logf("corrupt gzip: %T", err)
	err = get("lie")
	require.Error(t, err)
	t.Logf("gzip header on a plain body: %T", err)
}

func TestBodyCapBoundaries(t *testing.T) {
	oldR, oldE := maxResponseBytes, maxErrorBytes
	t.Cleanup(func() { maxResponseBytes, maxErrorBytes = oldR, oldE })
	maxResponseBytes, maxErrorBytes = 2048, 512
	st := jsonBytes(t, fakeapi.ServiceStatus())
	pad := func(n int) []byte { return append(append([]byte{}, st...), bytes.Repeat([]byte(" "), n-len(st))...) }
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
		var n int
		fmt.Sscanf(r.URL.Query().Get("n"), "%d", &n)
		chunked := r.URL.Query().Get("chunked") == "1"
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("err") == "1" {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(409)
			body := append([]byte(`{"title":"t","code":"reference_taken","status":409}`), bytes.Repeat([]byte(" "), n-len(`{"title":"t","code":"reference_taken","status":409}`))...)
			_, _ = w.Write(body)
			return
		}
		b := pad(n)
		if chunked {
			for i := 0; i < len(b); i += 100 {
				_, _ = w.Write(b[i:min(i+100, len(b))])
				w.(http.Flusher).Flush()
			}
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		_, _ = w.Write(b)
	}, WithRetryPolicy(RetryPolicy{}))
	for _, chunked := range []string{"0", "1"} {
		for _, n := range []int{2047, 2048, 2049, 4096} {
			var out map[string]any
			err := e.c.Do(context.Background(), Request{Method: "GET", Path: "/v1/status", Query: map[string][]string{"n": {fmt.Sprint(n)}, "chunked": {chunked}}}, &out)
			if n <= 2048 {
				assert.NoError(t, err, "n=%d chunked=%s", n, chunked)
			} else {
				var de *DecodeError
				assert.ErrorAs(t, err, &de, "n=%d chunked=%s", n, chunked)
			}
		}
		for _, n := range []int{511, 512, 513, 2000} {
			var out map[string]any
			err := e.c.Do(context.Background(), Request{Method: "GET", Path: "/v1/status", Query: map[string][]string{"n": {fmt.Sprint(n)}, "err": {"1"}}}, &out)
			var se *Error
			require.ErrorAs(t, err, &se)
			if n <= 512 {
				assert.Equal(t, "reference_taken", se.Code, "n=%d", n)
			} else {
				assert.Equal(t, "", se.Code, "n=%d (over the cap the body is dropped)", n)
			}
		}
	}
}

func pullReceipts(c *Client) (func() (Receipt, bool), func()) {
	seq := c.Receipts.All(context.Background(), nil)
	next, stop := iter.Pull2(seq)
	return func() (Receipt, bool) {
		r, _, ok := next()
		return r, ok
	}, stop
}

// ---- findings reproductions --------------------------------------------------

func TestJitterAtTheLargestDuration(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic: %v", r)
		}
	}()
	_ = defaultJitter(time.Duration(1<<63 - 1))
}

func TestBackoffCeilingDoesNotOverflow(t *testing.T) {
	p := RetryPolicy{BaseDelay: 1 << 62, MaxDelay: 1<<63 - 1}
	for n := 0; n < 4; n++ {
		if got := p.backoffCeiling(n); got < 1<<62 {
			t.Fatalf("backoffCeiling(%d) = %v (overflowed)", n, got)
		}
	}
}

func TestTypedIDsCannotBeDotSegments(t *testing.T) {
	rt := &recordingTransport{}
	c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("http://127.0.0.1:9"), WithHTTPClient(&http.Client{Transport: rt}), WithRetryPolicy(RetryPolicy{}))
	require.NoError(t, err)
	_, _ = c.Receipts.Get(context.Background(), "..")
	_ = c.Issuers.DeleteCertificate(context.Background(), "..")
	for _, u := range rt.urls {
		t.Logf("wire path: %s", u.EscapedPath())
	}
	assert.Empty(t, rt.urls, "an id of \"..\" must fail locally")
}

func TestTypedIDsMustNotBeEmpty(t *testing.T) {
	rt := &recordingTransport{}
	c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("http://127.0.0.1:9"), WithHTTPClient(&http.Client{Transport: rt}), WithRetryPolicy(RetryPolicy{}))
	require.NoError(t, err)
	_, _ = c.Receipts.Get(context.Background(), "")
	assert.Empty(t, rt.urls, "an empty id must fail locally")
}
