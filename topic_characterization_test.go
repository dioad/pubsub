package pubsub

// Characterization tests for topic.go, topic_lockfree.go and history.go.
//
// These pin what the code does today, not what it arguably should do. Tests
// marked QUIRK describe behavior that may be a bug; it is pinned on purpose and
// tracked in docs/TECH-DEBT.md. Do not "fix" one without a deliberate,
// separate behavior-change commit.

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingObserver records every callback and runs optional hooks.
type recordingObserver struct {
	mu                sync.Mutex
	publishes         int
	drops             int
	subscribes        int
	unsubscribes      int
	onPublishHook     func()
	onDropHook        func()
	onSubscribeHook   func()
	onUnsubscribeHook func()
}

func (o *recordingObserver) OnPublish(_ string, _ any) {
	o.mu.Lock()
	o.publishes++
	hook := o.onPublishHook
	o.mu.Unlock()
	if hook != nil {
		hook()
	}
}

func (o *recordingObserver) OnDrop(_ string, _ any) {
	o.mu.Lock()
	o.drops++
	hook := o.onDropHook
	o.mu.Unlock()
	if hook != nil {
		hook()
	}
}

func (o *recordingObserver) OnSubscribe(_ string) {
	o.mu.Lock()
	o.subscribes++
	hook := o.onSubscribeHook
	o.mu.Unlock()
	if hook != nil {
		hook()
	}
}

func (o *recordingObserver) OnUnsubscribe(_ string) {
	o.mu.Lock()
	o.unsubscribes++
	hook := o.onUnsubscribeHook
	o.mu.Unlock()
	if hook != nil {
		hook()
	}
}

type observerCounts struct {
	Publishes, Drops, Subscribes, Unsubscribes int
}

func (o *recordingObserver) counts() observerCounts {
	o.mu.Lock()
	defer o.mu.Unlock()
	return observerCounts{
		Publishes:    o.publishes,
		Drops:        o.drops,
		Subscribes:   o.subscribes,
		Unsubscribes: o.unsubscribes,
	}
}

func isClosed(ch <-chan any) bool {
	select {
	case _, ok := <-ch:
		return !ok
	default:
		return false
	}
}

func TestCharacterize_NewTopic_Selection(t *testing.T) {
	t.Parallel()

	t.Run("no options gives a plain topic", func(t *testing.T) {
		t.Parallel()
		assert.IsType(t, &pubsubTopic{}, NewTopic())
	})

	t.Run("history size zero gives a plain topic", func(t *testing.T) {
		t.Parallel()
		assert.IsType(t, &pubsubTopic{}, NewTopic(WithHistory(0)))
	})

	t.Run("negative history size gives a plain topic", func(t *testing.T) {
		t.Parallel()
		assert.IsType(t, &pubsubTopic{}, NewTopic(WithHistory(-1), WithLockFreeHistory(-1)))
	})

	t.Run("history size one is the smallest that enables history", func(t *testing.T) {
		t.Parallel()
		assert.IsType(t, &topicWithHistory{}, NewTopic(WithHistory(1)))
		assert.IsType(t, &topicWithHistory{}, NewTopic(WithLockFreeHistory(1)))
	})

	t.Run("history gives slice-backed history", func(t *testing.T) {
		t.Parallel()
		th, ok := NewTopic(WithHistory(2)).(*topicWithHistory)
		require.True(t, ok)
		assert.IsType(t, &sliceHistory{}, th.history)
	})

	t.Run("lock-free size zero falls back to slice history", func(t *testing.T) {
		t.Parallel()
		th, ok := NewTopic(WithHistory(2), WithLockFreeHistory(0)).(*topicWithHistory)
		require.True(t, ok)
		assert.IsType(t, &sliceHistory{}, th.history)
	})

	// QUIRK: WithLockFreeHistory silently wins over WithHistory.
	t.Run("lock-free history wins over history", func(t *testing.T) {
		t.Parallel()
		th, ok := NewTopic(WithHistory(2), WithLockFreeHistory(3)).(*topicWithHistory)
		require.True(t, ok)
		assert.IsType(t, &ringBufferHistory{}, th.history)
		assert.Equal(t, 3, th.history.Cap())
	})
}

func TestCharacterize_NilObserverIsReplacedWithNoop(t *testing.T) {
	t.Parallel()

	topic := NewTopic(WithTopicObserver(nil))
	ch := topic.Subscribe()

	assert.NotPanics(t, func() {
		res := topic.Publish("a")
		assert.Equal(t, 1, res.Deliveries)
	})
	assert.Equal(t, "a", <-ch)
	assert.NotPanics(t, topic.Close)
}

func TestCharacterize_SubscribeBufferSizes(t *testing.T) {
	t.Parallel()

	t.Run("plain Subscribe has buffer 1 and drops the second message", func(t *testing.T) {
		t.Parallel()
		topic := NewTopic()
		ch := topic.Subscribe()
		assert.Equal(t, 1, cap(ch))

		res := topic.Publish("a", "b")
		assert.Equal(t, PublishResult{Deliveries: 1, Drops: 1}, res)
		assert.Equal(t, "a", <-ch)
	})

	t.Run("SubscribeUnbuffered has no buffer", func(t *testing.T) {
		t.Parallel()
		ch := NewTopic().SubscribeUnbuffered()
		assert.Equal(t, 0, cap(ch))
	})

	t.Run("history Subscribe buffer is twice the history capacity", func(t *testing.T) {
		t.Parallel()
		for name, topic := range map[string]Topic{
			"slice":     NewTopic(WithHistory(3)),
			"lock-free": NewTopic(WithLockFreeHistory(3)),
		} {
			assert.Equal(t, 6, cap(topic.Subscribe()), name)
		}
	})

	t.Run("history SubscribeUnbuffered is non-nil with no buffer", func(t *testing.T) {
		t.Parallel()
		ch := NewTopic(WithHistory(3)).SubscribeUnbuffered()
		require.NotNil(t, ch)
		assert.Equal(t, 0, cap(ch))
	})

	t.Run("history SubscribeWithBuffer honours the requested size", func(t *testing.T) {
		t.Parallel()
		ch := NewTopic(WithHistory(3)).SubscribeWithBuffer(5)
		assert.Equal(t, 5, cap(ch))
	})
}

func TestCharacterize_SubscribeFunc_ReturnsUnsubscribableChannel(t *testing.T) {
	t.Parallel()

	for name, topic := range map[string]Topic{
		"plain":   NewTopic(),
		"history": NewTopic(WithHistory(2)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := make(chan any, 1)
			ch := topic.SubscribeFunc(func(msg any) { got <- msg })
			require.NotNil(t, ch)

			topic.Publish("x")
			assert.Equal(t, "x", <-got)

			topic.Unsubscribe(ch)
			assert.True(t, isClosed(ch))
		})
	}
}

func TestCharacterize_PublishMultipleMessages_PreservesOrder(t *testing.T) {
	t.Parallel()

	topic := NewTopic()
	ch := topic.SubscribeWithBuffer(3)

	res := topic.Publish("a", "b", "c")

	assert.Equal(t, PublishResult{Deliveries: 3}, res)
	assert.Equal(t, []any{"a", "b", "c"}, []any{<-ch, <-ch, <-ch})
}

func TestCharacterize_Observer_Callbacks(t *testing.T) {
	t.Parallel()

	t.Run("plain topic counts subscribe, publish, drop and unsubscribe", func(t *testing.T) {
		t.Parallel()
		obs := &recordingObserver{}
		topic := NewTopic(WithTopicObserver(obs))

		ch := topic.Subscribe()
		topic.Publish("a", "b") // second message is dropped (buffer 1)
		topic.Unsubscribe(ch)

		assert.Equal(t, observerCounts{Publishes: 2, Drops: 1, Subscribes: 1, Unsubscribes: 1}, obs.counts())
	})

	t.Run("history subscription fires OnSubscribe exactly once", func(t *testing.T) {
		t.Parallel()
		obs := &recordingObserver{}
		topic := NewTopic(WithTopicObserver(obs), WithHistory(2))

		topic.Subscribe()

		assert.Equal(t, 1, obs.counts().Subscribes)
	})
}

func TestCharacterize_Shutdown(t *testing.T) {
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

// QUIRK: Close does not mark the topic closed; it can be used again.
func TestCharacterize_TopicUsableAfterClose(t *testing.T) {
	t.Parallel()

	topic := NewTopic()
	topic.Close()

	ch := topic.Subscribe()
	assert.Equal(t, 1, topic.Publish("after close").Deliveries)
	assert.Equal(t, "after close", <-ch)
}

// QUIRK: unsubscribing a channel the topic does not know is a silent no-op and
// does not close the channel.
func TestCharacterize_Unsubscribe_UnknownChannel(t *testing.T) {
	t.Parallel()

	obs := &recordingObserver{}
	topic := NewTopic(WithTopicObserver(obs))
	foreign := make(chan any)

	topic.Unsubscribe(foreign)

	assert.False(t, isClosed(foreign))
	assert.Zero(t, obs.counts().Unsubscribes)
}

// Observer callbacks run after the topic lock is released, so an observer can
// re-enter the topic from any callback without deadlocking.
func TestObserverCallbacks_RunOutsideTopicLock(t *testing.T) {
	t.Parallel()

	obs := &recordingObserver{}
	topic := newTopic(obs, "t")

	lockHeld := func() bool {
		if topic.mu.TryLock() {
			topic.mu.Unlock()
			return false
		}
		return true
	}

	var heldDuringPublish, heldDuringDrop, heldDuringSubscribe, heldDuringUnsubscribe bool
	obs.onPublishHook = func() { heldDuringPublish = lockHeld() }
	obs.onDropHook = func() { heldDuringDrop = lockHeld() }
	obs.onSubscribeHook = func() { heldDuringSubscribe = lockHeld() }
	obs.onUnsubscribeHook = func() { heldDuringUnsubscribe = lockHeld() }

	ch := topic.SubscribeWithBuffer(0)
	topic.Publish("a")
	topic.Unsubscribe(ch)
	topic.SubscribeWithBuffer(0)
	topic.Close()

	assert.False(t, heldDuringPublish, "OnPublish")
	assert.False(t, heldDuringDrop, "OnDrop")
	assert.False(t, heldDuringSubscribe, "OnSubscribe")
	assert.False(t, heldDuringUnsubscribe, "OnUnsubscribe")
}

func TestObserverCallbacks_MayReenterTopic(t *testing.T) {
	t.Parallel()

	tests := map[string]func(topic Topic, obs *recordingObserver){
		"OnPublish subscribes": func(topic Topic, obs *recordingObserver) {
			obs.onPublishHook = func() { topic.SubscribeWithBuffer(1) }
			topic.Publish("a")
		},
		"OnSubscribe unsubscribes": func(topic Topic, obs *recordingObserver) {
			var ch <-chan any
			obs.onSubscribeHook = func() {
				if ch != nil {
					topic.Unsubscribe(ch)
				}
			}
			ch = topic.Subscribe()
			topic.Subscribe()
		},
		"OnUnsubscribe subscribes": func(topic Topic, obs *recordingObserver) {
			obs.onUnsubscribeHook = func() { topic.SubscribeWithBuffer(1) }
			topic.Unsubscribe(topic.Subscribe())
		},
		"OnUnsubscribe publishes during shutdown": func(topic Topic, obs *recordingObserver) {
			obs.onUnsubscribeHook = func() { topic.Publish("x") }
			topic.Subscribe()
			topic.Close()
		},
	}

	for name, run := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			obs := &recordingObserver{}
			topic := NewTopic(WithTopicObserver(obs))

			done := make(chan struct{})
			go func() {
				defer close(done)
				run(topic, obs)
			}()

			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("observer callback deadlocked on the topic lock")
			}
		})
	}
}

func TestCharacterize_PublishReliable_TimesOutOnUnreadSubscriber(t *testing.T) {
	t.Parallel()

	topic := NewTopic()
	topic.SubscribeUnbuffered() // never read

	start := time.Now()
	deliveries := topic.PublishReliable("a")
	elapsed := time.Since(start)

	assert.Zero(t, deliveries)
	assert.GreaterOrEqual(t, elapsed, 100*time.Millisecond, "send waits the full 100ms timeout")
	assert.Less(t, elapsed, 2*time.Second)
}

// publishReliableInBackground starts a PublishReliable that blocks on an unread
// subscriber and returns that subscriber's channel and a channel that yields
// the delivery count when the publish ends.
func publishReliableInBackground(topic Topic) (<-chan any, <-chan int) {
	blocked := topic.SubscribeUnbuffered()
	done := make(chan int, 1)
	go func() { done <- topic.PublishReliable("a") }()
	time.Sleep(20 * time.Millisecond) // let the publisher block on the subscriber
	return blocked, done
}

// A blocked PublishReliable must not hold up Subscribe, Unsubscribe or Publish.
func TestPublishReliable_DoesNotBlockTopicOperations(t *testing.T) {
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
	case <-time.After(80 * time.Millisecond):
		t.Fatal("Subscribe, Publish or Unsubscribe blocked behind PublishReliable")
	}
	assert.Zero(t, <-result)
}

// Unsubscribing the subscriber a PublishReliable is waiting on wakes it at once.
func TestPublishReliable_UnsubscribeWakesBlockedSend(t *testing.T) {
	t.Parallel()

	topic := NewTopic()
	start := time.Now()
	blocked, result := publishReliableInBackground(topic)

	topic.Unsubscribe(blocked)

	assert.Zero(t, <-result)
	assert.Less(t, time.Since(start), 90*time.Millisecond, "send should not wait out the timeout")
	assert.True(t, isClosed(blocked))
}

// Closing a topic while publishers are active must not panic with a send on a
// closed channel.
func TestPublish_ConcurrentWithUnsubscribeAndClose(t *testing.T) {
	t.Parallel()

	topic := NewTopic()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 200 {
				topic.Publish("x")
				topic.PublishReliable("y")
			}
		})
	}
	wg.Go(func() {
		for range 200 {
			topic.Unsubscribe(topic.SubscribeWithBuffer(1))
		}
		topic.Close()
	})

	assert.NotPanics(t, wg.Wait)
}

// QUIRK: history is recorded after the message is published, so while observers
// are being notified the message is not yet in history. A subscriber that joins
// in that window sees the message in neither replay nor live delivery.
func TestCharacterize_HistoryRecordedAfterPublish(t *testing.T) {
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

func TestCharacterize_WithLockFreeHistorySize_PubSubOption(t *testing.T) {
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

func TestUnsubscribe_KeepsRemainingSubscriptionsInOrder(t *testing.T) {
	t.Parallel()

	topic := NewTopic()
	first := topic.SubscribeWithBuffer(1)
	middle := topic.SubscribeWithBuffer(1)
	last := topic.SubscribeWithBuffer(1)

	topic.Unsubscribe(middle)

	assert.True(t, isClosed(middle))
	assert.Equal(t, PublishResult{Deliveries: 2}, topic.Publish("a"))
	assert.Equal(t, "a", <-first)
	assert.Equal(t, "a", <-last)
}

func TestPublishReliable_NotifiesObserver(t *testing.T) {
	t.Parallel()

	obs := &recordingObserver{}
	topic := NewTopic(WithTopicObserver(obs))
	ch := topic.SubscribeWithBuffer(2)

	assert.Equal(t, 2, topic.PublishReliable("a", "b"))

	assert.Equal(t, 2, obs.counts().Publishes)
	assert.Zero(t, obs.counts().Drops)
	assert.Equal(t, []any{"a", "b"}, []any{<-ch, <-ch})
}

func TestPublishReliable_ReportsDropsToObserver(t *testing.T) {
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
func TestPublishReliable_SnapshotContainsUnsubscribedSubscription(t *testing.T) {
	t.Parallel()

	topic := NewTopic()
	topic.SubscribeUnbuffered() // blocks the publish for the full timeout
	removed := topic.SubscribeWithBuffer(1)

	result := make(chan int, 1)
	go func() { result <- topic.PublishReliable("a") }()
	time.Sleep(20 * time.Millisecond) // the publish is now blocked on the first subscriber

	topic.Unsubscribe(removed)

	select {
	case deliveries := <-result:
		assert.Zero(t, deliveries)
	case <-time.After(2 * time.Second):
		t.Fatal("PublishReliable hung on an unsubscribed subscription")
	}
	assert.True(t, isClosed(removed))
}
