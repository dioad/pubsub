package pubsub

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// QUIRK: publishing to the wildcard topic "*" itself publishes to it twice, once
// as the named topic and once as the wildcard: each subscriber receives every
// message twice and the result counts double.
func TestPubSub_Publish_QuirkPublishingToTheWildcardTopicDeliversTwice(t *testing.T) {
	t.Parallel()
	ps := NewPubSub()
	ch := ps.SubscribeWithBuffer(WildcardTopic, 5)

	res := ps.Publish(WildcardTopic, "m")

	assert.Equal(t, PublishResult{Deliveries: 2, Drops: 0}, res)
	assert.Equal(t, []any{"m", "m"}, receiveN(t, ch, 2))
}

// QUIRK: the same double publication applies to reliable delivery.
func TestPubSub_PublishReliable_QuirkPublishingToTheWildcardTopicCountsTwice(t *testing.T) {
	t.Parallel()
	ps := NewPubSub()
	ps.SubscribeWithBuffer(WildcardTopic, 5)

	assert.Equal(t, 2, ps.PublishReliable(WildcardTopic, "m"))
}
