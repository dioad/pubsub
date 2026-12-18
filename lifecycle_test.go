package pubsub

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestTopic_Close(t *testing.T) {
	t.Parallel()
	topic := NewTopic()
	ch := topic.Subscribe()

	topic.Close()

	select {
	case _, ok := <-ch:
		assert.False(t, ok, "expected channel to be closed after topic.Close()")
	case <-time.After(100 * time.Millisecond):
		t.Error("timeout waiting for channel to close after topic.Close()")
	}
}

func TestPubSub_Shutdown(t *testing.T) {
	t.Parallel()
	ps := NewPubSub()
	ch1 := ps.Subscribe("topic1")
	ch2 := ps.Subscribe("topic2")
	chAll := ps.SubscribeAll()

	ps.Shutdown(context.Background())

	channels := []<-chan any{ch1, ch2, chAll}
	for i, ch := range channels {
		select {
		case _, ok := <-ch:
			assert.Falsef(t, ok, "channel %d expected to be closed after ps.Shutdown()", i)
		case <-time.After(100 * time.Millisecond):
			t.Errorf("timeout waiting for channel %d to close after ps.Shutdown()", i)
		}
	}

	assert.Empty(t, ps.Topics())
}

func TestShardedPubSub_Shutdown(t *testing.T) {
	t.Parallel()
	ps := NewShardedPubSub()
	ch1 := ps.Subscribe("topic1")
	ch2 := ps.Subscribe("topic2")
	chAll := ps.SubscribeAll()

	ps.Shutdown(context.Background())

	channels := []<-chan any{ch1, ch2, chAll}
	for i, ch := range channels {
		select {
		case _, ok := <-ch:
			assert.Falsef(t, ok, "channel %d expected to be closed after sharded ps.Shutdown()", i)
		case <-time.After(100 * time.Millisecond):
			t.Errorf("timeout waiting for channel %d to close after sharded ps.Shutdown()", i)
		}
	}

	assert.Empty(t, ps.Topics())
}

func TestTopic_Shutdown_DoubleClose_NoPanic(t *testing.T) {
	t.Parallel()
	topic := NewTopic()
	topic.Subscribe()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled — Shutdown will see ctx.Done() immediately

	topic.Shutdown(ctx) // partial shutdown (context already done)
	topic.Close()       // must not panic with "close of closed channel"
}

func TestPubSub_Shutdown_DoubleClose_NoPanic(t *testing.T) {
	t.Parallel()
	ps := NewPubSub()
	ps.Subscribe("topic1")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	ps.Shutdown(ctx)
	ps.Close() // must not panic
}

func TestAddFeeder_ContextCancel(t *testing.T) {
	t.Parallel()
	ps := NewPubSub()
	ch := ps.Subscribe("test")

	ctx, cancel := context.WithCancel(context.Background())

	feederCh := make(chan *EventTuple, 1)
	ps.AddFeeder(ctx, &mockFeeder{ch: feederCh})

	feederCh <- &EventTuple{Topic: "test", Event: "msg1"}

	select {
	case msg := <-ch:
		assert.Equal(t, "msg1", msg)
	case <-time.After(100 * time.Millisecond):
		t.Error("timeout waiting for message from feeder")
	}

	cancel()
	time.Sleep(10 * time.Millisecond) // Give goroutine time to exit

	feederCh <- &EventTuple{Topic: "test", Event: "msg2"}

	select {
	case msg := <-ch:
		t.Errorf("received message %v after feeder context was cancelled", msg)
	case <-time.After(100 * time.Millisecond):
		// Success: no message received
	}
}

func TestTopic_Shutdown(t *testing.T) {
	t.Parallel()

	t.Run("live context closes every subscription and fires OnUnsubscribe for each", func(t *testing.T) {
		t.Parallel()
		obs := &recordingObserver{}
		topic := NewTopic(WithTopicObserver(obs))
		a, b := topic.Subscribe(), topic.Subscribe()

		topic.Shutdown(context.Background())

		assert.True(t, isClosed(a))
		assert.True(t, isClosed(b))
		assert.Equal(t, 2, obs.counts().Unsubscribes)
	})

	// QUIRK: an already-cancelled context makes Shutdown a no-op; subscriptions
	// stay registered and open, and no OnUnsubscribe fires. A later Close works.
	t.Run("cancelled context leaves subscriptions registered", func(t *testing.T) {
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
	})

	t.Run("history topic Close delegates to the inner topic", func(t *testing.T) {
		t.Parallel()
		topic := NewTopic(WithHistory(2))
		ch := topic.Subscribe()

		topic.Close()

		assert.True(t, isClosed(ch))
	})

	t.Run("history topic Shutdown delegates to the inner topic", func(t *testing.T) {
		t.Parallel()
		topic := NewTopic(WithLockFreeHistory(2))
		ch := topic.Subscribe()

		topic.Shutdown(context.Background())

		assert.True(t, isClosed(ch))
	})

	t.Run("double close does not panic", func(t *testing.T) {
		t.Parallel()
		topic := NewTopic(WithHistory(2))
		topic.Subscribe()
		assert.NotPanics(t, func() {
			topic.Close()
			topic.Close()
		})
	})
}
