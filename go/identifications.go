package eidos

import (
	"context"
	"net/http"
)

// IdentificationsService validates identification numbers.
type IdentificationsService struct{ c *Client }

// Validate checks an identification number. It is a POST that stores nothing, so
// it is repeated after a network failure like a read.
func (s *IdentificationsService) Validate(ctx context.Context, req IdentificationRequest) (*IdentificationResult, error) {
	return callJSON[IdentificationResult](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.ValidateIdentification(ctx, req)
	})
}
