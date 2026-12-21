package eidos

import (
	"context"
	"net/http"
)

// CatalogsService reads the reference catalogs of the SRI.
type CatalogsService struct{ c *Client }

// Countries returns the country catalog.
func (s *CatalogsService) Countries(ctx context.Context) (*CatalogList, error) {
	return callJSON[CatalogList](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.ListCountries(ctx)
	})
}

// IdentificationTypes returns the identification type catalog.
func (s *CatalogsService) IdentificationTypes(ctx context.Context) (*CatalogList, error) {
	return callJSON[CatalogList](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.ListIdentificationTypes(ctx)
	})
}

// PaymentMethods returns the payment method catalog.
func (s *CatalogsService) PaymentMethods(ctx context.Context) (*CatalogList, error) {
	return callJSON[CatalogList](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.ListPaymentMethods(ctx)
	})
}

// TaxRates returns the VAT rates (the codes are the items' vat_code).
func (s *CatalogsService) TaxRates(ctx context.Context) (*TaxRateList, error) {
	return callJSON[TaxRateList](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.ListTaxRates(ctx)
	})
}

// WithholdingCodes returns the income-tax and VAT withholding codes.
func (s *CatalogsService) WithholdingCodes(ctx context.Context) (*WithholdingCatalog, error) {
	return callJSON[WithholdingCatalog](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.ListWithholdingCodes(ctx)
	})
}
