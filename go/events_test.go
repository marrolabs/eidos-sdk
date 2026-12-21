package eidos_test

import (
	"context"
	"testing"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/internal/fakeapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seqEvent is a webhook.test event with the given sequence.
func seqEvent(seq int) map[string]any {
	e := fakeapi.Event("webhook.test")
	e["sequence"] = seq
	return e
}

func TestIterate(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)

	s.Respond("list-events",
		fakeapi.JSON(200, fakeapi.EventList(true, seqEvent(11), seqEvent(12))),
		fakeapi.JSON(200, fakeapi.EventList(true, seqEvent(13), seqEvent(15))),
		fakeapi.JSON(200, fakeapi.EventList(false, seqEvent(16))))
	var seqs []int64
	for ev, err := range c.Events.Iterate(ctx, 10, nil) {
		require.NoError(t, err)
		seqs = append(seqs, ev.Sequence)
	}
	assert.Equal(t, []int64{11, 12, 13, 15, 16}, seqs)
	reqs := s.Requests("list-events")
	require.Len(t, reqs, 3)
	for i, after := range []string{"10", "12", "15"} {
		assert.Equal(t, after, reqs[i].Query.Get("after"))
		assert.Equal(t, "100", reqs[i].Query.Get("limit"))
		assert.Empty(t, reqs[i].Query.Get("starting_after"), "never starting_after")
		assert.Empty(t, reqs[i].Query.Get("type"))
	}

	// The type and the limit go through; the caller may stop early.
	s.Respond("list-events", fakeapi.JSON(200, fakeapi.EventList(true, seqEvent(1), seqEvent(2))))
	n := 0
	for _, err := range c.Events.Iterate(ctx, 0, &eidos.EventIterateParams{Type: "webhook.test", Limit: 2}) {
		require.NoError(t, err)
		n++
		break
	}
	assert.Equal(t, 1, n)
	q := s.Requests("list-events")[3].Query
	assert.Equal(t, "webhook.test", q.Get("type"))
	assert.Equal(t, "2", q.Get("limit"))
	assert.Equal(t, "0", q.Get("after"))
}

func TestIterateErrors(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)

	// An error cuts the walk after the events already delivered.
	s.Respond("list-events",
		fakeapi.JSON(200, fakeapi.EventList(true, seqEvent(1))),
		fakeapi.Problem(401, "invalid_api_key", nil))
	var seqs []int64
	var gotErr error
	for ev, err := range c.Events.Iterate(ctx, 0, nil) {
		if err != nil {
			gotErr = err
			continue
		}
		seqs = append(seqs, ev.Sequence)
	}
	assert.Equal(t, []int64{1}, seqs)
	assert.ErrorIs(t, gotErr, eidos.ErrInvalidAPIKey)
	assert.Len(t, s.Requests("list-events"), 2)

	// A page that claims more but gives nothing new is an error, not a loop.
	s.Respond("list-events", fakeapi.JSON(200, fakeapi.EventList(true)))
	gotErr = nil
	for _, err := range c.Events.Iterate(ctx, 5, nil) {
		gotErr = err
	}
	assert.Error(t, gotErr)
	assert.Len(t, s.Requests("list-events"), 3)

	// Arguments are checked before any request.
	for _, err := range c.Events.Iterate(ctx, -1, nil) {
		assert.ErrorIs(t, err, eidos.ErrInvalidArgument)
	}
	for _, err := range c.Events.Iterate(ctx, 0, &eidos.EventIterateParams{Limit: -1}) {
		assert.ErrorIs(t, err, eidos.ErrInvalidArgument)
	}
	assert.Len(t, s.Requests("list-events"), 3)
}

func TestLast(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)

	s.Respond("list-events", fakeapi.JSON(200, fakeapi.EventList(false)))
	n, err := c.Events.Last(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 0, n)
	q := s.Requests("list-events")[0].Query
	assert.Equal(t, "1", q.Get("limit"))
	assert.False(t, q.Has("after"))

	s.Respond("list-events", fakeapi.JSON(200, fakeapi.EventList(true, seqEvent(42))))
	n, err = c.Events.Last(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 42, n)

	s.Respond("list-events", fakeapi.Problem(401, "invalid_api_key", nil))
	_, err = c.Events.Last(ctx)
	assert.ErrorIs(t, err, eidos.ErrInvalidAPIKey)
}

func TestEventsGetAndList(t *testing.T) {
	ctx := context.Background()
	s := fakeapi.New(t)
	c := emissionClient(t, s)

	ev := fakeapi.Event("receipt.authorized")
	id := ev["id"].(string)
	s.Respond("get-event", fakeapi.JSON(200, ev))
	got, err := c.Events.Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, id, got.ID)
	assert.Equal(t, "/v1/events/"+id, s.Requests("get-event")[0].Path)
	r, err := got.Receipt()
	require.NoError(t, err)
	assert.NotEmpty(t, r.ID)

	s.Respond("get-event", fakeapi.Problem(404, "not_found", nil))
	_, err = c.Events.Get(ctx, id)
	assert.ErrorIs(t, err, eidos.ErrNotFound)

	// A body that is not an event is a decode error.
	s.Respond("get-event", fakeapi.Raw(200, "application/json", []byte(`{"data":1}`), nil))
	_, err = c.Events.Get(ctx, id)
	var de *eidos.DecodeError
	assert.ErrorAs(t, err, &de)

	a, b := seqEvent(7), seqEvent(6)
	unknown := fakeapi.Event("webhook.test")
	unknown["type"] = "algo.nuevo"
	s.Respond("list-events", fakeapi.JSON(200, fakeapi.EventList(true, a, b)))
	page, err := c.Events.List(ctx, &eidos.EventListParams{Type: "webhook.test", Limit: 5, StartingAfter: fakeapi.ID("evt")})
	require.NoError(t, err)
	assert.True(t, page.HasMore)
	require.Len(t, page.Data, 2)
	assert.Equal(t, a["id"], page.Data[0].ID)
	assert.EqualValues(t, 6, page.Data[1].Sequence)
	q := s.Requests("list-events")[0].Query
	assert.Equal(t, "webhook.test", q.Get("type"))
	assert.Equal(t, "5", q.Get("limit"))
	assert.NotEmpty(t, q.Get("starting_after"))
	assert.False(t, q.Has("after"))

	// An unknown type in a listing is kept, not an error.
	s.Respond("list-events", fakeapi.Raw(200, "application/json", rawJSON(t, fakeapi.EventList(false, unknown)), nil))
	page, err = c.Events.List(ctx, nil)
	require.NoError(t, err)
	require.Len(t, page.Data, 1)
	assert.Equal(t, "algo.nuevo", page.Data[0].Type)
	assert.Empty(t, s.Requests("list-events")[1].Query)

	// One malformed event spoils the page.
	s.Respond("list-events", fakeapi.Raw(200, "application/json", []byte(`{"data":[{"x":1}],"has_more":false}`), nil))
	_, err = c.Events.List(ctx, nil)
	assert.ErrorAs(t, err, &de)

	_, err = c.Events.List(ctx, &eidos.EventListParams{Limit: -1})
	assert.ErrorIs(t, err, eidos.ErrInvalidArgument)
}
