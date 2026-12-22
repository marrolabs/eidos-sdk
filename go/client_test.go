package eidos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testKey(mode string) string  { return "eid_" + mode + "_" + strings.Repeat("0", 43) }
func otherKey(mode string) string { return "eid_" + mode + "_" + strings.Repeat("1", 43) }

func newTestClient(t *testing.T, s *fakeapi.Server, extra ...Option) *Client {
	t.Helper()
	c, err := NewClient(append([]Option{WithAPIKey(testKey("test")), WithBaseURL(s.URL())}, extra...)...)
	require.NoError(t, err)
	return c
}

func callStatus(c *Client) error {
	resp, err := c.gen.GetStatus(withPolicy(context.Background(), callPolicy{class: classRead}))
	if err != nil {
		return err
	}
	_, err = decodeJSON[ServiceStatus](resp, callPolicy{}, 200)
	return err
}

func TestNewClientNeedsExactlyOneKeySource(t *testing.T) {
	_, err := NewClient()
	require.ErrorIs(t, err, ErrInvalidArgument)
	_, err = NewClient(WithAPIKey(testKey("test")), WithAPIKeyFunc(func(context.Context) (string, error) { return "", nil }))
	require.ErrorIs(t, err, ErrInvalidArgument)
	_, err = NewClient(WithAPIKeyFunc(nil))
	require.ErrorIs(t, err, ErrInvalidArgument)
	_, err = NewClient(WithAPIKey(testKey("live")))
	require.NoError(t, err)
}

func TestAPIKeyShape(t *testing.T) {
	for _, mode := range []string{"test", "live"} {
		_, err := NewClient(WithAPIKey(testKey(mode)))
		require.NoError(t, err, mode)
	}
	bad := []string{
		"abc_test_" + strings.Repeat("0", 43),
		testKey("test") + " ",
		testKey("test") + "\r\nX: y",
		"",
		"eid_test_" + strings.Repeat("0", 129-9),
		"eid_test_",
		"eid_test_" + strings.Repeat("0", 20) + "-" + strings.Repeat("0", 22),
	}
	for _, k := range bad {
		_, err := NewClient(WithAPIKey(k))
		require.ErrorIs(t, err, ErrInvalidArgument)
		if len(k) > 12 {
			assert.NotContains(t, err.Error(), k)
		}
		_, derr := (&Client{}).WithAPIKey(k)
		require.ErrorIs(t, derr, ErrInvalidArgument)
		if len(k) > 12 {
			assert.NotContains(t, derr.Error(), k)
		}
	}
	_, err := NewClient(WithAPIKey("eid_test_" + strings.Repeat("0", 128-9)))
	assert.NoError(t, err, "128 characters is the cap")
}

func TestModeOf(t *testing.T) {
	m, ok := ModeOf(testKey("test"))
	assert.True(t, ok)
	assert.Equal(t, ModeTest, m)
	m, ok = ModeOf(testKey("live"))
	assert.True(t, ok)
	assert.Equal(t, ModeLive, m)
	_, ok = ModeOf("nope")
	assert.False(t, ok)
}

type logHolder struct{ C *Client }

func TestClientNeverShowsTheKey(t *testing.T) {
	key := testKey("test")
	c, err := NewClient(WithAPIKey(key))
	require.NoError(t, err)
	d, err := c.WithAPIKey(otherKey("test"))
	require.NoError(t, err)
	for _, cl := range []*Client{c, d} {
		outs := []string{
			fmt.Sprintf("%v", cl), fmt.Sprintf("%+v", cl), fmt.Sprintf("%#v", cl), fmt.Sprintf("%s", cl),
			fmt.Sprintf("%v", *cl), fmt.Sprintf("%+v", logHolder{cl}),
		}
		var jb, tb bytes.Buffer
		slog.New(slog.NewJSONHandler(&jb, nil)).Info("x", "client", cl, slog.Any("c", cl))
		slog.New(slog.NewTextHandler(&tb, nil)).Info("x", "client", cl)
		outs = append(outs, jb.String(), tb.String())
		j, err := json.Marshal(cl)
		require.NoError(t, err)
		outs = append(outs, string(j))
		for _, o := range outs {
			assert.NotContains(t, o, "0000000000")
			assert.NotContains(t, o, "1111111111")
		}
	}
	assert.Equal(t, "eidos.Client{mode: test}", fmt.Sprintf("%v", c))
	assert.Equal(t, "eidos.Client{mode: test}", fmt.Sprintf("%#v", c))
	assert.Equal(t, "eidos.Client{mode: test}", fmt.Sprintf("%+v", c))
	assert.Equal(t, "eidos.Client{mode: test}", c.String())
}

func TestWithAPIKeyDerivesAClient(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("get-status", fakeapi.JSON(200, fakeapi.ServiceStatus()), fakeapi.JSON(200, fakeapi.ServiceStatus()))
	c := newTestClient(t, s)
	d, err := c.WithAPIKey(otherKey("live"))
	require.NoError(t, err)
	require.NoError(t, callStatus(d))
	require.NoError(t, callStatus(c))
	reqs := s.Requests("get-status")
	require.Len(t, reqs, 2)
	assert.Equal(t, "Bearer "+otherKey("live"), reqs[0].Header.Get("Authorization"))
	assert.Equal(t, "Bearer "+testKey("test"), reqs[1].Header.Get("Authorization"))
	assert.Same(t, c.http, d.http)
	assert.Equal(t, "eidos.Client{mode: live}", d.String())
}

func TestAPIKeyFuncPerCall(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("get-status", fakeapi.JSON(200, fakeapi.ServiceStatus()), fakeapi.JSON(200, fakeapi.ServiceStatus()))
	var calls atomic.Int32
	next := []string{testKey("test"), otherKey("test"), "", "short", ""}
	var failure error
	c, err := NewClient(WithBaseURL(s.URL()), WithAPIKeyFunc(func(context.Context) (string, error) {
		i := int(calls.Add(1)) - 1
		if failure != nil {
			return "", failure
		}
		return next[i], nil
	}))
	require.NoError(t, err)
	require.NoError(t, callStatus(c))
	require.NoError(t, callStatus(c))
	assert.EqualValues(t, 2, calls.Load(), "once per call")
	assert.Equal(t, "Bearer "+otherKey("test"), s.Requests("get-status")[1].Header.Get("Authorization"))

	assert.ErrorIs(t, callStatus(c), ErrInvalidArgument) // ""
	err = callStatus(c)                                  // malformed
	require.ErrorIs(t, err, ErrInvalidArgument)
	assert.NotContains(t, err.Error(), "short")

	failure = errors.New("vault down")
	err = callStatus(c)
	require.Error(t, err)
	assert.ErrorIs(t, err, failure)
	assert.Len(t, s.Requests("get-status"), 2, "nothing reached the server")
	assert.Equal(t, "eidos.Client{mode: dynamic}", c.String())
}

func TestBaseURLRules(t *testing.T) {
	good := []string{"https://api.example.com", "https://api.example.com/", "http://127.0.0.1:8080", "http://[::1]:9", "http://localhost:3000"}
	for _, u := range good {
		_, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL(u))
		assert.NoError(t, err, u)
	}
	bad := []string{"http://example.com", "http://127.0.0.1.example.com", "https://example.com/v1", "https://example.com?x=1",
		"https://example.com#f", "https://user@example.com", "ftp://example.com", "", "https://", "example.com", "https://example.com?"}
	for _, u := range bad {
		_, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL(u))
		assert.ErrorIs(t, err, ErrInvalidArgument, u)
	}
	c, err := NewClient(WithAPIKey(testKey("test")))
	require.NoError(t, err)
	assert.Equal(t, DefaultBaseURL, c.baseURL.String())
}

func TestUserAgent(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("get-status", fakeapi.JSON(200, fakeapi.ServiceStatus()), fakeapi.JSON(200, fakeapi.ServiceStatus()))
	require.NoError(t, callStatus(newTestClient(t, s)))
	require.NoError(t, callStatus(newTestClient(t, s, WithUserAgent("miapp/1.0"))))
	base := "eidos-sdk-go/" + Version + " go/" + runtime.Version()
	reqs := s.Requests("get-status")
	assert.Equal(t, base, reqs[0].Header.Get("User-Agent"))
	assert.Equal(t, base+" miapp/1.0", reqs[1].Header.Get("User-Agent"))

	for _, p := range []string{"has space", "", strings.Repeat("a", 65), "tab\t", "ñ"} {
		_, err := NewClient(WithAPIKey(testKey("test")), WithUserAgent(p))
		assert.ErrorIs(t, err, ErrInvalidArgument, p)
	}
	_, err := NewClient(WithAPIKey(testKey("test")), WithUserAgent(strings.Repeat("a", 64)))
	assert.NoError(t, err)
}

func TestOptionsRejectBadValues(t *testing.T) {
	_, err := NewClient(WithAPIKey(testKey("test")), WithTimeout(0))
	assert.ErrorIs(t, err, ErrInvalidArgument)
	_, err = NewClient(WithAPIKey(testKey("test")), WithHTTPClient(nil))
	assert.ErrorIs(t, err, ErrInvalidArgument)
}

var _ = http.StatusOK

// One Mode and one Environment across the API: the values of different
// resources compare without conversions.
func TestModeAndEnvironmentAreShared(t *testing.T) {
	r := Receipt{Mode: ModeLive, Environment: EnvironmentProduccion}
	smtp := SMTPSettings{Mode: r.Mode}
	st := ServiceStatus{Environment: r.Environment}
	m, ok := ModeOf(testKey("live"))
	assert.True(t, ok)
	assert.True(t, r.Mode == ModeLive && smtp.Mode == r.Mode && m == smtp.Mode)
	assert.True(t, st.Environment == EnvironmentProduccion)
	assert.Equal(t, "test", string(ModeTest))
	assert.Equal(t, "pruebas", string(EnvironmentPruebas))
}
