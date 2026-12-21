package eidos

import (
	"bytes"
	"context"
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

var uploadTokenRE = regexp.MustCompile(`^eup_[0-9a-z]+$`)

// uploadToken returns the token of a link that starts with the client's base URL
// and the upload path, with a token of the published shape and nothing after it.
func (c *Client) uploadToken(link string) (string, bool) {
	rest, ok := strings.CutPrefix(link, c.baseURL.String()+uploadPath)
	if !ok || !uploadTokenRE.MatchString(rest) {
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
	return callJSON[IssuerCertificate](ctx, classUpload, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.UploadCertificateWithBody(ctx, token, mw.FormDataContentType(), &body)
	})
}
