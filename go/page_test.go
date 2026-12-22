package eidos

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type item struct{ id string }

func itemID(i item) string { return i.id }

// pages serves canned pages by cursor and records the cursors it was asked for.
func pages(m map[string]*Page[item], cursors *[]string) func(context.Context, string) (*Page[item], error) {
	return func(_ context.Context, after string) (*Page[item], error) {
		*cursors = append(*cursors, after)
		p, ok := m[after]
		if !ok {
			return nil, errors.New("unexpected cursor " + after)
		}
		return p, nil
	}
}

func collect(seq func(func(item, error) bool)) (ids []string, errs []error) {
	for it, err := range seq {
		if err != nil {
			errs = append(errs, err)
			continue
		}
		ids = append(ids, it.id)
	}
	return
}

func TestPaginateStopsWhenNoMore(t *testing.T) {
	var cur []string
	f := pages(map[string]*Page[item]{"": {Data: []item{{"a"}, {"b"}}}}, &cur)
	ids, errs := collect(paginate(context.Background(), "", f, itemID))
	assert.Equal(t, []string{"a", "b"}, ids)
	assert.Empty(t, errs)
	assert.Equal(t, []string{""}, cur)
}

func TestPaginateAdvancesWithTheLastID(t *testing.T) {
	var cur []string
	f := pages(map[string]*Page[item]{
		"":  {Data: []item{{"a"}, {"b"}}, HasMore: true},
		"b": {Data: []item{{"c"}, {"d"}}, HasMore: true},
		"d": {Data: []item{{"e"}}},
	}, &cur)
	ids, errs := collect(paginate(context.Background(), "", f, itemID))
	assert.Equal(t, []string{"a", "b", "c", "d", "e"}, ids)
	assert.Empty(t, errs)
	assert.Equal(t, []string{"", "b", "d"}, cur)
}

func TestPaginateStopsOnError(t *testing.T) {
	boom := errors.New("boom")
	calls := 0
	f := func(_ context.Context, after string) (*Page[item], error) {
		calls++
		if after == "" {
			return &Page[item]{Data: []item{{"a"}}, HasMore: true}, nil
		}
		return nil, boom
	}
	ids, errs := collect(paginate(context.Background(), "", f, itemID))
	assert.Equal(t, []string{"a"}, ids)
	require.Len(t, errs, 1)
	assert.ErrorIs(t, errs[0], boom)
	assert.Equal(t, 2, calls)
}

func TestPaginateStopsOnBreak(t *testing.T) {
	var cur []string
	f := pages(map[string]*Page[item]{
		"":  {Data: []item{{"a"}, {"b"}}, HasMore: true},
		"b": {Data: []item{{"c"}}},
	}, &cur)
	n := 0
	for _, err := range paginate(context.Background(), "", f, itemID) {
		require.NoError(t, err)
		n++
		break
	}
	assert.Equal(t, 1, n)
	assert.Equal(t, []string{""}, cur)
}

func TestPaginateGuardsAgainstAStuckCursor(t *testing.T) {
	var cur []string
	stuck := &Page[item]{Data: []item{{"b"}}, HasMore: true}
	f := pages(map[string]*Page[item]{"": {Data: []item{{"a"}, {"b"}}, HasMore: true}, "b": stuck}, &cur)
	_, errs := collect(paginate(context.Background(), "", f, itemID))
	require.Len(t, errs, 1)
	assert.Len(t, cur, 2)

	// An empty page that claims more has no cursor to advance with.
	cur = nil
	f = pages(map[string]*Page[item]{"": {HasMore: true}}, &cur)
	_, errs = collect(paginate(context.Background(), "", f, itemID))
	require.Len(t, errs, 1)
	assert.Len(t, cur, 1)
}
