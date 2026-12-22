package eidos

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorTextIsSanitized(t *testing.T) {
	e := &Error{Status: 400, Code: "bad\r\ncode", Title: "\x1b[31mred\x1b[0m\u202eevil\u0085x", RequestID: "req\n_1"}
	got := e.Error()
	for _, r := range got {
		assert.False(t, r < 0x20 || (r >= 0x7f && r <= 0x9f) || r == 0x202e, "control rune %U in %q", r, got)
	}
	assert.Contains(t, got, "red")
	assert.Equal(t, "\x1b[31mred\x1b[0m\u202eevil\u0085x", e.Title, "the field keeps the raw value")

	long := &Error{Status: 500, Title: strings.Repeat("a", 64<<10), Code: strings.Repeat("é", 500), RequestID: strings.Repeat("r", 500)}
	s := long.Error()
	assert.LessOrEqual(t, utf8.RuneCountInString(s), 700)
	assert.Contains(t, s, "…")
}

func TestErrorFromResponseIsTolerant(t *testing.T) {
	h := http.Header{"Content-Type": {"application/problem+json"}}
	body := `{"type":"about:blank","title":"Conflict","status":409,"code":"reference_taken","receipt_id":"rcp_1","errors":"oops","retry_after":"soon","request_id":7,"extra":{"a":1}}`
	e := errorFromResponse(409, h, []byte(body), false)
	assert.Equal(t, "reference_taken", e.Code)
	assert.Equal(t, "Conflict", e.Title)
	assert.Equal(t, "rcp_1", e.ReceiptID)
	assert.Empty(t, e.Errors)
	_, ok := e.Member("extra")
	assert.True(t, ok)
	_, ok = e.Member("errors")
	assert.True(t, ok)
}

func TestApplicationJSONProblemIsRetriedAndBOMStripped(t *testing.T) {
	var calls atomic.Int64
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
		if calls.Add(1) == 1 {
			writeJSON(w, 409, []byte(`{"title":"t","code":"idempotency_in_progress","status":409}`))
			return
		}
		writeJSON(w, 200, []byte("\xef\xbb\xbf{\"ok\":true}"))
	}, WithRetryPolicy(RetryPolicy{MaxRetries: 2, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetryAfter: time.Second}))
	e.c.sleep = func(context.Context, time.Duration) error { return nil }
	var out map[string]any
	err := e.c.Do(context.Background(), Request{Method: "POST", Path: "/v1/invoices", IdempotencyKey: "k1", Body: map[string]any{}}, &out)
	require.NoError(t, err)
	assert.Equal(t, int64(2), calls.Load())
	assert.Equal(t, true, out["ok"])

	// a plain JSON error that is not a problem stays without a code
	pe := errorFromResponse(500, http.Header{"Content-Type": {"application/json"}}, []byte(`{"message":"x"}`), false)
	assert.Empty(t, pe.Code)
	// a BOM before a problem body
	pe = errorFromResponse(400, http.Header{"Content-Type": {"application/problem+json"}}, []byte("\xef\xbb\xbf{\"code\":\"c1\",\"title\":\"T\"}"), false)
	assert.Equal(t, "c1", pe.Code)
}

func TestRetryPolicyValidation(t *testing.T) {
	d := time.Second
	bad := []RetryPolicy{
		{MaxRetries: -1}, {MaxRetries: 11, BaseDelay: d, MaxDelay: d, MaxRetryAfter: d},
		{MaxRetries: 1, BaseDelay: -d, MaxDelay: d, MaxRetryAfter: d},
		{MaxRetries: 1, BaseDelay: d, MaxDelay: 2 * time.Hour, MaxRetryAfter: d},
		{MaxRetries: 1, BaseDelay: d, MaxDelay: d, MaxRetryAfter: 2 * time.Hour},
		{MaxRetries: 1, BaseDelay: 2 * d, MaxDelay: d, MaxRetryAfter: d},
		{MaxRetries: 1, BaseDelay: 1 << 62, MaxDelay: 1<<63 - 1, MaxRetryAfter: d},
	}
	for i, p := range bad {
		_, err := NewClient(WithAPIKey(testKey("test")), WithRetryPolicy(p))
		require.ErrorIs(t, err, ErrInvalidArgument, "case %d", i)
	}
	c, err := NewClient(WithAPIKey(testKey("test")), WithRetryPolicy(RetryPolicy{}))
	require.NoError(t, err)
	assert.Equal(t, RetryPolicy{}, c.retry)
	c, err = NewClient(WithAPIKey(testKey("test")), WithRetryPolicy(RetryPolicy{MaxRetries: 2}))
	require.NoError(t, err)
	assert.Equal(t, RetryPolicy{MaxRetries: 2, BaseDelay: DefaultRetryPolicy().BaseDelay, MaxDelay: DefaultRetryPolicy().MaxDelay, MaxRetryAfter: DefaultRetryPolicy().MaxRetryAfter}, c.retry)
	c, err = NewClient(WithAPIKey(testKey("test")), WithRetryPolicy(RetryPolicy{MaxRetries: 2, BaseDelay: time.Minute}))
	require.NoError(t, err)
	assert.GreaterOrEqual(t, c.retry.MaxDelay, time.Minute)
}

func TestRetryAfterStrictFormats(t *testing.T) {
	now := time.Now()
	for _, v := range []string{"+5", "-1", "5.5", "1e3", "abc", "0x10"} {
		_, ok := retryAfterHeader(http.Header{"Retry-After": {v}}, now)
		assert.False(t, ok, v)
	}
	d, ok := retryAfterHeader(http.Header{"Retry-After": {" 7 "}}, now)
	assert.True(t, ok)
	assert.Equal(t, 7*time.Second, d)
	d, ok = retryAfterHeader(http.Header{"Retry-After": {"99999999999999999999"}}, now)
	assert.True(t, ok)
	assert.Equal(t, maxRetryAfter, d)
	d, ok = retryAfterHeader(http.Header{"Retry-After": {now.Add(time.Hour).UTC().Format(http.TimeFormat)}}, now)
	assert.True(t, ok)
	assert.InDelta(t, float64(time.Hour), float64(d), float64(2*time.Second))
}

func TestDeadlineBeforeRetryWaitReturnsTheLastError(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
		w.Header().Set("Retry-After", "5")
		w.Header().Set("Eidos-Request-Id", "req_dl")
		w.WriteHeader(503)
	}, WithRetryPolicy(RetryPolicy{MaxRetries: 2, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetryAfter: 10 * time.Second}))
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := e.c.Status.Get(ctx)
	var se *Error
	require.ErrorAs(t, err, &se)
	assert.Equal(t, 503, se.Status)
	assert.Equal(t, 5*time.Second, se.RetryAfter)
	assert.Equal(t, "req_dl", se.RequestID)
	assert.Less(t, time.Since(start), 400*time.Millisecond)
}

func TestPaginateStopsOnAnyRepeatedCursor(t *testing.T) {
	type item struct{ id string }
	var fetches int
	next := map[string]string{"": "a", "a": "b", "b": "c", "c": "a"}
	var last error
	for _, err := range paginate(context.Background(), "", func(_ context.Context, after string) (*Page[item], error) {
		fetches++
		require.Less(t, fetches, 50)
		return &Page[item]{Data: []item{{next[after]}}, HasMore: true}, nil
	}, func(i item) string { return i.id }) {
		last = err
	}
	assert.ErrorIs(t, last, errStuckCursor)
	assert.Equal(t, 4, fetches)

	// the caller's starting cursor counts as seen
	fetches = 0
	last = nil
	for _, err := range paginate(context.Background(), "z", func(_ context.Context, after string) (*Page[item], error) {
		fetches++
		require.Less(t, fetches, 50)
		return &Page[item]{Data: []item{{map[string]string{"z": "a", "a": "z"}[after]}}, HasMore: true}, nil
	}, func(i item) string { return i.id }) {
		last = err
	}
	assert.ErrorIs(t, last, errStuckCursor)
}

func TestIterateStopsOnARepeatedSequence(t *testing.T) {
	var calls atomic.Int64
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
		n := calls.Add(1)
		require.Less(t, n, int64(20))
		seq := []int{5, 9, 5}[(n-1)%3]
		writeJSON(w, 200, []byte(`{"data":[{"id":"evt_1","type":"x","sequence":`+strconv.Itoa(seq)+`,"created_at":"2026-01-01T00:00:00Z","data":{}}],"has_more":true}`))
	})
	var last error
	for _, err := range e.c.Events.Iterate(context.Background(), 1, nil) {
		last = err
	}
	require.Error(t, last)
	assert.LessOrEqual(t, calls.Load(), int64(4))
}

func TestDoEmptySuccessLeavesOutUntouched(t *testing.T) {
	for _, status := range []int{200, 204} {
		e := newEnv(t, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) { w.WriteHeader(status) })
		out := map[string]any{"keep": 1}
		require.NoError(t, e.c.Do(context.Background(), Request{Method: "GET", Path: "/v1/status"}, &out), "%d", status)
		assert.Equal(t, map[string]any{"keep": 1}, out)
	}
}
