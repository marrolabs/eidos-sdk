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

// paginate walks every page of a listing with the cursor each next page needs: the
// id of the last item of the previous one. It delivers a fetch error once and
// stops, and stops when the caller does. A page that claims more but gives no new
// cursor is an error, never a loop.
func paginate[T any](ctx context.Context, fetch func(ctx context.Context, startingAfter string) (*Page[T], error), id func(T) string) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var after string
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
			if len(page.Data) == 0 || id(page.Data[len(page.Data)-1]) == after {
				var zero T
				yield(zero, errStuckCursor)
				return
			}
			after = id(page.Data[len(page.Data)-1])
		}
	}
}
