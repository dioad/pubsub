package pubsub

// Tests in this file pin behavior that may be a bug. They describe what the code
// does today, not what it arguably should do, and each is tracked in
// docs/TECH-DEBT.md. Do not "fix" one without a deliberate, separate
// behavior-change commit that updates the test and the ledger together.

import (
	"context"
	"testing"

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

// QUIRK: history is recorded after the message is published, so while observers
// are being notified the message is not yet in history. A subscriber that joins
// in that window sees the message in neither replay nor live delivery.
func TestTopicWithHistory_Publish_QuirkRecordsAfterPublishing(t *testing.T) {
	t.Parallel()

	obs := &recordingObserver{}
	topic, ok := newTopicWithHistory(obs, 5, "t").(*topicWithHistory)
	require.True(t, ok)

	var historyDuringPublish []any
	obs.onPublishHook = func() { historyDuringPublish = topic.history.GetAll() }

	topic.Publish("a")

	assert.Empty(t, historyDuringPublish)
	assert.Equal(t, []any{"a"}, topic.history.GetAll())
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
