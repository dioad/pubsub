package pubsub

import (
	"sync"
	"time"
)

// subscription is a single subscriber channel together with the machinery that
// lets it be closed safely while publishers may still be sending to it.
//
// Blocking senders (sendWithTimeout) hold mu for reading while they send.
// close signals done first, which wakes any blocked sender immediately, and
// only then takes mu for writing to close ch, so ch is never closed underneath
// an in-flight blocking send. Non-blocking senders are kept safe by the topic
// lock instead; see pubsubTopic.Publish.
type subscription struct {
	ch   chan any
	done chan struct{}
	mu   sync.RWMutex
}

func newSubscription(size int) *subscription {
	return &subscription{
		ch:   make(chan any, size),
		done: make(chan struct{}),
	}
}

// reliableSendTimeout bounds how long PublishReliable waits on each subscriber.
const reliableSendTimeout = 100 * time.Millisecond

// sendFunc is a function type for sending a message to a subscription.
// Returns true if the message was sent successfully.
type sendFunc func(s *subscription, m any) bool

// sendNonBlocking delivers m to s if there is room and reports whether it did.
// The caller must hold the topic lock, which keeps s open for the duration.
func sendNonBlocking(s *subscription, m any) bool {
	select {
	case s.ch <- m:
		return true
	default:
		return false
	}
}

// sendWithTimeout delivers m to s, waiting up to reliableSendTimeout, and
// reports whether it did. It gives up early if s is closed while waiting.
func sendWithTimeout(s *subscription, m any) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Once done is closed, ch may already be closed too, and select could pick
	// the send case. Holding the read lock with done still open guarantees ch
	// stays open until we release it.
	select {
	case <-s.done:
		return false
	default:
	}

	timer := time.NewTimer(reliableSendTimeout)
	defer timer.Stop()

	select {
	case s.ch <- m:
		return true
	case <-s.done:
		return false
	case <-timer.C:
		return false
	}
}

// close closes the subscriber channel once no sender is using it. It must be
// called at most once, by whoever removed s from its topic.
func (s *subscription) close() {
	close(s.done)
	s.mu.Lock()
	close(s.ch)
	s.mu.Unlock()
}

// deliver sends every message to every subscription using send and returns the
// number of successful deliveries and the messages that could not be delivered
// (one entry per failed delivery).
func deliver(subs []*subscription, msg []any, send sendFunc) (int, []any) {
	successCount := 0
	var drops []any
	for _, m := range msg {
		for _, sub := range subs {
			if send(sub, m) {
				successCount++
			} else {
				drops = append(drops, m)
			}
		}
	}
	return successCount, drops
}

// refill replaces the contents of sub's buffer with msgs, which must fit in it.
// It is only for a subscription that is not yet registered with a topic, so no
// publisher or receiver can see the channel while it changes.
func (s *subscription) refill(msgs []any) {
	for len(s.ch) > 0 {
		<-s.ch
	}
	for _, m := range msgs {
		s.ch <- m // never blocks: the buffer is empty and msgs fit in it
	}
}
