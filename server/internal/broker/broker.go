// Package broker fans live change notifications out to Server-Sent Events
// subscribers (the web UI and the iOS app).
package broker

import (
	"encoding/json"
	"sync"
)

// Message types published by the API.
const (
	EventCreated       = "event.created"
	EventUpdated       = "event.updated"
	EventsReadAll      = "events.read_all"
	SilenceChanged     = "silence.changed"
	ProjectChanged     = "project.changed"
	PreferencesChanged = "preferences.changed"
)

// DefaultMaxSubscribers caps concurrent streams.
const DefaultMaxSubscribers = 64

// subscriberBuffer is how many messages a slow subscriber may lag behind
// before further messages to it are dropped.
const subscriberBuffer = 32

// Message is one published change. Data is pre-encoded JSON.
type Message struct {
	ID   uint64
	Type string
	Data json.RawMessage
}

// Broker is a bounded publish/subscribe hub. The zero value is not usable; call New.
type Broker struct {
	mu     sync.Mutex
	subs   map[chan Message]struct{}
	max    int
	seq    uint64
	closed bool
}

// New returns a Broker allowing at most max concurrent subscribers.
func New(max int) *Broker {
	if max <= 0 {
		max = DefaultMaxSubscribers
	}
	return &Broker{subs: map[chan Message]struct{}{}, max: max}
}

// Subscribe registers a subscriber. ok is false when the cap is reached or the
// broker is closed. The channel is closed by cancel or Close.
func (b *Broker) Subscribe() (ch <-chan Message, cancel func(), ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || len(b.subs) >= b.max {
		return nil, func() {}, false
	}
	c := make(chan Message, subscriberBuffer)
	b.subs[c] = struct{}{}
	var once sync.Once
	return c, func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			if _, live := b.subs[c]; live {
				delete(b.subs, c)
				close(c)
			}
		})
	}, true
}

// Publish sends a message to every subscriber without blocking; a subscriber
// whose buffer is full misses it. Publishing on a nil Broker is a no-op.
func (b *Broker) Publish(typ string, data any) {
	if b == nil {
		return
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.seq++
	m := Message{ID: b.seq, Type: typ, Data: raw}
	for c := range b.subs {
		select {
		case c <- m:
		default:
		}
	}
}

// Subscribers returns the current subscriber count.
func (b *Broker) Subscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}

// Close disconnects every subscriber and refuses new ones (server shutdown).
func (b *Broker) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for c := range b.subs {
		delete(b.subs, c)
		close(c)
	}
}
