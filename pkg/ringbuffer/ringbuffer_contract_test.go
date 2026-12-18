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

// QUIRK: the slots are atomic.Value, which refuses nil and refuses a different
// concrete type than the slot last held. Push therefore panics for nil, and
// panics once a lap overwrites a slot with a differently typed message. A
// lock-free topic exposes both through Publish.
func TestRingBuffer_Push_QuirkPanicsOnNilAndOnTypeChangeAtASlot(t *testing.T) {
	t.Parallel()

	t.Run("nil", func(t *testing.T) {
		t.Parallel()
		assert.PanicsWithValue(t, "sync/atomic: store of nil value into Value", func() { New(2).Push(nil) })
	})

	t.Run("overwriting a slot with another type", func(t *testing.T) {
		t.Parallel()
		rb := New(2)
		pushAll(rb, "a", 1) // different types are fine while the slots are empty

		assert.PanicsWithValue(t, "sync/atomic: store of inconsistently typed value into Value", func() { rb.Push(2.5) })
	})

	t.Run("overwriting a slot with the same type", func(t *testing.T) {
		t.Parallel()
		rb := New(2)

		assert.NotPanics(t, func() { pushAll(rb, "a", 1, "b", 2) })
		assert.Equal(t, []any{"b", 2}, rb.GetAll())
	})
}
