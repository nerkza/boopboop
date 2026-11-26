package events

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chrisgreg/boop/server/internal/database"
	"github.com/chrisgreg/boop/server/internal/events/redact"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "boop.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, id := range []string{"prj_a", "prj_b"} {
		if _, err := db.Exec(`INSERT INTO projects (id, name, slug, api_key_hash, color, created_at, updated_at) VALUES (?, ?, ?, ?, '#112233', '', '')`, id, id, id+"-slug", "h"+id); err != nil {
			t.Fatal(err)
		}
	}
	return New(db)
}

func TestTagExtractionAndRedaction(t *testing.T) {
	st := newStore(t)
	r := redact.New("tenant")
	e, err := st.Create(context.Background(), "prj_a", Input{
		Title: "x",
		Tags:  map[string]string{" env ": "production", "release": "v2"},
		Data: json.RawMessage(`{"tags": {"release": "v1", "region": "eu", "attempt": 3, "ok": true, "nested": {"a": 1}, "nil": null,
			"token": "abc", "tenant": "acme", "bad=key": "x"}, "other": 1}`),
	}, r)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"env": "production", "release": "v2", "region": "eu", "attempt": "3", "ok": "true", "token": redact.Placeholder, "tenant": redact.Placeholder}
	if len(e.Tags) != len(want) {
		t.Fatalf("tags = %v", e.Tags)
	}
	for k, v := range want {
		if e.Tags[k] != v {
			t.Errorf("tag %s = %q want %q", k, e.Tags[k], v)
		}
	}
	if e.ProjectColor != "#112233" || e.Read || e.ReadAt != "" {
		t.Errorf("event = %+v", e)
	}
	// Explicit tags are validated strictly.
	if _, err := st.Create(context.Background(), "prj_a", Input{Title: "x", Tags: map[string]string{"a=b": "c"}}, r); err == nil {
		t.Error("tag key with = accepted")
	}
	many := map[string]string{}
	for i := 0; i <= MaxTags; i++ {
		many[string(rune('a'+i%26))+string(rune('a'+i/26))] = "v"
	}
	if _, err := st.Create(context.Background(), "prj_a", Input{Title: "x", Tags: many}, r); err == nil {
		t.Error("too many tags accepted")
	}
}

func TestCreateOrGetDeduplicates(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	r := redact.New()
	first, dup, err := st.CreateOrGet(ctx, "prj_a", Input{Title: "one", ExternalID: "job-1", DedupeKey: "ext:job-1"}, r)
	if err != nil || dup {
		t.Fatalf("first: %v %v", dup, err)
	}
	if pending, err := st.IsPending(ctx, first.ID); err != nil || !pending {
		t.Fatalf("new event must be stored with delivery_pending = 1: %v %v", pending, err)
	}
	again, dup, err := st.CreateOrGet(ctx, "prj_a", Input{Title: "changed title", ExternalID: "job-1", DedupeKey: "ext:job-1"}, r)
	if err != nil || !dup || again.ID != first.ID || again.Title != "one" {
		t.Fatalf("repeat: dup=%v id=%s title=%q err=%v", dup, again.ID, again.Title, err)
	}
	// Same external_id in another project is a different event.
	other, dup, err := st.CreateOrGet(ctx, "prj_b", Input{Title: "one", ExternalID: "job-1", DedupeKey: "ext:job-1"}, r)
	if err != nil || dup || other.ID == first.ID {
		t.Fatalf("other project: %v %v", dup, err)
	}
	// Concurrent repeats store exactly one row.
	var wg sync.WaitGroup
	var mu sync.Mutex
	created := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, dup, err := st.CreateOrGet(ctx, "prj_a", Input{Title: "race", ExternalID: "job-2", DedupeKey: "ext:job-2"}, r)
			if err != nil {
				t.Error(err)
				return
			}
			if !dup {
				mu.Lock()
				created++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM events WHERE external_id = 'job-2'`).Scan(&n); err != nil || n != 1 || created != 1 {
		t.Fatalf("concurrent: rows=%d created=%d err=%v", n, created, err)
	}
}

// A bare external_id is a reference only: without a DedupeKey every call
// stores a new event (v1.3 senders reuse external_id and expect a new event).
func TestCreateOrGetWithoutDedupeKeyAlwaysInserts(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	r := redact.New()
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		e, dup, err := st.CreateOrGet(ctx, "prj_a", Input{Title: "deploy", ExternalID: "build-7"}, r)
		if err != nil || dup || seen[e.ID] {
			t.Fatalf("call %d: dup=%v id=%s err=%v", i, dup, e.ID, err)
		}
		seen[e.ID] = true
	}
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM event_dedupe`).Scan(&n); err != nil || n != 0 {
		t.Errorf("dedupe rows = %d, want 0", n)
	}
	if _, err := st.Create(ctx, "prj_a", Input{Title: "x", DedupeKey: strings.Repeat("k", MaxDedupeKey+1)}, r); err == nil {
		t.Error("oversized dedupe key accepted")
	}
}

func TestFiltersTypeTagsUnreadQuery(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	r := redact.New()
	mk := func(in Input) Event {
		t.Helper()
		e, err := st.Create(ctx, "prj_a", in, r)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	a := mk(Input{Title: "Deploy ok", Type: "deploy", Tags: map[string]string{"env": "prod", "team": "core"}})
	b := mk(Input{Title: "Deploy failed", Type: "deploy", Tags: map[string]string{"env": "staging"}})
	c := mk(Input{Title: "Signup", Type: "user.signup", Tags: map[string]string{"plan": "Enterprise"}})
	ids := func(f Filter) []string {
		t.Helper()
		p, err := st.List(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range p.Events {
			out = append(out, e.ID)
		}
		return out
	}
	eq := func(name string, got []string, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Errorf("%s: got %v want %v", name, got, want)
			return
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s: got %v want %v", name, got, want)
				return
			}
		}
	}
	eq("type", ids(Filter{Type: "deploy"}), b.ID, a.ID)
	eq("tag key=value", ids(Filter{Tags: []string{"env=prod"}}), a.ID)
	eq("tag key", ids(Filter{Tags: []string{"env"}}), b.ID, a.ID)
	eq("two tags AND", ids(Filter{Tags: []string{"env=prod", "team"}}), a.ID)
	eq("tag miss", ids(Filter{Tags: []string{"env=dev"}}))
	eq("query matches tags", ids(Filter{Query: "enterprise"}), c.ID)
	eq("query matches type", ids(Filter{Query: "SIGNUP"}), c.ID)

	if _, err := st.MarkRead(ctx, a.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	unread, read := true, false
	eq("unread", ids(Filter{Unread: &unread}), c.ID, b.ID)
	eq("read", ids(Filter{Unread: &read}), a.ID)
}

func TestReadState(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	r := redact.New()
	var evs []Event
	for i, p := range []string{"prj_a", "prj_a", "prj_b", "prj_a"} {
		lvl := "info"
		if i == 1 {
			lvl = "error"
		}
		e, err := st.Create(ctx, p, Input{Title: "e", Level: lvl}, r)
		if err != nil {
			t.Fatal(err)
		}
		evs = append(evs, e)
		time.Sleep(time.Millisecond) // distinct created_at
	}
	total, by, err := st.UnreadCount(ctx)
	if err != nil || total != 4 || by["prj_a"] != 3 || by["prj_b"] != 1 {
		t.Fatalf("unread = %d %v %v", total, by, err)
	}
	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e, err := st.MarkRead(ctx, evs[0].ID, t1)
	if err != nil || !e.Read || e.ReadAt != "2026-01-01T00:00:00.000000000Z" {
		t.Fatalf("mark read: %+v %v", e, err)
	}
	// Marking again keeps the first read time.
	if e, _ = st.MarkRead(ctx, evs[0].ID, t1.Add(time.Hour)); e.ReadAt != "2026-01-01T00:00:00.000000000Z" {
		t.Errorf("read_at moved: %s", e.ReadAt)
	}
	if e, err = st.MarkUnread(ctx, evs[0].ID); err != nil || e.Read || e.ReadAt != "" {
		t.Fatalf("mark unread: %+v %v", e, err)
	}
	if _, err := st.MarkRead(ctx, "evt_nope", t1); err != ErrNotFound {
		t.Errorf("unknown id: %v", err)
	}
	// read-all scoped by project slug and level.
	if n, err := st.ReadAll(ctx, ReadAllFilter{ProjectID: "prj_a-slug", Level: "error"}, t1); err != nil || n != 1 {
		t.Fatalf("read-all level: %d %v", n, err)
	}
	// read-all with an event-id cursor covers that event and older ones.
	if n, err := st.ReadAll(ctx, ReadAllFilter{Before: evs[2].ID}, t1); err != nil || n != 2 {
		t.Fatalf("read-all before id: %d %v", n, err)
	}
	if n, err := st.ReadAll(ctx, ReadAllFilter{Before: "not-a-time-or-id"}, t1); err == nil {
		t.Fatalf("bad before accepted: %d", n)
	}
	if n, err := st.ReadAll(ctx, ReadAllFilter{}, t1); err != nil || n != 1 {
		t.Fatalf("read-all rest: %d %v", n, err)
	}
	if total, _, _ := st.UnreadCount(ctx); total != 0 {
		t.Errorf("unread after read-all = %d", total)
	}
}

func TestRecentTags(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	for _, env := range []string{"prod", "prod", "staging"} {
		if _, err := st.Create(ctx, "prj_a", Input{Title: "x", Tags: map[string]string{"env": env, "n": "1"}}, redact.New()); err != nil {
			t.Fatal(err)
		}
	}
	tags, err := st.RecentTags(ctx, 500, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 3 || tags[0] != (TagCount{"n", "1", 3}) || tags[1] != (TagCount{"env", "prod", 2}) || tags[2] != (TagCount{"env", "staging", 1}) {
		t.Fatalf("tags = %+v", tags)
	}
	if tags, _ := st.RecentTags(ctx, 1, 200); len(tags) != 2 {
		t.Errorf("scan window ignored: %+v", tags)
	}
	if tags, _ := st.RecentTags(ctx, 500, 1); len(tags) != 1 {
		t.Errorf("max ignored: %+v", tags)
	}
}
