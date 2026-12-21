package eidos

import (
	"context"
	"net/http"
)

// SRIService queries the SRI directly.
type SRIService struct{ c *Client }

// Authorization looks up the SRI's authorization of an access key.
func (s *SRIService) Authorization(ctx context.Context, accessKey string) (*SRIAuthorizationLookup, error) {
	return callJSON[SRIAuthorizationLookup](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.GetSRIAuthorization(ctx, accessKey)
	})
}
