package pubsub

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewPubSub_WithLockFreeHistorySize(t *testing.T) {
	t.Parallel()

	ps := NewPubSub(WithLockFreeHistorySize(3))
	topic := ps.Topic("t")
	for _, m := range []string{"a", "b", "c", "d", "e"} {
		topic.Publish(m)
	}

	ch := topic.Subscribe()
	assert.Equal(t, []any{"c", "d", "e"}, []any{<-ch, <-ch, <-ch})
}
