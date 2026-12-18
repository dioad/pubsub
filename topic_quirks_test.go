package pubsub

// Tests in this file pin behavior that may be a bug. They describe what the code
// does today, not what it arguably should do, and each is tracked in
// docs/TECH-DEBT.md. Do not "fix" one without a deliberate, separate
// behavior-change commit that updates the test and the ledger together.

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

// QUIRK: history is recorded after the message is delivered, so a subscriber
// that joins in between (here from OnDrop, which runs after delivery) sees the
// message in neither live delivery nor replay.
func TestTopic_Publish_QuirkMessageMissedByLateSubscriberIsRecordedAfterwards(t *testing.T) {
	t.Parallel()

	obs := &recordingObserver{}
	topic := NewTopic(WithTopicObserver(obs), WithHistory(5))
	topic.SubscribeUnbuffered() // never read, so the publish drops and calls OnDrop

	var late <-chan any
	obs.onDropHook = func() { late = topic.SubscribeWithBuffer(5) }

	topic.Publish("a")

	require.NotNil(t, late)
	assert.Empty(t, readAllFromChannel(late, 20*time.Millisecond), "the late subscriber never sees the message")
	assert.Equal(t, []any{"a"}, readAllFromChannel(topic.Subscribe(), 20*time.Millisecond), "but it is in history afterwards")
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
