package eidos_test

import (
	"context"
	"testing"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A required request date left at its zero value fails locally, before any
// request, with an error that wraps ErrInvalidArgument and ErrDateSyntax.
func TestZeroRequiredRequestDateFailsLocally(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)

	cn := decodeInto[eidos.CreditNoteRequest](t, rawJSON(t, fakeapi.CreditNoteRequest()))
	cn.ModifiedDocument = &eidos.ModifiedDocumentInput{Number: "001-001-000000001"}

	_, err := c.CreditNotes.Issue(ctx, cn, nil)
	require.ErrorIs(t, err, eidos.ErrInvalidArgument)
	require.ErrorIs(t, err, eidos.ErrDateSyntax)

	_, err = c.CreditNotes.Preview(ctx, cn)
	require.ErrorIs(t, err, eidos.ErrInvalidArgument)
	require.ErrorIs(t, err, eidos.ErrDateSyntax)

	reissue := decodeInto[eidos.CreditNoteReissueRequest](t, rawJSON(t, fakeapi.CreditNoteRequest()))
	reissue.ModifiedDocument = &eidos.ModifiedDocumentInput{Number: "001-001-000000001"}
	_, err = c.CreditNotes.Reissue(ctx, fakeapi.ID("rcp"), &reissue, nil)
	require.ErrorIs(t, err, eidos.ErrInvalidArgument)
	require.ErrorIs(t, err, eidos.ErrDateSyntax)

	assert.Empty(t, s.Operations(), "nothing is sent")
}

// The settings read from Eidos write back into a request without conversions.
func TestSharedEnumsWriteBack(t *testing.T) {
	cur := eidos.SMTPSettings{Auth: eidos.SMTPAuthOAuth2}
	var req eidos.SMTPSettingsRequest
	req.Auth = &cur.Auth
	require.NotNil(t, req.Auth)
	assert.Equal(t, eidos.SMTPAuthOAuth2, *req.Auth)
	req.Auth = new(eidos.SMTPAuth)
	*req.Auth = eidos.SMTPAuthPassword
	assert.Equal(t, eidos.SMTPAuth("password"), *req.Auth)

	var scope eidos.SettingsScope = eidos.SettingsScopeIssuer
	tmpl := eidos.EmailTemplate{Scope: scope}
	assert.Equal(t, eidos.SettingsScopeIssuer, tmpl.Scope)

	var idType eidos.IdentificationType = eidos.IdentificationTypeRUC
	_ = eidos.IdentificationRequest{IDType: idType}
	_ = eidos.BuyerInput{IDType: idType}
	_ = eidos.SupplierInput{IDType: eidos.SupplierIdentificationTypeRUC}
	_ = eidos.SettlementSupplierInput{IDType: eidos.SupplierIdentificationTypeCedula}
}

// A delivery guide without its transport dates fails locally too.
func TestZeroTransportDateFailsLocally(t *testing.T) {
	s := fakeapi.New(t)
	c := emissionClient(t, s)
	_, err := c.DeliveryGuides.Issue(context.Background(), eidos.DeliveryGuideRequest{}, nil)
	require.ErrorIs(t, err, eidos.ErrInvalidArgument)
	require.ErrorIs(t, err, eidos.ErrDateSyntax)
	assert.Empty(t, s.Operations())
}
