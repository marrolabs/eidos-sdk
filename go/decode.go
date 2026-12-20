package eidos

import (
	"encoding/json"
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
	if int64(len(body)) > limit {
		return body[:limit], true, err
	}
	return body, false, err
}

// decodeJSON checks the status (any 2xx when ok is empty), reads the body with
// the response cap and decodes it. It closes the body.
func decodeJSON[T any](resp *http.Response, p callPolicy, ok ...int) (*T, error) {
	defer resp.Body.Close()
	fail := func() error {
		return &DecodeError{Status: resp.StatusCode, RequestID: headerRequestID(resp.Header), IdempotencyKey: p.idempotencyKey}
	}
	if len(ok) == 0 {
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return nil, fail()
		}
	} else {
		found := false
		for _, s := range ok {
			found = found || s == resp.StatusCode
		}
		if !found {
			return nil, fail()
		}
	}
	body, truncated, err := readBody(resp, maxResponseBytes)
	if err != nil {
		return nil, newConnectionError(err, p.idempotencyKey)
	}
	if truncated {
		return nil, fail()
	}
	var out T
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fail()
	}
	return &out, nil
}
