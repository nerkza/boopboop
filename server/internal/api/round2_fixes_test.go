package api

import (
	"bufio"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A healthy idle SSE stream clears its per-frame write deadline after flushing,
// so keepalives arriving later than SSEWriteTimeout never disconnect the client.
func TestEventStreamSurvivesIdleKeepalives(t *testing.T) {
	e := newEnv(t)
	_, projKey := e.createProject("Stream")
	e.server.SSEWriteTimeout = 60 * time.Millisecond
	e.server.SSEKeepalive = 110 * time.Millisecond

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/v1/events/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}

	sc := bufio.NewScanner(res.Body)
	keepalives := 0
	for keepalives < 3 {
		if !sc.Scan() {
			t.Fatalf("stream closed after %d keepalives: %v", keepalives, sc.Err())
		}
		if sc.Text() == ": keepalive" {
			keepalives++
		}
	}

	// Stream must still deliver live events after surviving multiple idle periods.
	if r := e.do("POST", "/api/v1/events", projKey, map[string]any{"title": "after-idle"}); r.status != 201 {
		t.Fatalf("post: %d %s", r.status, r.raw)
	}
	seenEvent := false
	for sc.Scan() {
		if strings.Contains(sc.Text(), "after-idle") {
			seenEvent = true
			break
		}
	}
	if !seenEvent {
		t.Fatalf("did not receive event after idle keepalives: %v", sc.Err())
	}
}

// If an event committed with delivery_pending = 1 before dispatch ran, a
// deduplicated retry returns 200 (deduplicated: true) and resumes the push
// without waiting for a server restart.
func TestDeduplicatedRetryResumesPendingDelivery(t *testing.T) {
	e := newEnv(t)
	dctx, dcancel := context.WithCancel(context.Background())
	e.server.Dispatcher.Start(dctx)
	t.Cleanup(func() { dcancel(); e.server.Dispatcher.Wait() })

	pid, projKey := e.createProject("Resume")
	_, devCred := e.pairDevice("phone")
	if r := e.do("POST", "/api/v1/devices", devCred, map[string]string{"device_token": "tok_resume", "app_bundle_id": "com.example.Boop"}); r.status != 200 {
		t.Fatalf("register device: %d %s", r.status, r.raw)
	}

	// Simulate an event + dedupe row left pending after commit (e.g. crash/cancel).
	now := "2026-11-26T18:00:00.000000000Z"
	if _, err := e.server.DB.Exec(`INSERT INTO events
		(id, external_id, project_id, source, type, level, title, body, fingerprint, payload_json, actions_json, tags_json, occurred_at, created_at, delivery_pending)
		VALUES ('evt_pending1', 'ref-1', ?, 'api', '', 'error', 'Pending alert', 'body', '', '{}', '[]', '{}', ?, ?, 1)`, pid, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := e.server.DB.Exec(`INSERT INTO event_dedupe (project_id, dedupe_key, event_id, created_at) VALUES (?, 'ext:ref-1', 'evt_pending1', ?)`, pid, now); err != nil {
		t.Fatal(err)
	}

	r := e.do("POST", "/api/v1/events", projKey, map[string]any{"title": "Pending alert", "external_id": "ref-1", "dedupe": true})
	if r.status != 200 || r.body["deduplicated"] != true || r.body["id"] != "evt_pending1" {
		t.Fatalf("retry response: %d %s", r.status, r.raw)
	}
	if p := e.pushes(1); len(p) != 1 || p[0].n.EventID != "evt_pending1" {
		t.Fatalf("expected resumed push, got %+v", p)
	}
	var pending int
	if err := e.server.DB.QueryRow(`SELECT delivery_pending FROM events WHERE id = 'evt_pending1'`).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("delivery_pending = %d err=%v, want 0", pending, err)
	}
}

// The documented v1.3 rollback SQL removes every timed silence (expired or
// active, since v1.3 ignores expires_at) and every v2-only silence row while
// keeping permanent v1.3-compatible silences intact.
func TestMigrate0004RollbackSilenceCleanup(t *testing.T) {
	e := newEnv(t)
	now := time.Now().UTC()
	past := now.Add(-1 * time.Hour).Format(time.RFC3339Nano)
	future := now.Add(1 * time.Hour).Format(time.RFC3339Nano)
	created := now.Format(time.RFC3339Nano)

	rows := []struct {
		id, field, val, mode string
		expires              any
	}{
		{"sil_keep_perm", "fingerprint", "fp1", "exact", nil},
		{"sil_drop_active_timed", "title", "Disk full", "exact", future},
		{"sil_drop_expired", "fingerprint", "fp2", "exact", past},
		{"sil_drop_v2field", "tag", "env=staging", "exact", nil},
		{"sil_drop_contains", "title", "warn", "contains", nil},
	}
	for _, r := range rows {
		if _, err := e.server.DB.Exec(`INSERT INTO silences (id, field, value, match_mode, note, created_at, expires_at) VALUES (?,?,?,?, '', ?, ?)`,
			r.id, r.field, r.val, r.mode, created, r.expires); err != nil {
			t.Fatal(err)
		}
	}

	// Exact SQL from README "Upgrading from v1.3 and rollback".
	if _, err := e.server.DB.Exec(`DELETE FROM silences
		WHERE expires_at IS NOT NULL
		   OR field NOT IN ('fingerprint', 'title', 'source')
		   OR match_mode <> 'exact'`); err != nil {
		t.Fatal(err)
	}

	got := map[string]bool{}
	q, err := e.server.DB.Query(`SELECT id FROM silences`)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	for q.Next() {
		var id string
		_ = q.Scan(&id)
		got[id] = true
	}
	if len(got) != 1 || !got["sil_keep_perm"] {
		t.Fatalf("remaining silences = %v, want sil_keep_perm only", got)
	}
}
