package eidos_test

import (
	"context"
	"encoding/json"
	"testing"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Optional lists and maps of the request bodies are plain values, not
// pointers: nil and empty are both left out of the JSON (omitempty), which
// Eidos reads as "absent" — the same meaning it gives an empty list or map.
func TestOptionalContainersArePlainValues(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("issue-invoice", fakeapi.JSON(201, fakeapi.Receipt()), fakeapi.JSON(201, fakeapi.Receipt()))
	c := emissionClient(t, s)
	ctx := context.Background()

	req := decodeInto[eidos.InvoiceRequest](t, rawJSON(t, fakeapi.InvoiceRequest()))
	req.Metadata = map[string]string{"pedido": "A-1"}
	req.AdditionalFields = []eidos.AdditionalFieldInput{{Name: "Observacion", Value: "Prueba"}}
	req.Items[0].Details = []eidos.ItemDetailInput{{Name: "Color", Value: "Azul"}}
	_, err := c.Invoices.Issue(ctx, req, nil)
	require.NoError(t, err)

	req.Metadata = map[string]string{}
	req.AdditionalFields = []eidos.AdditionalFieldInput{}
	req.Reimbursements = []eidos.ReimbursementInput{}
	req.Items[0].Details = nil
	req.Items[0].OtherTaxes = []eidos.ItemOtherTaxInput{}
	_, err = c.Invoices.Issue(ctx, req, nil)
	require.NoError(t, err)

	reqs := s.Requests("issue-invoice")
	require.Len(t, reqs, 2)
	var full, empty map[string]any
	require.NoError(t, json.Unmarshal(reqs[0].Body, &full))
	require.NoError(t, json.Unmarshal(reqs[1].Body, &empty))
	assert.Equal(t, map[string]any{"pedido": "A-1"}, full["metadata"])
	assert.Len(t, full["additional_fields"], 1)
	assert.Len(t, full["items"].([]any)[0].(map[string]any)["details"], 1)
	for _, k := range []string{"metadata", "additional_fields", "reimbursements"} {
		assert.NotContains(t, empty, k, "an empty or nil container is left out")
	}
	item := empty["items"].([]any)[0].(map[string]any)
	assert.NotContains(t, item, "details")
	assert.NotContains(t, item, "other_taxes")
}

// A credit note re-issued without items is a note for the invoice's total;
// Eidos gives an empty list the same meaning, so the SDK leaves both out.
func TestReissueWithoutItemsLeavesThemOut(t *testing.T) {
	s := fakeapi.New(t)
	s.Respond("reissue-receipt", fakeapi.JSON(201, fakeapi.Receipt()), fakeapi.JSON(201, fakeapi.Receipt()))
	c := emissionClient(t, s)
	ctx := context.Background()
	id := fakeapi.ID("rcp")

	body := decodeInto[eidos.CreditNoteReissueRequest](t, rawJSON(t, fakeapi.CreditNoteRequest()))
	body.Items = []eidos.CreditNoteItemInput{{Description: eidos.Ptr("Servicio"), Quantity: eidos.MustDecimal("1"), UnitPrice: eidos.MustDecimal("1.00")}}
	body.Metadata = map[string]string{"pedido": "A-1"}
	_, err := c.CreditNotes.Reissue(ctx, id, &body, nil)
	require.NoError(t, err)
	body.Items = []eidos.CreditNoteItemInput{}
	body.Metadata = map[string]string{}
	_, err = c.CreditNotes.Reissue(ctx, id, &body, nil)
	require.NoError(t, err)

	reqs := s.Requests("reissue-receipt")
	require.Len(t, reqs, 2)
	var set, unset map[string]any
	require.NoError(t, json.Unmarshal(reqs[0].Body, &set))
	require.NoError(t, json.Unmarshal(reqs[1].Body, &unset))
	assert.Contains(t, set, "items", "the check below is not vacuous: filled containers are sent")
	assert.Contains(t, set, "metadata")
	assert.NotContains(t, unset, "items")
	assert.NotContains(t, unset, "metadata")
}
