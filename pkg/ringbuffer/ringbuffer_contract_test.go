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

func TestRingBuffer_Latest_ReturnsTheNewestMessagesOldestFirstWithTheVersion(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		push        []any
		max         int
		want        []any
		wantVersion uint64
	}{
		"empty":                     {nil, 3, nil, 0},
		"max zero":                  {[]any{"a", "b"}, 0, nil, 2},
		"negative max":              {[]any{"a", "b"}, -1, nil, 2},
		"fewer than max":            {[]any{"a", "b"}, 5, []any{"a", "b"}, 2},
		"exactly max":               {[]any{"a", "b"}, 2, []any{"a", "b"}, 2},
		"more than max":             {[]any{"a", "b", "c", "d"}, 2, []any{"c", "d"}, 4},
		"max beyond capacity":       {[]any{"a", "b", "c", "d", "e"}, 99, []any{"c", "d", "e"}, 5},
		"version counts past a lap": {[]any{"a", "b", "c", "d", "e", "f", "g"}, 3, []any{"e", "f", "g"}, 7},
		"nil messages are kept":     {[]any{"a", nil, "b"}, 3, []any{"a", nil, "b"}, 3},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rb := New(3)
			pushAll(rb, tc.push...)

			got, version, ok := rb.Latest(tc.max)

			assert.True(t, ok)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.wantVersion, version)
			assert.Equal(t, tc.wantVersion, rb.Version())
		})
	}
}

// A slot claimed by a Push that has not written yet, or one already overwritten
// by a newer lap, must make Latest report that it could not read consistently.
func TestRingBuffer_Latest_RejectsASlotThatIsUnwrittenOrOverwritten(t *testing.T) {
	t.Parallel()

	t.Run("claimed but not yet written", func(t *testing.T) {
		t.Parallel()
		rb := New(3)
		pushAll(rb, "a", "b", "c")
		rb.writePos.Add(1) // a Push has claimed position 3 but not stored it

		got, _, ok := rb.Latest(3)

		assert.False(t, ok)
		assert.Nil(t, got)
	})

	t.Run("claimed on the first lap", func(t *testing.T) {
		t.Parallel()
		rb := New(3)
		pushAll(rb, "a")
		rb.writePos.Add(1) // position 1 is claimed and its slot is still empty

		_, _, ok := rb.Latest(2)

		assert.False(t, ok)
	})

	t.Run("overwritten by a newer lap", func(t *testing.T) {
		t.Parallel()
		rb := New(3)
		pushAll(rb, "a", "b", "c")
		rb.buffer[1].Store(entry{seq: 4, msg: "e"}) // a later Push already reused slot 1

		_, _, ok := rb.Latest(3)

		assert.False(t, ok)
	})
}

// Whenever Latest accepts a read while Push is running, the messages are a
// contiguous run ending just before the version it reports.
func TestRingBuffer_Latest_IsConsistentWhilePushing(t *testing.T) {
	t.Parallel()
	rb := New(8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 20000 {
			rb.Push(i)
		}
	}()

	accepted := 0
	for {
		select {
		case <-done:
			assert.Positive(t, accepted, "at least one read should have been accepted")
			return
		default:
		}
		msgs, version, ok := rb.Latest(8)
		if !ok {
			continue
		}
		accepted++
		for i, m := range msgs {
			if !assert.Equal(t, int(version)-len(msgs)+i, m) { //nolint:gosec // version is bounded by the loop above
				return
			}
		}
	}
}
