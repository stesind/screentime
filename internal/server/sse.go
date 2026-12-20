package server

import (
	"sync"
)

// SSEBroker broadcasts policy version updates to all connected client SSE streams.
type SSEBroker struct {
	mu          sync.RWMutex
	subscribers map[chan int64]struct{}
}

// NewSSEBroker creates a new SSEBroker.
func NewSSEBroker() *SSEBroker {
	return &SSEBroker{
		subscribers: make(map[chan int64]struct{}),
	}
}

// Subscribe registers a subscriber channel receiving new policy versions.
func (b *SSEBroker) Subscribe() chan int64 {
	ch := make(chan int64, 8)
	b.mu.Lock()
	b.subscribers[ch] = struct{}{}
	b.mu.Unlock()
	return ch
}

// Unsubscribe removes a subscriber channel.
func (b *SSEBroker) Unsubscribe(ch chan int64) {
	b.mu.Lock()
	if _, ok := b.subscribers[ch]; ok {
		delete(b.subscribers, ch)
		close(ch)
	}
	b.mu.Unlock()
}

// NotifyPolicyChanged non-blockingly pushes a new policy version to all subscribers.
func (b *SSEBroker) NotifyPolicyChanged(version int64) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for ch := range b.subscribers {
		select {
		case ch <- version:
		default:
			// Drop oldest queued version if client is slow, then push latest.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- version:
			default:
			}
		}
	}
}

// SubscriberCount returns the number of currently connected SSE listeners.
func (b *SSEBroker) SubscriberCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subscribers)
}
