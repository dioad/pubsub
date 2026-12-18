package topicstore

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hangTimeout bounds operations that should return immediately, so a deadlock
// fails the test instead of hanging the suite.
const hangTimeout = 2 * time.Second

// stores lists every Store implementation; the contract below holds for all.
var stores = map[string]func() Store{
	"SimpleStore":  func() Store { return NewSimpleStore() },
	"ShardedStore": func() Store { return NewShardedStore() },
}

// spyTopic records Close calls and can run a hook when closed.
type spyTopic struct {
	closes  int
	onClose func()
}

func (s *spyTopic) Close() {
	s.closes++
	if s.onClose != nil {
		s.onClose()
	}
}

func topicNames(s Store) []string {
	var names []string
	s.Range(func(name string, _ Topic) bool {
		names = append(names, name)
		return true
	})
	sort.Strings(names)
	return names
}

func fill(s Store, n int) map[string]*spyTopic {
	topics := make(map[string]*spyTopic, n)
	for i := range n {
		name := fmt.Sprintf("topic-%d", i)
		topics[name] = &spyTopic{}
		s.GetOrCreate(name, func() Topic { return topics[name] }, nil)
	}
	return topics
}

func TestStore_GetOrCreate_CallsFactoryAndOnCreatedOnceAndReturnsTheTopic(t *testing.T) {
	t.Parallel()

	for name, newStore := range stores {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStore()
			made := &spyTopic{}
			factoryCalls, createdWith := 0, []Topic{}

			factory := func() Topic { factoryCalls++; return made }
			onCreated := func(topic Topic) { createdWith = append(createdWith, topic) }

			first := s.GetOrCreate("t", factory, onCreated)
			second := s.GetOrCreate("t", factory, onCreated)

			assert.Same(t, made, first)
			assert.Same(t, made, second)
			assert.Equal(t, 1, factoryCalls)
			require.Len(t, createdWith, 1, "onCreated runs only for the call that created the topic")
			assert.Same(t, made, createdWith[0])
		})
	}
}

func TestStore_Shutdown_ClosesAndRemovesEveryTopic(t *testing.T) {
	t.Parallel()

	for name, newStore := range stores {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStore()
			topics := fill(s, 100)

			s.Shutdown(context.Background())

			for topicName, topic := range topics {
				assert.Equal(t, 1, topic.closes, "%s should be closed exactly once", topicName)
			}
			assert.Empty(t, topicNames(s))
		})
	}
}

// With a context that is already cancelled nothing is closed, and every topic
// stays in the store so a later Shutdown can still close it.
func TestStore_Shutdown_CancelledContextLeavesEveryTopicOpenAndStored(t *testing.T) {
	t.Parallel()

	for name, newStore := range stores {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStore()
			topics := fill(s, 100)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			s.Shutdown(ctx)

			for topicName, topic := range topics {
				assert.Zero(t, topic.closes, "%s must not be closed", topicName)
			}
			assert.Len(t, topicNames(s), 100)

			s.Shutdown(context.Background())
			for _, topic := range topics {
				assert.Equal(t, 1, topic.closes)
			}
			assert.Empty(t, topicNames(s))
		})
	}
}

// Whatever point cancellation reaches, a topic is either closed and removed or
// untouched and still stored; never closed but kept, never removed but open.
func TestStore_Shutdown_CancelledPartWayKeepsExactlyTheUnclosedTopics(t *testing.T) {
	t.Parallel()

	for name, newStore := range stores {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStore()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			topics := make(map[string]*spyTopic)
			for i := range 100 {
				topicName := fmt.Sprintf("topic-%d", i)
				topics[topicName] = &spyTopic{onClose: cancel} // the first Close cancels the rest
				s.GetOrCreate(topicName, func() Topic { return topics[topicName] }, nil)
			}

			s.Shutdown(ctx)

			remaining := make(map[string]bool)
			for _, n := range topicNames(s) {
				remaining[n] = true
			}
			for topicName, topic := range topics {
				if topic.closes == 1 {
					assert.False(t, remaining[topicName], "%s was closed so must be removed", topicName)
				} else {
					assert.Zero(t, topic.closes)
					assert.True(t, remaining[topicName], "%s was not closed so must remain", topicName)
				}
			}
		})
	}
}

func TestStore_Clear_RemovesTopicsWithoutClosingAndStaysUsable(t *testing.T) {
	t.Parallel()

	for name, newStore := range stores {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStore()
			topics := fill(s, 100)

			s.Clear()

			assert.Empty(t, topicNames(s))
			for _, topic := range topics {
				assert.Zero(t, topic.closes)
			}

			// Touch every shard again: a Clear that left a shard locked deadlocks here.
			done := make(chan struct{})
			go func() {
				defer close(done)
				fill(s, 100)
				s.Shutdown(context.Background())
			}()
			select {
			case <-done:
			case <-time.After(hangTimeout):
				require.FailNow(t, "store deadlocked after Clear")
			}
		})
	}
}

func TestStore_DeleteTopic_ClosesOnlyThatTopic(t *testing.T) {
	t.Parallel()

	for name, newStore := range stores {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStore()
			topics := fill(s, 10)

			s.DeleteTopic("topic-3")
			s.DeleteTopic("missing") // deleting an unknown topic is a no-op

			assert.Equal(t, 1, topics["topic-3"].closes)
			assert.NotContains(t, topicNames(s), "topic-3")
			assert.Len(t, topicNames(s), 9)
			assert.Zero(t, topics["topic-4"].closes)
		})
	}
}

func TestStore_Range_StopsWhenCallbackReturnsFalse(t *testing.T) {
	t.Parallel()

	for name, newStore := range stores {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStore()
			fill(s, 100)

			visited := 0
			s.Range(func(string, Topic) bool { visited++; return visited < 7 })

			assert.Equal(t, 7, visited)
		})
	}
}

// Range skips entries that are not a string name with a Topic value. The
// public API cannot produce them; this pins the defensive skip.
func TestShardedStore_Range_SkipsForeignEntriesAndKeepsGoing(t *testing.T) {
	t.Parallel()
	s := NewShardedStore()
	fill(s, 20)
	for i := range numShards {
		s.shards[i].topics.Store(i, &spyTopic{})              // non-string key
		s.shards[i].topics.Store(fmt.Sprintf("x%d", i), "no") // value is not a Topic
	}

	assert.Len(t, topicNames(s), 20)
}

// A store handles a concurrent mix of creates, lookups and deletes.
func TestStore_ConcurrentUse(t *testing.T) {
	t.Parallel()

	for name, newStore := range stores {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStore()
			done := make(chan struct{})
			for g := range 8 {
				go func() {
					defer func() { done <- struct{}{} }()
					for i := range 200 {
						topicName := fmt.Sprintf("topic-%d", (g+i)%25)
						s.GetOrCreate(topicName, func() Topic { return &noopTopic{} }, nil)
						if i%7 == 0 {
							s.DeleteTopic(topicName)
						}
						s.Range(func(string, Topic) bool { return true })
					}
				}()
			}
			for range 8 {
				select {
				case <-done:
				case <-time.After(hangTimeout * 5):
					require.FailNow(t, "concurrent store use hung")
				}
			}
		})
	}
}

type noopTopic struct{}

func (*noopTopic) Close() {}
