package eidos

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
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

// maxTextRunes caps each server-controlled field in Error().
const maxTextRunes = 200

// isInvisible reports the runes Error() never prints.
func isInvisible(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
}

// stripInvisible drops invalid UTF-8 and every invisible rune: what Error()
// would print of s before the length cut.
func stripInvisible(s string) string {
	return strings.Map(func(r rune) rune {
		if isInvisible(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

// cleanText makes server-controlled text safe for logs and terminals: control
// characters (C0, DEL, C1), format characters (bidi controls, zero width) and
// line or paragraph separators are dropped, and the text is cut to 200 runes.
func cleanText(s string) string {
	cut := false
	if len(s) > 4*maxTextRunes+16 {
		s = s[:4*maxTextRunes+16] // enough for 200 runes after the drops of a normal text
		cut = true
	}
	var b strings.Builder
	n := 0
	for _, r := range strings.ToValidUTF8(s, "") {
		if isInvisible(r) {
			continue
		}
		if n == maxTextRunes {
			b.WriteString("…")
			return b.String()
		}
		b.WriteRune(r)
		n++
	}
	if cut {
		b.WriteString("…") // cut by bytes: say so, whatever was left
	}
	return b.String()
}

// Error returns "eidos: 409 reference_taken: <title> (request_id req_x)".
func (e *Error) Error() string {
	if e == nil {
		return "eidos: <nil>"
	}
	code, title, reqID := cleanText(e.Code), cleanText(e.Title), cleanText(e.RequestID)
	var b strings.Builder
	fmt.Fprintf(&b, "eidos: %d", e.Status)
	if code != "" {
		b.WriteString(" " + code)
	}
	if title != "" {
		if code != "" {
			b.WriteString(":")
		}
		b.WriteString(" " + title)
	}
	if reqID != "" {
		fmt.Fprintf(&b, " (request_id %s)", reqID)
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
// the body was longer than the cap: nothing of it is used. The core members are
// read one by one, so a malformed one does not hide the others.
func errorFromResponse(status int, h http.Header, body []byte, truncated bool) *Error {
	e := &Error{Status: status, RequestID: headerRequestID(h)}
	mt := mediaType(h)
	body = stripBOM(body)
	if truncated || len(body) == 0 || (mt != "application/problem+json" && mt != "application/json") {
		return e
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(body, &members); err != nil || members == nil {
		return e
	}
	str := func(name string) string {
		var v string
		_ = json.Unmarshal(members[name], &v)
		return v
	}
	if mt == "application/json" && str("code") == "" && (str("type") == "" || str("title") == "") {
		return e // a plain JSON error that is not a Problem
	}
	var p Problem
	_ = json.Unmarshal(body, &p) // best effort: members of another type stay zero
	e.Problem, e.members = &p, members
	e.Code, e.Title, e.Type, e.Detail = str("code"), str("title"), str("type"), str("detail")
	if v := str("request_id"); v != "" {
		e.RequestID = v
	}
	e.ReceiptID, e.IssuerID, e.EmissionPointID = str("receipt_id"), str("issuer_id"), str("emission_point_id")
	e.IdempotencyKey = str("idempotency_key")
	var fields []FieldError
	if json.Unmarshal(members["errors"], &fields) == nil {
		e.Errors = fields
	}
	if d, ok := bodyRetryAfter(members["retry_after"]); ok {
		e.RetryAfter = d
	}
	if d, ok := retryAfterHeader(h, time.Now()); ok {
		e.RetryAfter = d
	}
	return e
}

// bodyRetryAfter reads the retry_after member: a whole number of seconds. A
// member that is present but is not one (a float, an exponent, a string, a count
// that overflows int64) counts as over any cap, the same rule as the header. Null,
// zero and negative counts are absent.
func bodyRetryAfter(raw json.RawMessage) (time.Duration, bool) {
	v := strings.TrimSpace(string(raw))
	if v == "" || v == "null" {
		return 0, false
	}
	digits := strings.TrimPrefix(v, "-")
	if !allDigits(digits) {
		return maxRetryAfter, true
	}
	secs, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		if digits != v {
			return 0, false // a huge negative count is no wait
		}
		return maxRetryAfter, true
	}
	if secs <= 0 {
		return 0, false
	}
	return clampSeconds(secs), true
}

// stripBOM drops a leading UTF-8 byte order mark.
func stripBOM(b []byte) []byte { return bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")) }

func mediaType(h http.Header) string {
	mt, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil {
		return ""
	}
	return mt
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
	if allDigits(v) {
		s, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return maxRetryAfter, true // too large for int64: far over any cap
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

// allDigits reports whether v is only ASCII digits (no sign, no space).
func allDigits(v string) bool {
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return false
		}
	}
	return v != ""
}
