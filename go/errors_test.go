package eidos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func problemHeader() http.Header {
	h := http.Header{}
	h.Set("Content-Type", "application/problem+json")
	return h
}

func TestErrorFromProblem(t *testing.T) {
	body := `{"type":"https://docs.eidos.marrolabs.com/errors/reference_taken","title":"Referencia en uso","status":409,
"code":"reference_taken","request_id":"req_x","detail":"detalle privado",
"errors":[{"code":"c","field":"f","message":"m"}],
"receipt_id":"rec_1","issuer_id":"iss_1","emission_point_id":"ept_1","retry_after":7}`
	e := errorFromResponse(409, problemHeader(), []byte(body), false)
	require.NotNil(t, e.Problem)
	assert.Equal(t, 409, e.Status)
	assert.Equal(t, "reference_taken", e.Code)
	assert.Equal(t, "Referencia en uso", e.Title)
	assert.Equal(t, "detalle privado", e.Detail)
	assert.Equal(t, "https://docs.eidos.marrolabs.com/errors/reference_taken", e.Type)
	assert.Equal(t, "req_x", e.RequestID)
	require.Len(t, e.Errors, 1)
	assert.Equal(t, "f", e.Errors[0].Field)
	assert.Equal(t, "rec_1", e.ReceiptID)
	assert.Equal(t, "iss_1", e.IssuerID)
	assert.Equal(t, "ept_1", e.EmissionPointID)
	assert.Equal(t, 7*time.Second, e.RetryAfter)

	h := problemHeader()
	h.Set("Retry-After", "3")
	assert.Equal(t, 3*time.Second, errorFromResponse(429, h, []byte(body), false).RetryAfter)

	h.Set("Retry-After", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
	got := errorFromResponse(429, h, []byte(body), false).RetryAfter
	assert.Greater(t, got, 50*time.Minute)
	assert.LessOrEqual(t, got, time.Hour)

	h.Set("Retry-After", "basura")
	assert.Equal(t, 7*time.Second, errorFromResponse(429, h, []byte(body), false).RetryAfter)
	h.Set("Retry-After", "-5")
	assert.Equal(t, 7*time.Second, errorFromResponse(429, h, []byte(body), false).RetryAfter)
}

func TestErrorFromNonProblem(t *testing.T) {
	h := http.Header{}
	h.Set("Content-Type", "text/html")
	h.Set("Eidos-Request-Id", "req_x")
	e := errorFromResponse(502, h, []byte("<html>secreto del borde</html>"), false)
	assert.Equal(t, 502, e.Status)
	assert.Equal(t, "", e.Code)
	assert.Equal(t, "req_x", e.RequestID)
	assert.Nil(t, e.Problem)
	assert.Empty(t, e.Detail+e.Title+e.Type)
	_, ok := e.Member("anything")
	assert.False(t, ok)

	e = errorFromResponse(413, http.Header{}, nil, false)
	assert.Equal(t, Error{Status: 413}, Error{Status: e.Status, Code: e.Code, RequestID: e.RequestID})
	assert.Nil(t, e.Problem)

	// A malformed body with a problem content type is not a Problem either.
	e = errorFromResponse(500, problemHeader(), []byte("{no"), false)
	assert.Nil(t, e.Problem)
	assert.Equal(t, 500, e.Status)
}

func TestErrorBodyCap(t *testing.T) {
	h := problemHeader()
	h.Set("Eidos-Request-Id", "req_h")
	body := `{"title":"t","status":409,"code":"reference_taken","request_id":"req_b","type":"x"}`
	e := errorFromResponse(409, h, []byte(body), true)
	assert.Equal(t, 409, e.Status)
	assert.Equal(t, "req_h", e.RequestID)
	assert.Equal(t, "", e.Code)
	assert.Nil(t, e.Problem)
}

func TestErrorToleratesTheUnknown(t *testing.T) {
	body := `{"type":"x","title":"t","status":418,"code":"codigo_nuevo","request_id":"req_x","otro_dato":{"a":[1,2]}}`
	var e *Error
	require.NotPanics(t, func() { e = errorFromResponse(418, problemHeader(), []byte(body), false) })
	assert.Equal(t, "codigo_nuevo", e.Code)
	raw, ok := e.Member("otro_dato")
	require.True(t, ok)
	assert.JSONEq(t, `{"a":[1,2]}`, string(raw))
	_, ok = e.Member("no_existe")
	assert.False(t, ok)
	assert.False(t, errors.Is(e, ErrReferenceTaken))
}

func TestErrorText(t *testing.T) {
	body := `{"type":"x","title":"Referencia en uso","status":409,"code":"reference_taken","request_id":"req_x","detail":"detalle privado"}`
	e := errorFromResponse(409, problemHeader(), []byte(body), false)
	assert.Equal(t, "eidos: 409 reference_taken: Referencia en uso (request_id req_x)", e.Error())
	assert.NotContains(t, e.Error(), "detalle privado")

	h := http.Header{}
	h.Set("Eidos-Request-Id", "req_x")
	assert.Equal(t, "eidos: 502 (request_id req_x)", errorFromResponse(502, h, []byte("<html>"), false).Error())
	assert.Equal(t, "eidos: 502", errorFromResponse(502, http.Header{}, nil, false).Error())
}

func TestErrorsIsWithSentinels(t *testing.T) {
	body := `{"type":"x","title":"t","status":409,"code":"reference_taken","request_id":"req_x","receipt_id":"rec_1"}`
	var err error = errorFromResponse(409, problemHeader(), []byte(body), false)
	assert.ErrorIs(t, err, ErrReferenceTaken)
	wrapped := fmt.Errorf("emitir: %w", err)
	assert.ErrorIs(t, wrapped, ErrReferenceTaken)
	assert.NotErrorIs(t, wrapped, ErrNotFound)
	assert.NotErrorIs(t, wrapped, ErrInvalidArgument)
	// A target without code never matches.
	assert.NotErrorIs(t, wrapped, &Error{})
	var e *Error
	require.ErrorAs(t, wrapped, &e)
	assert.Equal(t, "rec_1", e.ReceiptID)
	assert.ErrorIs(t, fmt.Errorf("x: %w", ErrInvalidArgument), ErrInvalidArgument)
}

func TestErrorsGenCoversTheCatalog(t *testing.T) {
	raw, err := os.ReadFile("internal/fakeapi/openapi.json")
	require.NoError(t, err)
	var spec struct {
		Components struct {
			Schemas struct {
				Problem struct {
					Properties struct {
						Code struct {
							Codes []struct {
								Code   string `json:"code"`
								Status int    `json:"status"`
							} `json:"x-eidos-codes"`
						} `json:"code"`
					} `json:"properties"`
				} `json:"Problem"`
			} `json:"schemas"`
		} `json:"components"`
	}
	require.NoError(t, json.Unmarshal(raw, &spec))
	codes := spec.Components.Schemas.Problem.Properties.Code.Codes
	require.NotEmpty(t, codes)
	require.Len(t, errorCatalog, len(codes))
	for i, c := range codes {
		e := errorCatalog[i]
		assert.Equal(t, c.Code, e.Code)
		assert.Equal(t, c.Status, e.Status)
		require.NotNil(t, e.Sentinel)
		assert.Equal(t, c.Code, e.Sentinel.Code)
	}
	assert.Equal(t, "reference_taken", CodeReferenceTaken)
	assert.Equal(t, CodeInvalidAPIKey, ErrInvalidAPIKey.Code)
}

func TestConnectionErrorHidesTheURL(t *testing.T) {
	link := "https://api.eidos.marrolabs.com/v1/certificate-uploads/eup_" + strings.Repeat("0", 26)
	err := newConnectionError(&url.Error{Op: "Put", URL: link, Err: io.ErrUnexpectedEOF}, "idem-1")
	assert.NotContains(t, err.Error(), "eup_")
	assert.NotContains(t, err.Error(), "https://")
	assert.NotContains(t, fmt.Sprintf("%v %+v %#v", err, err, err.Err), "eup_")
	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, "idem-1", err.IdempotencyKey)
	var ue *url.Error
	assert.False(t, errors.As(err, &ue))

	c := newConnectionError(&url.Error{Op: "Get", URL: link, Err: context.Canceled}, "")
	assert.ErrorIs(t, c, context.Canceled)
	var ce *ConnectionError
	assert.ErrorAs(t, fmt.Errorf("w: %w", c), &ce)
}

func TestDecodeErrorText(t *testing.T) {
	e := &DecodeError{Status: 201, RequestID: "req_x", IdempotencyKey: "k"}
	assert.Equal(t, "eidos: respuesta ilegible (estado 201, request_id req_x)", e.Error())
	assert.Equal(t, "eidos: respuesta ilegible (estado 201)", (&DecodeError{Status: 201}).Error())
}

func TestNilErrorsDoNotPanic(t *testing.T) {
	var nilErr *Error
	assert.NotPanics(t, func() {
		assert.Equal(t, "eidos: <nil>", nilErr.Error())
		assert.False(t, ErrReferenceTaken.Is(nilErr), "a typed-nil target")
		assert.False(t, errors.Is(ErrReferenceTaken, nilErr))
		assert.False(t, nilErr.Is(ErrReferenceTaken), "a nil receiver")
		assert.False(t, errors.Is(error(nilErr), ErrReferenceTaken))
		_, ok := nilErr.Member("code")
		assert.False(t, ok)
	})
	assert.NotPanics(t, func() {
		assert.Equal(t, "eidos: error de conexión", (&ConnectionError{}).Error())
		var nilConn *ConnectionError
		assert.Equal(t, "eidos: error de conexión", nilConn.Error())
		assert.Nil(t, nilConn.Unwrap())
	})
}

func TestConnectionErrorWithoutCauseHidesTheURL(t *testing.T) {
	link := "https://api.eidos.marrolabs.com/v1/certificate-uploads/eup_" + strings.Repeat("0", 43)
	for name, in := range map[string]error{
		"bare":    &url.Error{Op: "Put", URL: link},
		"wrapped": fmt.Errorf("transport: %w", &url.Error{Op: "Put", URL: link}),
		"nested":  &url.Error{Op: "Put", URL: link, Err: &url.Error{Op: "Put", URL: link}},
	} {
		err := newConnectionError(in, "")
		require.NotNil(t, err.Err, name)
		assert.NotContains(t, fmt.Sprintf("%v %+v %#v", err, err, err.Err), "eup_", name)
		assert.NotContains(t, err.Error(), "https://", name)
		var ue *url.Error
		assert.False(t, errors.As(err, &ue), name)
	}
}
