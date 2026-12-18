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
	mu            sync.Mutex
	publishes     int
	drops         int
	subscribes    int
	unsubscribes  int
	onPublishHook func()
	onDropHook    func()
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
	defer o.mu.Unlock()
	o.subscribes++
}

func (o *recordingObserver) OnUnsubscribe(_ string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.unsubscribes++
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

// QUIRK: OnPublish (and OnSubscribe/OnUnsubscribe) run while the topic lock is
// held, but OnDrop runs after it is released. An observer that re-enters the
// topic from OnPublish can therefore deadlock; from OnDrop it cannot.
func TestCharacterize_ObserverLockScope(t *testing.T) {
	t.Parallel()

	obs := &recordingObserver{}
	topic := newTopic(obs, "t")
	topic.SubscribeWithBuffer(0)

	var lockedDuringPublish, lockedDuringDrop bool
	obs.onPublishHook = func() {
		if topic.mu.TryLock() {
			topic.mu.Unlock()
			return
		}
		lockedDuringPublish = true
	}
	obs.onDropHook = func() {
		if topic.mu.TryLock() {
			topic.mu.Unlock()
			return
		}
		lockedDuringDrop = true
	}

	res := topic.Publish("a")

	assert.Equal(t, 1, res.Drops)
	assert.True(t, lockedDuringPublish, "OnPublish runs under the topic lock")
	assert.False(t, lockedDuringDrop, "OnDrop runs after the topic lock is released")
}

// QUIRK: PublishReliable keeps the topic read lock for the whole blocking send,
// so Subscribe/Unsubscribe (which need the write lock) wait for the timeout.
func TestCharacterize_PublishReliable_TimeoutAndLockHold(t *testing.T) {
	t.Parallel()

	topic := newTopic(NoopObserver{}, "t")
	topic.SubscribeUnbuffered() // never read

	done := make(chan int)
	start := time.Now()
	go func() { done <- topic.PublishReliable("a") }()

	time.Sleep(20 * time.Millisecond)
	acquired := topic.mu.TryLock()
	if acquired {
		topic.mu.Unlock()
	}
	assert.False(t, acquired, "topic lock is held while PublishReliable blocks")

	deliveries := <-done
	elapsed := time.Since(start)

	assert.Zero(t, deliveries)
	assert.GreaterOrEqual(t, elapsed, 100*time.Millisecond, "send waits the full 100ms timeout")
	assert.Less(t, elapsed, 2*time.Second)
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
