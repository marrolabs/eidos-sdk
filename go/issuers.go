package eidos

import (
	"context"
	"encoding/base64"
	"iter"
	"net/http"
)

// IssuersService manages the issuers of the account, their emission points,
// signature and logo.
type IssuersService struct{ c *Client }

// callJSON runs one call of the class and decodes its answer of the given status.
func callJSON[T any](ctx context.Context, class retryClass, status int, call func(ctx context.Context) (*http.Response, error)) (*T, error) {
	p := callPolicy{class: class}
	resp, err := call(withPolicy(ctx, p))
	if err != nil {
		return nil, err
	}
	return decodeJSON[T](resp, p, status)
}

// callNoContent runs one call of the class whose success is a 204 with no body.
func callNoContent(ctx context.Context, class retryClass, call func(ctx context.Context) (*http.Response, error)) error {
	p := callPolicy{class: class}
	resp, err := call(withPolicy(ctx, p))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return &DecodeError{Status: resp.StatusCode, RequestID: headerRequestID(resp.Header)}
	}
	return nil
}

// List returns one page of issuers, newest first.
func (s *IssuersService) List(ctx context.Context, p *IssuerListParams) (*Page[Issuer], error) {
	params, err := p.toGen()
	if err != nil {
		return nil, err
	}
	l, err := callJSON[IssuerList](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.ListIssuers(ctx, params)
	})
	if err != nil {
		return nil, err
	}
	return &Page[Issuer]{Data: l.Data, HasMore: l.HasMore}, nil
}

// All iterates over every issuer, fetching pages as needed. A StartingAfter in p
// is where the walk begins.
func (s *IssuersService) All(ctx context.Context, p *IssuerListParams) iter.Seq2[Issuer, error] {
	var q IssuerListParams
	if p != nil {
		q = *p
	}
	first := q.StartingAfter
	return paginate(ctx, func(ctx context.Context, after string) (*Page[Issuer], error) {
		q.StartingAfter = after
		if after == "" {
			q.StartingAfter = first
		}
		return s.List(ctx, &q)
	}, func(i Issuer) string { return i.ID })
}

// Get returns one issuer.
func (s *IssuersService) Get(ctx context.Context, id string) (*Issuer, error) {
	return callJSON[Issuer](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.GetIssuer(ctx, id)
	})
}

// Create registers an issuer. It is not repeated after a network failure; if the
// answer is lost, Get the issuer by listing before trying again (a duplicate RUC
// answers ErrIssuerExists with the existing IssuerID).
func (s *IssuersService) Create(ctx context.Context, req IssuerCreateRequest) (*Issuer, error) {
	return callJSON[Issuer](ctx, classUnsafe, http.StatusCreated, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.CreateIssuer(ctx, req)
	})
}

// Update changes an issuer. It is not repeated after a network failure.
func (s *IssuersService) Update(ctx context.Context, id string, req IssuerUpdateRequest) (*Issuer, error) {
	return callJSON[Issuer](ctx, classUnsafe, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.UpdateIssuer(ctx, id, req)
	})
}

// CreateEmissionPoint adds an emission point to the issuer. It is not repeated
// after a network failure.
func (s *IssuersService) CreateEmissionPoint(ctx context.Context, issuerID string, req EmissionPointCreateRequest) (*EmissionPoint, error) {
	return callJSON[EmissionPoint](ctx, classUnsafe, http.StatusCreated, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.CreateEmissionPoint(ctx, issuerID, req)
	})
}

// UpdateEmissionPoint changes an emission point (it can move its counters). It
// is not repeated after a network failure.
func (s *IssuersService) UpdateEmissionPoint(ctx context.Context, issuerID, pointID string, req EmissionPointUpdateRequest) (*EmissionPoint, error) {
	return callJSON[EmissionPoint](ctx, classUnsafe, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.UpdateEmissionPoint(ctx, issuerID, pointID, req)
	})
}

// RequestCertificateUpload asks for a single-use link to upload the issuer's
// signature with UploadCertificate. The link is a credential: keep it out of logs.
// It is not repeated after a network failure.
func (s *IssuersService) RequestCertificateUpload(ctx context.Context, issuerID string) (*CertificateUpload, error) {
	return callJSON[CertificateUpload](ctx, classUnsafe, http.StatusCreated, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.CreateCertificateUpload(ctx, issuerID)
	})
}

// DeleteCertificate removes the issuer's signature.
func (s *IssuersService) DeleteCertificate(ctx context.Context, issuerID string) error {
	return callNoContent(ctx, classRead, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.DeleteIssuerCertificate(ctx, issuerID)
	})
}

// PutLogo sets the issuer's logo (PNG or JPEG), sent as standard base64.
func (s *IssuersService) PutLogo(ctx context.Context, issuerID string, image []byte) (*Issuer, error) {
	if len(image) == 0 {
		return nil, invalid("la imagen del logo está vacía")
	}
	body := LogoRequest{Logo: base64.StdEncoding.EncodeToString(image)}
	return callJSON[Issuer](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.PutIssuerLogo(ctx, issuerID, body)
	})
}

// DeleteLogo removes the issuer's logo.
func (s *IssuersService) DeleteLogo(ctx context.Context, issuerID string) error {
	return callNoContent(ctx, classRead, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.DeleteIssuerLogo(ctx, issuerID)
	})
}
