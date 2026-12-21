package eidos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"regexp"
	"strings"
)

// The published limits of the upload route.
const (
	maxP12Bytes    = 64 << 10
	maxPhraseBytes = 256
)

const (
	uploadPath       = "/v1/certificate-uploads/"
	certPartName     = "p12"
	phrasePartName   = "password"
	uploadFileName   = "firma.p12"
	errBadUploadLink = "el enlace de subida no es válido: debe ser el que entregó RequestCertificateUpload, sin cambios"
)

// uploadLinkTailRE is the shape Eidos issues: "eup_" and exactly 43 base62
// characters (32 random bytes).
var uploadLinkTailRE = regexp.MustCompile(`^eup_[0-9A-Za-z]{43}$`)

// uploadToken returns the token of a link that starts with the client's base URL
// and the upload path, with a token of the published shape and nothing after it.
func (c *Client) uploadToken(link string) (string, bool) {
	rest, ok := strings.CutPrefix(link, c.baseURL.String()+uploadPath)
	if !ok || !uploadLinkTailRE.MatchString(rest) {
		return "", false
	}
	return rest, true
}

// UploadCertificate sends the issuer's .p12 and its file phrase to the single-use
// link of RequestCertificateUpload. The link is the credential, so no API key is
// sent, and it is only used when it points at this client's base URL; the request
// is rebuilt from the token, never from the link. A network failure is not
// repeated (the link has three attempts); "upload_busy" is. No error shows the
// link, the file or the phrase.
func (s *IssuersService) UploadCertificate(ctx context.Context, uploadURL string, p12 []byte, p12Pass string) (*IssuerCertificate, error) {
	token, ok := s.c.uploadToken(uploadURL)
	if !ok {
		return nil, invalid(errBadUploadLink)
	}
	if len(p12) == 0 || len(p12) > maxP12Bytes {
		return nil, invalid("el archivo .p12 debe pesar de 1 byte a 64 KiB")
	}
	if len(p12Pass) == 0 || len(p12Pass) > maxPhraseBytes {
		return nil, invalid("la clave del archivo debe tener de 1 a 256 bytes")
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	file, err := mw.CreateFormFile(certPartName, uploadFileName)
	if err != nil {
		return nil, invalid("no se pudo armar el cuerpo de la subida")
	}
	if _, err := file.Write(p12); err != nil {
		return nil, invalid("no se pudo armar el cuerpo de la subida")
	}
	if err := mw.WriteField(phrasePartName, p12Pass); err != nil {
		return nil, invalid("no se pudo armar el cuerpo de la subida")
	}
	if err := mw.Close(); err != nil {
		return nil, invalid("no se pudo armar el cuerpo de la subida")
	}
	cert, err := callJSON[IssuerCertificate](ctx, classUpload, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.UploadCertificateWithBody(ctx, token, mw.FormDataContentType(), &body)
	})
	if err != nil {
		return nil, scrubUploadError(err, uploadURL, token, p12Pass)
	}
	return cert, nil
}

const (
	uploadPlaceholder = "[enlace de subida]"
	phrasePlaceholder = "[clave del archivo]"
)

// uploadScrubber removes what an error of the upload must never show. The link
// and the token go wherever they appear inside a text; the file phrase goes only
// when a whole text equals it (a substring rule would garble every message that
// happens to contain a short phrase). Keys are renamed only when equal to the
// link or the token, and the Problem's code is never touched: it is a closed set.
type uploadScrubber struct {
	link, token, phrase string
	rep                 *strings.Replacer
}

func newUploadScrubber(link, token, phrase string) uploadScrubber {
	return uploadScrubber{link, token, phrase, strings.NewReplacer(link, uploadPlaceholder, token, uploadPlaceholder)}
}

func (u uploadScrubber) text(s string) string {
	if u.phrase != "" && s == u.phrase {
		return phrasePlaceholder
	}
	return u.rep.Replace(s)
}

func (u uploadScrubber) key(k string) string {
	if k == u.link || k == u.token {
		return uploadPlaceholder
	}
	return k
}

func (u uploadScrubber) value(v any) any {
	switch t := v.(type) {
	case string:
		return u.text(t)
	case []any:
		for i := range t {
			t[i] = u.value(t[i])
		}
		return t
	case map[string]any:
		m := make(map[string]any, len(t))
		for k, x := range t {
			m[u.key(k)] = u.value(x)
		}
		return m
	}
	return v
}

// scrubUploadError returns err with the link, token and file phrase removed from
// every server-written text of an *Error (title, detail, field errors, Problem,
// ids and the raw members). A server never echoes them, but an error of this
// call must not be able to show them.
func scrubUploadError(err error, link, token, phrase string) error {
	var e *Error
	if !errors.As(err, &e) {
		return err
	}
	u := newUploadScrubber(link, token, phrase)
	out := *e // Code and Status stay as they came
	out.Title, out.Detail, out.Type, out.RequestID = u.text(e.Title), u.text(e.Detail), u.text(e.Type), u.text(e.RequestID)
	out.ReceiptID, out.IssuerID, out.EmissionPointID = u.text(e.ReceiptID), u.text(e.IssuerID), u.text(e.EmissionPointID)
	out.Errors, out.Problem, out.members = nil, nil, nil
	if e.members == nil {
		return &out
	}
	clean := make(map[string]any, len(e.members))
	for k, raw := range e.members {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		if dec.Decode(&v) != nil {
			continue
		}
		if k == "code" {
			clean[k] = v
			continue
		}
		clean[u.key(k)] = u.value(v)
	}
	// Rebuilding can only fail if scrubbing changed a type, which it never does
	// (strings stay strings); the fallback above is scrubbed all the same.
	body, merr := json.Marshal(clean)
	if merr != nil {
		return &out
	}
	rebuilt := errorFromResponse(e.Status, http.Header{"Content-Type": {"application/problem+json"}}, body, false)
	rebuilt.RequestID, rebuilt.RetryAfter, rebuilt.IdempotencyKey = out.RequestID, e.RetryAfter, e.IdempotencyKey
	if rebuilt.Problem == nil {
		return &out
	}
	return rebuilt
}
