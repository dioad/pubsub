package pubsub

import "sync"

// historyStore defines the interface for message history storage. Besides
// sliceHistory, *ringbuffer.RingBuffer satisfies it directly.
type historyStore interface {
	// Push adds a message to the history.
	Push(msg any)
	// GetAll returns all messages in the history.
	GetAll() []any
	// Cap returns the capacity of the history store.
	Cap() int
}

// sliceHistory is a mutex-protected slice-based history store.
type sliceHistory struct {
	mu      sync.RWMutex
	history []any
	size    int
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

// Cap returns the capacity of the history store.
func (h *sliceHistory) Cap() int {
	return h.size
}

// historyBurstFactor sizes a history subscription's buffer as a multiple of the
// history capacity, leaving room for live messages that arrive during replay.
const historyBurstFactor = 2
