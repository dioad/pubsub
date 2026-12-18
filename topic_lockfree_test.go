package pubsub

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewPubSub_WithLockFreeHistorySize(t *testing.T) {
	t.Parallel()

	ps := NewPubSub(WithLockFreeHistorySize(3))
	topic := ps.Topic("t")
	for _, m := range []string{"a", "b", "c", "d", "e"} {
		topic.Publish(m)
	}

	th, ok := topic.(*topicWithHistory)
	require.True(t, ok)
	assert.IsType(t, &ringBufferHistory{}, th.history)

	ch := topic.Subscribe()
	assert.Equal(t, []any{"c", "d", "e"}, []any{<-ch, <-ch, <-ch})
}
