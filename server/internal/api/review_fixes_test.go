package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chrisgreg/boop/server/internal/delivery"
	"github.com/chrisgreg/boop/server/internal/events"
)

// doHeaders is env.do with extra request headers.
func (e *env) doHeaders(method, path, bearer string, body any, headers map[string]string) resp {
	e.t.Helper()
	buf, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(buf))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := resp{status: res.StatusCode, raw: raw}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

// v1.3 senders reuse external_id as a plain reference and expect a new event
// (201) every time: native ingestion only de-duplicates when asked to.
func TestNativeIngestDoesNotDedupeBareExternalID(t *testing.T) {
	e := newEnv(t)
	e.startDispatcher()
	_, key := e.createProject("Uini")
	e.phone()
	seen := map[any]bool{}
	for i := 0; i < 3; i++ {
		r := e.do("POST", "/api/v1/events", key, map[string]any{"title": "Deploy", "external_id": "build-7"})
		if r.status != 201 || r.body["deduplicated"] != false || seen[r.body["id"]] {
			t.Fatalf("post %d: %d %s", i, r.status, r.raw)
		}
		seen[r.body["id"]] = true
	}
	if sent := e.pushes(3); len(sent) != 3 {
		t.Fatalf("pushes = %d, want 3", len(sent))
	}
	// "dedupe": true without a key is a client error.
	if r := e.do("POST", "/api/v1/events", key, map[string]any{"title": "x", "dedupe": true}); r.status != 422 {
		t.Errorf("dedupe without key: %d %s", r.status, r.raw)
	}
}

func TestNativeIngestIdempotencyKeyHeader(t *testing.T) {
	e := newEnv(t)
	_, key := e.createProject("Uini")
	h := map[string]string{"Idempotency-Key": "req-42"}
	r1 := e.doHeaders("POST", "/api/v1/events", key, map[string]any{"title": "Charge"}, h)
	r2 := e.doHeaders("POST", "/api/v1/events", key, map[string]any{"title": "Charge (retry)"}, h)
	if r1.status != 201 || r2.status != 200 || r2.body["deduplicated"] != true || r2.body["id"] != r1.body["id"] {
		t.Fatalf("idempotency: %d %s / %d %s", r1.status, r1.raw, r2.status, r2.raw)
	}
	// The header key and an external_id key live in separate namespaces.
	r3 := e.do("POST", "/api/v1/events", key, map[string]any{"title": "Other", "external_id": "req-42", "dedupe": true})
	if r3.status != 201 {
		t.Errorf("external_id key must not collide with the header key: %d %s", r3.status, r3.raw)
	}
	if r := e.doHeaders("POST", "/api/v1/events", key, map[string]any{"title": "x"}, map[string]string{"Idempotency-Key": strings.Repeat("k", 201)}); r.status != 422 {
		t.Errorf("long Idempotency-Key: %d %s", r.status, r.raw)
	}
}

// A request cancelled right after the insert commits must still push: the
// decision and the push ignore the caller's context.
func TestIngestPushSurvivesCancelledRequestContext(t *testing.T) {
	e := newEnv(t)
	e.startDispatcher()
	pid, _ := e.createProject("Uini")
	e.phone()
	p, err := e.server.Projects.Get(context.Background(), pid)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	// Store as ingest does, then cancel before the dispatch runs.
	stored, _, err := e.server.Events.CreateOrGet(ctx, p.ID, events.Input{Title: "Disk full", Level: "error"}, e.server.redactor(ctx))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	got := e.server.Dispatcher.Dispatch(ctx, stored, p, time.Now())
	if got.SuppressedReason != "" {
		t.Fatalf("suppressed: %q", got.SuppressedReason)
	}
	if sent := e.pushes(1); len(sent) != 1 || sent[0].n.EventID != stored.ID {
		t.Fatalf("pushes after cancel = %+v", sent)
	}
	waitNotPending(t, e, stored.ID)
}

// An event committed but never pushed (process killed after the insert) is
// resumed when the dispatcher starts again.
func TestPendingDeliveryResumesOnStart(t *testing.T) {
	e := newEnv(t)
	_, key := e.createProject("Uini")
	e.phone()
	// No worker yet: the push stays queued in memory only, and pending in the DB.
	r := e.do("POST", "/api/v1/events", key, map[string]any{"title": "Payment failed", "level": "error"})
	if r.status != 201 {
		t.Fatalf("post: %d %s", r.status, r.raw)
	}
	id := r.body["id"].(string)
	if pending, err := e.server.Events.IsPending(context.Background(), id); err != nil || !pending {
		t.Fatalf("pending before start = %v %v", pending, err)
	}
	// "Restart": a fresh dispatcher on the same database.
	e.server.Dispatcher = delivery.New(e.server.DB, e.server.Devices, e.sender, e.server.Log)
	e.startDispatcher()
	if sent := e.pushes(1); len(sent) != 1 || sent[0].n.EventID != id {
		t.Fatalf("resumed pushes = %+v", sent)
	}
	waitNotPending(t, e, id)
	// A second start finds nothing left to resume.
	if n := e.server.Dispatcher.Recover(context.Background()); n != 0 {
		t.Errorf("second recovery dispatched %d events", n)
	}
}

func waitNotPending(t *testing.T, e *env, id string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		pending, err := e.server.Events.IsPending(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if !pending {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("event %s still delivery_pending", id)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A client that stops reading is dropped after the per-frame write deadline
// and frees its broker slot.
func TestEventStreamDropsStalledClient(t *testing.T) {
	e := newEnv(t)
	e.server.SSEWriteTimeout = 200 * time.Millisecond
	conn, err := net.Dial("tcp", strings.TrimPrefix(e.srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(4096)
	}
	if _, err := io.WriteString(conn, "GET /api/v1/events/stream HTTP/1.1\r\nHost: x\r\nAccept: text/event-stream\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	// Read the response head and the first frame, then stop reading.
	br := bufio.NewReader(conn)
	if line, err := br.ReadString('\n'); err != nil || !strings.Contains(line, "200") {
		t.Fatalf("stream status: %q %v", line, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for e.server.Broker.Subscribers() != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if e.server.Broker.Subscribers() != 1 {
		t.Fatal("stream did not subscribe")
	}
	big := strings.Repeat("x", 256<<10)
	start := time.Now()
	for e.server.Broker.Subscribers() != 0 {
		if time.Since(start) > 10*time.Second {
			t.Fatal("stalled client still holds its broker slot")
		}
		e.server.Broker.Publish("event.created", map[string]string{"pad": big})
		time.Sleep(2 * time.Millisecond)
	}
	// The slot is free again for a new stream.
	ch, cancel, ok := e.server.Broker.Subscribe()
	if !ok || ch == nil {
		t.Fatal("slot not released")
	}
	cancel()
}

// cooldown_seconds = -1 turns the cooldown off for one project even when the
// global default is on; values below -1 are rejected.
func TestProjectCooldownOptOut(t *testing.T) {
	e := newEnv(t)
	e.startDispatcher()
	pid, key := e.createProject("Uini")
	e.phone()
	if r := e.do("PATCH", "/api/v1/preferences", "", map[string]any{"default_cooldown_seconds": 600}); r.status != 200 {
		t.Fatalf("prefs: %d %s", r.status, r.raw)
	}
	if r := e.do("PATCH", "/api/v1/projects/"+pid, "", map[string]any{"cooldown_seconds": -2}); r.status != 422 {
		t.Errorf("cooldown -2: %d %s", r.status, r.raw)
	}
	if r := e.do("PATCH", "/api/v1/projects/"+pid, "", map[string]any{"cooldown_seconds": -1}); r.status != 200 || r.body["cooldown_seconds"] != float64(-1) {
		t.Fatalf("cooldown -1: %d %s", r.status, r.raw)
	}
	ev := map[string]any{"title": "DB timeout", "level": "error", "fingerprint": "db-timeout"}
	for i := 0; i < 3; i++ {
		if r := e.event(key, ev); r.body["suppressed_reason"] != nil {
			t.Fatalf("post %d suppressed with cooldown off: %s", i, r.raw)
		}
	}
	if sent := e.pushes(3); len(sent) != 3 {
		t.Errorf("pushes = %d, want 3", len(sent))
	}
}
