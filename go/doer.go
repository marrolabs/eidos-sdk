package eidos

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type retryClass int

const (
	classRead     retryClass = iota // GET/HEAD/DELETE: repeated on transient failures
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

// doer makes one attempt per Do; it implements gen.HttpRequestDoer.
type doer struct {
	key     func(ctx context.Context) (string, error)
	base    *url.URL
	http    *http.Client
	timeout time.Duration
	agent   string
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

	actx, cancel := context.WithTimeout(ctx, d.timeout+p.wait)
	resp, err := d.http.Do(req.WithContext(actx))
	if err != nil {
		cancel()
		return nil, newConnectionError(err, p.idempotencyKey)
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
		return nil, e
	}
	resp.Body = &attemptBody{Reader: &boundedReader{r: resp.Body, limit: maxResponseBytes}, closer: resp.Body, cancel: cancel}
	return resp, nil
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
