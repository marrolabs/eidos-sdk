package eidos_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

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
	token  string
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
	token := fakeapi.ID("eup")
	return uploadKit{
		p12:    randomBytes(t, 300),
		phrase: hex.EncodeToString(randomBytes(t, 12)),
		token:  token,
		link:   s.URL() + "/v1/certificate-uploads/" + token,
	}
}

// leaks lists what an error text must never carry for this kit.
func (k uploadKit) leaks() []string {
	return []string{
		k.token, k.link, k.phrase, string(k.p12),
		base64.StdEncoding.EncodeToString(k.p12), hex.EncodeToString(k.p12),
	}
}

func assertNoLeak(t *testing.T, k uploadKit, err error, what string) {
	t.Helper()
	require.Error(t, err, what)
	forms := []string{fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err), err.Error()}
	var e *eidos.Error
	if errors.As(err, &e) {
		forms = append(forms, fmt.Sprintf("%v", *e), fmt.Sprintf("%+v", *e), fmt.Sprintf("%#v", *e))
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
	otherHost := "http://example.invalid/v1/certificate-uploads/" + k.token
	for name, link := range map[string]string{
		"other host":       otherHost,
		"other port":       strings.Replace(k.link, "127.0.0.1:", "127.0.0.1:1", 1),
		"other scheme":     strings.Replace(k.link, "http://", "https://", 1),
		"other path":       s.URL() + "/v1/receipts/" + k.token,
		"path prefix":      s.URL() + "/x/v1/certificate-uploads/" + k.token,
		"query":            k.link + "?a=1",
		"empty query":      k.link + "?",
		"fragment":         k.link + "#f",
		"userinfo":         strings.Replace(k.link, "http://", "http://u@", 1),
		"uppercase":        s.URL() + "/v1/certificate-uploads/eup_" + strings.ToUpper(strings.TrimPrefix(k.token, "eup_")),
		"no prefix":        s.URL() + "/v1/certificate-uploads/" + strings.TrimPrefix(k.token, "eup_"),
		"empty token":      s.URL() + "/v1/certificate-uploads/eup_",
		"no token":         s.URL() + "/v1/certificate-uploads/",
		"nested":           k.link + "/x",
		"dot segment":      s.URL() + "/v1/certificate-uploads/../" + k.token,
		"encoded slash":    s.URL() + "/v1/certificate-uploads/eup_a%2fb",
		"trailing newline": k.link + "\n",
		"leading space":    " " + k.link,
		"empty":            "",
		"relative":         "/v1/certificate-uploads/" + k.token,
	} {
		_, err := c.Issuers.UploadCertificate(context.Background(), link, k.p12, k.phrase)
		require.ErrorIs(t, err, eidos.ErrInvalidArgument, name)
		assert.NotContains(t, err.Error(), link+"x", name)
		if link != "" {
			assert.NotContains(t, err.Error(), link, name)
		}
		assertNoLeak(t, k, err, name)
	}
	_ = otherHost
	assert.Empty(t, s.Operations(), "the fake received nothing")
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
	assert.Equal(t, "/v1/certificate-uploads/"+k.token, r.Path)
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
	for name, link := range map[string]string{"foreign": "http://example.invalid/" + k.token, "query": k.link + "?x=1"} {
		_, err := c.Issuers.UploadCertificate(ctx, link, k.p12, k.phrase)
		assertNoLeak(t, k, err, name)
	}
	_, err := c.Issuers.UploadCertificate(ctx, k.link, k.p12, "")
	assertNoLeak(t, k, err, "empty phrase")
	var cancelled context.CancelFunc
	cctx, cancelled := context.WithCancel(ctx)
	cancelled()
	_, err = c.Issuers.UploadCertificate(cctx, k.link, k.p12, k.phrase)
	assertNoLeak(t, k, err, "cancelled")
}
