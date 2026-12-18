package pubsub

import (
	"slices"
	"sync"
)

// historyStore defines the interface for message history storage. Besides
// sliceHistory, *ringbuffer.RingBuffer satisfies it directly.
type historyStore interface {
	// Push adds a message to the history.
	Push(msg any)
	// Version returns the number of messages ever pushed. It does not change
	// while no Push is running.
	Version() uint64
	// Latest returns up to limit of the most recent messages, oldest first, with
	// the Version they are consistent with. ok is false if a concurrent Push made
	// the read inconsistent, in which case nothing is returned and the caller may
	// retry. With no Push running it is always ok.
	Latest(limit int) (msgs []any, version uint64, ok bool)
	// Cap returns the capacity of the history store.
	Cap() int
}

// sliceHistory is a mutex-protected slice-based history store.
type sliceHistory struct {
	mu      sync.RWMutex
	history []any
	size    int
	pushes  uint64 // messages ever pushed, guarded by mu
}

// newSliceHistory creates a new slice-based history store.
func newSliceHistory(size int) *sliceHistory {
	return &sliceHistory{
		history: make([]any, 0, size),
		size:    size,
	}
}

// Push adds a message to the history, evicting the oldest one when the history is full.
func (h *sliceHistory) Push(msg any) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.pushes++
	h.history = append(h.history, msg)
	if len(h.history) > h.size {
		h.history = h.history[1:]
	}
}

// GetAll returns all messages in the history.
func (h *sliceHistory) GetAll() []any {
	h.mu.RLock()
	defer h.mu.RUnlock()

	result := make([]any, len(h.history))
	copy(result, h.history)
	return result
}

// Version returns the number of messages ever pushed.
func (h *sliceHistory) Version() uint64 {
	h.mu.RLock()
	defer h.mu.RUnlock()

	return h.pushes
}

// Latest returns up to limit of the most recent messages, oldest first, with the
// Version they are consistent with. The messages and the version are read under
// one lock, so the read is always consistent and ok is always true.
func (h *sliceHistory) Latest(limit int) ([]any, uint64, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	n := min(len(h.history), max(limit, 0))
	if n == 0 {
		return nil, h.pushes, true
	}
	return slices.Clone(h.history[len(h.history)-n:]), h.pushes, true
}

// Cap returns the capacity of the history store.
func (h *sliceHistory) Cap() int {
	return h.size
}

// historyBurstFactor sizes a history subscription's buffer as a multiple of the
// history capacity, leaving room for live messages that arrive during replay.
const historyBurstFactor = 2
