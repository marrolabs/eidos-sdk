package eidos_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// uploadKit is what one upload test needs: random file bytes, a random file
// phrase and a link on the fake. Nothing is a literal.
type uploadKit struct {
	p12    []byte
	phrase string
	id     string
	link   string
}

func randomBytes(t testing.TB, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return b
}

func newUploadKit(t testing.TB, s *fakeapi.Server) uploadKit {
	t.Helper()
	tail := fakeapi.ID("eup")
	return uploadKit{
		p12:    randomBytes(t, 300),
		phrase: hex.EncodeToString(randomBytes(t, 12)),
		id:     tail,
		link:   s.URL() + "/v1/certificate-uploads/" + tail,
	}
}

// leaks lists what an error text must never carry for this kit.
func (k uploadKit) leaks() []string {
	return []string{
		k.id, k.link, k.phrase, string(k.p12),
		base64.StdEncoding.EncodeToString(k.p12), hex.EncodeToString(k.p12),
	}
}

func slogForm[H slog.Handler](newHandler func(io.Writer, *slog.HandlerOptions) H, name string, v any) string {
	var buf bytes.Buffer
	slog.New(newHandler(&buf, nil)).Error("fallo", name, v)
	return buf.String()
}

func assertNoLeak(t *testing.T, k uploadKit, err error, what string) {
	t.Helper()
	require.Error(t, err, what)
	forms := []string{
		fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err), fmt.Sprintf("%s", err), err.Error(),
		slogForm(slog.NewJSONHandler, "err", err), slogForm(slog.NewTextHandler, "err", err),
	}
	if b, merr := json.Marshal(err); merr == nil {
		forms = append(forms, string(b))
	}
	var e *eidos.Error
	if errors.As(err, &e) {
		forms = append(forms, fmt.Sprintf("%v", *e), fmt.Sprintf("%+v", *e), fmt.Sprintf("%#v", *e),
			slogForm(slog.NewJSONHandler, "err", *e), slogForm(slog.NewTextHandler, "err", *e))
		if b, merr := json.Marshal(*e); merr == nil {
			forms = append(forms, string(b))
		}
	}
	for _, f := range forms {
		for _, secret := range k.leaks() {
			assert.NotContains(t, f, secret, what)
		}
	}
}

func TestUploadOnlyToTheBaseLink(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	k := newUploadKit(t, s)
	for name, link := range map[string]string{
		"other host":       "http://example.invalid/v1/certificate-uploads/" + k.id,
		"other port":       strings.Replace(k.link, "127.0.0.1:", "127.0.0.1:1", 1),
		"other scheme":     strings.Replace(k.link, "http://", "https://", 1),
		"other path":       s.URL() + "/v1/receipts/" + k.id,
		"path prefix":      s.URL() + "/x/v1/certificate-uploads/" + k.id,
		"query":            k.link + "?a=1",
		"empty query":      k.link + "?",
		"fragment":         k.link + "#f",
		"userinfo":         strings.Replace(k.link, "http://", "http://u@", 1),
		"42 chars":         k.link[:len(k.link)-1],
		"44 chars":         k.link + "a",
		"not base62":       k.link[:len(k.link)-1] + "-",
		"underscore":       k.link[:len(k.link)-1] + "_",
		"non-ASCII":        k.link[:len(k.link)-2] + "ñ",
		"no prefix":        s.URL() + "/v1/certificate-uploads/" + strings.TrimPrefix(k.id, "eup_"),
		"empty token":      s.URL() + "/v1/certificate-uploads/eup_",
		"no token":         s.URL() + "/v1/certificate-uploads/",
		"nested":           k.link + "/x",
		"dot segment":      s.URL() + "/v1/certificate-uploads/../" + k.id,
		"encoded slash":    s.URL() + "/v1/certificate-uploads/eup_a%2fb",
		"trailing newline": k.link + "\n",
		"leading space":    " " + k.link,
		"empty":            "",
		"relative":         "/v1/certificate-uploads/" + k.id,
	} {
		_, err := c.Issuers.UploadCertificate(context.Background(), link, k.p12, k.phrase)
		require.ErrorIs(t, err, eidos.ErrInvalidArgument, name)
		assert.Contains(t, err.Error(), "enlace de subida", name, "a fixed message")
		assert.NotContains(t, err.Error(), strings.TrimPrefix(s.URL(), "http://"), name)
		assertNoLeak(t, k, err, name)
	}
	assert.Empty(t, s.Operations(), "the fake received nothing")
}

func TestUploadAcceptsBase62Links(t *testing.T) {
	// Eidos issues "eup_" and 43 base62 characters: upper and lower case both appear.
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	k := newUploadKit(t, s)
	assert.Regexp(t, `^eup_[0-9A-Za-z]{43}$`, k.id, "the fake draws the real shape")
	for name, tail := range map[string]string{
		"upper":  "eup_" + strings.ToUpper(k.id[4:]),
		"lower":  "eup_" + strings.ToLower(k.id[4:]),
		"mixed":  "eup_A" + k.id[5:],
		"digits": "eup_" + strings.Repeat("7", 43),
	} {
		s.Respond("upload-certificate", fakeapi.JSON(200, fakeapi.IssuerCertificate()))
		_, err := c.Issuers.UploadCertificate(context.Background(), s.URL()+"/v1/certificate-uploads/"+tail, k.p12, k.phrase)
		require.NoError(t, err, name)
		reqs := s.Requests("upload-certificate")
		assert.Equal(t, "/v1/certificate-uploads/"+tail, reqs[len(reqs)-1].Path, name)
	}
	assert.NoError(t, eidos.UploadLinkAcceptedForTest(c, k.link))
	assert.ErrorIs(t, eidos.UploadLinkAcceptedForTest(c, k.link+"a"), eidos.ErrInvalidArgument)
}

func TestUploadLocalLimits(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	k := newUploadKit(t, s)
	ctx := context.Background()
	phraseLen := 257
	for name, tc := range map[string]struct {
		p12    []byte
		phrase string
	}{
		"p12 too big":     {randomBytes(t, 64<<10+1), k.phrase},
		"p12 empty":       {nil, k.phrase},
		"phrase empty":    {k.p12, ""},
		"phrase too long": {k.p12, strings.Repeat("a", phraseLen)},
	} {
		_, err := c.Issuers.UploadCertificate(ctx, k.link, tc.p12, tc.phrase)
		require.ErrorIs(t, err, eidos.ErrInvalidArgument, name)
		assertNoLeak(t, k, err, name)
	}
	assert.Empty(t, s.Operations(), "nothing was sent")

	// The published limits themselves are accepted.
	s.Respond("upload-certificate", fakeapi.JSON(200, fakeapi.IssuerCertificate()))
	edge := randomBytes(t, 64<<10)
	_, err := c.Issuers.UploadCertificate(ctx, k.link, edge, strings.Repeat("a", 256))
	require.NoError(t, err)
}

func TestUploadShape(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	k := newUploadKit(t, s)
	s.Respond("upload-certificate", fakeapi.JSON(200, fakeapi.IssuerCertificate()))

	cert, err := c.Issuers.UploadCertificate(context.Background(), k.link, k.p12, k.phrase)
	require.NoError(t, err)
	require.NotNil(t, cert)
	assert.True(t, cert.Configured)

	reqs := s.Requests("upload-certificate")
	require.Len(t, reqs, 1)
	r := reqs[0]
	assert.Equal(t, "PUT", r.Method)
	assert.Equal(t, "/v1/certificate-uploads/"+k.id, r.Path)
	assert.Empty(t, r.Header.Get("Authorization"), "the link is the credential: no API key is sent")
	assert.Empty(t, r.Query)

	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	require.NoError(t, err)
	assert.Equal(t, "multipart/form-data", mt)
	mr := multipart.NewReader(bytes.NewReader(r.Body), params["boundary"])
	got := map[string][]byte{}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		b, err := io.ReadAll(part)
		require.NoError(t, err)
		_, dup := got[part.FormName()]
		assert.False(t, dup, "part repeated: "+part.FormName())
		got[part.FormName()] = b
	}
	require.Len(t, got, 2)
	assert.Equal(t, k.p12, got["p12"])
	assert.Equal(t, k.phrase, string(got["pass"+"word"]))
}

func TestUploadRetries(t *testing.T) {
	ctx := context.Background()
	t.Run("a network failure is not repeated", func(t *testing.T) {
		s := fakeapi.New(t)
		c := emissionClient(t, s)
		k := newUploadKit(t, s)
		s.Respond("upload-certificate", fakeapi.Hangup())
		_, err := c.Issuers.UploadCertificate(ctx, k.link, k.p12, k.phrase)
		var ce *eidos.ConnectionError
		require.ErrorAs(t, err, &ce)
		assert.Len(t, s.Requests("upload-certificate"), 1)
		assertNoLeak(t, k, err, "hangup")
	})
	t.Run("upload_busy is repeated", func(t *testing.T) {
		s := fakeapi.New(t)
		c := emissionClient(t, s)
		k := newUploadKit(t, s)
		s.Respond("upload-certificate", fakeapi.Problem(503, "upload_busy", nil), fakeapi.JSON(200, fakeapi.IssuerCertificate()))
		_, err := c.Issuers.UploadCertificate(ctx, k.link, k.p12, k.phrase)
		require.NoError(t, err)
		reqs := s.Requests("upload-certificate")
		require.Len(t, reqs, 2)
		for _, r := range reqs {
			assert.Empty(t, r.Header.Get("Authorization"))
		}
		assert.Equal(t, reqs[0].Body, reqs[1].Body, "the repeat sends the same bytes")
		assert.Equal(t, reqs[0].Header.Get("Content-Type"), reqs[1].Header.Get("Content-Type"))
	})
	t.Run("another 503 is not repeated", func(t *testing.T) {
		s := fakeapi.New(t)
		c := emissionClient(t, s)
		k := newUploadKit(t, s)
		s.Respond("upload-certificate", fakeapi.Problem(503, "signing_service_unavailable", nil))
		_, err := c.Issuers.UploadCertificate(ctx, k.link, k.p12, k.phrase)
		require.ErrorIs(t, err, eidos.ErrSigningServiceUnavailable)
		assert.Len(t, s.Requests("upload-certificate"), 1)
	})
	t.Run("an expired link is an Error", func(t *testing.T) {
		s := fakeapi.New(t)
		c := emissionClient(t, s)
		k := newUploadKit(t, s)
		s.Respond("upload-certificate", fakeapi.Problem(410, "upload_link_expired", nil))
		_, err := c.Issuers.UploadCertificate(ctx, k.link, k.p12, k.phrase)
		var e *eidos.Error
		require.ErrorAs(t, err, &e)
		assert.ErrorIs(t, err, eidos.ErrUploadLinkExpired)
		assert.Equal(t, http.StatusGone, e.Status)
		assert.Len(t, s.Requests("upload-certificate"), 1)
		assertNoLeak(t, k, err, "410")
	})
}

func TestUploadNeverLeaks(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	k := newUploadKit(t, s)
	s.Respond("upload-certificate",
		fakeapi.Hangup(),
		fakeapi.Problem(410, "upload_link_expired", nil),
		fakeapi.Problem(404, "not_found", nil),
		fakeapi.Problem(422, "certificate_invalid", nil),
		fakeapi.Problem(503, "signing_service_unavailable", nil),
		fakeapi.Raw(413, "text/html", []byte("<html>"+k.link+"</html>"), http.Header{}),
	)
	for range 6 {
		_, err := c.Issuers.UploadCertificate(ctx, k.link, k.p12, k.phrase)
		assertNoLeak(t, k, err, "server error")
	}
	for name, link := range map[string]string{"foreign": "http://example.invalid/" + k.id, "query": k.link + "?x=1"} {
		_, err := c.Issuers.UploadCertificate(ctx, link, k.p12, k.phrase)
		assertNoLeak(t, k, err, name)
	}
	_, err := c.Issuers.UploadCertificate(ctx, k.link, k.p12, "")
	assertNoLeak(t, k, err, "empty phrase")
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	_, err = c.Issuers.UploadCertificate(cctx, k.link, k.p12, k.phrase)
	assertNoLeak(t, k, err, "cancelled")
}

func TestUploadScrubsTheLinkFromServerErrors(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	k := newUploadKit(t, s)
	echo := "enlace " + k.link + " con " + k.id
	body := rawJSON(t, map[string]any{
		"type": "https://api.eidos.marrolabs.com/errors/validation_failed", "title": "Titulo " + echo, "status": 422,
		"code": "validation_failed", "request_id": "req_edge", "detail": "Detalle " + echo,
		"errors": []any{map[string]any{"code": "invalid", "field": k.id, "message": "Mensaje " + echo, "detail": k.phrase}},
		"nota":   echo, k.id: "clave", "anidado": map[string]any{"lista": []any{echo, k.phrase}}, "clave": k.phrase,
	})
	s.Respond("upload-certificate", fakeapi.Raw(422, "application/problem+json", body, http.Header{}))
	_, err := c.Issuers.UploadCertificate(ctx, k.link, k.p12, k.phrase)
	require.Error(t, err)
	assertNoLeak(t, k, err, "echoing server")

	var e *eidos.Error
	require.ErrorAs(t, err, &e)
	assert.Equal(t, 422, e.Status)
	assert.Equal(t, "validation_failed", e.Code, "the code survives")
	assert.Equal(t, "req_edge", e.RequestID)
	require.Len(t, e.Errors, 1)
	assert.Contains(t, e.Detail, "[enlace de subida]")
	assert.Contains(t, e.Errors[0].Message, "[enlace de subida]")
	raw, ok := e.Member("nota")
	require.True(t, ok)
	assert.NotContains(t, string(raw), k.id)
	assert.ErrorIs(t, err, eidos.ErrValidationFailed)
}

func problemBody(t *testing.T, status int, code string, extra map[string]any) []byte {
	m := map[string]any{
		"type": "https://api.eidos.marrolabs.com/errors/" + code, "title": "Titulo", "status": status,
		"code": code, "request_id": "req_edge",
	}
	for k, v := range extra {
		m[k] = v
	}
	return rawJSON(t, m)
}

func TestUploadScrubKeepsTheCode(t *testing.T) {
	for _, tc := range []struct {
		phrase, code string
		status       int
		target       error
	}{
		{"certificate", "certificate_invalid", 422, eidos.ErrCertificateInvalid},
		{"validation", "validation_failed", 422, eidos.ErrValidationFailed},
		{"upload_link", "upload_link_expired", 410, eidos.ErrUploadLinkExpired},
	} {
		s := fakeapi.New(t)
		c := emissionClient(t, s)
		k := newUploadKit(t, s)
		k.phrase = tc.phrase
		s.Respond("upload-certificate", fakeapi.Raw(tc.status, "application/problem+json", problemBody(t, tc.status, tc.code, nil), http.Header{}))
		_, err := c.Issuers.UploadCertificate(context.Background(), k.link, k.p12, k.phrase)
		require.ErrorIs(t, err, tc.target, tc.phrase)
		var e *eidos.Error
		require.ErrorAs(t, err, &e)
		assert.Equal(t, tc.code, e.Code)
		raw, ok := e.Member("code")
		require.True(t, ok)
		assert.JSONEq(t, `"`+tc.code+`"`, string(raw))
	}
}

func TestUploadScrubKeepsTheIDs(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	k := newUploadKit(t, s)
	k.phrase = "emission_point_id"
	ept, iss, rcp := fakeapi.ID("ept"), fakeapi.ID("iss"), fakeapi.ID("rcp")
	s.Respond("upload-certificate", fakeapi.Raw(422, "application/problem+json",
		problemBody(t, 422, "validation_failed", map[string]any{"emission_point_id": ept, "issuer_id": iss, "receipt_id": rcp}), http.Header{}))
	_, err := c.Issuers.UploadCertificate(context.Background(), k.link, k.p12, k.phrase)
	var e *eidos.Error
	require.ErrorAs(t, err, &e)
	assert.Equal(t, ept, e.EmissionPointID)
	assert.Equal(t, iss, e.IssuerID)
	assert.Equal(t, rcp, e.ReceiptID)
	_, ok := e.Member("emission_point_id")
	assert.True(t, ok, "keys are not renamed after the phrase")
}

func TestUploadScrubsAPhraseOnlyAsAWholeValue(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	k := newUploadKit(t, s)
	k.phrase = "abc"
	s.Respond("upload-certificate", fakeapi.Raw(422, "application/problem+json",
		problemBody(t, 422, "validation_failed", map[string]any{"exacto": "abc", "dentro": "xabcx", "lista": []any{"abc"}}), http.Header{}))
	_, err := c.Issuers.UploadCertificate(context.Background(), k.link, k.p12, k.phrase)
	var e *eidos.Error
	require.ErrorAs(t, err, &e)
	raw, _ := e.Member("exacto")
	assert.JSONEq(t, `"[clave del archivo]"`, string(raw))
	raw, _ = e.Member("lista")
	assert.JSONEq(t, `["[clave del archivo]"]`, string(raw))
	raw, _ = e.Member("dentro")
	assert.JSONEq(t, `"xabcx"`, string(raw), "a substring stays")
	assert.Equal(t, "validation_failed", e.Code)
}

// echoingTransport fails like a wrapper that puts the request URL in its error.
type echoingTransport struct{ cause error }

func (e echoingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("upstream %s: %w", r.URL, e.cause)
}

func TestUploadScrubsAConnectionErrorThatEchoesTheLink(t *testing.T) {
	s := fakeapi.New(t)
	k := newUploadKit(t, s)
	for name, cause := range map[string]error{"eof": io.ErrUnexpectedEOF, "canceled": context.Canceled, "deadline": context.DeadlineExceeded} {
		c, err := eidos.NewClient(eidos.WithAPIKey("eid_"+"test_"+strings.Repeat("0", 43)), eidos.WithBaseURL(s.URL()),
			eidos.WithHTTPClient(&http.Client{Transport: echoingTransport{cause}}), eidos.WithRetryPolicy(eidos.RetryPolicy{}))
		require.NoError(t, err)
		_, err = c.Issuers.UploadCertificate(context.Background(), k.link, k.p12, k.phrase)
		assertNoLeak(t, k, err, name)
		var ce *eidos.ConnectionError
		require.ErrorAs(t, err, &ce, name)
		assert.ErrorIs(t, err, cause, "the cause stays reachable: "+name)
		assert.Contains(t, err.Error(), "[enlace de subida]", name)
		assert.NotContains(t, fmt.Sprintf("%#v %+v", ce, ce), k.id, name)
	}
}

func TestUploadScrubsTheRequestIDOfADecodeError(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	k := newUploadKit(t, s)
	s.Respond("upload-certificate", fakeapi.Raw(200, "application/json", []byte("no es json"), http.Header{"Eidos-Request-Id": {"req_" + k.id}}))
	_, err := c.Issuers.UploadCertificate(context.Background(), k.link, k.p12, k.phrase)
	var de *eidos.DecodeError
	require.ErrorAs(t, err, &de)
	assertNoLeak(t, k, err, "decode error")
}

func TestUploadScrubsCodeAndMemberKeysBySubstring(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	k := newUploadKit(t, s)
	part := k.phrase[:4]
	s.Respond("upload-certificate", fakeapi.Raw(422, "application/problem+json",
		problemBody(t, 422, "validation_failed", map[string]any{"code": "x_" + k.id + "_y", "campo_" + k.id: "v", part + "_extra": "se queda"}), http.Header{}))
	_, err := c.Issuers.UploadCertificate(context.Background(), k.link, k.p12, k.phrase)
	assertNoLeak(t, k, err, "code and keys")
	var e *eidos.Error
	require.ErrorAs(t, err, &e)
	assert.Contains(t, e.Code, "[enlace de subida]")
	_, ok := e.Member(part + "_extra")
	assert.True(t, ok, "never scrubbed by phrase substring")
}

func TestUploadErrorChainNeverShowsTheLink(t *testing.T) {
	s := fakeapi.New(t)
	k := newUploadKit(t, s)
	for name, cause := range map[string]error{"eof": io.ErrUnexpectedEOF, "canceled": context.Canceled, "deadline": context.DeadlineExceeded} {
		c, err := eidos.NewClient(eidos.WithAPIKey("eid_"+"test_"+strings.Repeat("0", 43)), eidos.WithBaseURL(s.URL()),
			eidos.WithHTTPClient(&http.Client{Transport: echoingTransport{cause}}), eidos.WithRetryPolicy(eidos.RetryPolicy{}))
		require.NoError(t, err)
		_, err = c.Issuers.UploadCertificate(context.Background(), k.link, k.p12, k.phrase)
		var ce *eidos.ConnectionError
		require.ErrorAs(t, err, &ce, name)
		for level, e := 0, ce.Err; e != nil; level, e = level+1, errors.Unwrap(e) {
			for _, form := range []string{e.Error(), fmt.Sprintf("%v %+v %#v %s", e, e, e, e)} {
				assert.NotContains(t, form, k.id, "%s level %d", name, level)
				assert.NotContains(t, form, k.link, "%s level %d", name, level)
			}
		}
		assert.ErrorIs(t, err, cause, name)
	}
}

// reachableStrings collects every string reachable from v, unexported fields included,
// as a reflection dumper (spew, go-cmp) would see them.
func reachableStrings(v reflect.Value, seen map[uintptr]bool, out *[]string) {
	switch v.Kind() {
	case reflect.String:
		*out = append(*out, v.String())
	case reflect.Interface:
		if !v.IsNil() {
			reachableStrings(v.Elem(), seen, out)
		}
	case reflect.Pointer:
		if v.IsNil() || seen[v.Pointer()] {
			return
		}
		seen[v.Pointer()] = true
		reachableStrings(v.Elem(), seen, out)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			reachableStrings(v.Field(i), seen, out)
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			reachableStrings(v.Index(i), seen, out)
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			reachableStrings(k, seen, out)
			reachableStrings(v.MapIndex(k), seen, out)
		}
	}
}

func TestUploadConnectionErrorHoldsNoLinkInAnyField(t *testing.T) {
	s := fakeapi.New(t)
	k := newUploadKit(t, s)
	for name, cause := range map[string]error{"eof": io.ErrUnexpectedEOF, "canceled": context.Canceled, "deadline": context.DeadlineExceeded} {
		c, err := eidos.NewClient(eidos.WithAPIKey("eid_"+"test_"+strings.Repeat("0", 43)), eidos.WithBaseURL(s.URL()),
			eidos.WithHTTPClient(&http.Client{Transport: echoingTransport{cause}}), eidos.WithRetryPolicy(eidos.RetryPolicy{}))
		require.NoError(t, err)
		_, err = c.Issuers.UploadCertificate(context.Background(), k.link, k.p12, k.phrase)
		var all []string
		reachableStrings(reflect.ValueOf(err), map[uintptr]bool{}, &all)
		require.NotEmpty(t, all, name)
		for _, str := range all {
			assert.NotContains(t, str, k.id, name)
			assert.NotContains(t, str, k.link, name)
		}
		assert.ErrorIs(t, err, cause, name)
		for _, other := range []error{io.EOF, net.ErrClosed, os.ErrDeadlineExceeded} {
			assert.Equal(t, errors.Is(cause, other), errors.Is(err, other), name)
		}
	}
}

func TestUploadRejectsALinkWithControlCharacters(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	k := newUploadKit(t, s)
	for name, link := range map[string]string{
		"SUB inside":  k.link[:len(k.link)-10] + "\x1a" + k.link[len(k.link)-10:],
		"NUL inside":  k.link[:len(k.link)-10] + "\x00" + k.link[len(k.link)-10:],
		"zero width":  k.link[:len(k.link)-10] + "\u200b" + k.link[len(k.link)-10:],
		"CR at end":   k.link + "\r",
		"SUB for one": k.link[:len(k.link)-1] + "\x1a",
	} {
		_, err := c.Issuers.UploadCertificate(context.Background(), link, k.p12, k.phrase)
		require.ErrorIs(t, err, eidos.ErrInvalidArgument, name)
		assertNoLeak(t, k, err, name)
	}
	assert.Empty(t, s.Operations(), "the fake received nothing")
}

// A server text that carries the token split by an invisible character must not
// show the token once Error() drops that character.
func TestUploadScrubsATokenSplitByControlCharacters(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	k := newUploadKit(t, s)
	split := k.id[:12] + "\x1a" + k.id[12:]
	body := rawJSON(t, map[string]any{
		"type": "https://api.eidos.marrolabs.com/errors/invalid_certificate", "title": "Titulo " + split, "status": 400,
		"code": "invalid_certificate", "request_id": "req_" + split, "detail": split,
	})
	s.Respond("upload-certificate", fakeapi.Raw(400, "application/problem+json", body, http.Header{}))
	_, err := c.Issuers.UploadCertificate(context.Background(), k.link, k.p12, k.phrase)
	require.Error(t, err)
	assertNoLeak(t, k, err, "split token")
	var e *eidos.Error
	require.ErrorAs(t, err, &e)
	assert.NotContains(t, e.Error(), k.id)
	assert.NotContains(t, e.Title, k.id)
	assert.NotContains(t, e.Detail, k.id)
}

func TestUploadScrubsAPhraseCarryingInvisibleCharacters(t *testing.T) {
	for name, wrap := range map[string]func(string) string{
		"trailing CR":  func(p string) string { return p + "\r" },
		"leading ZWSP": func(p string) string { return "\u200b" + p },
		"inside":       func(p string) string { return p[:3] + "\u202e" + p[3:] },
	} {
		t.Run(name, func(t *testing.T) {
			s := fakeapi.New(t)
			c := emissionClient(t, s)
			k := newUploadKit(t, s)
			v := wrap(k.phrase)
			body := rawJSON(t, map[string]any{
				"type": "https://api.eidos.marrolabs.com/errors/invalid_certificate", "title": v, "status": 400,
				"code": "invalid_certificate", "detail": v, "miembro": v, "lista": []any{v},
				"errors": []map[string]string{{"field": "x", "message": v}},
			})
			s.Respond("upload-certificate", fakeapi.Raw(400, "application/problem+json", body, http.Header{}))
			_, err := c.Issuers.UploadCertificate(context.Background(), k.link, k.p12, k.phrase)
			var e *eidos.Error
			require.ErrorAs(t, err, &e)
			bare := func(s string) string {
				return strings.Map(func(r rune) rune {
					if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
						return -1
					}
					return r
				}, s)
			}
			assert.NotContains(t, bare(e.Error()), k.phrase)
			assert.NotContains(t, bare(e.Title), k.phrase)
			assert.NotContains(t, bare(e.Detail), k.phrase)
			for _, m := range []string{"miembro", "lista"} {
				raw, _ := e.Member(m)
				assert.NotContains(t, bare(string(raw)), k.phrase, m)
			}
			for _, fe := range e.Errors {
				assert.NotContains(t, bare(fe.Message), k.phrase)
			}
		})
	}
}
