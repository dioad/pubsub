package pubsub

import (
	"context"
	"slices"
	"sync"

	"github.com/dioad/pubsub/pkg/ringbuffer"
)

// Topic is a simple, single topic, publish/subscribe interface.
// It provides methods to publish messages, subscribe to messages,
// and unsubscribe from the topic. Messages can be of any type.
//
// NewTopic returns one of three variants, chosen by the options it is given:
//   - No history option: A simple topic with no history.
//   - WithHistory: Maintains a history of messages using a mutex-protected slice.
//     Good for most use cases where history is needed.
//   - WithLockFreeHistory: Maintains history using a lock-free ring buffer.
//     Recommended for high-concurrency environments to minimize contention on the
//     publish path. If both history options are given, this one wins.
//
// Basic usage:
//
//	// Create a new Topic
//	topic := pubsub.NewTopic()
//
//	// Subscribe to the topic
//	ch := topic.Subscribe()
//
//	// Process messages in a goroutine
//	go func() {
//	    for msg := range ch {
//	        fmt.Printf("Received: %v\n", msg)
//	    }
//	}()
//
//	// Publish messages to the topic
//	topic.Publish("Hello, World!")
//
//	// With history:
//	topicWithHistory := pubsub.NewTopic(pubsub.WithHistory(10))
type Topic interface {
	// Publish sends one or more messages to all subscribers of the topic.
	// Uses a non-blocking send to prevent deadlocks if a subscriber is not reading.
	// Returns a PublishResult containing the number of successful deliveries and drops.
	Publish(msg ...any) PublishResult

	// Subscribe returns a channel that will receive messages published to the topic.
	// If the topic has history enabled, the channel will receive historical messages.
	Subscribe() <-chan any

	// SubscribeFunc subscribes to the topic and calls the provided function for each message.
	// Returns the subscription channel that can be used to unsubscribe later.
	// If the topic has history enabled, the function will be called for historical messages.
	//
	// The function runs on a goroutine that exits when the subscription channel is
	// closed, so unsubscribe or close the topic to release it. The library does not
	// recover from panics: a panic in f crashes the process. SubscribeFunc panics
	// immediately if f is nil.
	SubscribeFunc(f func(msg any)) <-chan any

	// SubscribeWithBuffer returns a channel with a custom buffer size that will receive messages.
	// Larger buffer sizes can help prevent message loss when subscribers can't keep up.
	// A negative size panics.
	// If the topic has history, the channel is first filled with the most recent
	// history messages that fit in the buffer, oldest first; a buffer of size zero
	// receives no history.
	SubscribeWithBuffer(size int) <-chan any

	// Unsubscribe removes a channel from the list of subscribers and closes the channel.
	// After unsubscribing, the channel will be closed.
	Unsubscribe(ch <-chan any)

	// PublishReliable publishes a message to the topic using blocking sends with timeout.
	// This ensures messages are delivered even to unbuffered channels, but may block briefly.
	// Returns the number of subscribers that successfully received the message.
	PublishReliable(msg ...any) int

	// SubscribeUnbuffered returns an unbuffered channel that will receive messages.
	// Should be used with PublishReliable for guaranteed message delivery.
	SubscribeUnbuffered() <-chan any

	// Shutdown closes all subscriptions with context for timeout support.
	Shutdown(ctx context.Context)

	// Close shuts down the topic and closes all subscription channels.
	Close()
}

// PublishResult contains information about the result of a Publish operation.
type PublishResult struct {
	// Deliveries is the number of successful deliveries.
	Deliveries int
	// Drops is the number of messages dropped due to full buffers.
	Drops int
}

// pubsubTopic is the Topic implementation. Its concurrency design in one place:
//
//   - mu guards the subscriptions slice. The slice is replaced, never modified in
//     place, so a reader that copied the slice header under mu may keep iterating
//     it after releasing mu.
//   - Publish holds mu for reading while it delivers. Its sends never block, and
//     because removing a subscription needs mu for writing, no subscription can be
//     closed while Publish is sending to it.
//   - PublishReliable copies the slice header under mu and sends without it, so a
//     slow subscriber never blocks Subscribe or Unsubscribe. It is safe because a
//     subscription is closed only through subscription.close, which first wakes
//     and then waits for in-flight blocking senders.
//   - Observer callbacks never run with mu held, so an observer may call back into
//     the topic.
//   - history is recorded while mu is held for reading, in the same step that
//     delivers (Publish) or chooses the recipients (PublishReliable). A
//     subscriber therefore joins either before a message, and receives it live,
//     or after it, and finds it in the replay: never both and never neither. A
//     buffer too small for the history receives the most recent messages that
//     fit; see subscribe.
//   - subscribe gets that guarantee without making publishers wait for the copy:
//     it snapshots the history and fills its private channel with no lock held,
//     then takes mu for writing only to check that the history's version has not
//     moved and to register, which is constant time. If a publish slipped in, it
//     tries again, and after optimisticReplayAttempts failures it does the whole
//     replay under mu for writing, so under a constant stream of publishes
//     Subscribe still completes, at a cost to publishers proportional to the
//     history size.
type pubsubTopic struct {
	mu            sync.RWMutex
	subscriptions []*subscription
	observer      Observer
	name          string

	// history records published messages for replay to new subscribers.
	// It is nil when the topic has no history.
	history historyStore

	// replayAttempts is how many lock-free snapshots subscribe tries before
	// falling back to replaying under the write lock. Tests set it to zero to
	// exercise the fallback.
	replayAttempts int
}

// defaultSubscriberBuffer is the buffer size used by Subscribe on a topic without history.
const defaultSubscriberBuffer = 1

// optimisticReplayAttempts is how many times subscribe tries to snapshot the
// history without the topic lock before it takes the lock for the whole replay.
const optimisticReplayAttempts = 2

// notifyPublish tells the observer about each message. It must be called
// without the topic lock held so an observer may safely subscribe or
// unsubscribe from inside a callback.
func (t *pubsubTopic) notifyPublish(msg []any) {
	for _, m := range msg {
		t.observer.OnPublish(t.name, m)
	}
}

// notifyDrops tells the observer about each dropped message, without the topic
// lock held.
func (t *pubsubTopic) notifyDrops(drops []any) {
	for _, m := range drops {
		t.observer.OnDrop(t.name, m)
	}
}

// Publish publishes a message to the topic.
// Uses a non-blocking send to prevent deadlocks if a subscriber is not reading.
//
// The topic read lock is held for the whole delivery. That is cheap because the
// sends never block, and it guarantees no subscription is closed mid-send:
// removing a subscription needs the write lock.
func (t *pubsubTopic) Publish(msg ...any) PublishResult {
	t.notifyPublish(msg)

	deliveries, drops := t.deliverAndRecord(msg)

	t.notifyDrops(drops)
	return PublishResult{Deliveries: deliveries, Drops: len(drops)}
}

// deliverAndRecord delivers msg without blocking and records it in the history,
// all under the read lock. The lock is released by defer so that a panic from
// the history store cannot leave the topic locked.
func (t *pubsubTopic) deliverAndRecord(msg []any) (int, []any) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	deliveries, drops := deliver(t.subscriptions, msg, sendNonBlocking)
	t.record(msg)
	return deliveries, drops
}

// PublishReliable publishes a message to the topic using blocking sends with timeout.
// This ensures messages are delivered even to unbuffered channels, but may block briefly.
// Returns the number of subscribers that successfully received the message.
//
// It sends to a snapshot of the subscriptions without holding the topic lock,
// so a slow subscriber never blocks Subscribe or Unsubscribe. Subscriptions are
// replaced rather than modified in place, which makes the snapshot safe to read.
func (t *pubsubTopic) PublishReliable(msg ...any) int {
	t.notifyPublish(msg)

	deliveries, drops := deliver(t.snapshotAndRecord(msg), msg, sendWithTimeout)

	t.notifyDrops(drops)
	return deliveries
}

// snapshotAndRecord returns the current subscriptions and records msg in the
// history under the same read lock, so a subscriber joining concurrently either
// is in the snapshot or finds msg in its replay. The lock is released by defer
// for the same reason as in deliverAndRecord.
func (t *pubsubTopic) snapshotAndRecord(msg []any) []*subscription {
	t.mu.RLock()
	defer t.mu.RUnlock()

	t.record(msg)
	return t.subscriptions
}

// record stores msg in the history, if the topic has one.
func (t *pubsubTopic) record(msg []any) {
	if t.history == nil {
		return
	}
	for _, m := range msg {
		t.history.Push(m)
	}
}

// SubscribeWithBuffer returns a channel that will receive messages published to the topic.
//
// The channel will have a buffer of `size` messages.
func (t *pubsubTopic) SubscribeWithBuffer(size int) <-chan any {
	return t.subscribe(size)
}

// subscribe creates a subscription channel with the given buffer size,
// pre-fills it with the history, and registers it, so that no message can be
// published in between: replayed messages always precede live ones, and no
// message is both replayed and delivered live or neither. A buffer too small for
// the whole history receives the most recent messages that fit, oldest first; an
// unbuffered subscription receives no replay because nothing can be delivered
// without a receiver.
func (t *pubsubTopic) subscribe(size int) chan any {
	sub := newSubscription(size)
	if t.history != nil {
		for range t.replayAttempts {
			if t.joinAfterSnapshot(sub) {
				t.observer.OnSubscribe(t.name)
				return sub.ch
			}
		}
	}
	t.joinUnderLock(sub)
	t.observer.OnSubscribe(t.name)
	return sub.ch
}

// joinAfterSnapshot copies the history and fills sub's private buffer without
// holding the topic lock, then takes the write lock only to check that nothing
// was published in the meantime and to register sub. It reports false, leaving
// sub unregistered, if the snapshot was unreadable or a publish intervened.
func (t *pubsubTopic) joinAfterSnapshot(sub *subscription) bool {
	replay, version, ok := t.history.Latest(cap(sub.ch))
	if !ok {
		return false
	}
	sub.refill(replay)

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.history.Version() != version {
		return false
	}
	t.register(sub)
	return true
}

// joinUnderLock does the snapshot and the registration under one write lock, so
// no publish can intervene. It is the fallback when publishes keep interrupting
// joinAfterSnapshot; every Publish waits for it, for a time proportional to the
// replay size.
func (t *pubsubTopic) joinUnderLock(sub *subscription) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.history != nil {
		replay, _, ok := t.history.Latest(cap(sub.ch))
		if !ok {
			// No Push can be running while the write lock is held.
			panic("pubsub: history store unreadable while the topic is locked")
		}
		sub.refill(replay)
	}
	t.register(sub)
}

// register adds sub to the subscriptions. The caller must hold t.mu for writing.
func (t *pubsubTopic) register(sub *subscription) {
	t.subscriptions = append(slices.Clip(t.subscriptions), sub)
}

// defaultBuffer is the buffer size used by Subscribe. With history it is sized to
// the history capacity plus a burst allowance, so that history replay and
// concurrent live messages do not block each other.
func (t *pubsubTopic) defaultBuffer() int {
	if t.history == nil {
		return defaultSubscriberBuffer
	}
	return t.history.Cap() * historyBurstFactor
}

// SubscribeFunc subscribes to the topic and calls the provided function for each message.
// Returns the subscription channel that can be used to unsubscribe later.
// If the topic has history enabled, the function will be called for historical messages.
func (t *pubsubTopic) SubscribeFunc(f func(msg any)) <-chan any {
	if f == nil {
		panic("pubsub: SubscribeFunc called with a nil function")
	}
	ch := t.Subscribe()
	go func() {
		for msg := range ch {
			f(msg)
		}
	}()
	return ch
}

// Subscribe returns a channel that will receive messages published to the topic.
// Uses a small buffer to prevent message loss with non-blocking sends.
func (t *pubsubTopic) Subscribe() <-chan any {
	return t.subscribe(t.defaultBuffer())
}

// SubscribeUnbuffered returns an unbuffered channel that will receive messages.
// Should be used with PublishReliable for guaranteed message delivery.
func (t *pubsubTopic) SubscribeUnbuffered() <-chan any {
	return t.subscribe(0)
}

// Unsubscribe removes a channel from the list of subscribers and closes the channel.
// After unsubscribing, the channel will be closed.
func (t *pubsubTopic) Unsubscribe(ch <-chan any) {
	if !t.removeAndClose(ch) {
		return
	}
	t.observer.OnUnsubscribe(t.name)
}

// removeAndClose removes ch from the subscriptions and closes it, reporting
// whether ch was subscribed. The channel is closed after the topic lock is
// released so that waiting for in-flight senders never blocks the topic.
func (t *pubsubTopic) removeAndClose(ch <-chan any) bool {
	removed := t.removeSubscription(ch)
	if removed == nil {
		return false
	}
	removed.close()
	return true
}

// removeSubscription unregisters the subscription whose channel is ch and
// returns it, or returns nil if ch is not subscribed.
func (t *pubsubTopic) removeSubscription(ch <-chan any) *subscription {
	t.mu.Lock()
	defer t.mu.Unlock()

	i := slices.IndexFunc(t.subscriptions, func(sub *subscription) bool { return sub.ch == ch })
	if i < 0 {
		return nil
	}
	removed := t.subscriptions[i]
	t.subscriptions = withoutIndex(t.subscriptions, i)
	return removed
}

// withoutIndex returns a copy of subs without subs[i]. It never modifies subs,
// which publishers may still be iterating without the topic lock.
func withoutIndex(subs []*subscription, i int) []*subscription {
	return slices.Concat(subs[:i], subs[i+1:])
}

// Shutdown closes all subscriptions with context for timeout support.
func (t *pubsubTopic) Shutdown(ctx context.Context) {
	closed := t.closeSubscriptions(ctx)
	for range closed {
		t.observer.OnUnsubscribe(t.name)
	}
}

// closeSubscriptions closes every subscription it reaches before ctx is done,
// keeps the rest registered, and returns how many it closed.
func (t *pubsubTopic) closeSubscriptions(ctx context.Context) int {
	t.mu.Lock()
	var closing []*subscription
	remaining := make([]*subscription, 0, len(t.subscriptions))
	for _, sub := range t.subscriptions {
		select {
		case <-ctx.Done():
			remaining = append(remaining, sub)
		default:
			closing = append(closing, sub)
		}
	}
	t.subscriptions = remaining
	t.mu.Unlock()

	for _, sub := range closing {
		sub.close()
	}
	return len(closing)
}

// Close shuts down the topic and closes all subscription channels.
func (t *pubsubTopic) Close() {
	t.Shutdown(context.Background())
}

func newTopic(o Observer, name string) *pubsubTopic {
	if o == nil {
		o = NoopObserver{}
	}
	return &pubsubTopic{
		observer:       o,
		name:           name,
		replayAttempts: optimisticReplayAttempts,
	}
}

// TopicOpt is a functional option for configuring a Topic instance.
type TopicOpt func(*topicConfig)

type topicConfig struct {
	historySize  int
	lockFreeSize int
	observer     Observer
	name         string
}

// WithTopicObserver sets the observer for the Topic instance.
//
// Callbacks run on the goroutine that called Publish, Subscribe, Unsubscribe or
// Shutdown, after the topic lock is released, so an observer may call back into
// the topic. The library does not recover from panics: a panic in a callback
// propagates to that caller.
func WithTopicObserver(o Observer) TopicOpt {
	return func(cfg *topicConfig) {
		cfg.observer = o
	}
}

// WithTopicName sets the name used in observer callbacks for the Topic instance.
func WithTopicName(name string) TopicOpt {
	return func(cfg *topicConfig) {
		cfg.name = name
	}
}

// WithHistory enables message history for the Topic.
func WithHistory(size int) TopicOpt {
	return func(cfg *topicConfig) {
		cfg.historySize = size
	}
}

// WithLockFreeHistory enables lock-free message history for the Topic.
func WithLockFreeHistory(size int) TopicOpt {
	return func(cfg *topicConfig) {
		cfg.lockFreeSize = size
	}
}

// NewTopic creates a new Topic instance that implements a simple
// publish/subscribe messaging system. It accepts variadic options
// to configure features like history and observers.
//
// Example:
//
//	topic := pubsub.NewTopic(pubsub.WithHistory(10))
func NewTopic(opts ...TopicOpt) Topic {
	cfg := &topicConfig{
		observer: NoopObserver{},
	}

	for _, opt := range opts {
		opt(cfg)
	}

	t := newTopic(cfg.observer, cfg.name)
	switch {
	case cfg.lockFreeSize > 0: // wins if both history options are set
		t.history = ringbuffer.New(cfg.lockFreeSize)
	case cfg.historySize > 0:
		t.history = newSliceHistory(cfg.historySize)
	}
	return t
}
