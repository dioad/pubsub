package pubsub

// Tests in this file pin behavior that may be a bug. They describe what the code
// does today, not what it arguably should do, and each is tracked in
// docs/TECH-DEBT.md. Do not "fix" one without a deliberate, separate
// behavior-change commit that updates the test and the ledger together.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

// QUIRK: Close does not mark the topic closed; it can be used again.
func TestTopic_Close_QuirkAllowsLaterUse(t *testing.T) {
	t.Parallel()

	topic := NewTopic()
	topic.Close()

	ch := topic.Subscribe()
	assert.Equal(t, 1, topic.Publish("after close").Deliveries)
	assert.Equal(t, "after close", <-ch)
}

// QUIRK: unsubscribing a channel the topic does not know is a silent no-op and
// does not close the channel.
func TestTopic_Unsubscribe_QuirkUnknownChannelIsNoop(t *testing.T) {
	t.Parallel()

	obs := &recordingObserver{}
	topic := NewTopic(WithTopicObserver(obs))
	foreign := make(chan any)

	topic.Unsubscribe(foreign)

	assert.False(t, isClosed(foreign))
	assert.Zero(t, obs.counts().Unsubscribes)
}

// QUIRK: an already-cancelled context makes Shutdown a no-op; subscriptions
// stay registered and open, and no OnUnsubscribe fires. A later Close works.
func TestTopic_Shutdown_QuirkCancelledContextKeepsSubscriptions(t *testing.T) {
	t.Parallel()
	obs := &recordingObserver{}
	topic := NewTopic(WithTopicObserver(obs))
	ch := topic.SubscribeWithBuffer(1)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	topic.Shutdown(ctx)

	assert.False(t, isClosed(ch))
	assert.Zero(t, obs.counts().Unsubscribes)
	assert.Equal(t, 1, topic.Publish("still delivered").Deliveries)
	assert.Equal(t, "still delivered", <-ch)

	topic.Close()
	assert.True(t, isClosed(ch))
}

// QUIRK: history replay fills the new subscriber's buffer oldest-first and
// silently discards what does not fit: the newest history messages are lost,
// OnDrop is not called, and a subscriber with no buffer gets no replay at all.
func TestTopic_SubscribeWithBuffer_QuirkReplayKeepsOldestAndDropsTheRest(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		bufferSize int
		want       []any
	}{
		"unbuffered gets no replay": {0, nil},
		"smaller than history":      {2, []any{"a", "b"}},
		"as large as history":       {5, []any{"a", "b", "c", "d", "e"}},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			obs := &recordingObserver{}
			topic := NewTopic(WithTopicObserver(obs), WithHistory(5))
			topic.Publish("a", "b", "c", "d", "e")

			ch := topic.SubscribeWithBuffer(tc.bufferSize)

			var got []any
			for len(ch) > 0 {
				got = append(got, <-ch)
			}
			assert.Equal(t, tc.want, got)
			assert.Zero(t, obs.counts().Drops, "discarded replay messages are not reported to the observer")
		})
	}
}
