package pubsub

import (
	"sync"
	"time"
)

const (
	// settleTime is how long a test waits for a background publish to reach the
	// point where it is blocked on a subscriber.
	settleTime = 20 * time.Millisecond

	// hangTimeout is how long a test waits for an operation that should be
	// immediate before deciding it is stuck.
	hangTimeout = 2 * time.Second
)

// observerCounts is the number of callbacks an observer has received.
type observerCounts struct {
	Publishes, Drops, Subscribes, Unsubscribes int
}

// recordingObserver counts callbacks per topic name and can run a hook inside
// each callback. The zero value is ready to use. Hooks must be set before the
// observer is handed to a topic.
type recordingObserver struct {
	mu      sync.Mutex
	byTopic map[string]observerCounts

	onPublishHook     func()
	onDropHook        func()
	onSubscribeHook   func()
	onUnsubscribeHook func()
}

func (o *recordingObserver) OnPublish(topic string, _ any) {
	o.callback(topic, func(c *observerCounts) { c.Publishes++ }, o.onPublishHook)
}

func (o *recordingObserver) OnDrop(topic string, _ any) {
	o.callback(topic, func(c *observerCounts) { c.Drops++ }, o.onDropHook)
}

func (o *recordingObserver) OnSubscribe(topic string) {
	o.callback(topic, func(c *observerCounts) { c.Subscribes++ }, o.onSubscribeHook)
}

func (o *recordingObserver) OnUnsubscribe(topic string) {
	o.callback(topic, func(c *observerCounts) { c.Unsubscribes++ }, o.onUnsubscribeHook)
}

// callback records one event and then runs hook outside the observer's own lock.
func (o *recordingObserver) callback(topic string, update func(*observerCounts), hook func()) {
	o.mu.Lock()
	if o.byTopic == nil {
		o.byTopic = make(map[string]observerCounts)
	}
	c := o.byTopic[topic]
	update(&c)
	o.byTopic[topic] = c
	o.mu.Unlock()

	if hook != nil {
		hook()
	}
}

// counts returns the callbacks received across all topic names.
func (o *recordingObserver) counts() observerCounts {
	o.mu.Lock()
	defer o.mu.Unlock()

	var total observerCounts
	for _, c := range o.byTopic {
		total.Publishes += c.Publishes
		total.Drops += c.Drops
		total.Subscribes += c.Subscribes
		total.Unsubscribes += c.Unsubscribes
	}
	return total
}

// countsFor returns the callbacks received for one topic name.
func (o *recordingObserver) countsFor(topic string) observerCounts {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.byTopic[topic]
}

// isClosed reports whether ch is closed without blocking.
func isClosed(ch <-chan any) bool {
	select {
	case _, ok := <-ch:
		return !ok
	default:
		return false
	}
}
