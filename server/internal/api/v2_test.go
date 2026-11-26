package api

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chrisgreg/boop/server/internal/broker"
)

// testClock is a settable clock for Server.Clock.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

func (e *env) useClock(t time.Time) *testClock {
	c := &testClock{t: t}
	e.server.Clock = c.Now
	return c
}

// startDispatcher runs the async push worker for the rest of the test.
func (e *env) startDispatcher() {
	ctx, cancel := context.WithCancel(context.Background())
	e.server.Dispatcher.Start(ctx)
	e.t.Cleanup(func() { cancel(); e.server.Dispatcher.Wait() })
}

// pushes waits until at least want pushes were sent (or 2s pass), then lets
// stragglers arrive and returns the total.
func (e *env) pushes(want int) []sentPush {
	e.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(e.sender.snapshot()) < want && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	return e.sender.snapshot()
}

// phone pairs a device with a push token and returns its credential.
func (e *env) phone() string {
	e.t.Helper()
	_, cred := e.pairDevice("phone")
	if r := e.do("POST", "/api/v1/devices", cred, map[string]string{"device_token": "tok-" + cred[len(cred)-6:]}); r.status != 200 {
		e.t.Fatalf("register: %d %s", r.status, r.raw)
	}
	return cred
}

func (e *env) event(key string, body map[string]any) resp {
	e.t.Helper()
	r := e.do("POST", "/api/v1/events", key, body)
	if r.status != 201 && r.status != 200 {
		e.t.Fatalf("post event: %d %s", r.status, r.raw)
	}
	return r
}

func TestIngestDeduplicatesExternalID(t *testing.T) {
	e := newEnv(t)
	e.startDispatcher()
	_, key := e.createProject("Uini")
	e.phone()
	r1 := e.event(key, map[string]any{"title": "Job done", "external_id": "job-1", "dedupe": true})
	if r1.status != 201 || r1.body["deduplicated"] != false || r1.body["id"] == nil || r1.body["created_at"] == nil || r1.body["title"] != "Job done" {
		t.Fatalf("first: %d %s", r1.status, r1.raw)
	}
	r2 := e.event(key, map[string]any{"title": "Job done (retry)", "external_id": "job-1", "dedupe": true})
	if r2.status != 200 || r2.body["deduplicated"] != true || r2.body["id"] != r1.body["id"] || r2.body["title"] != "Job done" {
		t.Fatalf("repeat: %d %s", r2.status, r2.raw)
	}
	// Concurrent retries: exactly one more stored event.
	var wg sync.WaitGroup
	var mu sync.Mutex
	statuses := map[int]int{}
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := e.do("POST", "/api/v1/events", key, map[string]any{"title": "Race", "external_id": "job-2", "dedupe": true})
			mu.Lock()
			statuses[r.status]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if statuses[201] != 1 || statuses[200] != 9 {
		t.Fatalf("concurrent statuses = %v", statuses)
	}
	if sent := e.pushes(3); len(sent) != 2 {
		t.Fatalf("pushes = %d, want 2 (one per distinct external_id)", len(sent))
	}
	if r := e.do("GET", "/api/v1/events?limit=50", "", nil); len(r.body["events"].([]any)) != 2 {
		t.Errorf("stored events: %s", r.raw)
	}
}

func TestIngestCooldown(t *testing.T) {
	e := newEnv(t)
	e.startDispatcher()
	clock := e.useClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC))
	_, key := e.createProject("Uini")
	e.phone()
	if r := e.do("PATCH", "/api/v1/preferences", "", map[string]any{"default_cooldown_seconds": 600}); r.status != 200 {
		t.Fatalf("prefs: %d %s", r.status, r.raw)
	}
	ev := map[string]any{"title": "DB timeout", "level": "error", "fingerprint": "db-timeout"}
	e.event(key, ev)
	clock.Set(clock.Now().Add(time.Minute))
	r := e.event(key, ev)
	if r.body["suppressed_reason"] != "cooldown" {
		t.Errorf("repeat within cooldown: %s", r.raw)
	}
	clock.Set(clock.Now().Add(time.Minute))
	crit := map[string]any{"title": "DB down", "level": "critical", "fingerprint": "db-timeout"}
	if r := e.event(key, crit); r.body["suppressed_reason"] != nil {
		t.Errorf("critical escalation suppressed: %s", r.raw)
	}
	clock.Set(clock.Now().Add(11 * time.Minute))
	if r := e.event(key, ev); r.body["suppressed_reason"] != nil {
		t.Errorf("after window: %s", r.raw)
	}
	if sent := e.pushes(3); len(sent) != 3 {
		t.Fatalf("pushes = %d, want 3", len(sent))
	}
	// The stored event remembers why.
	if r := e.do("GET", "/api/v1/events?fingerprint=db-timeout&limit=10", "", nil); !strings.Contains(string(r.raw), `"suppressed_reason":"cooldown"`) {
		t.Errorf("listing: %s", r.raw)
	}
}

func TestIngestQuietHoursAndProjectGates(t *testing.T) {
	e := newEnv(t)
	e.startDispatcher()
	// 23:30 in London (GMT in November).
	e.useClock(time.Date(2026, 11, 26, 23, 30, 0, 0, time.UTC))
	pid, key := e.createProject("Uini")
	e.phone()
	r := e.do("PATCH", "/api/v1/preferences", "", map[string]any{"quiet_hours": map[string]any{"enabled": true, "start": "23:00", "end": "07:00", "timezone": "Europe/London", "bypass_level": "critical"}})
	if r.status != 200 {
		t.Fatalf("prefs: %d %s", r.status, r.raw)
	}
	if r := e.event(key, map[string]any{"title": "nightly", "level": "error"}); r.body["suppressed_reason"] != "quiet_hours" {
		t.Errorf("quiet: %s", r.raw)
	}
	if r := e.event(key, map[string]any{"title": "fire", "level": "critical"}); r.body["suppressed_reason"] != nil {
		t.Errorf("critical bypass: %s", r.raw)
	}
	e.do("PATCH", "/api/v1/preferences", "", map[string]any{"quiet_hours": map[string]any{"enabled": false, "start": "23:00", "end": "07:00", "timezone": "UTC"}})
	e.do("PATCH", "/api/v1/projects/"+pid, "", map[string]any{"min_level": "warning"})
	if r := e.event(key, map[string]any{"title": "fyi"}); r.body["suppressed_reason"] != "below_min_level" {
		t.Errorf("min level: %s", r.raw)
	}
	e.do("PATCH", "/api/v1/projects/"+pid, "", map[string]any{"notify": false})
	if r := e.event(key, map[string]any{"title": "x", "level": "critical"}); r.body["suppressed_reason"] != "project_disabled" {
		t.Errorf("disabled: %s", r.raw)
	}
	if sent := e.pushes(1); len(sent) != 1 {
		t.Fatalf("pushes = %d, want 1", len(sent))
	}
}

func TestTimedSilenceFromPhone(t *testing.T) {
	e := newEnv(t)
	e.startDispatcher()
	clock := e.useClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC))
	pid, key := e.createProject("Uini")
	cred := e.phone()
	r := e.do("POST", "/api/v1/silences", cred, map[string]any{"project_id": pid, "field": "tag", "value": "env=stag", "match_mode": "contains", "duration_seconds": 3600})
	if r.status != 201 || r.body["expires_at"] != "2026-11-26T13:00:00.000000000Z" || r.body["active"] != true {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	silID := r.body["id"].(string)
	ev := map[string]any{"title": "deploy", "tags": map[string]string{"env": "staging"}}
	r = e.event(key, ev)
	if r.body["silenced"] != true || r.body["silence_id"] != silID || r.body["suppressed_reason"] != "silence" {
		t.Fatalf("silenced: %s", r.raw)
	}
	if r := e.event(key, map[string]any{"title": "deploy", "tags": map[string]string{"env": "production"}}); r.body["silenced"] != false {
		t.Errorf("non-matching tag silenced: %s", r.raw)
	}
	clock.Set(clock.Now().Add(61 * time.Minute))
	if r := e.event(key, ev); r.body["silenced"] != false {
		t.Errorf("expired silence still applied: %s", r.raw)
	}
	// Expired rules are hidden unless asked for.
	if r := e.do("GET", "/api/v1/silences", cred, nil); len(r.body["silences"].([]any)) != 0 {
		t.Errorf("expired rule listed: %s", r.raw)
	}
	r = e.do("GET", "/api/v1/silences?include_expired=true", cred, nil)
	if l := r.body["silences"].([]any); len(l) != 1 || l[0].(map[string]any)["active"] != false {
		t.Errorf("include_expired: %s", r.raw)
	}
	if r := e.do("DELETE", "/api/v1/silences/"+silID, cred, nil); r.status != 204 {
		t.Errorf("delete from phone: %d", r.status)
	}
	if sent := e.pushes(2); len(sent) != 2 {
		t.Fatalf("pushes = %d, want 2", len(sent))
	}
}

func TestReadStateEndpoints(t *testing.T) {
	e := newEnv(t)
	pid, key := e.createProject("Uini")
	_, key2 := e.createProject("Other")
	cred := e.phone()
	a := e.event(key, map[string]any{"title": "Deploy ok", "type": "deploy", "tags": map[string]string{"env": "prod"}}).body["id"].(string)
	e.event(key, map[string]any{"title": "Deploy failed", "type": "deploy", "level": "error", "data": map[string]any{"tags": map[string]any{"env": "staging", "build": 42}}})
	e.event(key2, map[string]any{"title": "Signup", "type": "user.signup"})

	r := e.do("GET", "/api/v1/events/unread-count", cred, nil)
	if r.status != 200 || r.body["unread_count"] != float64(3) || r.body["by_project"].(map[string]any)[pid] != float64(2) {
		t.Fatalf("unread-count: %d %s", r.status, r.raw)
	}
	r = e.do("POST", "/api/v1/events/"+a+"/read", cred, nil)
	if r.status != 200 || r.body["unread_count"] != float64(2) || r.body["event"].(map[string]any)["read"] != true {
		t.Fatalf("read: %d %s", r.status, r.raw)
	}
	if r := e.do("GET", "/api/v1/events?unread=true", "", nil); len(r.body["events"].([]any)) != 2 || r.body["unread_count"] != float64(2) {
		t.Errorf("unread filter: %s", r.raw)
	}
	if r := e.do("GET", "/api/v1/events?unread=false", "", nil); len(r.body["events"].([]any)) != 1 {
		t.Errorf("read filter: %s", r.raw)
	}
	if r := e.do("GET", "/api/v1/events?type=deploy", "", nil); len(r.body["events"].([]any)) != 2 {
		t.Errorf("type filter: %s", r.raw)
	}
	if r := e.do("GET", "/api/v1/events?tag=env=staging&tag=build=42", "", nil); len(r.body["events"].([]any)) != 1 {
		t.Errorf("tag filter (data.tags extracted): %s", r.raw)
	}
	if r := e.do("GET", "/api/v1/events?tag=env", "", nil); len(r.body["events"].([]any)) != 2 {
		t.Errorf("tag key filter: %s", r.raw)
	}
	if r := e.do("GET", "/api/v1/events?tag==x", "", nil); r.status != 422 {
		t.Errorf("bad tag filter: %d", r.status)
	}
	if r := e.do("GET", "/api/v1/events?q=signup", "", nil); len(r.body["events"].([]any)) != 1 {
		t.Errorf("q: %s", r.raw)
	}
	r = e.do("POST", "/api/v1/events/"+a+"/unread", cred, nil)
	if r.status != 200 || r.body["unread_count"] != float64(3) || r.body["event"].(map[string]any)["read"] != false {
		t.Fatalf("unread: %d %s", r.status, r.raw)
	}
	r = e.do("POST", "/api/v1/events/read-all", cred, map[string]any{"project_id": pid, "level": "error"})
	if r.status != 200 || r.body["updated"] != float64(1) || r.body["unread_count"] != float64(2) {
		t.Fatalf("read-all scoped: %d %s", r.status, r.raw)
	}
	r = e.do("POST", "/api/v1/events/read-all", cred, nil) // empty body = everything
	if r.status != 200 || r.body["updated"] != float64(2) || r.body["unread_count"] != float64(0) {
		t.Fatalf("read-all: %d %s", r.status, r.raw)
	}
	if r := e.do("POST", "/api/v1/events/evt_nope/read", cred, nil); r.status != 404 {
		t.Errorf("unknown event: %d", r.status)
	}
	if r := e.do("POST", "/api/v1/events/read-all", cred, map[string]any{"level": "loud"}); r.status != 422 {
		t.Errorf("bad level: %d", r.status)
	}
}

func TestPushPayloadCustomisation(t *testing.T) {
	e := newEnv(t)
	e.startDispatcher()
	pid, key := e.createProject("Uini")
	e.phone()
	r := e.do("PATCH", "/api/v1/projects/"+pid, "", map[string]any{"color": "#AABBCC", "tags": []string{"web", " web ", "prod"}, "interruption_level": "passive"})
	if r.status != 200 || r.body["color"] != "#aabbcc" || len(r.body["tags"].([]any)) != 2 || r.body["push_sound"] != "default" {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	for _, bad := range []map[string]any{{"color": "red"}, {"push_sound": "trumpet"}, {"interruption_level": "critical"}, {"cooldown_seconds": 86401}, {"tags": []string{strings.Repeat("x", 41)}}} {
		if r := e.do("PATCH", "/api/v1/projects/"+pid, "", bad); r.status != 422 {
			t.Errorf("patch %v: %d", bad, r.status)
		}
	}
	e.do("PATCH", "/api/v1/preferences", "", map[string]any{"level_push_config": map[string]any{"error": map[string]string{"sound": "bell", "interruption_level": "time-sensitive"}}})
	e.event(key, map[string]any{"title": "boom", "level": "error", "tags": map[string]string{"env": "prod"}})
	sent := e.pushes(1)
	if len(sent) != 1 {
		t.Fatalf("pushes = %d", len(sent))
	}
	n := sent[0].n
	if n.Sound != "bell" || n.InterruptionLevel != "passive" || n.ThreadID != pid || n.Badge == nil || *n.Badge != 1 ||
		n.Level != "error" || n.ProjectName != "Uini" || n.ProjectColor != "#aabbcc" || n.Tags["env"] != "prod" {
		t.Errorf("notification = %+v", n)
	}
}

func TestPreferencesAndSettings(t *testing.T) {
	e := newEnv(t)
	cred := e.phone()
	r := e.do("GET", "/api/v1/preferences", cred, nil)
	if r.status != 200 || r.body["quiet_hours"].(map[string]any)["bypass_level"] != "critical" || r.body["default_cooldown_seconds"] != float64(0) {
		t.Fatalf("get: %d %s", r.status, r.raw)
	}
	r = e.do("PATCH", "/api/v1/preferences", cred, map[string]any{"custom_level_colors": map[string]any{"error": map[string]string{"fill": "#ffeeee"}}, "default_cooldown_seconds": 60})
	if r.status != 200 || r.body["default_cooldown_seconds"] != float64(60) {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if r := e.do("PATCH", "/api/v1/preferences", cred, map[string]any{"quiet_hours": map[string]any{"start": "22:00", "end": "07:00", "timezone": "Not/AZone"}}); r.status != 422 {
		t.Errorf("bad tz: %d %s", r.status, r.raw)
	}
	// The admin settings include the preferences, and a bad preference
	// rejects the whole PATCH without a partial write.
	r = e.do("GET", "/api/v1/settings", "", nil)
	if r.body["default_cooldown_seconds"] != float64(60) || r.body["retention_days"] == nil || r.body["custom_level_colors"].(map[string]any)["error"] == nil {
		t.Fatalf("settings: %s", r.raw)
	}
	if r := e.do("PATCH", "/api/v1/settings", "", map[string]any{"retention_days": 7, "default_cooldown_seconds": -5}); r.status != 422 {
		t.Fatalf("bad settings patch: %d", r.status)
	}
	if r := e.do("GET", "/api/v1/settings", "", nil); r.body["retention_days"] != float64(30) {
		t.Errorf("partial write: %s", r.raw)
	}
	if r := e.do("PATCH", "/api/v1/settings", "", map[string]any{"retention_days": 7, "default_cooldown_seconds": 120}); r.status != 200 || r.body["default_cooldown_seconds"] != float64(120) || r.body["retention_days"] != float64(7) {
		t.Errorf("settings patch: %d %s", r.status, r.raw)
	}
}

func TestTagStylesAndTags(t *testing.T) {
	e := newEnv(t)
	_, key := e.createProject("Uini")
	cred := e.phone()
	e.event(key, map[string]any{"title": "a", "tags": map[string]string{"env": "prod"}})
	e.event(key, map[string]any{"title": "b", "tags": map[string]string{"env": "prod", "region": "eu"}})
	r := e.do("GET", "/api/v1/tags", cred, nil)
	tags := r.body["tags"].([]any)
	if r.status != 200 || len(tags) != 2 || tags[0].(map[string]any)["key"] != "env" || tags[0].(map[string]any)["count"] != float64(2) {
		t.Fatalf("tags: %d %s", r.status, r.raw)
	}
	r = e.do("PUT", "/api/v1/tag-styles", cred, map[string]any{"tag_key": "env", "tag_value": "prod", "color": "#FF0000", "label": "Prod"})
	if r.status != 201 || r.body["color"] != "#ff0000" {
		t.Fatalf("create style: %d %s", r.status, r.raw)
	}
	id := r.body["id"].(string)
	if r := e.do("PUT", "/api/v1/tag-styles", "", map[string]any{"tag_key": "env", "tag_value": "prod", "color": "#00ff00"}); r.status != 200 || r.body["id"] != id {
		t.Errorf("update style: %d %s", r.status, r.raw)
	}
	if r := e.do("PUT", "/api/v1/tag-styles", cred, map[string]any{"tag_key": "env", "color": "green"}); r.status != 422 {
		t.Errorf("bad colour: %d", r.status)
	}
	if r := e.do("GET", "/api/v1/tag-styles", cred, nil); len(r.body["tag_styles"].([]any)) != 1 {
		t.Errorf("list: %s", r.raw)
	}
	if r := e.do("DELETE", "/api/v1/tag-styles/"+id, cred, nil); r.status != 204 {
		t.Errorf("delete: %d", r.status)
	}
	if r := e.do("DELETE", "/api/v1/tag-styles/"+id, cred, nil); r.status != 404 {
		t.Errorf("delete again: %d", r.status)
	}
}

func TestDeviceAuthBoundaries(t *testing.T) {
	e := newEnv(t)
	pid, key := e.createProject("Uini")
	cred := e.phone()
	evID := e.event(key, map[string]any{"title": "x"}).body["id"].(string)
	allowed := []struct{ method, path string }{
		{"GET", "/api/v1/projects"},
		{"GET", "/api/v1/projects/" + pid},
		{"GET", "/api/v1/silences"},
		{"GET", "/api/v1/preferences"},
		{"GET", "/api/v1/tag-styles"},
		{"GET", "/api/v1/tags"},
		{"GET", "/api/v1/events/unread-count"},
		{"POST", "/api/v1/events/" + evID + "/read"},
		{"POST", "/api/v1/events/" + evID + "/unread"},
		{"POST", "/api/v1/events/read-all"},
	}
	for _, a := range allowed {
		if r := e.do(a.method, a.path, cred, nil); r.status != 200 {
			t.Errorf("device %s %s: %d %s", a.method, a.path, r.status, r.raw)
		}
	}
	if r := e.do("PATCH", "/api/v1/projects/"+pid, cred, map[string]any{"color": "#123456"}); r.status != 200 {
		t.Errorf("device patch project: %d", r.status)
	}
	r := e.do("POST", "/api/v1/silences", cred, map[string]any{"field": "all", "duration_seconds": 60})
	if r.status != 201 {
		t.Fatalf("device create silence: %d %s", r.status, r.raw)
	}
	if r := e.do("GET", "/api/v1/silences/"+r.body["id"].(string), cred, nil); r.status != 200 {
		t.Errorf("device get silence: %d", r.status)
	}
	if r := e.do("POST", "/api/v1/events/"+evID+"/unsilence", cred, nil); r.status != 422 {
		t.Errorf("device unsilence (not silenced): %d", r.status)
	}
	if r := e.do("PATCH", "/api/v1/preferences", cred, map[string]any{"default_cooldown_seconds": 5}); r.status != 200 {
		t.Errorf("device patch prefs: %d", r.status)
	}
	denied := []struct{ method, path string }{
		{"POST", "/api/v1/projects"},
		{"DELETE", "/api/v1/projects/" + pid},
		{"POST", "/api/v1/projects/" + pid + "/rotate-key"},
		{"GET", "/api/v1/devices"},
		{"POST", "/api/v1/pairing"},
		{"GET", "/api/v1/settings"},
		{"PATCH", "/api/v1/settings"},
		{"GET", "/api/v1/status"},
	}
	for _, d := range denied {
		if r := e.do(d.method, d.path, cred, map[string]any{"name": "x"}); r.status != 403 {
			t.Errorf("device %s %s: %d (want 403)", d.method, d.path, r.status)
		}
	}
	// Project keys get nothing on reader endpoints; bad credentials are 401.
	for _, c := range []string{key, "boop_dev_bogus"} {
		if r := e.do("GET", "/api/v1/preferences", c, nil); r.status != 401 {
			t.Errorf("%s on preferences: %d", c[:9], r.status)
		}
	}
}

// readSSE reads frames from an SSE body and sends each "event: x" type (and
// ":"-comments as "#comment") on a channel.
func readSSE(body *bufio.Reader) <-chan string {
	out := make(chan string, 64)
	go func() {
		defer close(out)
		for {
			line, err := body.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\n")
			switch {
			case strings.HasPrefix(line, "event: "):
				out <- strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, ":"):
				out <- "#" + strings.TrimSpace(strings.TrimPrefix(line, ":"))
			case strings.HasPrefix(line, "data: "):
				out <- "data " + strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return out
}

func waitFor(t *testing.T, ch <-chan string, want string, within time.Duration) string {
	t.Helper()
	deadline := time.After(within)
	for {
		select {
		case got, ok := <-ch:
			if !ok {
				t.Fatalf("stream closed while waiting for %q", want)
			}
			if strings.HasPrefix(got, want) {
				return got
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %q", want)
		}
	}
}

func TestEventStream(t *testing.T) {
	e := newEnv(t)
	// A real server with short timeouts proves the stream outlives them.
	e.srv.Close()
	srv := httptest.NewUnstartedServer(e.server.Handler())
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Config.ReadTimeout = 300 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)
	e.srv = srv
	e.server.SSEKeepalive = 100 * time.Millisecond

	_, key := e.createProject("Uini")
	cred := e.phone()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/v1/events/stream", nil)
	req.Header.Set("Authorization", "Bearer "+cred)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" || res.Header.Get("X-Accel-Buffering") != "no" || res.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("stream: %d %v", res.StatusCode, res.Header)
	}
	frames := readSSE(bufio.NewReader(res.Body))
	waitFor(t, frames, "#connected", time.Second)
	// Outlive the 300ms Read/WriteTimeout.
	time.Sleep(700 * time.Millisecond)
	waitFor(t, frames, "#keepalive", time.Second)

	id := e.event(key, map[string]any{"title": "live"}).body["id"].(string)
	waitFor(t, frames, broker.EventCreated, time.Second)
	if data := waitFor(t, frames, "data ", time.Second); !strings.Contains(data, id) || !strings.Contains(data, `"unread_count":1`) {
		t.Errorf("event.created data = %s", data)
	}
	e.do("POST", "/api/v1/events/"+id+"/read", cred, nil)
	waitFor(t, frames, broker.EventUpdated, time.Second)
	e.do("POST", "/api/v1/events/read-all", cred, nil)
	waitFor(t, frames, broker.EventsReadAll, time.Second)
	e.do("POST", "/api/v1/silences", cred, map[string]any{"field": "all"})
	waitFor(t, frames, broker.SilenceChanged, time.Second)
	e.do("PATCH", "/api/v1/preferences", cred, map[string]any{"default_cooldown_seconds": 1})
	waitFor(t, frames, broker.PreferencesChanged, time.Second)

	if e.server.Broker.Subscribers() != 1 {
		t.Fatalf("subscribers = %d", e.server.Broker.Subscribers())
	}
	cancel()
	deadline := time.Now().Add(2 * time.Second)
	for e.server.Broker.Subscribers() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := e.server.Broker.Subscribers(); n != 0 {
		t.Fatalf("subscriber not released after client cancel: %d", n)
	}
}

func TestEventStreamCapAndAuth(t *testing.T) {
	e := newEnv(t)
	e.server.Broker = broker.New(1)
	e.srv.Close()
	e.srv = httptest.NewServer(e.server.Handler())
	t.Cleanup(e.srv.Close)
	_, key := e.createProject("Uini")
	if r := e.do("GET", "/api/v1/events/stream", key, nil); r.status != 401 {
		t.Errorf("project key on stream: %d", r.status)
	}
	_, cancel, _ := e.server.Broker.Subscribe() // take the only slot
	defer cancel()
	if r := e.do("GET", "/api/v1/events/stream", "", nil); r.status != 503 || r.body["error"] != "too_many_streams" {
		t.Errorf("over cap: %d %s", r.status, r.raw)
	}
}
