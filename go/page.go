package eidos

import (
	"context"
	"errors"
	"iter"
)

var errStuckCursor = errors.New("eidos: la paginación no avanza: la página dice que hay más pero su último id no cambió")

// Page is one page of a listing; HasMore says another follows it.
type Page[T any] struct {
	Data    []T
	HasMore bool
}

// maxRememberedCursors bounds the memory of paginate's cycle check.
const maxRememberedCursors = 1024

// recentCursors is a bounded set: it remembers the last n cursors it was given
// (oldest dropped first).
type recentCursors struct {
	n    int
	ring []string
	in   map[string]bool
}

func newRecentCursors(n int) *recentCursors { return &recentCursors{n: n, in: map[string]bool{}} }

func (s *recentCursors) has(c string) bool { return s.in[c] }

func (s *recentCursors) add(c string) {
	if s.in[c] {
		return
	}
	if len(s.ring) == s.n {
		delete(s.in, s.ring[0])
		s.ring = append(s.ring[1:], c)
	} else {
		s.ring = append(s.ring, c)
	}
	s.in[c] = true
}

// paginate walks every page of a listing with the cursor each next page needs: the
// id of the last item of the previous one. It delivers a fetch error once and
// stops, and stops when the caller does. A page that claims more but gives no new
// cursor, or one among the last 1024 seen, is an error, never a loop. A cycle
// longer than that is not detected (memory stays bounded).
func paginate[T any](ctx context.Context, start string, fetch func(ctx context.Context, startingAfter string) (*Page[T], error), id func(T) string) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		after := start
		seen := newRecentCursors(maxRememberedCursors)
		seen.add(start)
		for {
			page, err := fetch(ctx, after)
			if err != nil {
				var zero T
				yield(zero, err)
				return
			}
			for _, it := range page.Data {
				if !yield(it, nil) {
					return
				}
			}
			if !page.HasMore {
				return
			}
			if len(page.Data) == 0 || seen.has(id(page.Data[len(page.Data)-1])) {
				var zero T
				yield(zero, errStuckCursor)
				return
			}
			after = id(page.Data[len(page.Data)-1])
			seen.add(after)
		}
	}
}
