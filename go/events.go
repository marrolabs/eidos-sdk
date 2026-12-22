package eidos

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"net/http"

	"github.com/marrolabs/eidos-sdk/go/internal/gen"
)

var errStuckSequence = errors.New("eidos: la lectura de eventos no avanza: la página dice que hay más pero su último sequence no pasó de after")

// defaultIterateLimit is the page size Iterate asks for.
const defaultIterateLimit = 100

// EventsService reads the events of the account (GET /v1/events). The list is
// decoded here, not by the generated layer: the data of an event has no schema
// of its own and a type this version does not know must not fail a page.
type EventsService struct{ c *Client }

func parseEvent(body []byte) (*Event, error) {
	ev, err := ParseEvent(body)
	if err != nil {
		return nil, err
	}
	return &ev, nil
}

func parseEventPage(body []byte) (*Page[Event], error) {
	var l struct {
		Data    []json.RawMessage `json:"data"`
		HasMore bool              `json:"has_more"`
	}
	if err := json.Unmarshal(body, &l); err != nil {
		return nil, err
	}
	page := &Page[Event]{Data: make([]Event, 0, len(l.Data)), HasMore: l.HasMore}
	for _, raw := range l.Data {
		ev, err := ParseEvent(raw)
		if err != nil {
			return nil, err
		}
		page.Data = append(page.Data, ev)
	}
	return page, nil
}

// Get returns one event.
func (s *EventsService) Get(ctx context.Context, id string) (*Event, error) {
	if err := pathID("id", id); err != nil {
		return nil, err
	}
	p := callPolicy{class: classRead}
	resp, err := s.c.gen.GetEvent(withPolicy(ctx, p), id)
	if err != nil {
		return nil, err
	}
	return decodeWith(resp, p, parseEvent, http.StatusOK)
}

func (s *EventsService) list(ctx context.Context, q *gen.ListEventsParams) (*Page[Event], error) {
	p := callPolicy{class: classRead}
	resp, err := s.c.gen.ListEvents(withPolicy(ctx, p), q)
	if err != nil {
		return nil, err
	}
	return decodeWith(resp, p, parseEventPage, http.StatusOK)
}

// List returns one page of events, newest first. To read the events in order
// from a point, use Iterate.
func (s *EventsService) List(ctx context.Context, p *EventListParams) (*Page[Event], error) {
	q := &gen.ListEventsParams{}
	if p != nil {
		if err := checkLimit(p.Limit); err != nil {
			return nil, err
		}
		q.Type = optString(p.Type)
		q.StartingAfter = optString(p.StartingAfter)
		if p.Limit > 0 {
			l := int64(p.Limit)
			q.Limit = &l
		}
	}
	return s.list(ctx, q)
}

// Iterate delivers the events whose sequence is greater than after, oldest
// first, fetching pages of 100 (p.Limit) as needed, until none is left: it does
// not keep listening. The caller keeps the cursor: save the Sequence of each
// event after processing it, and start the next walk from there. There is one
// sequence per mode, and Eidos keeps events for 90 days. An error is delivered
// once and ends the walk.
func (s *EventsService) Iterate(ctx context.Context, after int64, p *EventIterateParams) iter.Seq2[Event, error] {
	var params EventIterateParams
	if p != nil {
		params = *p
	}
	return func(yield func(Event, error) bool) {
		fail := func(err error) { yield(Event{}, err) }
		if after < 0 {
			fail(invalid("after no puede ser negativo"))
			return
		}
		if err := checkLimit(params.Limit); err != nil {
			fail(err)
			return
		}
		limit := int64(defaultIterateLimit)
		if params.Limit > 0 {
			limit = int64(params.Limit)
		}
		for {
			cursor := after
			page, err := s.list(ctx, &gen.ListEventsParams{Type: optString(params.Type), Limit: &limit, After: &cursor})
			if err != nil {
				fail(err)
				return
			}
			for _, ev := range page.Data {
				if !yield(ev, nil) {
					return
				}
			}
			if !page.HasMore {
				return
			}
			if len(page.Data) == 0 || page.Data[len(page.Data)-1].Sequence <= after {
				fail(errStuckSequence)
				return
			}
			after = page.Data[len(page.Data)-1].Sequence
		}
	}
}

// Last returns the sequence of the newest event, or 0 when there is none: where
// to start a synchronization that wants no history. Store it as the cursor right
// away, even when it is 0, so a later run does not call Last again and skip
// the events in between.
func (s *EventsService) Last(ctx context.Context) (int64, error) {
	one := int64(1)
	page, err := s.list(ctx, &gen.ListEventsParams{Limit: &one})
	if err != nil {
		return 0, err
	}
	if len(page.Data) == 0 {
		return 0, nil
	}
	return page.Data[0].Sequence, nil
}
