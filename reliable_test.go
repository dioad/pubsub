package pubsub

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestReliableDelivery(t *testing.T) {
	t.Parallel()
	ps := NewPubSub()
	topic := ps.Topic("reliable")

	// Subscriber with unbuffered channel
	ch := topic.SubscribeUnbuffered()

	received := make(chan any, 1)
	go func() {
		msg := <-ch
		received <- msg
	}()

	// Give the goroutine a moment to start and block on channel read
	time.Sleep(10 * time.Millisecond)

	n := ps.PublishReliable("reliable", "test-msg")
	assert.GreaterOrEqual(t, n, 1)

	select {
	case msg := <-received:
		assert.Equal(t, "test-msg", msg)
	case <-time.After(500 * time.Millisecond):
		t.Error("timeout waiting for reliable delivery")
	}
}

func TestReliableDeliveryTimeout(t *testing.T) {
	t.Parallel()
	ps := NewPubSub()
	topic := ps.Topic("reliable-timeout")

	// Subscriber with unbuffered channel that is NOT reading
	_ = topic.SubscribeUnbuffered()

	start := time.Now()
	n := ps.PublishReliable("reliable-timeout", "test-msg")
	duration := time.Since(start)

	assert.Equal(t, 0, n)
	assert.GreaterOrEqual(t, duration, 100*time.Millisecond)
}

func TestAddFeederReliable(t *testing.T) {
	t.Parallel()
	ps := NewPubSub()
	ch := ps.SubscribeUnbuffered("test")

	feederCh := make(chan *EventTuple)
	feeder := &mockFeeder{ch: feederCh}
	ps.AddFeederReliable(context.Background(), feeder)

	received := make(chan any, 1)
	go func() {
		msg := <-ch
		received <- msg
	}()

	time.Sleep(10 * time.Millisecond)
	feederCh <- &EventTuple{Topic: "test", Event: "feeder-msg"}

	select {
	case msg := <-received:
		assert.Equal(t, "feeder-msg", msg)
	case <-time.After(500 * time.Millisecond):
		t.Error("timeout waiting for feeder reliable delivery")
	}

	close(feederCh)
}

func TestTopicWithHistoryReliable(t *testing.T) {
	t.Parallel()
	ps := NewPubSub(WithHistorySize(5))
	topic := ps.Topic("history-reliable")

	n := ps.PublishReliable("history-reliable", "msg1", "msg2")
	assert.Equal(t, 0, n)

	// New subscriber should receive history
	ch := topic.Subscribe()
	received := readAllFromChannel(ch, 50*time.Millisecond)
	assert.Len(t, received, 2)

	// Test SubscribeUnbuffered on topic with history
	ch2 := topic.SubscribeUnbuffered()
	assert.Equal(t, 0, cap(ch2))

	// Test PublishReliable on topicWithHistory with a subscriber
	ch3 := topic.SubscribeUnbuffered()
	received3 := make(chan any, 1)
	go func() {
		msg := <-ch3
		received3 <- msg
	}()
	time.Sleep(10 * time.Millisecond)
	n2 := topic.PublishReliable("msg3")
	assert.GreaterOrEqual(t, n2, 1)
}

func TestSubscribeAllUnbuffered(t *testing.T) {
	t.Parallel()
	ps := NewPubSub()
	ch := ps.SubscribeAllUnbuffered()

	received := make(chan any, 1)
	go func() {
		msg := <-ch
		received <- msg
	}()

	time.Sleep(10 * time.Millisecond)
	ps.PublishReliable("any-topic", "all-msg")

	select {
	case msg := <-received:
		assert.Equal(t, "all-msg", msg)
	case <-time.After(500 * time.Millisecond):
		t.Error("timeout waiting for SubscribeAllUnbuffered")
	}
}

func TestAddFeedingFuncReliable_Nil(t *testing.T) {
	t.Parallel()
	ps := NewPubSub()
	ps.AddFeedingFuncReliable(context.Background(), nil)

	// Should return nil channel
	ps.AddFeedingFuncReliable(context.Background(), func() <-chan *EventTuple {
		return nil
	})
}

func TestTopic_PublishReliable_TimesOutOnUnreadSubscriber(t *testing.T) {
	t.Parallel()

	topic := NewTopic()
	topic.SubscribeUnbuffered() // never read

	start := time.Now()
	deliveries := topic.PublishReliable("a")
	elapsed := time.Since(start)

	assert.Zero(t, deliveries)
	assert.GreaterOrEqual(t, elapsed, reliableSendTimeout, "send waits the full timeout")
	assert.Less(t, elapsed, hangTimeout)
}

// publishReliableInBackground starts a PublishReliable that blocks on an unread
// subscriber and returns that subscriber's channel and a channel that yields
// the delivery count when the publish ends.
func publishReliableInBackground(topic Topic) (<-chan any, <-chan int) {
	blocked := topic.SubscribeUnbuffered()
	done := make(chan int, 1)
	go func() { done <- topic.PublishReliable("a") }()
	time.Sleep(settleTime) // let the publisher block on the subscriber
	return blocked, done
}

// A blocked PublishReliable must not hold up Subscribe, Unsubscribe or Publish.
func TestTopic_PublishReliable_DoesNotBlockTopicOperations(t *testing.T) {
	t.Parallel()

	topic := NewTopic()
	_, result := publishReliableInBackground(topic)

	ops := make(chan struct{})
	go func() {
		defer close(ops)
		other := topic.Subscribe()
		topic.Publish("b")
		topic.Unsubscribe(other)
	}()

	select {
	case <-ops:
	case <-result:
		t.Fatal("PublishReliable returned before the other operations; the test did not overlap them")
	case <-time.After(reliableSendTimeout - settleTime):
		t.Fatal("Subscribe, Publish or Unsubscribe blocked behind PublishReliable")
	}
	assert.Zero(t, <-result)
}

// Unsubscribing the subscriber a PublishReliable is waiting on wakes it at once.
func TestTopic_PublishReliable_UnsubscribeWakesBlockedSend(t *testing.T) {
	t.Parallel()

	topic := NewTopic()
	start := time.Now()
	blocked, result := publishReliableInBackground(topic)

	topic.Unsubscribe(blocked)

	assert.Zero(t, <-result)
	assert.Less(t, time.Since(start), reliableSendTimeout-settleTime/2, "send should not wait out the timeout")
	assert.True(t, isClosed(blocked))
}

func TestTopic_PublishReliable_NotifiesObserver(t *testing.T) {
	t.Parallel()

	obs := &recordingObserver{}
	topic := NewTopic(WithTopicObserver(obs))
	ch := topic.SubscribeWithBuffer(2)

	assert.Equal(t, 2, topic.PublishReliable("a", "b"))

	assert.Equal(t, 2, obs.counts().Publishes)
	assert.Zero(t, obs.counts().Drops)
	assert.Equal(t, []any{"a", "b"}, []any{<-ch, <-ch})
}

func TestTopic_PublishReliable_ReportsDropsToObserver(t *testing.T) {
	t.Parallel()

	obs := &recordingObserver{}
	topic := NewTopic(WithTopicObserver(obs))
	topic.SubscribeUnbuffered() // never read

	assert.Zero(t, topic.PublishReliable("a"))

	assert.Equal(t, 1, obs.counts().Drops)
}

// PublishReliable sends to a snapshot of the subscriptions, so a subscription
// removed while the publish is blocked on an earlier one is still in the
// snapshot. Sending to it must fail cleanly instead of panicking or hanging.
func TestTopic_PublishReliable_SnapshotContainsUnsubscribedSubscription(t *testing.T) {
	t.Parallel()

	topic := NewTopic()
	topic.SubscribeUnbuffered() // blocks the publish for the full timeout
	removed := topic.SubscribeWithBuffer(1)

	result := make(chan int, 1)
	go func() { result <- topic.PublishReliable("a") }()
	time.Sleep(settleTime) // the publish is now blocked on the first subscriber

	topic.Unsubscribe(removed)

	select {
	case deliveries := <-result:
		assert.Zero(t, deliveries)
	case <-time.After(hangTimeout):
		t.Fatal("PublishReliable hung on an unsubscribed subscription")
	}
	assert.True(t, isClosed(removed))
}
