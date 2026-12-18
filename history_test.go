package pubsub

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSliceHistory_Latest_ReturnsTheNewestMessagesOldestFirstWithTheVersion(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		push        []any
		limit       int
		want        []any
		wantVersion uint64
	}{
		"empty":                    {nil, 3, nil, 0},
		"limit zero":               {[]any{"a", "b"}, 0, nil, 2},
		"negative limit":           {[]any{"a", "b"}, -1, nil, 2},
		"fewer than limit":         {[]any{"a", "b"}, 5, []any{"a", "b"}, 2},
		"more than limit":          {[]any{"a", "b", "c"}, 2, []any{"b", "c"}, 3},
		"limit beyond capacity":    {[]any{"a", "b", "c", "d", "e"}, 99, []any{"c", "d", "e"}, 5},
		"version counts evictions": {[]any{"a", "b", "c", "d", "e", "f", "g"}, 3, []any{"e", "f", "g"}, 7},
		"nil messages are kept":    {[]any{"a", nil, "b"}, 3, []any{"a", nil, "b"}, 3},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newSliceHistory(3)
			for _, m := range tc.push {
				h.Push(m)
			}

			got, version, ok := h.Latest(tc.limit)

			assert.True(t, ok)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.wantVersion, version)
			assert.Equal(t, tc.wantVersion, h.Version())
		})
	}
}

// The returned slice is a copy: later pushes must not change what was returned.
func TestSliceHistory_Latest_ReturnsACopy(t *testing.T) {
	t.Parallel()
	h := newSliceHistory(3)
	h.Push("a")
	h.Push("b")

	got, _, _ := h.Latest(2)
	h.Push("c")
	h.Push("d")

	assert.Equal(t, []any{"a", "b"}, got)
}
