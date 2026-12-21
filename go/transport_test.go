package eidos

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedirectsAreNotFollowed(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(other.Close)
	s := fakeapi.New(t)
	s.Respond("get-status", fakeapi.Raw(302, "text/plain", nil, http.Header{"Location": {other.URL + "/v1/status"}}))
	err := callStatus(newTestClient(t, s))
	var e *Error
	require.ErrorAs(t, err, &e)
	assert.Equal(t, 302, e.Status)
	assert.EqualValues(t, 0, hits.Load())
}

func TestAuthorizationOnlyToTheBaseURL(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(other.Close)
	s := fakeapi.New(t)
	c := newTestClient(t, s)
	for _, target := range []string{other.URL + "/v1/status", "https://" + c.baseURL.Host + "/v1/status", "http://user@" + c.baseURL.Host + "/v1/status"} {
		req, err := http.NewRequest("GET", target, nil)
		require.NoError(t, err)
		resp, err := c.d.Do(req)
		require.ErrorIs(t, err, ErrInvalidArgument, target)
		assert.Nil(t, resp)
	}
	assert.EqualValues(t, 0, hits.Load())
	assert.Empty(t, s.Operations())
}

func TestCallersHTTPClientIsCopied(t *testing.T) {
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	var redirected bool
	mine := &http.Client{
		Timeout: 7 * time.Second, Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { redirected = true; return nil },
	}
	c, err := NewClient(WithAPIKey(testKey("test")), WithHTTPClient(mine))
	require.NoError(t, err)
	assert.Equal(t, 7*time.Second, mine.Timeout)
	assert.Same(t, jar, mine.Jar.(*cookiejar.Jar))
	require.NotNil(t, mine.CheckRedirect)
	_ = mine.CheckRedirect(nil, nil)
	assert.True(t, redirected)

	assert.NotSame(t, mine, c.http)
	assert.Zero(t, c.http.Timeout)
	assert.Nil(t, c.http.Jar)
	assert.ErrorIs(t, c.http.CheckRedirect(nil, nil), http.ErrUseLastResponse)
	assert.NotNil(t, c.http.Transport, "a nil Transport gets the strict default")
}

func TestDefaultTransport(t *testing.T) {
	tr := newTransport()
	require.NotNil(t, tr.HTTP2)
	assert.Equal(t, 10*time.Second, tr.HTTP2.SendPingTimeout)
	assert.Equal(t, 5*time.Second, tr.HTTP2.PingTimeout)
	require.NotNil(t, tr.TLSClientConfig)
	assert.EqualValues(t, tls.VersionTLS12, tr.TLSClientConfig.MinVersion)
	assert.NotSame(t, http.DefaultTransport, tr)
}

func TestResponseReadCaps(t *testing.T) {
	oldR, oldE := maxResponseBytes, maxErrorBytes
	t.Cleanup(func() { maxResponseBytes, maxErrorBytes = oldR, oldE })
	maxResponseBytes, maxErrorBytes = 64, 64

	s := fakeapi.New(t)
	s.Respond("get-status", fakeapi.JSON(200, fakeapi.ServiceStatus()))
	err := callStatus(newTestClient(t, s))
	var de *DecodeError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, 200, de.Status)
	assert.Equal(t, "req_fake1", de.RequestID)

	huge := fakeapi.Problem(500, "internal_error", map[string]any{"detail": string(make([]byte, 200))})
	s.Respond("get-status", huge)
	err = callStatus(newTestClient(t, s))
	var e *Error
	require.ErrorAs(t, err, &e)
	assert.Equal(t, 500, e.Status)
	assert.Empty(t, e.Code)
	assert.Equal(t, "req_fake2", e.RequestID, "from the header")
}

func TestDecodeJSONChecksTheStatus(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("get-status", fakeapi.JSON(200, fakeapi.ServiceStatus()), fakeapi.Raw(200, "application/json", []byte("not json"), nil))
	c := newTestClient(t, s)
	resp, err := c.gen.GetStatus(context.Background())
	require.NoError(t, err)
	_, err = decodeJSON[ServiceStatus](resp, callPolicy{idempotencyKey: "k"}, 201)
	var de *DecodeError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, "k", de.IdempotencyKey)
	resp, err = c.gen.GetStatus(context.Background())
	require.NoError(t, err)
	_, err = decodeJSON[ServiceStatus](resp, callPolicy{})
	assert.ErrorAs(t, err, &de)
}

func TestTimeoutPerAttempt(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("get-status", fakeapi.Delay(time.Second, fakeapi.JSON(200, fakeapi.ServiceStatus())))
	c := newTestClient(t, s, WithTimeout(200*time.Millisecond))
	start := time.Now()
	resp, err := c.gen.GetStatus(withPolicy(context.Background(), callPolicy{class: classUnsafe, idempotencyKey: "k"}))
	assert.Nil(t, resp)
	var ce *ConnectionError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, "k", ce.IdempotencyKey)
	assert.Less(t, time.Since(start), time.Second)
}

func TestUploadClassSendsNoAuthorization(t *testing.T) {
	var got atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Header.Get("Authorization") + "|" + r.Header.Get("User-Agent"))
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL(srv.URL))
	require.NoError(t, err)
	req, err := http.NewRequest("PUT", srv.URL+"/v1/uploads/x", nil)
	require.NoError(t, err)
	resp, err := c.d.Do(req.WithContext(withPolicy(context.Background(), callPolicy{class: classUpload})))
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, "|eidos-sdk-go/"+Version+" go/"+runtime.Version(), got.Load())
}

func TestDoerBoundsEvery2xxBody(t *testing.T) {
	old := maxResponseBytes
	t.Cleanup(func() { maxResponseBytes = old })
	maxResponseBytes = 64
	s := fakeapi.New(t)
	s.Respond("get-status", fakeapi.JSON(200, fakeapi.ServiceStatus()))
	c := newTestClient(t, s)
	resp, err := c.gen.GetStatus(context.Background())
	require.NoError(t, err)
	b, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.Error(t, err, "a raw reader must not read past the cap")
	assert.LessOrEqual(t, len(b), 64)
	_, _ = s, c
}
