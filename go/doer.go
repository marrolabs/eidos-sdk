package eidos

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type retryClass int

const (
	classRead     retryClass = iota // reads and the other calls that are harmless to repeat: repeated on transient failures
	classEmission                   // issuing with an Idempotency-Key: repeated
	classUnsafe                     // other POST/PATCH: repeated only on a clear refusal
	classUpload                     // the signature upload: its link is the credential
)

// callPolicy travels in the request context from the facade to the doer.
type callPolicy struct {
	class          retryClass
	idempotencyKey string
	wait           time.Duration // Prefer: wait, added to the attempt timeout
}

type policyKey struct{}

func withPolicy(ctx context.Context, p callPolicy) context.Context {
	return context.WithValue(ctx, policyKey{}, p)
}

func policyOf(ctx context.Context) callPolicy {
	p, _ := ctx.Value(policyKey{}).(callPolicy)
	return p
}

// doer runs one logical call: the key is fetched once, the request body is
// read once, and the attempts the retry table allows reuse both. It implements
// gen.HttpRequestDoer.
type doer struct {
	key     func(ctx context.Context) (string, error)
	base    *url.URL
	http    *http.Client
	timeout time.Duration
	agent   string
	c       *Client // retry policy, sleep and jitter (replaceable in tests)
}

func (d *doer) Do(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	p := policyOf(ctx)
	if req.URL.Scheme != d.base.Scheme || req.URL.Host != d.base.Host || req.URL.User != nil {
		return nil, invalid("la petición no va al servidor configurado")
	}
	req = req.Clone(ctx)
	if p.class != classUpload {
		key, err := d.key(ctx)
		if err != nil {
			return nil, fmt.Errorf("eidos: no se pudo obtener la clave de API: %w", err)
		}
		if _, ok := ModeOf(key); !ok {
			return nil, errBadKey()
		}
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("User-Agent", d.agent)

	var body []byte
	if req.Body != nil && req.Body != http.NoBody {
		b, err := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, invalid("no se pudo leer el cuerpo de la petición")
		}
		body = b
	}
	ambiguous := false // an earlier attempt may have been processed by Eidos
	for n := 0; ; n++ {
		att := req.Clone(ctx)
		if body != nil {
			att.Body = io.NopCloser(bytes.NewReader(body))
			att.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
			att.ContentLength = int64(len(body))
		}
		resp, after, err := d.attempt(ctx, att, p)
		if err == nil {
			return resp, nil
		}
		if ambiguous && req.Method == http.MethodDelete && p.class == classRead && isNotFound(err) {
			// The retried DELETE finds nothing: the attempt that lost its answer
			// did the deletion. A 404 on the first attempt stays an error.
			return &http.Response{Status: "204 No Content", StatusCode: http.StatusNoContent, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
		}
		ambiguous = ambiguous || isAmbiguous(err)
		delay, ok := d.c.nextWait(ctx, p, err, after, n)
		if !ok {
			return nil, err
		}
		var last *Error
		if dl, has := ctx.Deadline(); has && errors.As(err, &last) && time.Until(dl) < delay {
			return nil, err // the wait would outlive the call: report the server's answer
		}
		if serr := d.c.sleep(ctx, delay); serr != nil {
			return nil, newConnectionError(serr, p.idempotencyKey)
		}
	}
}

// isNotFound reports whether err is Eidos's own "not found" answer: a 404 whose
// Problem carries the not_found code. A bare 404 (an edge that misroutes) is not.
func isNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound && e.Code == CodeNotFound
}

// isAmbiguous reports whether a failed attempt may still have been processed:
// a network error, an attempt timeout, or a 502 or 504.
func isAmbiguous(err error) bool {
	var e *Error
	if errors.As(err, &e) {
		return e.Status == http.StatusBadGateway || e.Status == http.StatusGatewayTimeout
	}
	return true
}

// nextWait says whether to repeat after err (the n-th failed attempt, from 0)
// and how long to wait first. after is the server's Retry-After, if it sent one.
func (c *Client) nextWait(ctx context.Context, p callPolicy, err error, after *time.Duration, n int) (time.Duration, bool) {
	if ctx.Err() != nil || n >= c.retry.MaxRetries {
		return 0, false
	}
	var v verdict
	var e *Error
	if errors.As(err, &e) {
		v = classify(p.class, e.Status, e.Code, false)
	} else {
		v = classify(p.class, 0, "", true)
	}
	if v == giveUp {
		return 0, false
	}
	var delay time.Duration
	if after != nil {
		if *after > c.retry.MaxRetryAfter {
			return 0, false
		}
		delay = *after
	} else {
		delay = c.jitter(c.retry.backoffCeiling(n))
	}
	if v == repeatInProgress {
		delay = max(delay, minInProgressWait)
	}
	return delay, true
}

// attempt makes one HTTP request. On failure it returns a *ConnectionError or
// an *Error (and, for 429 and 503, the Retry-After header, from any body).
// For reads and emissions a 2xx body is read here, so a cut can be repeated.
func (d *doer) attempt(ctx context.Context, req *http.Request, p callPolicy) (*http.Response, *time.Duration, error) {
	actx, cancel := context.WithTimeout(ctx, d.timeout+p.wait)
	resp, err := d.http.Do(req.WithContext(actx))
	if err != nil {
		cancel()
		return nil, nil, newConnectionError(err, p.idempotencyKey)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer cancel()
		defer resp.Body.Close()
		body, truncated, rerr := readBody(resp, maxErrorBytes)
		if rerr != nil {
			body, truncated = nil, true
		}
		e := errorFromResponse(resp.StatusCode, resp.Header, body, truncated)
		e.IdempotencyKey = p.idempotencyKey
		var after *time.Duration
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			if h, ok := retryAfterHeader(resp.Header, time.Now()); ok {
				after, e.RetryAfter = &h, h
			} else if e.RetryAfter > 0 {
				h := e.RetryAfter
				after = &h
			}
		}
		return nil, after, e
	}
	if p.class == classRead || p.class == classEmission {
		// Read the whole answer inside the attempt: a cut mid-body is a network
		// error of this attempt and is repeated like one. A body over the cap
		// keeps its extra byte, so the decoder still reports it as truncated.
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
		_ = resp.Body.Close()
		cancel()
		if rerr != nil {
			return nil, nil, newConnectionError(rerr, p.idempotencyKey)
		}
		resp.Body = io.NopCloser(&boundedReader{r: bytes.NewReader(body), limit: maxResponseBytes})
		return resp, nil, nil
	}
	resp.Body = &attemptBody{Reader: &boundedReader{r: resp.Body, limit: maxResponseBytes}, closer: resp.Body, cancel: cancel}
	return resp, nil, nil
}

// attemptBody ends the attempt's context when the body is closed.
type attemptBody struct {
	io.Reader
	closer io.Closer
	cancel context.CancelFunc
}

func (b *attemptBody) Close() error {
	err := b.closer.Close()
	b.cancel()
	return err
}
