package eidos

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/marrolabs/eidos-sdk/go/internal/gen"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// issue makes one logical issuance as the facade will: prepareIssue, then the call.
func issue(t *testing.T, c *Client, opts *IssueOptions) (key string, err error) {
	t.Helper()
	key, wait, err := prepareIssue(opts)
	if err != nil {
		return "", err
	}
	body, merr := json.Marshal(fakeapi.InvoiceRequest())
	require.NoError(t, merr)
	params := &gen.IssueInvoiceParams{IdempotencyKey: &key, Prefer: preferHeader(wait)}
	resp, err := c.gen.IssueInvoiceWithBody(withPolicy(context.Background(), callPolicy{class: classEmission, idempotencyKey: key, wait: wait}), params, "application/json", bytes.NewReader(body))
	if err == nil {
		_ = resp.Body.Close()
	}
	return key, err
}

func TestGeneratedKey(t *testing.T) {
	re := `^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`
	s := fakeapi.New(t)
	s.Respond("issue-invoice", fakeapi.Hangup(), fakeapi.JSON(201, fakeapi.Receipt()), fakeapi.JSON(201, fakeapi.Receipt()))
	c := newTestClient(t, s)
	instrument(c)
	k1, err := issue(t, c, nil)
	require.NoError(t, err)
	k2, err := issue(t, c, &IssueOptions{})
	require.NoError(t, err)
	assert.Regexp(t, re, k1)
	assert.Regexp(t, re, k2)
	assert.NotEqual(t, k1, k2)
	reqs := s.Requests("issue-invoice")
	require.Len(t, reqs, 3)
	assert.Equal(t, k1, reqs[0].Header.Get("Idempotency-Key"))
	assert.Equal(t, k1, reqs[1].Header.Get("Idempotency-Key"), "same key between attempts of one call")
	assert.Equal(t, k2, reqs[2].Header.Get("Idempotency-Key"))
}

func TestGivenKey(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("issue-invoice", fakeapi.JSON(201, fakeapi.Receipt()), fakeapi.JSON(201, fakeapi.Receipt()))
	c := newTestClient(t, s)
	given := "pedido-" + "0001"
	k, err := issue(t, c, &IssueOptions{IdempotencyKey: given})
	require.NoError(t, err)
	assert.Equal(t, given, k)
	assert.Equal(t, given, s.Requests("issue-invoice")[0].Header.Get("Idempotency-Key"))

	for name, bad := range map[string]string{
		"256 characters": strings.Repeat("a", 256), "space": "a b", "non ASCII": "ñandú", "control": "a\tb", "newline": "a\r\nX: y",
	} {
		_, err := issue(t, c, &IssueOptions{IdempotencyKey: bad})
		require.ErrorIs(t, err, ErrInvalidArgument, name)
	}
	_, err = issue(t, c, &IssueOptions{IdempotencyKey: strings.Repeat("a", 255)})
	require.NoError(t, err, "255 characters is the cap")
	assert.Len(t, s.Requests("issue-invoice"), 2)
}

func TestWait(t *testing.T) {
	s := fakeapi.New(t)
	for range 3 {
		s.Respond("issue-invoice", fakeapi.JSON(201, fakeapi.Receipt()))
	}
	c := newTestClient(t, s)
	for _, d := range []time.Duration{0, 1500 * time.Millisecond, 30 * time.Second} {
		_, err := issue(t, c, &IssueOptions{Wait: d})
		require.NoError(t, err)
	}
	reqs := s.Requests("issue-invoice")
	require.Len(t, reqs, 3)
	_, has := reqs[0].Header["Prefer"]
	assert.False(t, has)
	assert.Equal(t, "wait=2", reqs[1].Header.Get("Prefer"))
	assert.Equal(t, "wait=30", reqs[2].Header.Get("Prefer"))
	for _, d := range []time.Duration{31 * time.Second, -time.Millisecond} {
		_, err := issue(t, c, &IssueOptions{Wait: d})
		require.ErrorIs(t, err, ErrInvalidArgument, d.String())
	}
	assert.Len(t, s.Requests("issue-invoice"), 3)
}

func TestAttemptTimeoutIncludesWait(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("issue-invoice", fakeapi.Delay(time.Second, fakeapi.JSON(201, fakeapi.Receipt())))
	c := newTestClient(t, s, WithTimeout(300*time.Millisecond))
	instrument(c)
	_, err := issue(t, c, &IssueOptions{Wait: time.Second})
	require.NoError(t, err, "the attempt admits Timeout + Wait")

	s2 := fakeapi.New(t)
	s2.Respond("issue-invoice", fakeapi.Delay(6*time.Second, fakeapi.JSON(201, fakeapi.Receipt())), fakeapi.JSON(201, fakeapi.Receipt()))
	c2 := newTestClient(t, s2, WithTimeout(300*time.Millisecond))
	instrument(c2)
	_, err = issue(t, c2, &IssueOptions{Wait: time.Second, IdempotencyKey: "pedido-" + "0002"})
	require.NoError(t, err)
	reqs := s2.Requests("issue-invoice")
	require.Len(t, reqs, 2, "the attempt expired and was repeated")
	assert.Equal(t, reqs[0].Header.Get("Idempotency-Key"), reqs[1].Header.Get("Idempotency-Key"))
}
