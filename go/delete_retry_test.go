package eidos

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type scriptedTransport struct {
	steps []func(*http.Request) (*http.Response, error)
	n     atomic.Int32
}

func (s *scriptedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	i := int(s.n.Add(1)) - 1
	if i >= len(s.steps) {
		i = len(s.steps) - 1
	}
	return s.steps[i](r)
}

func status(code int) func(*http.Request) (*http.Response, error) {
	return func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: code, Status: http.StatusText(code), Header: http.Header{"Content-Type": {"application/problem+json"}},
			Body: io.NopCloser(strings.NewReader(`{"code":"not_found","title":"No existe","status":404}`)), Request: r}, nil
	}
}

func netErr(*http.Request) (*http.Response, error) {
	return nil, &url.Error{Op: "Delete", URL: "http://x", Err: io.ErrUnexpectedEOF}
}

func deleteClient(t *testing.T, tr http.RoundTripper) *Client {
	c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("http://127.0.0.1:9"), WithHTTPClient(&http.Client{Transport: tr}),
		WithRetryPolicy(RetryPolicy{MaxRetries: 3, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetryAfter: time.Second}))
	require.NoError(t, err)
	instrument(c)
	return c
}

func TestRetriedDeleteThatFindsNothingIsSuccess(t *testing.T) {
	ctx := context.Background()
	for name, first := range map[string]func(*http.Request) (*http.Response, error){
		"network error": netErr,
		"502":           status(502),
		"504":           status(504),
		"timeout": func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		},
	} {
		tr := &scriptedTransport{steps: []func(*http.Request) (*http.Response, error){first, status(404)}}
		c := deleteClient(t, tr)
		c.d.timeout = 20 * time.Millisecond
		assert.NoError(t, c.Account.DeleteSMTP(ctx), name)
		assert.EqualValues(t, 2, tr.n.Load(), name)
	}
}

func TestFirstAttemptDelete404StaysNotFound(t *testing.T) {
	tr := &scriptedTransport{steps: []func(*http.Request) (*http.Response, error){status(404)}}
	c := deleteClient(t, tr)
	err := c.Account.DeleteSMTP(context.Background())
	assert.ErrorIs(t, err, ErrNotFound)
	assert.EqualValues(t, 1, tr.n.Load())
}

func TestDelete404AfterClearRefusalStaysNotFound(t *testing.T) {
	// A 429 was refused before processing: the 404 is the real answer.
	tr := &scriptedTransport{steps: []func(*http.Request) (*http.Response, error){status(429), status(404)}}
	c := deleteClient(t, tr)
	assert.ErrorIs(t, c.Account.DeleteSMTP(context.Background()), ErrNotFound)
	assert.EqualValues(t, 2, tr.n.Load())
}

func TestRetried404IsNotSuccessForOtherMethods(t *testing.T) {
	tr := &scriptedTransport{steps: []func(*http.Request) (*http.Response, error){status(502), status(404)}}
	c := deleteClient(t, tr)
	_, err := c.Account.SMTP(context.Background())
	assert.ErrorIs(t, err, ErrNotFound)
}

// bare404 answers 404 with no problem body, as an edge that misroutes would.
func bare404(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 404, Status: "404 Not Found", Header: http.Header{}, Body: http.NoBody, Request: r}, nil
}

func TestRetriedDeleteWithBare404StaysAnError(t *testing.T) {
	tr := &scriptedTransport{steps: []func(*http.Request) (*http.Response, error){netErr, bare404}}
	c := deleteClient(t, tr)
	err := c.Account.DeleteSMTP(context.Background())
	require.Error(t, err)
	assert.EqualValues(t, 2, tr.n.Load())
}

func TestRetriedDeleteWithOtherCode404StaysAnError(t *testing.T) {
	other := func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Status: "404 Not Found", Header: http.Header{"Content-Type": {"application/problem+json"}},
			Body: io.NopCloser(strings.NewReader(`{"code":"route_missing","title":"x","status":404}`)), Request: r}, nil
	}
	tr := &scriptedTransport{steps: []func(*http.Request) (*http.Response, error){netErr, other}}
	c := deleteClient(t, tr)
	require.Error(t, c.Account.DeleteSMTP(context.Background()))
}
