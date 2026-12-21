package eidos

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Event is the envelope of an event of Eidos, as a webhook delivers it and as
// GET /v1/events lists it. Data depends on Type: read it with DecodeData, with
// Receipt or with the As<Schema> accessors; a Type this version does not know is
// kept as it came.
type Event struct {
	ID        string
	Type      string
	Sequence  int64
	CreatedAt time.Time
	Mode      Mode
	Data      json.RawMessage

	raw []byte // the whole envelope, for the As<Schema> accessors
}

// ParseEvent reads an event envelope. It requires id and type; any other member,
// known or not, is tolerated, and so is a type this version does not know.
func ParseEvent(raw []byte) (Event, error) {
	var env struct {
		ID        string          `json:"id"`
		Type      string          `json:"type"`
		Sequence  int64           `json:"sequence"`
		CreatedAt time.Time       `json:"created_at"`
		Mode      Mode            `json:"mode"`
		Data      json.RawMessage `json:"data"`
	}
	// The error text of encoding/json is not passed on: it must never repeat the body.
	if err := json.Unmarshal(raw, &env); err != nil {
		return Event{}, invalid("el evento no es un objeto JSON con la forma esperada")
	}
	if env.ID == "" || env.Type == "" {
		return Event{}, invalid("el evento no trae id o type")
	}
	return Event{
		ID: env.ID, Type: env.Type, Sequence: env.Sequence, CreatedAt: env.CreatedAt,
		Mode: env.Mode, Data: env.Data, raw: bytes.Clone(raw),
	}, nil
}

// DecodeData decodes the event's data into v. A missing or null data is an
// error, never a zero value.
func (e Event) DecodeData(v any) error {
	if v == nil || !hasData(e.Data) {
		return invalid("el evento no trae datos o no se dio dónde decodificarlos")
	}
	if err := json.Unmarshal(e.Data, v); err != nil {
		return invalid("los datos del evento no se pueden leer como %T", v)
	}
	return nil
}

// hasData reports whether d is a JSON value other than null.
func hasData(d json.RawMessage) bool {
	t := bytes.TrimSpace(d)
	return len(t) > 0 && !bytes.Equal(t, []byte("null"))
}

// Receipt decodes the event's data as a Receipt. It works for the types whose
// data is a Receipt (receipt.authorized, receipt.rejected, receipt.delayed and
// receipt.needs_attention) and fails with ErrInvalidArgument for any other.
func (e Event) Receipt() (*Receipt, error) {
	if !slices.Contains(receiptDataEventTypes, e.Type) {
		return nil, invalid("los datos de un evento %s no son un comprobante", e.Type)
	}
	var r Receipt
	if err := e.DecodeData(&r); err != nil {
		return nil, err
	}
	return &r, nil
}

// decodeEvent is what the generated As<Schema> accessors call: it decodes the
// whole envelope as T when the event's type is one the schema serves.
func decodeEvent[T any](e Event, schema string, types ...string) (*T, error) {
	if !slices.Contains(types, e.Type) {
		return nil, invalid("un evento %s no es de %s (sirve a %s)", e.Type, schema, strings.Join(types, ", "))
	}
	if len(e.raw) == 0 {
		return nil, invalid("el evento no se leyó con ParseEvent")
	}
	var out T
	if err := json.Unmarshal(e.raw, &out); err != nil {
		return nil, invalid("el evento no tiene la forma de %s", schema)
	}
	return &out, nil
}
