package sse

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"
)

// Event represents a server-sent JSON event broadcast to connected clients.
type Event struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Payload   any    `json:"payload"`
}

type subscriber struct {
	ch chan Event
}

// Broker is a thread-safe pub/sub broker for Server-Sent Events.
type Broker struct {
	mu          sync.RWMutex
	subscribers map[*subscriber]struct{}
	closed      bool
}

func NewBroker() *Broker {
	return &Broker{
		subscribers: make(map[*subscriber]struct{}),
	}
}

// Subscribe registers a new subscriber and returns its event channel and an unsubscribe callback.
func (b *Broker) Subscribe(bufferSize int) (<-chan Event, func()) {
	if bufferSize <= 0 {
		bufferSize = 32
	}
	sub := &subscriber{
		ch: make(chan Event, bufferSize),
	}
	b.mu.Lock()
	if b.closed {
		close(sub.ch)
		b.mu.Unlock()
		return sub.ch, func() {}
	}
	b.subscribers[sub] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			b.mu.Lock()
			if _, ok := b.subscribers[sub]; ok {
				delete(b.subscribers, sub)
				close(sub.ch)
			}
			b.mu.Unlock()
		})
	}
	return sub.ch, unsub
}

// Publish broadcasts an event to all active subscribers without blocking slow consumers.
func (b *Broker) Publish(eventType string, payload any) {
	now := time.Now().UTC()
	id := ulid.MustNew(ulid.Timestamp(now), rand.Reader).String()
	ev := Event{
		ID:        id,
		Type:      eventType,
		Timestamp: now.Format(time.RFC3339),
		Payload:   payload,
	}

	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return
	}
	for sub := range b.subscribers {
		select {
		case sub.ch <- ev:
		default:
			// Drop oldest or skip if subscriber buffer is full so publishers never stall.
		}
	}
}

// SubscriberCount returns the current number of active SSE subscribers.
func (b *Broker) SubscriberCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subscribers)
}

// Close closes all active subscriber channels (used during graceful shutdown).
func (b *Broker) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for sub := range b.subscribers {
		delete(b.subscribers, sub)
		close(sub.ch)
	}
}

// ServeHTTP streams SSE frames to the client until request context cancellation or broker shutdown.
func (b *Broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ch, unsub := b.Subscribe(64)
	defer unsub()

	// Send immediate connected event so clients confirm stream readiness.
	connectedPayload, _ := json.Marshal(map[string]string{
		"status":      "connected",
		"server_time": time.Now().UTC().Format(time.RFC3339),
	})
	_, _ = fmt.Fprintf(w, "event: connected\ndata: %s\n\n", connectedPayload)
	flusher.Flush()

	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev, open := <-ch:
			if !open {
				return
			}
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", ev.ID, ev.Type, data)
			flusher.Flush()
		}
	}
}
