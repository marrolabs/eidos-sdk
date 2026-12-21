package eidos

import (
	"context"
	"net/http"

	"github.com/marrolabs/eidos-sdk/go/internal/gen"
)

// LicenseService reads the account's license.
type LicenseService struct{ c *Client }

// UsageService reads the account's monthly usage.
type UsageService struct{ c *Client }

// StatusService reads the service status.
type StatusService struct{ c *Client }

// Get returns the license, its quota and issuers.
func (s *LicenseService) Get(ctx context.Context) (*License, error) {
	return callJSON[License](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.GetLicense(ctx)
	})
}

// Get returns the usage of a month ("YYYY-MM"); "" is the current month.
func (s *UsageService) Get(ctx context.Context, month string) (*Usage, error) {
	var params gen.GetUsageParams
	if month != "" {
		params.Month = &month
	}
	return callJSON[Usage](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.GetUsage(ctx, &params)
	})
}

// Get returns the status of Eidos and of the SRI.
func (s *StatusService) Get(ctx context.Context) (*ServiceStatus, error) {
	return callJSON[ServiceStatus](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.GetStatus(ctx)
	})
}
