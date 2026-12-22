package eidos

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProblemAndErrorCodeComeFromTheSameRule(t *testing.T) {
	h := http.Header{"Content-Type": {"application/problem+json"}}
	for name, tc := range map[string]struct{ body, want string }{
		"duplicate, lowercase wins": {`{"code":"a","Code":"b","title":"t","type":"x"}`, "a"},
		"duplicate, order swapped":  {`{"Code":"b","code":"a","title":"t","type":"x"}`, "a"},
		"only a cased name":         {`{"Code":"reference_taken","title":"t","type":"x"}`, ""},
	} {
		e := errorFromResponse(409, h, []byte(tc.body), false)
		if tc.want == "" && e.Problem == nil {
			assert.Empty(t, e.Code, name)
			continue
		}
		require.NotNil(t, e.Problem, name)
		assert.Equal(t, tc.want, e.Code, name)
		assert.Equal(t, tc.want, e.Problem.Code, name)
	}
}

func TestBodyRetryAfterThatIsNotAPlainSecondsCountGivesUp(t *testing.T) {
	h := http.Header{"Content-Type": {"application/problem+json"}}
	for name, v := range map[string]string{
		"overflow": `99999999999999999999`, "float": `3600.0`, "exponent": `1e3`, "string": `"soon"`,
	} {
		e := errorFromResponse(429, h, []byte(`{"code":"c","title":"t","type":"x","retry_after":`+v+`}`), false)
		assert.Equal(t, maxRetryAfter, e.RetryAfter, name)
	}
	for name, v := range map[string]string{"null": `null`, "zero": `0`, "negative": `-4`} {
		e := errorFromResponse(429, h, []byte(`{"code":"c","title":"t","type":"x","retry_after":`+v+`}`), false)
		assert.Zero(t, e.RetryAfter, name)
	}
	e := errorFromResponse(429, h, []byte(`{"code":"c","title":"t","type":"x","retry_after":7}`), false)
	assert.Equal(t, 7*time.Second, e.RetryAfter)
}

func TestRetryPolicyWithASmallMaxDelayAndZeroBaseIsAccepted(t *testing.T) {
	p, err := RetryPolicy{MaxRetries: 2, MaxDelay: 100 * time.Millisecond}.normalized()
	require.NoError(t, err)
	assert.Equal(t, 100*time.Millisecond, p.BaseDelay)
	assert.Equal(t, 100*time.Millisecond, p.MaxDelay)
	_, err = NewClient(WithAPIKey(testKey("test")), WithRetryPolicy(RetryPolicy{MaxRetries: 2, MaxDelay: 100 * time.Millisecond}))
	require.NoError(t, err)
}

func TestCleanTextAlwaysShowsATruncation(t *testing.T) {
	for name, in := range map[string]string{
		"runes":                  strings.Repeat("a", 300),
		"bytes, all dropped":     strings.Repeat("\x1b", 2000) + "tail",
		"bytes, few runes":       "abc" + strings.Repeat("\x01", 2000),
		"bytes, then rune limit": strings.Repeat("é", 700),
	} {
		got := cleanText(in)
		assert.True(t, strings.HasSuffix(got, "…"), name)
		assert.LessOrEqual(t, utf8.RuneCountInString(got), maxTextRunes+1, name)
	}
	assert.Equal(t, "short", cleanText("short"))
	assert.Equal(t, strings.Repeat("a", 200), cleanText(strings.Repeat("a", 200)))
}

func TestPaginateRemembersOnlyTheLastCursors(t *testing.T) {
	s := newRecentCursors(3)
	for _, c := range []string{"a", "b", "c", "d"} {
		s.add(c)
	}
	assert.False(t, s.has("a"), "the oldest was dropped")
	assert.True(t, s.has("b") && s.has("c") && s.has("d"))
	s.add("d")
	assert.True(t, s.has("b"), "a repeated add does not evict")
	assert.Equal(t, 1024, maxRememberedCursors)
}

func TestPaginateStillDetectsShortCyclesAndSurvivesLongWalks(t *testing.T) {
	ctx := context.Background()
	// A -> B -> A
	fetch := func(_ context.Context, after string) (*Page[item], error) {
		next := map[string]string{"": "A", "A": "B", "B": "A"}[after]
		return &Page[item]{Data: []item{{next}}, HasMore: true}, nil
	}
	_, errs := collect(paginate(ctx, "", fetch, itemID))
	require.Len(t, errs, 1)
	assert.ErrorIs(t, errs[0], errStuckCursor)
	// a long walk of distinct cursors keeps going
	n := 0
	for _, err := range paginate(ctx, "", func(_ context.Context, after string) (*Page[item], error) {
		i, _ := strconv.Atoi(after)
		return &Page[item]{Data: []item{{strconv.Itoa(i + 1)}}, HasMore: true}, nil
	}, itemID) {
		require.NoError(t, err)
		if n++; n == 5000 {
			break
		}
	}
	assert.Equal(t, 5000, n)
}
