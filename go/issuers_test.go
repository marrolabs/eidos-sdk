package eidos_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"testing"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func issuerWithID(id string) map[string]any {
	i := fakeapi.Issuer()
	i["id"] = id
	return i
}

func TestIssuersGetListAll(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)

	one := fakeapi.Issuer()
	s.Respond("get-issuer", fakeapi.JSON(200, one))
	got, err := c.Issuers.Get(ctx, one["id"].(string))
	require.NoError(t, err)
	assert.Equal(t, one["id"], got.ID)
	assert.Equal(t, "/v1/issuers/"+one["id"].(string), s.Requests("get-issuer")[0].Path)

	a, b, d := fakeapi.ID("iss"), fakeapi.ID("iss"), fakeapi.ID("iss")
	s.Respond("list-issuers", fakeapi.JSON(200, fakeapi.IssuerList(true, issuerWithID(a))))
	page, err := c.Issuers.List(ctx, &eidos.IssuerListParams{Limit: 5, StartingAfter: fakeapi.ID("iss")})
	require.NoError(t, err)
	assert.True(t, page.HasMore)
	require.Len(t, page.Data, 1)
	assert.Equal(t, a, page.Data[0].ID)
	q := s.Requests("list-issuers")[0].Query
	assert.Equal(t, "5", q.Get("limit"))
	assert.NotEmpty(t, q.Get("starting_after"))

	s.Respond("list-issuers", fakeapi.JSON(200, fakeapi.IssuerList(false)))
	_, err = c.Issuers.List(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, s.Requests("list-issuers")[1].Query)

	_, err = c.Issuers.List(ctx, &eidos.IssuerListParams{Limit: -1})
	assert.ErrorIs(t, err, eidos.ErrInvalidArgument)
	assert.Len(t, s.Requests("list-issuers"), 2)

	s.Respond("list-issuers",
		fakeapi.JSON(200, fakeapi.IssuerList(true, issuerWithID(a), issuerWithID(b))),
		fakeapi.JSON(200, fakeapi.IssuerList(false, issuerWithID(d))))
	var ids []string
	for i, err := range c.Issuers.All(ctx, nil) {
		require.NoError(t, err)
		ids = append(ids, i.ID)
	}
	assert.Equal(t, []string{a, b, d}, ids)
	reqs := s.Requests("list-issuers")
	require.Len(t, reqs, 4)
	assert.Empty(t, reqs[2].Query.Get("starting_after"))
	assert.Equal(t, b, reqs[3].Query.Get("starting_after"))
}

func TestIssuersCreateUpdate(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)

	s.Respond("create-issuer", fakeapi.JSON(201, fakeapi.Issuer()))
	created, err := c.Issuers.Create(ctx, eidos.IssuerCreateRequest{
		RUC: "1790000002001", BusinessName: "Empresa de Prueba S.A.", MainAddress: "Calle 1", EstablishmentAddress: "Calle 1",
	})
	require.NoError(t, err)
	assert.NotEmpty(t, created.ID)
	var sent map[string]any
	require.NoError(t, json.Unmarshal(s.Requests("create-issuer")[0].Body, &sent))
	assert.Equal(t, "1790000002001", sent["ruc"])

	// A duplicate RUC names the existing issuer.
	existing := fakeapi.ID("iss")
	s.Respond("create-issuer", fakeapi.Problem(409, "issuer_exists", map[string]any{"issuer_id": existing}))
	_, err = c.Issuers.Create(ctx, eidos.IssuerCreateRequest{RUC: "1790000002001", BusinessName: "x", MainAddress: "x", EstablishmentAddress: "x"})
	require.ErrorIs(t, err, eidos.ErrIssuerExists)
	var e *eidos.Error
	require.ErrorAs(t, err, &e)
	assert.Equal(t, existing, e.IssuerID)
	assert.Len(t, s.Requests("create-issuer"), 2)

	id := fakeapi.ID("iss")
	s.Respond("update-issuer", fakeapi.JSON(200, issuerWithID(id)))
	name := "Otro Nombre S.A."
	up, err := c.Issuers.Update(ctx, id, eidos.IssuerUpdateRequest{BusinessName: &name})
	require.NoError(t, err)
	assert.Equal(t, id, up.ID)
	r := s.Requests("update-issuer")[0]
	assert.Equal(t, "PATCH", r.Method)
	assert.Equal(t, "/v1/issuers/"+id, r.Path)
	assert.JSONEq(t, `{"business_name":"Otro Nombre S.A."}`, string(r.Body))
}

func TestEmissionPoints(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	iss := fakeapi.ID("iss")

	s.Respond("create-emission-point", fakeapi.JSON(201, fakeapi.EmissionPoint()))
	p, err := c.Issuers.CreateEmissionPoint(ctx, iss, eidos.EmissionPointCreateRequest{Establishment: "001", Point: "002"})
	require.NoError(t, err)
	assert.NotEmpty(t, p.ID)
	r := s.Requests("create-emission-point")[0]
	assert.Equal(t, "/v1/issuers/"+iss+"/emission-points", r.Path)
	assert.JSONEq(t, `{"establishment":"001","point":"002"}`, string(r.Body))

	existing := fakeapi.ID("ept")
	s.Respond("create-emission-point", fakeapi.Problem(409, "emission_point_exists", map[string]any{"emission_point_id": existing}))
	_, err = c.Issuers.CreateEmissionPoint(ctx, iss, eidos.EmissionPointCreateRequest{Establishment: "001", Point: "002"})
	require.ErrorIs(t, err, eidos.ErrEmissionPointExists)
	var e *eidos.Error
	require.ErrorAs(t, err, &e)
	assert.Equal(t, existing, e.EmissionPointID)

	pid := fakeapi.ID("ept")
	s.Respond("update-emission-point", fakeapi.JSON(200, fakeapi.EmissionPoint()))
	off := false
	_, err = c.Issuers.UpdateEmissionPoint(ctx, iss, pid, eidos.EmissionPointUpdateRequest{Active: &off})
	require.NoError(t, err)
	r = s.Requests("update-emission-point")[0]
	assert.Equal(t, "PATCH", r.Method)
	assert.Equal(t, "/v1/issuers/"+iss+"/emission-points/"+pid, r.Path)
	assert.JSONEq(t, `{"active":false}`, string(r.Body))
}

func TestPatchIsNotRepeatedAfterAHangup(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	name := "Otro Nombre S.A."

	s.Respond("update-issuer", fakeapi.Hangup())
	_, err := c.Issuers.Update(ctx, fakeapi.ID("iss"), eidos.IssuerUpdateRequest{BusinessName: &name})
	var ce *eidos.ConnectionError
	require.ErrorAs(t, err, &ce)
	assert.Len(t, s.Requests("update-issuer"), 1)

	s.Respond("update-emission-point", fakeapi.Hangup())
	off := false
	_, err = c.Issuers.UpdateEmissionPoint(ctx, fakeapi.ID("iss"), fakeapi.ID("ept"), eidos.EmissionPointUpdateRequest{Active: &off})
	require.ErrorAs(t, err, &ce)
	assert.Len(t, s.Requests("update-emission-point"), 1)
}

func TestRequestCertificateUpload(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	iss := fakeapi.ID("iss")

	// A network failure is not repeated: the first attempt may have made a link.
	s.Respond("create-certificate-upload", fakeapi.Hangup())
	_, err := c.Issuers.RequestCertificateUpload(ctx, iss)
	var ce *eidos.ConnectionError
	require.ErrorAs(t, err, &ce)
	assert.Len(t, s.Requests("create-certificate-upload"), 1)

	// A clear refusal (503) is repeated.
	s.Respond("create-certificate-upload",
		fakeapi.Problem(503, "signing_service_unavailable", nil),
		fakeapi.JSON(201, fakeapi.CertificateUpload(s.URL(), fakeapi.ID("eup"))))
	up, err := c.Issuers.RequestCertificateUpload(ctx, iss)
	require.NoError(t, err)
	assert.Contains(t, up.UploadURL, "/v1/certificate-uploads/eup_")
	reqs := s.Requests("create-certificate-upload")
	require.Len(t, reqs, 3)
	assert.Equal(t, "POST", reqs[2].Method)
	assert.Equal(t, "/v1/issuers/"+iss+"/certificate-uploads", reqs[2].Path)
}

func TestDeleteCertificateIsRepeated(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	iss := fakeapi.ID("iss")
	s.Respond("delete-issuer-certificate", fakeapi.Hangup(), fakeapi.Bytes(204, "", nil))
	require.NoError(t, c.Issuers.DeleteCertificate(context.Background(), iss))
	reqs := s.Requests("delete-issuer-certificate")
	require.Len(t, reqs, 2)
	assert.Equal(t, "DELETE", reqs[1].Method)
	assert.Equal(t, "/v1/issuers/"+iss+"/certificate", reqs[1].Path)

	s.Respond("delete-issuer-certificate", fakeapi.Problem(404, "not_found", nil))
	assert.ErrorIs(t, c.Issuers.DeleteCertificate(context.Background(), iss), eidos.ErrNotFound)
}

func TestLogo(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	iss := fakeapi.ID("iss")
	image := []byte{0x89, 'P', 'N', 'G', 0xfb, 0xff, 0x00, 0x01}

	s.Respond("put-issuer-logo", fakeapi.JSON(200, issuerWithID(iss)))
	got, err := c.Issuers.PutLogo(ctx, iss, image)
	require.NoError(t, err)
	assert.Equal(t, iss, got.ID)
	r := s.Requests("put-issuer-logo")[0]
	assert.Equal(t, "PUT", r.Method)
	var sent map[string]string
	require.NoError(t, json.Unmarshal(r.Body, &sent))
	assert.Equal(t, base64.StdEncoding.EncodeToString(image), sent["logo"], "standard base64 with padding")
	assert.Len(t, sent, 1)

	_, err = c.Issuers.PutLogo(ctx, iss, nil)
	assert.ErrorIs(t, err, eidos.ErrInvalidArgument)
	assert.Len(t, s.Requests("put-issuer-logo"), 1)

	s.Respond("delete-issuer-logo", fakeapi.Bytes(204, "", nil))
	require.NoError(t, c.Issuers.DeleteLogo(ctx, iss))
	assert.Equal(t, "/v1/issuers/"+iss+"/logo", s.Requests("delete-issuer-logo")[0].Path)
}
