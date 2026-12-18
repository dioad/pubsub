// Package pubsub provides a high-performance, thread-safe publish/subscribe messaging system.
// It supports topic-based message distribution, message history, type-safe filtering,
// and reliable delivery mechanisms.
package pubsub

import (
	"context"

	"github.com/dioad/pubsub/internal/topicstore"
)

// WildcardTopic is the special topic name that receives a copy of every message
// published to any topic. Subscribing to it is equivalent to calling SubscribeAll.
const WildcardTopic = "*"

// Observer is an interface for components that want to observe events in the PubSub system.
type Observer interface {
	// OnPublish is called when a message is published to a topic.
	OnPublish(topic string, msg any)
	// OnDrop is called when a message is dropped due to a full buffer.
	OnDrop(topic string, msg any)
	// OnSubscribe is called when a new subscription is created for a topic.
	OnSubscribe(topic string)
	// OnUnsubscribe is called when a subscription is removed from a topic.
	OnUnsubscribe(topic string)
}

// NoopObserver is an Observer that does nothing.
type NoopObserver struct{}

// OnPublish does nothing.
func (o NoopObserver) OnPublish(_ string, _ any) {}

// OnDrop does nothing.
func (o NoopObserver) OnDrop(_ string, _ any) {}

// OnSubscribe does nothing.
func (o NoopObserver) OnSubscribe(_ string) {}

// OnUnsubscribe does nothing.
func (o NoopObserver) OnUnsubscribe(_ string) {}

// Opt is a functional option for configuring a PubSub instance.
type Opt func(*pubSub)

// WithObserver sets the observer for the PubSub instance.
func WithObserver(o Observer) Opt {
	return func(ps *pubSub) {
		ps.observer = o
	}
}

// WithHistorySize enables message history for all topics created by the PubSub instance.
// It sets the maximum number of historical messages to store per topic.
func WithHistorySize(size int) Opt {
	return func(ps *pubSub) {
		ps.topicFunc = func(name string) Topic {
			return NewTopic(WithHistory(size), WithTopicObserver(ps.observer), WithTopicName(name))
		}
	}
}

// EventTuple represents a message and its associated topic, used by Feeders.
type EventTuple struct {
	// Topic is the name of the topic the message belongs to.
	Topic string
	// Event is the actual message content.
	Event any
}

// Feeder is an interface for components that provide a stream of messages to PubSub.
type Feeder interface {
	// Feed returns a channel that emits EventTuple instances to be published.
	Feed() <-chan *EventTuple
}

// FeedingFunc is a function type that implements Feeder.
type FeedingFunc func() <-chan *EventTuple

// Feed implements Feeder so FeedingFunc values can be used wherever a Feeder is expected.
func (f FeedingFunc) Feed() <-chan *EventTuple { return f() }

// PubSub is a thread-safe publish/subscribe message broker interface that enables
// topic-based message distribution. It supports both direct channel subscriptions
// and callback-based message handling. The interface provides message history
// capabilities when enabled, and supports a special "*" topic that receives
// all messages from all topics.
//
// There are two main implementations of the PubSub interface:
//   - Default PubSub (NewPubSub): Appropriate for most use cases with a moderate
//     number of topics and message rates.
//   - Sharded PubSub (NewShardedPubSub): Optimized for high-concurrency scenarios
//     with many topics, reducing lock contention by sharding topics across
//     multiple internal maps.
//
// Basic usage:
//
//	// Create a new PubSub instance
//	ps := pubsub.NewPubSub()
//
//	// Subscribe to a topic
//	ch := ps.Subscribe("notifications")
//
//	// Process messages in a goroutine
//	go func() {
//	    for msg := range ch {
//	        fmt.Printf("Received: %v\n", msg)
//	    }
//	}()
//
//	// Publish messages to the topic
//	ps.Publish("notifications", "Hello, World!")
//
//	// With history:
//	ps := pubsub.NewPubSub(pubsub.WithHistorySize(10))
type PubSub interface {
	// Publish sends messages to a specific topic. All subscribers to the topic
	// and subscribers to the "*" topic will receive these messages.
	Publish(topic string, msg ...any) PublishResult

	// AddFeeder registers a Feeder that will provide messages to the PubSub system.
	// The Feeder should implement the Feed method, which returns a channel that emits
	// EventTuple instances. Each EventTuple contains the topic and the event message.
	// This allows for dynamic message feeding into the PubSub system.
	// The context can be used to cancel the feeding process.
	AddFeeder(ctx context.Context, f Feeder)

	// AddFeedingFunc registers a FeedingFunc that will provide messages to the PubSub system.
	// The FeedingFunc should return a channel that emits EventTuple instances.
	// Each EventTuple contains the topic and the event message.
	// This allows for dynamic message feeding into the PubSub system.
	// The context can be used to cancel the feeding process.
	AddFeedingFunc(ctx context.Context, f FeedingFunc)

	// Topic returns a Topic instance for the given topic name.
	// If the topic doesn't exist, it creates a new one.
	Topic(topic string) Topic

	// Topics returns a list of all currently registered topics.
	Topics() []string

	// Subscribe creates a subscription to a specific topic and returns a channel
	// that will receive all messages published to that topic.
	// If history is enabled, new subscribers will receive historical messages.
	Subscribe(topic string) <-chan any

	// SubscribeFunc registers a callback function that will be invoked for
	// each message published to the specified topic.
	// If history is enabled, the callback will be invoked for historical messages.
	SubscribeFunc(topic string, f func(msg any))

	// Unsubscribe removes a subscription channel from a specific topic.
	// After unsubscribing, the channel will be closed.
	Unsubscribe(topic string, sub <-chan any)

	// SubscribeAll creates a subscription to all topics by subscribing to
	// the special "*" topic and returns a channel for receiving messages.
	// If history is enabled, new subscribers will receive historical messages from all topics.
	SubscribeAll() <-chan any

	// SubscribeAllFunc registers a callback function that will be invoked
	// for every message published to any topic.
	// If history is enabled, the callback will be invoked for historical messages from all topics.
	SubscribeAllFunc(f func(msg any))

	// UnsubscribeAll removes a subscription channel from the special "*" topic,
	// effectively unsubscribing from all messages.
	// After unsubscribing, the channel will be closed.
	UnsubscribeAll(sub <-chan any)

	// SubscribeWithBuffer creates a subscription to a specific topic with a custom buffer size.
	SubscribeWithBuffer(topic string, size int) <-chan any

	// DeleteTopic removes a topic and closes all its subscriptions.
	DeleteTopic(name string)

	// PublishReliable sends messages to a specific topic using blocking sends with a timeout.
	// This ensures messages are delivered even to unbuffered channels, but may block briefly.
	// Returns the total number of deliveries across the topic and the "*" topic.
	PublishReliable(topic string, msg ...any) int

	// AddFeederReliable registers a Feeder that will provide messages to the PubSub system using reliable delivery.
	// The context can be used to cancel the feeding process.
	AddFeederReliable(ctx context.Context, f Feeder)

	// AddFeedingFuncReliable registers a FeedingFunc that will provide messages to the PubSub system using reliable delivery.
	// The context can be used to cancel the feeding process.
	AddFeedingFuncReliable(ctx context.Context, f FeedingFunc)

	// SubscribeUnbuffered creates a subscription to a specific topic and returns an unbuffered channel.
	// This should be used with PublishReliable for guaranteed message delivery.
	SubscribeUnbuffered(topic string) <-chan any

	// SubscribeAllUnbuffered creates a subscription to all topics and returns an unbuffered channel.
	SubscribeAllUnbuffered() <-chan any

	// Shutdown gracefully shuts down the PubSub instance, closing all topics and subscriptions.
	// The context can be used to set a timeout for the shutdown process.
	Shutdown(ctx context.Context)

	// Close is an alias for Shutdown with a background context.
	Close()
}

// pubSub is a simple publish/subscribe implementation
// It supports subscribing to topics and publishing messages to topics
// Optionally, it can keep a history of messages for each topic
// and deliver them to new subscribers
// It is safe for concurrent use.
type pubSub struct {
	store     topicstore.Store
	topicFunc func(name string) Topic
	observer  Observer
}

// initPubSub applies options and sets defaults for a pubSub instance.
func initPubSub(ps *pubSub, opt ...Opt) {
	for _, o := range opt {
		o(ps)
	}

	if ps.topicFunc == nil {
		ps.topicFunc = func(name string) Topic {
			return NewTopic(WithTopicObserver(ps.observer), WithTopicName(name))
		}
	}
}

// newPubSubWithStore creates a new PubSub instance with the specified store.
func newPubSubWithStore(store topicstore.Store, opt ...Opt) PubSub {
	ps := &pubSub{
		store:    store,
		observer: NoopObserver{},
	}
	initPubSub(ps, opt...)
	return ps
}

// NewPubSub creates a new default PubSub instance.
// This implementation uses a single map and mutex for topic management,
// which is efficient for most applications with a standard number of topics.
// Optionally pass WithHistorySize to enable history for all topics
// and set the size of the history buffer.
func NewPubSub(opt ...Opt) PubSub {
	return newPubSubWithStore(topicstore.NewSimpleStore(), opt...)
}

// NewShardedPubSub creates a new sharded PubSub instance optimized for
// high-concurrency scenarios. It distributes topics across 16 shards
// to minimize lock contention by reducing the frequency of global lock acquisition.
// This is particularly beneficial when many topics are being created or accessed
// simultaneously by different goroutines.
func NewShardedPubSub(opt ...Opt) PubSub {
	return newPubSubWithStore(topicstore.NewShardedStore(), opt...)
}

// SubscribeFunc registers a callback function that will be invoked for
// each message published to the specified topic.
// If history is enabled, the callback will be invoked for historical messages.
func (ps *pubSub) SubscribeFunc(topic string, f func(msg any)) {
	ps.Topic(topic).SubscribeFunc(f)
}

// Subscribe creates a subscription to a specific topic and returns a channel
// that will receive all messages published to that topic.
// If history is enabled, new subscribers will receive historical messages.
// "*" is a special topic that will receive all messages to all topics.
func (ps *pubSub) Subscribe(topic string) <-chan any {
	return ps.Topic(topic).Subscribe()
}

// SubscribeAllFunc registers a callback function that will be invoked
// for every message published to any topic.
// If history is enabled, the callback will be invoked for historical messages from all topics.
func (ps *pubSub) SubscribeAllFunc(f func(msg any)) {
	ps.SubscribeFunc(WildcardTopic, f)
}

// SubscribeAll creates a subscription to all topics by subscribing to
// the special "*" topic and returns a channel for receiving messages.
// If history is enabled, new subscribers will receive historical messages from all topics.
func (ps *pubSub) SubscribeAll() <-chan any {
	return ps.Topic(WildcardTopic).Subscribe()
}

// Topics returns a list of all currently registered topics.
func (ps *pubSub) Topics() []string {
	var topicNames []string
	ps.store.Range(func(name string, _ topicstore.Topic) bool {
		topicNames = append(topicNames, name)
		return true
	})
	return topicNames
}

// Topic returns a Topic instance for the given topic name.
// If the topic doesn't exist, it creates a new one.
func (ps *pubSub) Topic(topicName string) Topic {
	t := ps.store.GetOrCreate(topicName, func() topicstore.Topic {
		return ps.topicFunc(topicName)
	}, nil)
	return t.(Topic) //nolint:forcetypeassert // the factory above always returns a value created by ps.topicFunc, which always returns a Topic
}

func (ps *pubSub) publishToTopic(topic string, msg ...any) PublishResult {
	return ps.Topic(topic).Publish(msg...)
}

// Publish sends messages to a specific topic. All subscribers to the topic
// and subscribers to the "*" topic will receive these messages. Publishing to
// the "*" topic itself reaches its subscribers once.
func (ps *pubSub) Publish(topic string, msg ...any) PublishResult {
	res1 := ps.publishToTopic(topic, msg...)
	if topic == WildcardTopic {
		return res1
	}
	res2 := ps.publishToTopic(WildcardTopic, msg...)
	return PublishResult{
		Deliveries: res1.Deliveries + res2.Deliveries,
		Drops:      res1.Drops + res2.Drops,
	}
}

func (ps *pubSub) publishReliableToTopic(topic string, msg ...any) int {
	return ps.Topic(topic).PublishReliable(msg...)
}

// PublishReliable publishes a message to a topic using reliable delivery, and
// to the "*" topic as well unless that is the topic named.
func (ps *pubSub) PublishReliable(topic string, msg ...any) int {
	total := ps.publishReliableToTopic(topic, msg...)
	if topic == WildcardTopic {
		return total
	}
	total += ps.publishReliableToTopic(WildcardTopic, msg...)
	return total
}

// UnsubscribeAll unsubscribes a channel from the "*" special topic.
func (ps *pubSub) UnsubscribeAll(sub <-chan any) {
	ps.Unsubscribe(WildcardTopic, sub)
}

// Unsubscribe removes a subscription channel from a specific topic.
// After unsubscribing, the channel will be closed.
func (ps *pubSub) Unsubscribe(topic string, sub <-chan any) {
	ps.Topic(topic).Unsubscribe(sub)
}

// SubscribeWithBuffer creates a subscription to a specific topic with a custom buffer size.
func (ps *pubSub) SubscribeWithBuffer(topic string, size int) <-chan any {
	return ps.Topic(topic).SubscribeWithBuffer(size)
}

// DeleteTopic removes a topic and closes all its subscriptions.
func (ps *pubSub) DeleteTopic(name string) {
	ps.store.DeleteTopic(name)
}

// SubscribeUnbuffered returns an unbuffered channel for a topic.
func (ps *pubSub) SubscribeUnbuffered(topic string) <-chan any {
	return ps.Topic(topic).SubscribeUnbuffered()
}

// SubscribeAllUnbuffered returns an unbuffered channel for all topics.
func (ps *pubSub) SubscribeAllUnbuffered() <-chan any {
	return ps.SubscribeUnbuffered(WildcardTopic)
}

// runFeedingLoop runs a feeding loop that reads from a FeedingFunc and publishes messages.
func runFeedingLoop(ctx context.Context, f FeedingFunc, publishFn func(topic string, msg ...any)) {
	if f == nil {
		return
	}
	go func() {
		feedChan := f()
		if feedChan == nil {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case eventTuple, ok := <-feedChan:
				if !ok {
					return
				}
				if eventTuple != nil {
					publishFn(eventTuple.Topic, eventTuple.Event)
				}
			}
		}
	}()
}

// AddFeeder registers a Feeder that will provide messages to the PubSub system.
// The Feeder should implement the Feed method, which returns a channel that emits
// EventTuple instances. Each EventTuple contains the topic and the event message.
// This allows for dynamic message feeding into the PubSub system.
// The context can be used to cancel the feeding process.
func (ps *pubSub) AddFeeder(ctx context.Context, f Feeder) {
	ps.AddFeedingFunc(ctx, f.Feed)
}

// AddFeedingFunc registers a FeedingFunc that will provide messages to the PubSub system.
// The context can be used to cancel the feeding process.
func (ps *pubSub) AddFeedingFunc(ctx context.Context, f FeedingFunc) {
	runFeedingLoop(ctx, f, func(topic string, msg ...any) { ps.Publish(topic, msg...) })
}

// AddFeederReliable registers a Feeder that will provide messages using reliable delivery.
// The context can be used to cancel the feeding process.
func (ps *pubSub) AddFeederReliable(ctx context.Context, f Feeder) {
	ps.AddFeedingFuncReliable(ctx, f.Feed)
}

// AddFeedingFuncReliable registers a FeedingFunc that will provide messages using reliable delivery.
// The context can be used to cancel the feeding process.
func (ps *pubSub) AddFeedingFuncReliable(ctx context.Context, f FeedingFunc) {
	runFeedingLoop(ctx, f, func(topic string, msg ...any) { ps.PublishReliable(topic, msg...) })
}

// Shutdown gracefully shuts down the PubSub instance, closing all topics and subscriptions.
// The context can be used to set a timeout for the shutdown process.
func (ps *pubSub) Shutdown(ctx context.Context) {
	ps.store.Shutdown(ctx)
}

// Close is an alias for Shutdown with a background context.
func (ps *pubSub) Close() {
	ps.Shutdown(context.Background())
}
