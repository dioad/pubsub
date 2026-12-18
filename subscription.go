package pubsub

import "time"

// subscription is a single subscriber channel registered with a topic.
type subscription struct {
	ch chan any
}

// sendFunc is a function type for sending a message to a subscription.
// Returns true if the message was sent successfully.
type sendFunc func(s *subscription, m any) bool

// sendNonBlocking delivers m to s if there is room and reports whether it did.
func sendNonBlocking(s *subscription, m any) bool {
	select {
	case s.ch <- m:
		return true
	default:
		return false
	}
}

// sendWithTimeout delivers m to s, waiting up to reliableSendTimeout, and reports whether it did.
func sendWithTimeout(s *subscription, m any) bool {
	timer := time.NewTimer(reliableSendTimeout)
	defer timer.Stop()
	select {
	case s.ch <- m:
		return true
	case <-timer.C:
		return false
	}
}
