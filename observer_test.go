package pubsub

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestObserver_PubSub(t *testing.T) {
	t.Parallel()
	obs := &recordingObserver{}
	ps := NewPubSub(WithObserver(obs))

	topic := "test-topic"
	ch := ps.Subscribe(topic)
	ps.Publish(topic, "msg1")
	ps.Unsubscribe(topic, ch)

	assert.Equal(t, 1, obs.countsFor(topic).Subscribes)
	assert.Equal(t, 1, obs.countsFor(topic).Publishes)
	assert.Equal(t, 1, obs.countsFor(WildcardTopic).Publishes)
	assert.Equal(t, 1, obs.countsFor(topic).Unsubscribes)
}

func TestObserver_ShardedPubSub(t *testing.T) {
	t.Parallel()
	obs := &recordingObserver{}
	ps := NewShardedPubSub(WithObserver(obs))

	topic := "test-topic"
	ch := ps.Subscribe(topic)
	ps.Publish(topic, "msg1")
	ps.Unsubscribe(topic, ch)

	assert.Equal(t, 1, obs.countsFor(topic).Subscribes)
	assert.Equal(t, 1, obs.countsFor(topic).Publishes)
	assert.Equal(t, 1, obs.countsFor(topic).Unsubscribes)
}

func TestObserver_Topic(t *testing.T) {
	t.Parallel()
	obs := &recordingObserver{}
	topic := NewTopic(WithTopicObserver(obs))

	ch := topic.Subscribe()
	topic.Publish("msg1")
	topic.Unsubscribe(ch)

	// Topic name is empty when created via NewTopic(obs).
	assert.Equal(t, observerCounts{Publishes: 1, Subscribes: 1, Unsubscribes: 1}, obs.countsFor(""))
}
