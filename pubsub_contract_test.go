package pubsub

import (
	"bytes"
	"context"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPubSub_Publish_SumsTheTopicAndWildcardResults(t *testing.T) {
	t.Parallel()

	for name, newPubSub := range map[string]func(...Opt) PubSub{"default": NewPubSub, "sharded": NewShardedPubSub} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ps := newPubSub()
			ps.SubscribeWithBuffer("t", 5) // takes both messages
			ps.SubscribeWithBuffer("*", 1) // takes one and drops one

			res := ps.Publish("t", "a", "b")

			assert.Equal(t, PublishResult{Deliveries: 3, Drops: 1}, res)
		})
	}
}

func TestPubSub_PublishReliable_SumsTheTopicAndWildcardDeliveries(t *testing.T) {
	t.Parallel()

	for name, newPubSub := range map[string]func(...Opt) PubSub{"default": NewPubSub, "sharded": NewShardedPubSub} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ps := newPubSub()
			ps.SubscribeWithBuffer("t", 1)
			ps.SubscribeWithBuffer("t", 1)
			ps.SubscribeWithBuffer("*", 1)

			assert.Equal(t, 3, ps.PublishReliable("t", "a"))
		})
	}
}

func TestPubSub_Close_ClosesEverySubscriberChannel(t *testing.T) {
	t.Parallel()

	for name, newPubSub := range map[string]func(...Opt) PubSub{"default": NewPubSub, "sharded": NewShardedPubSub} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ps := newPubSub()
			chans := []<-chan any{ps.Subscribe("a"), ps.Subscribe("b"), ps.SubscribeAll()}

			ps.Close()

			for i, ch := range chans {
				select {
				case _, open := <-ch:
					assert.False(t, open, "channel %d should be closed", i)
				case <-time.After(hangTimeout):
					require.FailNowf(t, "timed out", "channel %d was not closed", i)
				}
			}
		})
	}
}

func TestFeedingFunc_Feed_ReturnsTheChannelTheFunctionProduces(t *testing.T) {
	t.Parallel()
	feed := make(chan *EventTuple)

	var feeder Feeder = FeedingFunc(func() <-chan *EventTuple { return feed })

	assert.Equal(t, (<-chan *EventTuple)(feed), feeder.Feed())
}

type testFeeder struct{ ch chan *EventTuple }

func (f testFeeder) Feed() <-chan *EventTuple { return f.ch }

func TestPubSub_AddFeeder_PublishesWhatTheFeederEmits(t *testing.T) {
	t.Parallel()
	ps := NewPubSub()
	ch := ps.SubscribeWithBuffer("t", 2)
	feeder := testFeeder{ch: make(chan *EventTuple, 2)}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	ps.AddFeeder(ctx, feeder)
	feeder.ch <- &EventTuple{Topic: "t", Event: "a"}
	feeder.ch <- nil // nil tuples are ignored
	feeder.ch <- &EventTuple{Topic: "t", Event: "b"}

	assert.Equal(t, []any{"a", "b"}, receiveN(t, ch, 2))
}

func TestPubSub_AddFeederReliable_PublishesToUnbufferedSubscribers(t *testing.T) {
	t.Parallel()
	ps := NewPubSub()
	ch := ps.SubscribeUnbuffered("t")
	feeder := testFeeder{ch: make(chan *EventTuple, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	ps.AddFeederReliable(ctx, feeder)
	feeder.ch <- &EventTuple{Topic: "t", Event: "a"}

	assert.Equal(t, []any{"a"}, receiveN(t, ch, 1))
}

func TestRunFeedingLoop_NilFunctionStartsNothing(t *testing.T) {
	t.Parallel()

	assert.NotPanics(t, func() { runFeedingLoop(context.Background(), nil, func(string, ...any) {}) })
}

// feedingLoops counts live goroutines running a feeding loop.
func feedingLoops() int {
	var dump bytes.Buffer
	_ = pprof.Lookup("goroutine").WriteTo(&dump, 2)
	return strings.Count(dump.String(), "pubsub.runFeedingLoop.func1(")
}

// Not parallel: it counts goroutines process-wide, and parallel tests that
// leave a feeding loop running would change the count under it.
func TestRunFeedingLoop_StopsWhenTheFeedChannelCloses(t *testing.T) {
	baseline := feedingLoops()
	feed := make(chan *EventTuple)
	publish := func(string, ...any) {}

	runFeedingLoop(context.Background(), func() <-chan *EventTuple { return feed }, publish)
	require.Eventually(t, func() bool { return feedingLoops() == baseline+1 }, hangTimeout, time.Millisecond)

	close(feed)

	require.Eventually(t, func() bool { return feedingLoops() == baseline }, hangTimeout, time.Millisecond,
		"the loop must exit when the feed closes, not spin on the closed channel")
}

func TestRunFeedingLoop_StopsWhenTheContextIsCancelled(t *testing.T) {
	baseline := feedingLoops()
	feed := make(chan *EventTuple)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	runFeedingLoop(ctx, func() <-chan *EventTuple { return feed }, func(string, ...any) {})
	require.Eventually(t, func() bool { return feedingLoops() == baseline+1 }, hangTimeout, time.Millisecond)

	cancel()

	require.Eventually(t, func() bool { return feedingLoops() == baseline }, hangTimeout, time.Millisecond)
}

func TestNoopObserver_ImplementsObserverAndDoesNothing(t *testing.T) {
	t.Parallel()
	var obs Observer = NoopObserver{}

	assert.NotPanics(t, func() {
		obs.OnPublish("t", "msg")
		obs.OnDrop("t", "msg")
		obs.OnSubscribe("t")
		obs.OnUnsubscribe("t")
	})
}

// Not parallel, for the same reason as the closed-feed test.
func TestRunFeedingLoop_NilFeedChannelEndsTheLoop(t *testing.T) {
	baseline := feedingLoops()
	called := make(chan struct{})

	runFeedingLoop(context.Background(), func() <-chan *EventTuple {
		close(called)
		return nil
	}, func(string, ...any) {})
	<-called // the loop goroutine is running and is about to see the nil channel

	require.Eventually(t, func() bool { return feedingLoops() == baseline }, hangTimeout, time.Millisecond,
		"a nil feed channel would block forever, so the loop must exit instead")
}

// The wildcard topic is itself a topic: publishing to it reaches each
// subscriber once, not once as the named topic and again as the wildcard.
func TestPubSub_Publish_ToTheWildcardTopicDeliversOnce(t *testing.T) {
	t.Parallel()

	for name, newPubSub := range map[string]func(...Opt) PubSub{"default": NewPubSub, "sharded": NewShardedPubSub} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ps := newPubSub()
			ch := ps.SubscribeWithBuffer(WildcardTopic, 5)

			res := ps.Publish(WildcardTopic, "m")

			assert.Equal(t, PublishResult{Deliveries: 1, Drops: 0}, res)
			assert.Equal(t, []any{"m"}, receiveN(t, ch, 1))
			assert.Empty(t, ch, "no second copy was delivered")
		})
	}
}

func TestPubSub_PublishReliable_ToTheWildcardTopicDeliversOnce(t *testing.T) {
	t.Parallel()

	for name, newPubSub := range map[string]func(...Opt) PubSub{"default": NewPubSub, "sharded": NewShardedPubSub} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ps := newPubSub()
			ch := ps.SubscribeWithBuffer(WildcardTopic, 5)

			assert.Equal(t, 1, ps.PublishReliable(WildcardTopic, "m"))
			assert.Equal(t, []any{"m"}, receiveN(t, ch, 1))
			assert.Empty(t, ch, "no second copy was delivered")
		})
	}
}

// Publishing to a named topic still reaches the wildcard subscribers, once each.
func TestPubSub_Publish_ToANamedTopicReachesWildcardSubscribersOnce(t *testing.T) {
	t.Parallel()
	ps := NewPubSub()
	all := ps.SubscribeWithBuffer(WildcardTopic, 5)

	ps.Publish("t", "m")
	ps.PublishReliable("t", "n")

	assert.Equal(t, []any{"m", "n"}, receiveN(t, all, 2))
	assert.Empty(t, all)
}
