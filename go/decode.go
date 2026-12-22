package eidos

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// The caps are variables so tests can lower them.
var (
	maxResponseBytes int64 = 32 << 20
	maxErrorBytes    int64 = 64 << 10
)

// readBody reads at most limit bytes of the body; truncated reports that there
// was more. It does not close the body.
func readBody(resp *http.Response, limit int64) (body []byte, truncated bool, err error) {
	body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if errors.Is(err, errResponseTooLarge) {
		return body, true, nil
	}
	if int64(len(body)) > limit {
		return body[:limit], true, err
	}
	return body, false, err
}

// decodeJSON checks the status (any 2xx when ok is empty), reads the body with
// the response cap and decodes it. It closes the body.
func decodeJSON[T any](resp *http.Response, p callPolicy, ok ...int) (*T, error) {
	return decodeWith(resp, p, func(body []byte) (*T, error) {
		var out T
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}, ok...)
}

// decodeWith is decodeJSON with the parsing left to the caller: a parse error is
// a DecodeError. It closes the body.
func decodeWith[T any](resp *http.Response, p callPolicy, parse func(body []byte) (T, error), ok ...int) (T, error) {
	defer resp.Body.Close()
	var zero T
	fail := func() error {
		return &DecodeError{Status: resp.StatusCode, RequestID: headerRequestID(resp.Header), IdempotencyKey: p.idempotencyKey}
	}
	if len(ok) == 0 {
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return zero, fail()
		}
	} else {
		found := false
		for _, s := range ok {
			found = found || s == resp.StatusCode
		}
		if !found {
			return zero, fail()
		}
	}
	body, truncated, err := readBody(resp, maxResponseBytes)
	if err != nil {
		return zero, newConnectionError(err, p.idempotencyKey)
	}
	if truncated {
		return zero, fail()
	}
	out, err := parse(stripBOM(body))
	if err != nil {
		return zero, fail()
	}
	return out, nil
}

var errResponseTooLarge = errors.New("eidos: la respuesta supera el tope")

// boundedReader fails with errResponseTooLarge once more than limit bytes come out.
type boundedReader struct {
	r     io.Reader
	limit int64
	n     int64
}

func (b *boundedReader) Read(p []byte) (int, error) {
	if b.n > b.limit {
		return 0, errResponseTooLarge
	}
	n, err := b.r.Read(p)
	b.n += int64(n)
	if b.n > b.limit {
		keep := int64(n) - (b.n - b.limit)
		return int(max(keep, 0)), errResponseTooLarge
	}
	return n, err
}
