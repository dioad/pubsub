package pubsub

import (
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTopic_Publish(t *testing.T) {
	t.Parallel()
	topic := NewTopic()

	ch := topic.Subscribe()
	topic.Publish("msg1")

	msg := <-ch
	assert.Equal(t, "msg1", msg)
}

func TestTopic_SubscribeFunc(t *testing.T) {
	t.Parallel()
	topic := NewTopic()

	ch := make(chan any)
	topic.SubscribeFunc(func(msg any) {
		ch <- msg
	})
	topic.Publish("msg1")

	msg := <-ch
	assert.Equal(t, "msg1", msg)
}

func TestTopic_SubscribeWithBuffer(t *testing.T) {
	t.Parallel()
	topic := NewTopic()

	ch := topic.SubscribeWithBuffer(1)
	topic.Publish("msg1")

	msg := <-ch
	assert.Equal(t, "msg1", msg)
}

func TestTopic_Unsubscribe(t *testing.T) {
	t.Parallel()
	topic := NewTopic()

	ch := topic.Subscribe()
	topic.Unsubscribe(ch)
	topic.Publish("msg1")

	select {
	case m, ok := <-ch:
		assert.False(t, ok, "expected channel to be closed, got %v", m)
	default:
	}
}

func TestTopicWithHistory_Publish(t *testing.T) {
	t.Parallel()
	topic := NewTopic(WithHistory(10))

	ch := topic.Subscribe()
	topic.Publish("msg1", "msg2")

	msg1 := <-ch
	msg2 := <-ch
	assert.Equal(t, "msg1", msg1)
	assert.Equal(t, "msg2", msg2)
}

func TestTopicWithHistory_Subscribe(t *testing.T) {
	t.Parallel()
	topic := NewTopic(WithHistory(10))

	ch := topic.Subscribe()
	topic.Publish("msg1", "msg2")

	msg1 := <-ch
	msg2 := <-ch
	assert.Equal(t, "msg1", msg1)
	assert.Equal(t, "msg2", msg2)
}

func TestTopicWithHistory_SubscribeFunc(t *testing.T) {
	t.Parallel()
	topic := NewTopic(WithHistory(10))

	ch := make(chan any)
	topic.SubscribeFunc(func(msg any) {
		ch <- msg
	})
	topic.Publish("msg1", "msg2")

	msg1 := <-ch
	msg2 := <-ch
	assert.Equal(t, "msg1", msg1)
	assert.Equal(t, "msg2", msg2)
}

func TestTopicWithHistory_Unsubscribe(t *testing.T) {
	t.Parallel()
	topic := NewTopic(WithHistory(10))

	ch := topic.Subscribe()
	topic.Unsubscribe(ch)
	topic.Publish("msg1", "msg2")

	select {
	case m, ok := <-ch:
		assert.False(t, ok, "expected channel to be closed, got %v", m)
	case <-time.After(100 * time.Millisecond):
		t.Errorf("timeout waiting for channel to close")
	}
}

func TestTopicWithHistory_SubscribeWithBuffer(t *testing.T) {
	t.Parallel()
	topic := NewTopic(WithHistory(2))
	topic.Publish("msg1")
	topic.Publish("msg2")
	topic.Publish("msg3")

	// Wait a bit to ensure history is updated if there's any async (there isn't but for safety)
	time.Sleep(10 * time.Millisecond)

	// History only has "msg2", "msg3"
	ch := topic.SubscribeWithBuffer(10)

	received := readAllFromChannel(ch, 20*time.Millisecond)
	expected := []any{"msg2", "msg3"}

	assert.Equal(t, expected, received)
	assert.Equal(t, 10, cap(ch))
}

// The variant NewTopic builds is visible through Subscribe: a topic without
// history buffers one message, a topic with history buffers twice its capacity.
func TestNewTopic_VariantSelection(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		opts       []TopicOpt
		wantBuffer int
	}{
		"no options has no history":                       {nil, 1},
		"history size zero has no history":                {[]TopicOpt{WithHistory(0)}, 1},
		"negative history sizes have no history":          {[]TopicOpt{WithHistory(-1), WithLockFreeHistory(-1)}, 1},
		"history size one is the smallest with history":   {[]TopicOpt{WithHistory(1)}, 2},
		"lock-free size one is the smallest with history": {[]TopicOpt{WithLockFreeHistory(1)}, 2},
		"history": {[]TopicOpt{WithHistory(2)}, 4},
		"lock-free size zero falls back to history": {[]TopicOpt{WithHistory(2), WithLockFreeHistory(0)}, 4},
		// Documented on Topic: if both history options are given, lock-free wins.
		"lock-free history wins over history": {[]TopicOpt{WithHistory(2), WithLockFreeHistory(3)}, 6},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.wantBuffer, cap(NewTopic(tc.opts...).Subscribe()))
		})
	}
}

func TestNewTopic_History_ReplaysMostRecentMessages(t *testing.T) {
	t.Parallel()

	for name, opt := range map[string]TopicOpt{
		"history":           WithHistory(3),
		"lock-free history": WithLockFreeHistory(3),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			topic := NewTopic(opt)
			topic.Publish("a", "b", "c", "d", "e")

			ch := topic.Subscribe()

			assert.Equal(t, []any{"c", "d", "e"}, readAllFromChannel(ch, 20*time.Millisecond))
		})
	}
}

func TestNewTopic_NilObserver(t *testing.T) {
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

func TestTopic_Subscribe_BufferSizes(t *testing.T) {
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

func TestTopic_SubscribeFunc_ReturnsUnsubscribableChannel(t *testing.T) {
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

func TestTopic_Publish_PreservesMessageOrder(t *testing.T) {
	t.Parallel()

	topic := NewTopic()
	ch := topic.SubscribeWithBuffer(3)

	res := topic.Publish("a", "b", "c")

	assert.Equal(t, PublishResult{Deliveries: 3}, res)
	assert.Equal(t, []any{"a", "b", "c"}, []any{<-ch, <-ch, <-ch})
}

func TestTopic_ObserverCallbacks(t *testing.T) {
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

// Observer callbacks run after the topic lock is released, so an observer can
// re-enter the topic from any callback without deadlocking.
func TestTopic_ObserverCallbacks_RunOutsideTopicLock(t *testing.T) {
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

func TestTopic_ObserverCallbacks_MayReenterTopic(t *testing.T) {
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
			case <-time.After(hangTimeout):
				t.Fatal("observer callback deadlocked on the topic lock")
			}
		})
	}
}

// Closing a topic while publishers are active must not panic with a send on a
// closed channel.
func TestTopic_Publish_ConcurrentWithUnsubscribeAndClose(t *testing.T) {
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

func TestTopic_Unsubscribe_KeepsRemainingSubscriptionsInOrder(t *testing.T) {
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

func TestTopic_SubscribeFunc_NilFunctionPanicsAtCallSite(t *testing.T) {
	t.Parallel()

	for name, topic := range map[string]Topic{
		"plain":     NewTopic(),
		"history":   NewTopic(WithHistory(2)),
		"lock-free": NewTopic(WithLockFreeHistory(2)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.PanicsWithValue(t, "pubsub: SubscribeFunc called with a nil function", func() {
				topic.SubscribeFunc(nil)
			})

			assert.Zero(t, topic.Publish("a").Deliveries, "a rejected call must not leave a subscription behind")
		})
	}
}

// A subscriber that joins after a message was delivered must find it in the
// replay: delivery and recording happen as one step as far as subscribers see.
func TestTopic_Publish_SubscriberJoiningDuringOnDropReplaysTheMessage(t *testing.T) {
	t.Parallel()

	obs := &recordingObserver{}
	topic := NewTopic(WithTopicObserver(obs), WithHistory(5))
	topic.SubscribeUnbuffered() // never read, so the publish drops and calls OnDrop

	var late <-chan any
	obs.onDropHook = func() { late = topic.SubscribeWithBuffer(5) }

	topic.Publish("a")

	require.NotNil(t, late)
	assert.Equal(t, []any{"a"}, readAllFromChannel(late, 20*time.Millisecond))
}

// Subscribers that join while messages are being published must see every
// message exactly once, in order: either live or from the replay, never both,
// never neither.
func TestTopic_History_ConcurrentSubscribersSeeEveryMessageExactlyOnce(t *testing.T) {
	t.Parallel()

	const messages = 500
	want := make([]any, messages)
	for i := range want {
		want[i] = i
	}

	tests := map[string]struct {
		opt     TopicOpt
		publish func(topic Topic, msg any)
	}{
		"history/Publish":                   {WithHistory(messages), func(topic Topic, msg any) { topic.Publish(msg) }},
		"lock-free history/Publish":         {WithLockFreeHistory(messages), func(topic Topic, msg any) { topic.Publish(msg) }},
		"history/PublishReliable":           {WithHistory(messages), func(topic Topic, msg any) { topic.PublishReliable(msg) }},
		"lock-free history/PublishReliable": {WithLockFreeHistory(messages), func(topic Topic, msg any) { topic.PublishReliable(msg) }},
	}

	// Zero attempts forces the fallback that replays under the write lock; the
	// default tries the lock-free snapshot first. Both must keep the guarantee.
	for _, mode := range []struct {
		name     string
		attempts int
	}{{"snapshot first", optimisticReplayAttempts}, {"under lock", 0}} {
		for name, tc := range tests {
			t.Run(mode.name+"/"+name, func(t *testing.T) {
				t.Parallel()
				topic, ok := NewTopic(tc.opt).(*pubsubTopic)
				require.True(t, ok)
				topic.replayAttempts = mode.attempts

				subscribers := make(chan (<-chan any), 64)
				var wg sync.WaitGroup
				wg.Add(2)
				go func() {
					defer wg.Done()
					for i := range messages {
						tc.publish(topic, i)
					}
				}()
				go func() {
					defer wg.Done()
					for range 50 {
						subscribers <- topic.Subscribe()
						runtime.Gosched()
					}
				}()
				wg.Wait()
				close(subscribers)

				for ch := range subscribers {
					got := make([]any, 0, messages)
					for len(ch) > 0 {
						got = append(got, <-ch)
					}
					assert.Equal(t, want, got)
				}
			})
		}
	}
}

// panickingHistory is a history store whose Push always panics.
type panickingHistory struct{}

func (panickingHistory) Push(any)                         { panic("history store failure") }
func (panickingHistory) Version() uint64                  { return 0 }
func (panickingHistory) Latest(int) ([]any, uint64, bool) { return nil, 0, true }
func (panickingHistory) Cap() int                         { return 1 }

// A panic while recording history must not leave the topic locked: the caller
// may recover, and the topic must stay usable.
func TestTopic_Publish_PanicWhileRecordingHistoryDoesNotLeaveTheTopicLocked(t *testing.T) {
	t.Parallel()

	publishers := map[string]func(Topic){
		"Publish":         func(topic Topic) { topic.Publish("a") },
		"PublishReliable": func(topic Topic) { topic.PublishReliable("a") },
	}

	for name, publish := range publishers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			topic := newTopic(NoopObserver{}, "t")
			topic.history = panickingHistory{}

			require.Panics(t, func() { publish(topic) })

			done := make(chan struct{})
			go func() {
				defer close(done)
				topic.Subscribe()
				topic.Unsubscribe(topic.SubscribeWithBuffer(1))
			}()
			select {
			case <-done:
			case <-time.After(hangTimeout):
				require.FailNow(t, "topic is still locked after the recovered panic")
			}
		})
	}
}

// Whatever callers publish, nil and values of differing types included, every
// history store must accept it and replay it in order.
func TestTopic_History_AcceptsAnyMessageIncludingNilAndMixedTypes(t *testing.T) {
	t.Parallel()

	for name, opt := range map[string]TopicOpt{
		"history":           WithHistory(2),
		"lock-free history": WithLockFreeHistory(2),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			topic := NewTopic(opt)

			require.NotPanics(t, func() { topic.Publish("a", 1, nil, 2.5, struct{}{}, nil) })

			assert.Equal(t, []any{struct{}{}, nil}, readAllFromChannel(topic.Subscribe(), settleTime))
		})
	}
}

// When the subscriber's buffer cannot hold the whole history, replay keeps the
// most recent messages, which are the ones a late joiner most needs, and the
// result is still oldest-first. An unbuffered subscriber gets no replay because
// nothing can be delivered without a receiver.
func TestTopic_SubscribeWithBuffer_ReplaysTheMostRecentMessagesThatFit(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		bufferSize int
		want       []any
	}{
		"unbuffered gets no replay": {0, nil},
		"one":                       {1, []any{"e"}},
		"smaller than history":      {2, []any{"d", "e"}},
		"as large as history":       {5, []any{"a", "b", "c", "d", "e"}},
		"larger than history":       {9, []any{"a", "b", "c", "d", "e"}},
	}

	for storeName, opt := range map[string]TopicOpt{"history": WithHistory(5), "lock-free history": WithLockFreeHistory(5)} {
		for name, tc := range tests {
			t.Run(storeName+"/"+name, func(t *testing.T) {
				t.Parallel()
				topic := NewTopic(opt)
				topic.Publish("a", "b", "c", "d", "e")

				ch := topic.SubscribeWithBuffer(tc.bufferSize)

				var got []any
				for len(ch) > 0 {
					got = append(got, <-ch)
				}
				assert.Equal(t, tc.want, got)
			})
		}
	}
}

// Live messages published after a truncated replay follow it in order.
func TestTopic_SubscribeWithBuffer_TruncatedReplayIsFollowedByLiveMessages(t *testing.T) {
	t.Parallel()
	topic := NewTopic(WithHistory(5))
	topic.Publish("a", "b", "c", "d", "e")

	ch := topic.SubscribeWithBuffer(3) // replays "c", "d", "e"
	assert.Equal(t, "c", <-ch)         // makes room for one live message
	topic.Publish("f")

	assert.Equal(t, []any{"d", "e", "f"}, receiveN(t, ch, 3))
}

// scriptedHistory is a slice history that misbehaves on demand, to drive each
// path through subscribe without relying on timing.
type scriptedHistory struct {
	*sliceHistory

	unreadable   int // Latest reports ok=false this many times before behaving
	drift        int // Version reports one more than the real value this many times
	latestCalled int
}

func (h *scriptedHistory) Latest(limit int) ([]any, uint64, bool) {
	h.latestCalled++
	if h.unreadable > 0 {
		h.unreadable--
		return nil, 0, false
	}
	return h.sliceHistory.Latest(limit)
}

func (h *scriptedHistory) Version() uint64 {
	version := h.sliceHistory.Version()
	if h.drift > 0 {
		h.drift--
		version++ // as if a publish slipped in after the snapshot
	}
	return version
}

func topicWithScriptedHistory(attempts int, history *scriptedHistory) *pubsubTopic {
	topic := newTopic(NoopObserver{}, "t")
	topic.history = history
	topic.replayAttempts = attempts
	return topic
}

func newScriptedHistory(msgs ...any) *scriptedHistory {
	h := &scriptedHistory{sliceHistory: newSliceHistory(5)}
	for _, m := range msgs {
		h.Push(m)
	}
	return h
}

func TestTopic_Subscribe_SnapshotsWithoutTheLockWhenNothingIsPublishedMeanwhile(t *testing.T) {
	t.Parallel()
	history := newScriptedHistory("a", "b", "c")
	topic := topicWithScriptedHistory(2, history)

	ch := topic.SubscribeWithBuffer(5)

	assert.Equal(t, 1, history.latestCalled, "one lock-free snapshot is enough")
	assert.Equal(t, []any{"a", "b", "c"}, readAllFromChannel(ch, settleTime))
}

// A snapshot that is unreadable, or goes stale because a publish slipped in,
// is retried; the retry must not leave the earlier replay in the buffer.
func TestTopic_Subscribe_RetriesAnUnreadableOrStaleSnapshotWithoutDuplicatingTheReplay(t *testing.T) {
	t.Parallel()

	tests := map[string]*scriptedHistory{
		"unreadable": {unreadable: 1},
		"stale":      {drift: 1},
	}

	for name, script := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			history := newScriptedHistory("a", "b", "c")
			history.unreadable, history.drift = script.unreadable, script.drift
			topic := topicWithScriptedHistory(2, history)

			ch := topic.SubscribeWithBuffer(5)

			assert.Equal(t, 2, history.latestCalled)
			assert.Equal(t, []any{"a", "b", "c"}, readAllFromChannel(ch, settleTime))
		})
	}
}

// When every attempt is interrupted, subscribe replays under the write lock,
// which always succeeds.
func TestTopic_Subscribe_FallsBackToReplayingUnderTheLockAfterTheAttemptsRunOut(t *testing.T) {
	t.Parallel()

	tests := map[string]*scriptedHistory{
		"unreadable every time": {unreadable: 2},
		"stale every time":      {drift: 2},
	}

	for name, script := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			history := newScriptedHistory("a", "b", "c")
			history.unreadable, history.drift = script.unreadable, script.drift
			topic := topicWithScriptedHistory(2, history)

			ch := topic.SubscribeWithBuffer(5)

			assert.Equal(t, 3, history.latestCalled, "two attempts, then the locked replay")
			assert.Equal(t, []any{"a", "b", "c"}, readAllFromChannel(ch, settleTime))
		})
	}
}

func TestTopic_Subscribe_WithNoAttemptsReplaysUnderTheLock(t *testing.T) {
	t.Parallel()
	history := newScriptedHistory("a", "b", "c")
	topic := topicWithScriptedHistory(0, history)

	ch := topic.SubscribeWithBuffer(2)

	assert.Equal(t, 1, history.latestCalled)
	assert.Equal(t, []any{"b", "c"}, readAllFromChannel(ch, settleTime))
}

// A history store that cannot be read while the topic is locked has broken its
// contract, since no Push can be running; subscribe fails fast and releases the lock.
func TestTopic_Subscribe_PanicsWhenTheStoreIsUnreadableUnderTheLock(t *testing.T) {
	t.Parallel()
	history := newScriptedHistory("a")
	history.unreadable = 1
	topic := topicWithScriptedHistory(0, history)

	assert.PanicsWithValue(t, "pubsub: history store unreadable while the topic is locked", func() { topic.Subscribe() })

	done := make(chan struct{})
	go func() { topic.Publish("b"); close(done) }()
	select {
	case <-done:
	case <-time.After(hangTimeout):
		require.FailNow(t, "the topic was left locked")
	}
}

// A topic built the normal way tries the lock-free snapshot twice before it
// replays under the lock.
func TestTopic_Subscribe_DefaultsToTwoSnapshotAttemptsBeforeLocking(t *testing.T) {
	t.Parallel()
	history := newScriptedHistory("a", "b")
	history.drift = 10 // every check finds a publish slipped in
	topic := newTopic(NoopObserver{}, "t")
	topic.history = history

	ch := topic.SubscribeWithBuffer(5)

	assert.Equal(t, 3, history.latestCalled, "two attempts, then the locked replay")
	assert.Equal(t, []any{"a", "b"}, readAllFromChannel(ch, settleTime))
}
