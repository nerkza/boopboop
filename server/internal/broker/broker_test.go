package broker

import (
	"testing"
)

func TestPublishSubscribeCapAndClose(t *testing.T) {
	b := New(2)
	a, cancelA, ok := b.Subscribe()
	if !ok {
		t.Fatal("subscribe a")
	}
	_, cancelB, ok := b.Subscribe()
	if !ok {
		t.Fatal("subscribe b")
	}
	if _, _, ok := b.Subscribe(); ok {
		t.Fatal("cap not enforced")
	}
	b.Publish(EventCreated, map[string]string{"id": "evt_1"})
	m := <-a
	if m.Type != EventCreated || string(m.Data) != `{"id":"evt_1"}` || m.ID != 1 {
		t.Fatalf("message = %+v", m)
	}
	cancelB()
	cancelB() // idempotent
	if b.Subscribers() != 1 {
		t.Fatalf("subscribers = %d", b.Subscribers())
	}
	if _, cancel, ok := b.Subscribe(); !ok {
		t.Fatal("slot not freed")
	} else {
		cancel()
	}
	// A slow subscriber never blocks Publish.
	for i := 0; i < subscriberBuffer*3; i++ {
		b.Publish(EventUpdated, i)
	}
	b.Close()
	n := 0
	for range a {
		n++
	}
	if n != subscriberBuffer {
		t.Fatalf("buffered %d messages, want %d", n, subscriberBuffer)
	}
	cancelA() // after Close: no panic
	if _, _, ok := b.Subscribe(); ok {
		t.Fatal("subscribe after close")
	}
	var nilBroker *Broker
	nilBroker.Publish(EventCreated, nil) // no-op
}
