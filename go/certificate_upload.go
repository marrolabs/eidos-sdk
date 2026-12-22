package eidos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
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
// and the token go wherever they appear inside a text, a member name or the
// code; the file phrase goes only when a whole text equals it (a substring rule
// would garble every message that happens to contain a short phrase) and never
// from a name or the code.
type uploadScrubber struct {
	link, token, phrase string
	bare                string // phrase without invisible runes; empty when nothing visible is left
	rep                 *strings.Replacer
}

func newUploadScrubber(link, token, phrase string) uploadScrubber {
	return uploadScrubber{link, token, phrase, stripInvisible(phrase), strings.NewReplacer(link, uploadPlaceholder, token, uploadPlaceholder)}
}

func (u uploadScrubber) text(s string) string {
	// Whole value only, also when Error() would print it bare of invisible runes.
	if u.phrase != "" && (s == u.phrase || (u.bare != "" && stripInvisible(s) == u.bare)) {
		return phrasePlaceholder
	}
	return u.inText(s)
}

// inText replaces the upload link and its token wherever they appear inside s.
// Unlike text it never looks at the file phrase. A link or token split by
// invisible characters would print whole once Error() drops them, so when
// removing them reveals one the text is returned without them.
func (u uploadScrubber) inText(s string) string {
	out := u.rep.Replace(s)
	if bare := stripInvisible(s); bare != s {
		if clean := u.rep.Replace(bare); clean != bare {
			return clean
		}
	}
	return out
}

// key cleans a member name: the link or token anywhere in it is replaced. The
// phrase never counts here (only an exact whole value is the phrase).
func (u uploadScrubber) key(k string) string { return u.inText(k) }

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

// scrubbedCause is the cause of a ConnectionError with the upload link taken
// out of its text. It does not unwrap: the original cause may carry the link at
// any depth of its chain. errors.Is still answers true for the few stdlib
// sentinels that callers test (see causeSentinels) when the original cause
// matches them. Every print form shows only the cleaned text.
//
// The matches are decided when it is built and the original cause is dropped, so
// no field (not even for a reflection dumper) reaches the link.
type scrubbedCause struct {
	msg string
	is  []error // the causeSentinels the original cause matched
}

func newScrubbedCause(msg string, cause error) *scrubbedCause {
	c := &scrubbedCause{msg: msg}
	for _, s := range causeSentinels {
		if errors.Is(cause, s) {
			c.is = append(c.is, s)
		}
	}
	return c
}

var causeSentinels = []error{context.Canceled, context.DeadlineExceeded, io.EOF, io.ErrUnexpectedEOF, net.ErrClosed, os.ErrDeadlineExceeded}

func (c *scrubbedCause) Error() string              { return c.msg }
func (c *scrubbedCause) GoString() string           { return strconv.Quote(c.msg) }
func (c *scrubbedCause) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, c.msg) }

// Is reports whether target is one of causeSentinels that the original cause is.
func (c *scrubbedCause) Is(target error) bool {
	return slices.Contains(c.is, target)
}

// scrubUploadError returns err with the link, token and file phrase removed from
// every server-written text of an *Error (title, detail, field errors, Problem,
// ids and the raw members). A server never echoes them, but an error of this
// call must not be able to show them.
func scrubUploadError(err error, link, token, phrase string) error {
	u := newUploadScrubber(link, token, phrase)
	var ce *ConnectionError
	if errors.As(err, &ce) {
		if ce.Err == nil {
			return err
		}
		return &ConnectionError{Err: newScrubbedCause(u.text(ce.Err.Error()), ce.Err), IdempotencyKey: ce.IdempotencyKey}
	}
	var de *DecodeError
	if errors.As(err, &de) {
		out := *de
		out.RequestID = u.text(de.RequestID)
		return &out
	}
	var e *Error
	if !errors.As(err, &e) {
		return err
	}
	out := *e // Status stays as it came
	out.Code = u.inText(e.Code)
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
			if code, ok := v.(string); ok {
				v = u.inText(code) // by link or token only, never by the phrase
			}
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
