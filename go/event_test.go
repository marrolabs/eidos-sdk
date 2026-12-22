package eidos_test

import (
	"encoding/json"
	"testing"
	"time"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseEvent(t *testing.T) {
	for _, typ := range fakeapi.EventTypes() {
		t.Run(typ, func(t *testing.T) {
			m := fakeapi.Event(typ)
			ev, err := eidos.ParseEvent(rawJSON(t, m))
			require.NoError(t, err)
			assert.Equal(t, m["id"], ev.ID)
			assert.Equal(t, typ, ev.Type)
			assert.IsType(t, int64(0), ev.Sequence)
			assert.EqualValues(t, m["sequence"], ev.Sequence)
			want, perr := time.Parse(time.RFC3339, m["created_at"].(string))
			require.NoError(t, perr)
			assert.True(t, want.Equal(ev.CreatedAt))
			assert.Equal(t, eidos.Mode(m["mode"].(string)), ev.Mode)
			wantMode := eidos.ModeTest
			if m["mode"] == "live" {
				wantMode = eidos.ModeLive
			}
			assert.True(t, ev.Mode == wantMode, "mode %v", m["mode"])
			assert.JSONEq(t, string(rawJSON(t, m["data"])), string(ev.Data))
		})
	}

	for _, drop := range []string{"id", "type"} {
		m := fakeapi.Event("webhook.test")
		delete(m, "id")
		m["id"] = fakeapi.ID("evt")
		delete(m, drop)
		_, err := eidos.ParseEvent(rawJSON(t, m))
		assert.Error(t, err, "without "+drop)
	}
	_, err := eidos.ParseEvent([]byte(`not json`))
	assert.Error(t, err)
	_, err = eidos.ParseEvent([]byte(`[1]`))
	assert.Error(t, err)

	// Unknown types and extra members are tolerated.
	m := fakeapi.Event("webhook.test")
	m["type"] = "algo.nuevo"
	m["miembro_nuevo"] = map[string]any{"a": 1}
	ev, err := eidos.ParseEvent(rawJSON(t, m))
	require.NoError(t, err)
	assert.Equal(t, "algo.nuevo", ev.Type)
	_, err = ev.AsReceiptStatusEvent()
	assert.Error(t, err, "a type the accessor does not serve")
	assert.Error(t, ev.DecodeData(nil))
}

func TestAccessors(t *testing.T) {
	parse := func(typ string) eidos.Event {
		ev, err := eidos.ParseEvent(rawJSON(t, fakeapi.Event(typ)))
		require.NoError(t, err)
		return ev
	}

	auth := parse("receipt.authorized")
	got, err := auth.AsReceiptStatusEvent()
	require.NoError(t, err)
	assert.Equal(t, auth.ID, got.ID)
	assert.Equal(t, auth.Sequence, got.Sequence)
	assert.Equal(t, "receipt.authorized", string(got.Type))
	assert.NotEmpty(t, got.Data.ID)

	_, err = parse("webhook.test").AsReceiptStatusEvent()
	require.Error(t, err)
	assert.ErrorIs(t, err, eidos.ErrInvalidArgument)

	for _, typ := range []string{"receipt.authorized", "receipt.rejected", "receipt.delayed", "receipt.needs_attention"} {
		r, err := parse(typ).Receipt()
		require.NoError(t, err, typ)
		assert.NotEmpty(t, r.ID, typ)
	}
	for _, typ := range []string{"receipt.email_failed", "webhook.test", "license.renewed", "issuer.certificate_changed"} {
		_, err := parse(typ).Receipt()
		assert.Error(t, err, typ)
	}

	var data struct {
		ID string `json:"id"`
	}
	require.NoError(t, auth.DecodeData(&data))
	assert.Equal(t, got.Data.ID, data.ID)
	var wrong []int
	assert.Error(t, auth.DecodeData(&wrong))
	assert.Error(t, auth.DecodeData(nil))

	// The envelope keeps what the caller can still read as JSON.
	var back map[string]any
	require.NoError(t, json.Unmarshal(rawJSON(t, auth.Data), &back))
	assert.NotEmpty(t, back)
}

func TestNullDataIsMissingData(t *testing.T) {
	for name, data := range map[string]any{"null": nil, "absent": "drop"} {
		m := fakeapi.Event("receipt.authorized")
		if data == "drop" {
			delete(m, "data")
		} else {
			m["data"] = data
		}
		ev, err := eidos.ParseEvent(rawJSON(t, m))
		require.NoError(t, err, name)
		_, err = ev.Receipt()
		assert.ErrorIs(t, err, eidos.ErrInvalidArgument, name)
		var r eidos.Receipt
		assert.ErrorIs(t, ev.DecodeData(&r), eidos.ErrInvalidArgument, name)
	}
	// An Event built by hand with a null data fails the same way.
	ev := eidos.Event{ID: fakeapi.ID("evt"), Type: "receipt.authorized", Data: json.RawMessage(" null ")}
	_, err := ev.Receipt()
	assert.ErrorIs(t, err, eidos.ErrInvalidArgument)
}

func TestEventTypeConstantCompares(t *testing.T) {
	ev, err := eidos.ParseEvent(rawJSON(t, fakeapi.Event("receipt.authorized")))
	require.NoError(t, err)
	assert.True(t, ev.Type == eidos.EventTypeReceiptAuthorized)
	assert.False(t, ev.Type == eidos.EventTypeReceiptRejected)
}
