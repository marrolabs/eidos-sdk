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

var uploadLinkTailRE = regexp.MustCompile(`^eup_[0-9a-z]+$`)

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

const uploadPlaceholder = "[enlace de subida]"

// minScrubbedPhrase is the shortest file phrase removed from server text: a
// shorter one would garble every message it happens to occur in.
const minScrubbedPhrase = 8

// scrubUploadError returns err with the link, the token and the file phrase
// replaced by a placeholder everywhere a server-written text of an *Error lives
// (title, detail, field errors, the Problem and the raw members). A server never
// echoes them, but an error of this call must not be able to show them.
func scrubUploadError(err error, link, token, phrase string) error {
	var e *Error
	if !errors.As(err, &e) {
		return err
	}
	pairs := []string{link, uploadPlaceholder, token, uploadPlaceholder}
	if len(phrase) >= minScrubbedPhrase {
		pairs = append(pairs, phrase, uploadPlaceholder)
	}
	rep := strings.NewReplacer(pairs...)
	out := *e
	out.Title, out.Detail, out.Type = rep.Replace(e.Title), rep.Replace(e.Detail), rep.Replace(e.Type)
	out.Code, out.RequestID = rep.Replace(e.Code), rep.Replace(e.RequestID)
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
		clean[rep.Replace(k)] = scrubValue(v, rep)
	}
	body, merr := json.Marshal(clean)
	if merr != nil {
		return &out
	}
	h := http.Header{"Content-Type": {"application/problem+json"}}
	rebuilt := errorFromResponse(e.Status, h, body, false)
	rebuilt.RequestID, rebuilt.RetryAfter, rebuilt.IdempotencyKey = out.RequestID, e.RetryAfter, e.IdempotencyKey
	if rebuilt.Problem == nil {
		return &out
	}
	return rebuilt
}

func scrubValue(v any, rep *strings.Replacer) any {
	switch t := v.(type) {
	case string:
		return rep.Replace(t)
	case []any:
		for i := range t {
			t[i] = scrubValue(t[i], rep)
		}
		return t
	case map[string]any:
		m := make(map[string]any, len(t))
		for k, x := range t {
			m[rep.Replace(k)] = scrubValue(x, rep)
		}
		return m
	}
	return v
}
