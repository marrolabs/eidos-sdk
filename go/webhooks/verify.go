package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	eidos "github.com/marrolabs/eidos-sdk/go"
)

// SignatureHeader is the name of the HTTP header that carries the signature of
// a delivery; pass its value to Verify.
const SignatureHeader = "Eidos-Signature"

// Tolerance is how far the timestamp of a signature may be from now, in
// either direction: 5 minutes, as the protocol defines it.
const Tolerance = 5 * time.Minute

var (
	// ErrMissingSecret means the signing value is empty.
	ErrMissingSecret = errors.New("eidos: falta el valor de firma del webhook")
	// ErrMalformedHeader means the signature header does not have the expected form.
	ErrMalformedHeader = errors.New("eidos: la cabecera de firma del webhook no es válida")
	// ErrTimestamp means the signature is too old or too far in the future.
	ErrTimestamp = errors.New("eidos: la marca de tiempo de la firma está fuera de tolerancia")
	// ErrSignature means no signature of the header matches the body.
	ErrSignature = errors.New("eidos: la firma del webhook no coincide")
	// ErrBody means the signature is good but the body is not an event.
	ErrBody = errors.New("eidos: el cuerpo del webhook no es un evento válido")
)

// Verify checks the SignatureHeader value against the raw body and returns
// the decoded event. The secret is the endpoint's signing value, used as is
// (with or without its prefix, never base64-decoded); body must be the raw
// bytes received, before any JSON decoding.
//
// The rules run in order: secret, header, time, signature, body. The errors
// are fixed values that never include the secret, the header or the body.
func Verify(secret, header string, body []byte, now time.Time) (eidos.Event, error) {
	if secret == "" {
		return eidos.Event{}, ErrMissingSecret
	}
	ts, sigs, err := parseHeader(header)
	if err != nil {
		return eidos.Event{}, err
	}
	unix, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return eidos.Event{}, ErrMalformedHeader // digits only, but it does not fit 64 bits
	}
	// Integer seconds: no Duration arithmetic that could overflow.
	tol, n := int64(Tolerance/time.Second), now.Unix()
	if unix > n+tol || unix < n-tol {
		return eidos.Event{}, ErrTimestamp
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(ts))
	m.Write([]byte("."))
	m.Write(body)
	expected := m.Sum(nil)
	// Every candidate is compared, in constant time; none short-circuits on content.
	matched := false
	for _, s := range sigs {
		if hmac.Equal(s, expected) {
			matched = true
		}
	}
	if !matched {
		return eidos.Event{}, ErrSignature
	}
	ev, err := eidos.ParseEvent(body)
	if err != nil {
		return eidos.Event{}, ErrBody
	}
	return ev, nil
}

// parseHeader returns the single t (digits only) and every v1 (64 hex
// characters, decoded). Unknown keys are ignored.
func parseHeader(header string) (string, [][]byte, error) {
	var ts string
	var haveT bool
	var sigs [][]byte
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			return "", nil, ErrMalformedHeader
		}
		switch k {
		case "t":
			if haveT || v == "" || strings.Trim(v, "0123456789") != "" {
				return "", nil, ErrMalformedHeader
			}
			haveT, ts = true, v
		case "v1":
			if len(v) != 64 {
				return "", nil, ErrMalformedHeader
			}
			b, err := hex.DecodeString(v)
			if err != nil {
				return "", nil, ErrMalformedHeader
			}
			sigs = append(sigs, b)
		}
	}
	if !haveT || len(sigs) == 0 {
		return "", nil, ErrMalformedHeader
	}
	return ts, sigs, nil
}
