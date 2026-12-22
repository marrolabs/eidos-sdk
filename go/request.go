package eidos

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// Request is a call to an Eidos route the SDK does not wrap yet.
type Request struct {
	Method         string // GET, POST, PUT, PATCH or DELETE
	Path           string // starts with /v1/, literal: without "..", "%", a query or a fragment
	Query          url.Values
	Body           any    // serialized once as JSON; nil for none
	IdempotencyKey string // POST to an emission route only: makes the call repeatable with that key
}

// validPath accepts literal "/v1/..." paths that cannot climb out of /v1. A "%"
// is refused: url.URL would encode it again, so an escape would not reach Eidos
// as written (query values go in Request.Query).
func validPath(p string) bool {
	if !strings.HasPrefix(p, "/v1/") || len(p) == len("/v1/") {
		return false
	}
	if strings.ContainsAny(p, "?#\\%") || strings.Contains(p, "//") {
		return false
	}
	if strings.ContainsFunc(p, func(r rune) bool { return r < 0x21 || r == 0x7f }) {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." {
			return false
		}
	}
	return true
}

// emissionPaths are the POST routes whose operation declares an Idempotency-Key
// header in the pinned contract (a test compares them with openapi/v1.json).
var emissionPaths = map[string]bool{
	"/v1/invoices": true, "/v1/credit-notes": true, "/v1/debit-notes": true,
	"/v1/withholdings": true, "/v1/delivery-guides": true, "/v1/purchase-settlements": true,
}

// idempotentRoute reports whether Eidos deduplicates POST p by Idempotency-Key.
func idempotentRoute(p string) bool {
	if emissionPaths[p] {
		return true
	}
	rest, ok := strings.CutPrefix(p, "/v1/receipts/")
	id, tail, found := strings.Cut(rest, "/")
	return ok && found && id != "" && tail == "reissue"
}

// Do sends r through the same pipeline as the typed methods (key, retries,
// errors) and decodes a 2xx JSON answer into out (nil to ignore the body).
// GET, PUT and DELETE repeat on transient failures; POST to an
// emission route (or a reissue) with an IdempotencyKey repeats with that key; other POST and PATCH are not repeated
// after a network error.
func (c *Client) Do(ctx context.Context, r Request, out any) error {
	if !validPath(r.Path) {
		return invalid("la ruta debe empezar por /v1/ y no llevar .., %%, consulta ni fragmento")
	}
	// The upload link is a credential with its own rules: only UploadCertificate
	// may reach that route (no API key, no repeats, link checked).
	if un, err := url.PathUnescape(r.Path); err != nil || strings.HasPrefix(strings.ToLower(un), "/v1/certificate-uploads") {
		return invalid("la subida de la firma solo se hace con Issuers.UploadCertificate")
	}
	p := callPolicy{class: classUnsafe}
	switch r.Method {
	case http.MethodGet, http.MethodPut, http.MethodDelete:
		p.class = classRead
	case http.MethodPost, http.MethodPatch:
	default:
		return invalid("método no admitido: GET, POST, PUT, PATCH o DELETE")
	}
	if r.IdempotencyKey != "" {
		if r.Method != http.MethodPost {
			return invalid("IdempotencyKey solo vale con POST")
		}
		if !idempotentRoute(r.Path) {
			return invalid("IdempotencyKey solo vale en las rutas de emisión que Eidos deduplica por esa clave")
		}
		if !validIdempotencyKey(r.IdempotencyKey) {
			return invalid("la clave de idempotencia debe tener de 1 a %d caracteres ASCII visibles, sin espacios", maxIdempotencyKey)
		}
		p.class, p.idempotencyKey = classEmission, r.IdempotencyKey
	}
	u := *c.baseURL
	u.Path = r.Path
	if len(r.Query) > 0 {
		u.RawQuery = r.Query.Encode()
	}
	var body *bytes.Reader
	if r.Body != nil {
		b, err := json.Marshal(r.Body)
		if err != nil {
			return invalid("el cuerpo no se pudo serializar a JSON")
		}
		body = bytes.NewReader(b)
	}
	var req *http.Request
	var err error
	rctx := withPolicy(ctx, p)
	if body != nil {
		req, err = http.NewRequestWithContext(rctx, r.Method, u.String(), body)
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
		}
	} else {
		req, err = http.NewRequestWithContext(rctx, r.Method, u.String(), nil)
	}
	if err != nil {
		return invalid("la petición no es válida")
	}
	req.Header.Set("Accept", "application/json")
	if p.idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", p.idempotencyKey)
	}
	resp, err := c.d.Do(req)
	if err != nil {
		return err
	}
	if out == nil {
		_ = resp.Body.Close()
		return nil
	}
	status, reqID := resp.StatusCode, headerRequestID(resp.Header)
	if status == http.StatusNoContent {
		_ = resp.Body.Close()
		return nil
	}
	raw, err := decodeWith(resp, p, func(b []byte) (json.RawMessage, error) {
		if len(bytes.TrimSpace(b)) == 0 {
			return nil, nil
		}
		return json.RawMessage(b), nil
	})
	if err != nil {
		return err
	}
	if raw == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &DecodeError{Status: status, RequestID: reqID, IdempotencyKey: p.idempotencyKey}
	}
	return nil
}
