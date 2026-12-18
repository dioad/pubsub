package ringbuffer

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func pushAll(rb *RingBuffer, msgs ...any) {
	for _, m := range msgs {
		rb.Push(m)
	}
}

func TestRingBuffer_GetAll_ReturnsTheMostRecentMessagesOldestFirst(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		size int
		push []any
		want []any
	}{
		"empty is nil, not an empty slice": {3, nil, nil},
		"one message":                      {3, []any{"a"}, []any{"a"}},
		"partly filled":                    {3, []any{"a", "b"}, []any{"a", "b"}},
		"exactly full":                     {3, []any{"a", "b", "c"}, []any{"a", "b", "c"}},
		"one past full drops the oldest":   {3, []any{"a", "b", "c", "d"}, []any{"b", "c", "d"}},
		"several past full":                {3, []any{"a", "b", "c", "d", "e"}, []any{"c", "d", "e"}},
		"a whole lap and more":             {3, []any{"a", "b", "c", "d", "e", "f", "g"}, []any{"e", "f", "g"}},
		"size one keeps only the latest":   {1, []any{"a", "b", "c"}, []any{"c"}},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rb := New(tc.size)
			pushAll(rb, tc.push...)

			assert.Equal(t, tc.want, rb.GetAll())
		})
	}
}

func TestRingBuffer_Len_GrowsToCapacityThenStays(t *testing.T) {
	t.Parallel()
	rb := New(3)
	assert.Zero(t, rb.Len())

	lens := make([]int, 0, 5)
	for _, m := range []any{"a", "b", "c", "d", "e"} {
		rb.Push(m)
		lens = append(lens, rb.Len())
	}

	assert.Equal(t, []int{1, 2, 3, 3, 3}, lens)
	assert.Equal(t, 3, rb.Cap())
}

func TestRingBuffer_New_SizeBelowOneBecomesOne(t *testing.T) {
	t.Parallel()

	for _, size := range []int{1, 0, -5} {
		rb := New(size)
		assert.Equal(t, 1, rb.Cap(), "size %d", size)
	}
}

// Messages of any type, including nil, can be pushed in any order: the
// buffer must not constrain what a topic's callers publish.
func TestRingBuffer_Push_AcceptsNilAndMixedTypesAcrossLaps(t *testing.T) {
	t.Parallel()
	rb := New(2)

	assert.NotPanics(t, func() { pushAll(rb, "a", 1, nil, 2.5, struct{}{}, nil) })

	assert.Equal(t, []any{struct{}{}, nil}, rb.GetAll())
	assert.Equal(t, 2, rb.Len())
}

func TestRingBuffer_GetAll_KeepsANilMessageAmongOthers(t *testing.T) {
	t.Parallel()
	rb := New(3)

	pushAll(rb, "a", nil, "b")

	assert.Equal(t, []any{"a", nil, "b"}, rb.GetAll())
}
