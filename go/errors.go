package eidos

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrInvalidArgument is wrapped (with %w) by the errors the SDK returns for a
// bad argument before sending anything.
var ErrInvalidArgument = errors.New("eidos: argumento inválido")

// Error is an error response of the API (RFC 9457 Problem). Its text never
// includes the detail, the body, a URL or a header; read Detail to show it to a
// person.
type Error struct {
	Status          int    // HTTP status
	Code            string // the Problem's code; "" when the body was not a Problem
	Title, Detail   string
	Type            string
	RequestID       string // from the body or, when missing, the Eidos-Request-Id header
	Errors          []FieldError
	RetryAfter      time.Duration
	IdempotencyKey  string // the key used, when issuing
	ReceiptID       string // reference_taken
	IssuerID        string // issuer_exists, issuer_production_not_enabled
	EmissionPointID string // emission_point_exists
	Problem         *Problem

	members map[string]json.RawMessage
}

// Error returns "eidos: 409 reference_taken: <title> (request_id req_x)".
func (e *Error) Error() string {
	if e == nil {
		return "eidos: <nil>"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "eidos: %d", e.Status)
	if e.Code != "" {
		b.WriteString(" " + e.Code)
	}
	if e.Title != "" {
		if e.Code != "" {
			b.WriteString(":")
		}
		b.WriteString(" " + e.Title)
	}
	if e.RequestID != "" {
		fmt.Fprintf(&b, " (request_id %s)", e.RequestID)
	}
	return b.String()
}

// Is reports whether target is an *Error with a code equal to e's: this is what
// makes errors.Is(err, eidos.ErrReferenceTaken) work.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && e != nil && t != nil && t.Code != "" && t.Code == e.Code
}

// Member returns any member of the Problem body as raw JSON, including those
// the SDK does not know yet.
func (e *Error) Member(name string) (json.RawMessage, bool) {
	if e == nil {
		return nil, false
	}
	raw, ok := e.members[name]
	return raw, ok
}

// ConnectionError is a failure to complete the exchange (network, timeout,
// cancellation). It wraps the cause without the request URL, which for an
// upload carries a credential.
type ConnectionError struct {
	Err            error
	IdempotencyKey string
}

// Error returns the cause's text, without the URL.
func (e *ConnectionError) Error() string {
	if e == nil || e.Err == nil {
		return "eidos: error de conexión"
	}
	return "eidos: error de conexión: " + e.Err.Error()
}

// Unwrap returns the cause.
func (e *ConnectionError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// DecodeError is a response with a success status whose body could not be read.
type DecodeError struct {
	Status         int
	RequestID      string
	IdempotencyKey string
}

// Error returns "eidos: respuesta ilegible (estado 201, request_id req_x)".
func (e *DecodeError) Error() string {
	if e.RequestID == "" {
		return fmt.Sprintf("eidos: respuesta ilegible (estado %d)", e.Status)
	}
	return fmt.Sprintf("eidos: respuesta ilegible (estado %d, request_id %s)", e.Status, e.RequestID)
}

// errNoCause replaces a *url.Error that carries no cause: keeping the shell would
// keep its URL.
var errNoCause = errors.New("la petición falló sin causa conocida")

// newConnectionError wraps err, dropping the *url.Error shell (and its URL).
func newConnectionError(err error, key string) *ConnectionError {
	var ue *url.Error
	for errors.As(err, &ue) {
		if ue.Err == nil {
			err = errNoCause
			break
		}
		err = ue.Err
		ue = nil
	}
	return &ConnectionError{Err: err, IdempotencyKey: key}
}

// errorFromResponse builds the *Error of a non-success response. truncated means
// the body was longer than the cap: nothing of it is used.
func errorFromResponse(status int, h http.Header, body []byte, truncated bool) *Error {
	e := &Error{Status: status, RequestID: headerRequestID(h)}
	if truncated || len(body) == 0 || !isProblemJSON(h) {
		return e
	}
	var p Problem
	if err := json.Unmarshal(body, &p); err != nil {
		return e
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(body, &members); err != nil {
		return e
	}
	e.Problem, e.members = &p, members
	e.Code, e.Title, e.Type = p.Code, p.Title, p.Type
	if p.RequestID != "" {
		e.RequestID = p.RequestID
	}
	e.Detail = deref(p.Detail)
	if p.Errors != nil {
		e.Errors = *p.Errors
	}
	e.ReceiptID, e.IssuerID, e.EmissionPointID = deref(p.ReceiptID), deref(p.IssuerID), deref(p.EmissionPointID)
	if p.RetryAfter != nil && *p.RetryAfter > 0 {
		e.RetryAfter = clampSeconds(int64(*p.RetryAfter))
	}
	if d, ok := retryAfterHeader(h, time.Now()); ok {
		e.RetryAfter = d
	}
	return e
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func isProblemJSON(h http.Header) bool {
	mt, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	return err == nil && mt == "application/problem+json"
}

// headerRequestID reads Eidos-Request-Id, accepting only short printable ASCII.
func headerRequestID(h http.Header) string {
	v := h.Get("Eidos-Request-Id")
	if len(v) > 128 {
		return ""
	}
	for _, r := range v {
		if r < 0x21 || r > 0x7e {
			return ""
		}
	}
	return v
}

const maxRetryAfter = 365 * 24 * time.Hour

func clampSeconds(s int64) time.Duration {
	if s > int64(maxRetryAfter/time.Second) {
		return maxRetryAfter
	}
	return time.Duration(s) * time.Second
}

// retryAfterHeader reads Retry-After as delay-seconds or an HTTP date.
func retryAfterHeader(h http.Header, now time.Time) (time.Duration, bool) {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0, false
	}
	if s, err := strconv.ParseInt(v, 10, 64); err == nil {
		if s < 0 {
			return 0, false
		}
		return clampSeconds(s), true
	}
	if t, err := http.ParseTime(v); err == nil {
		d := t.Sub(now)
		if d < 0 {
			d = 0
		}
		return min(d, maxRetryAfter), true
	}
	return 0, false
}
