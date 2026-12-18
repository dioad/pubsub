// Package ringbuffer provides a lock-free ring buffer implementation
// for storing message history with concurrent read/write support.
package ringbuffer

import (
	"sync/atomic"
)

// RingBuffer is a lock-free ring buffer for storing message history.
// It uses atomic operations to allow concurrent reads and writes
// without mutex contention.
type RingBuffer struct {
	buffer   []atomic.Value // each slot holds an entry, or nothing until first written
	size     uint64
	writePos atomic.Uint64
	count    atomic.Uint64
}

// entry wraps a stored message. atomic.Value rejects nil and rejects a store
// whose concrete type differs from the previous one; storing every message as
// the same entry type lets a buffer hold anything, nil included. seq is the
// position the message was pushed at, which lets Latest tell a slot that has been
// overwritten, or claimed but not yet written, from the one it expected.
type entry struct {
	seq uint64
	msg any
}

// New creates a new ring buffer with the specified capacity.
func New(size int) *RingBuffer {
	if size <= 0 {
		size = 1
	}
	rb := &RingBuffer{
		buffer: make([]atomic.Value, size),
		size:   uint64(size),
	}
	return rb
}

// Push adds a message to the ring buffer. Any message is accepted, including nil.
// This is safe to call concurrently with other Push and GetAll calls.
func (rb *RingBuffer) Push(msg any) {
	// Get the next write position atomically
	pos := rb.writePos.Add(1) - 1
	idx := int(pos % rb.size) // #nosec G115 -- result is always < rb.size, which originated from a validated int

	// Store the message
	rb.buffer[idx].Store(entry{seq: pos, msg: msg})

	// Update count (capped at size)
	for {
		current := rb.count.Load()
		newCount := min(current+1, rb.size)
		if rb.count.CompareAndSwap(current, newCount) {
			break
		}
	}
}

// GetAll returns all messages currently in the buffer in order.
// This is safe to call concurrently with Push.
func (rb *RingBuffer) GetAll() []any {
	count := rb.count.Load()
	if count == 0 {
		return nil
	}

	writePos := rb.writePos.Load()
	result := make([]any, 0, count)

	// Calculate start position
	var startPos uint64
	if count < rb.size {
		startPos = 0
	} else {
		startPos = writePos - rb.size
	}

	// Read messages in order
	for i := range count {
		idx := int((startPos + i) % rb.size) // #nosec G115 -- result is always < rb.size, which originated from a validated int
		if stored, ok := rb.buffer[idx].Load().(entry); ok {
			result = append(result, stored.msg)
		}
	}

	return result
}

// Version returns the number of messages ever pushed. It is unchanged while no
// Push is running, so two equal readings with no Push in flight between them
// bracket a period in which the contents did not change.
func (rb *RingBuffer) Version() uint64 {
	return rb.writePos.Load()
}

// Latest returns up to limit of the most recent messages, oldest first, together
// with the Version they are consistent with. Unlike GetAll it is exact: ok is
// false, and nothing is returned, if a concurrent Push claimed or overwrote one
// of the slots being read, in which case the caller can try again.
func (rb *RingBuffer) Latest(limit int) ([]any, uint64, bool) {
	version := rb.writePos.Load()
	n := min(version, rb.size, uint64(max(limit, 0))) // #nosec G115 -- limit is clamped to be non-negative
	if n == 0 {
		return nil, version, true
	}

	msgs := make([]any, 0, n)
	for seq := version - n; seq < version; seq++ {
		stored, written := rb.buffer[seq%rb.size].Load().(entry)
		if !written || stored.seq != seq {
			return nil, 0, false
		}
		msgs = append(msgs, stored.msg)
	}
	return msgs, version, true
}

// Len returns the current number of messages in the buffer.
func (rb *RingBuffer) Len() int {
	count := rb.count.Load()
	if count > rb.size {
		return int(rb.size) // #nosec G115 -- rb.size originated from a validated int
	}
	return int(count) // #nosec G115 -- count is capped at rb.size, which originated from an int
}

// Cap returns the capacity of the ring buffer.
func (rb *RingBuffer) Cap() int {
	return int(rb.size) // #nosec G115 -- rb.size originated from a validated int
}
