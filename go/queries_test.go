package eidos_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCatalogs(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)

	for op, call := range map[string]func() (*eidos.CatalogList, error){
		"list-countries":            func() (*eidos.CatalogList, error) { return c.Catalogs.Countries(ctx) },
		"list-identification-types": func() (*eidos.CatalogList, error) { return c.Catalogs.IdentificationTypes(ctx) },
		"list-payment-methods":      func() (*eidos.CatalogList, error) { return c.Catalogs.PaymentMethods(ctx) },
	} {
		s.Respond(op, fakeapi.JSON(200, fakeapi.CatalogList()))
		l, err := call()
		require.NoError(t, err, op)
		require.NotNil(t, l, op)
		require.Len(t, l.Data, 2, op)
		assert.Equal(t, "EC", l.Data[0].Code, op)
		assert.Equal(t, "Ecuador", l.Data[0].Name, op)
	}

	s.Respond("list-tax-rates", fakeapi.JSON(200, fakeapi.TaxRateList()))
	tr, err := c.Catalogs.TaxRates(ctx)
	require.NoError(t, err)
	require.NotNil(t, tr)
	require.Len(t, tr.Data, 2)
	assert.Equal(t, int64(15), tr.Data[1].Rate)

	s.Respond("list-withholding-codes", fakeapi.JSON(200, fakeapi.WithholdingCatalog()))
	w, err := c.Catalogs.WithholdingCodes(ctx)
	require.NoError(t, err)
	require.NotNil(t, w)
	require.Len(t, w.Renta, 1)
	assert.Equal(t, "303", w.Renta[0].Code)
	require.Len(t, w.IVA, 1)
	assert.Equal(t, "30.00", w.IVA[0].Percentage.String())
}

func TestCatalogsAreRepeatedAfterAHangup(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	s.Respond("list-countries", fakeapi.Hangup(), fakeapi.JSON(200, fakeapi.CatalogList()))
	l, err := c.Catalogs.Countries(context.Background())
	require.NoError(t, err)
	require.NotNil(t, l)
	assert.Len(t, s.Requests("list-countries"), 2)
}

func TestIdentificationsValidateIsRepeatedLikeARead(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	req := eidos.IdentificationRequest{IDType: eidos.IdentificationTypeRUC, ID: "1790000002001"}

	s.Respond("validate-identification", fakeapi.Hangup(), fakeapi.JSON(200, fakeapi.IdentificationResult(true)))
	r, err := c.Identifications.Validate(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, r)
	assert.True(t, r.Valid)
	reqs := s.Requests("validate-identification")
	require.Len(t, reqs, 2)
	assert.Equal(t, "POST", reqs[1].Method)
	assert.JSONEq(t, `{"id_type":"ruc","id":"1790000002001"}`, string(reqs[1].Body))

	s.Respond("validate-identification", fakeapi.JSON(200, fakeapi.IdentificationResult(false)))
	r, err = c.Identifications.Validate(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, r)
	assert.False(t, r.Valid)
	require.NotNil(t, r.Code)
	assert.Equal(t, eidos.IdentificationResultCode("party_ruc_invalid"), *r.Code)
}

func TestSRIAuthorization(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	key := strings.Repeat("1", 49)

	s.Respond("get-sri-authorization",
		fakeapi.Raw(503, "application/problem+json",
			rawJSON(t, map[string]any{"type": "https://api.eidos.marrolabs.com/errors/sri_unavailable", "title": "sri_unavailable", "status": 503, "code": "sri_unavailable", "request_id": "req_edge"}),
			http.Header{"Retry-After": {"1"}}),
		fakeapi.JSON(200, fakeapi.SRIAuthorizationLookup(key)))
	start := time.Now()
	l, err := c.SRI.Authorization(ctx, key)
	require.NoError(t, err)
	require.NotNil(t, l)
	assert.GreaterOrEqual(t, time.Since(start), time.Second)
	assert.Equal(t, key, l.AccessKey)
	assert.Equal(t, eidos.SRIAuthorizationLookupStatus("authorized"), l.Status)
	reqs := s.Requests("get-sri-authorization")
	require.Len(t, reqs, 2)
	assert.Equal(t, "/v1/sri/authorizations/"+key, reqs[1].Path)

	s.Respond("get-sri-authorization", edgeJSONProblem(t, 422, "validation_failed", nil))
	_, err = c.SRI.Authorization(ctx, key)
	var ae *eidos.Error
	assert.True(t, errors.As(err, &ae))
}

func TestLicenseGet(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	s.Respond("get-license", fakeapi.JSON(200, fakeapi.License()))
	l, err := c.License.Get(context.Background())
	require.NoError(t, err)
	require.NotNil(t, l)
	assert.Equal(t, eidos.LicenseTier("trial"), l.Tier)
	assert.Equal(t, int64(1), l.Issuers.Maximum)
	assert.Nil(t, l.Usage)
}

func TestUsageGetSendsTheMonthOnlyWhenGiven(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)

	s.Respond("get-usage", fakeapi.JSON(200, fakeapi.Usage("2026-11")))
	u, err := c.Usage.Get(ctx, "2026-11")
	require.NoError(t, err)
	require.NotNil(t, u)
	assert.Equal(t, "2026-11", u.Month)
	assert.Equal(t, "2026-11", s.Requests("get-usage")[0].Query.Get("month"))

	s.Respond("get-usage", fakeapi.JSON(200, fakeapi.Usage("2026-12")))
	u, err = c.Usage.Get(ctx, "")
	require.NoError(t, err)
	require.NotNil(t, u)
	assert.False(t, s.Requests("get-usage")[1].Query.Has("month"))
}

func TestStatusGet(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	s.Respond("get-status", fakeapi.JSON(200, fakeapi.ServiceStatus()))
	st, err := c.Status.Get(context.Background())
	require.NoError(t, err)
	require.NotNil(t, st)
	assert.Equal(t, "pruebas", string(st.Environment))
	assert.Equal(t, "operational", string(st.Eidos.Signing))
	assert.Equal(t, "operational", string(st.SRI.Reception))
	assert.Equal(t, "operational", string(st.SRI.Authorization))
	assert.True(t, st.SRI.Known)
	assert.Zero(t, st.Queued)
	assert.Nil(t, st.Catalogs, "the catalogs state is absent unless the copy is old")
}
