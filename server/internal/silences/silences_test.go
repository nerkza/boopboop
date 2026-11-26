package silences

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/chrisgreg/boop/server/internal/database"
)

var t0 = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

func newStore(t *testing.T) *Store {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "boop.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, id := range []string{"prj_a", "prj_b"} {
		if _, err := db.Exec(`INSERT INTO projects (id, name, slug, api_key_hash, created_at, updated_at) VALUES (?, ?, ?, ?, '', '')`, id, id, id, "h"+id); err != nil {
			t.Fatal(err)
		}
	}
	return New(db)
}

func mustCreate(t *testing.T, st *Store, in Input, now time.Time) Silence {
	t.Helper()
	s, err := st.CreateAt(context.Background(), in, now)
	if err != nil {
		t.Fatalf("create %+v: %v", in, err)
	}
	return s
}

func TestCreateValidation(t *testing.T) {
	st := newStore(t)
	for name, in := range map[string]Input{
		"bad field":          {Field: "body", Value: "x"},
		"bad mode":           {Field: "title", Value: "x", MatchMode: "regex"},
		"empty value":        {Field: "title"},
		"bad level":          {Field: "level", Value: "loud"},
		"all with value":     {Field: "all", Value: "abc"},
		"tag without key":    {Field: "tag", Value: "=prod"},
		"past expiry":        {Field: "title", Value: "x", ExpiresAt: t0.Add(-time.Minute).Format(time.RFC3339)},
		"bad expiry":         {Field: "title", Value: "x", ExpiresAt: "tomorrow"},
		"both expiry kinds":  {Field: "title", Value: "x", ExpiresAt: t0.Add(time.Hour).Format(time.RFC3339), DurationSeconds: 60},
		"negative duration":  {Field: "title", Value: "x", DurationSeconds: -1},
		"unknown project":    {ProjectID: "prj_zzz", Field: "title", Value: "x"},
		"over-long duration": {Field: "title", Value: "x", DurationSeconds: MaxDurationSeconds + 1},
	} {
		if _, err := st.CreateAt(context.Background(), in, t0); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// Normalisation.
	all := mustCreate(t, st, Input{Field: "ALL", MatchMode: "contains"}, t0)
	if all.Value != "*" || all.MatchMode != ModeExact || !all.Active || all.ExpiresAt != "" {
		t.Errorf("all rule = %+v", all)
	}
	lvl := mustCreate(t, st, Input{Field: "level", Value: "Warning", MatchMode: "contains"}, t0)
	if lvl.Value != "warning" || lvl.MatchMode != ModeExact {
		t.Errorf("level rule = %+v", lvl)
	}
	d := mustCreate(t, st, Input{Field: "title", Value: "x", DurationSeconds: 3600}, t0)
	if d.ExpiresAt != "2026-11-26T13:00:00.000000000Z" {
		t.Errorf("duration expiry = %q", d.ExpiresAt)
	}
	e := mustCreate(t, st, Input{Field: "title", Value: "x", ExpiresAt: "2026-11-26T14:30:00+01:00"}, t0)
	if e.ExpiresAt != "2026-11-26T13:30:00.000000000Z" {
		t.Errorf("expires_at normalised = %q", e.ExpiresAt)
	}
}

func TestMatchFieldsAndModes(t *testing.T) {
	ev := EventMatchInput{ProjectID: "prj_a", Fingerprint: "db-timeout-42", Title: "Disk Usage High", Source: "worker-eu", Type: "deploy.failed", Level: "warning",
		Tags: map[string]string{"env": "production", "region": "eu-west-1"}}
	cases := []struct {
		rule Silence
		want bool
	}{
		{Silence{Field: FieldFingerprint, Value: "db-timeout-42", MatchMode: ModeExact}, true},
		{Silence{Field: FieldFingerprint, Value: "DB-TIMEOUT", MatchMode: ModeContains}, true},
		{Silence{Field: FieldFingerprint, Value: "db-timeout", MatchMode: ModeExact}, false},
		{Silence{Field: FieldTitle, Value: "disk usage high", MatchMode: ModeExact}, true}, // title exact is case-insensitive (v1 behaviour)
		{Silence{Field: FieldTitle, Value: "usage", MatchMode: ModeContains}, true},
		{Silence{Field: FieldTitle, Value: "usage", MatchMode: ModeExact}, false},
		{Silence{Field: FieldSource, Value: "worker-eu", MatchMode: ModeExact}, true},
		{Silence{Field: FieldSource, Value: "Worker-EU", MatchMode: ModeExact}, false},
		{Silence{Field: FieldSource, Value: "WORKER", MatchMode: ModeContains}, true},
		{Silence{Field: FieldType, Value: "deploy.failed", MatchMode: ModeExact}, true},
		{Silence{Field: FieldType, Value: "deploy", MatchMode: ModeContains}, true},
		{Silence{Field: FieldType, Value: "deploy", MatchMode: ModeExact}, false},
		{Silence{Field: FieldLevel, Value: "warning", MatchMode: ModeExact}, true},
		{Silence{Field: FieldLevel, Value: "error", MatchMode: ModeExact}, false},
		{Silence{Field: FieldTag, Value: "env", MatchMode: ModeExact}, true},
		{Silence{Field: FieldTag, Value: "team", MatchMode: ModeExact}, false},
		{Silence{Field: FieldTag, Value: "env=production", MatchMode: ModeExact}, true},
		{Silence{Field: FieldTag, Value: "env=prod", MatchMode: ModeExact}, false},
		{Silence{Field: FieldTag, Value: "env=PROD", MatchMode: ModeContains}, true},
		{Silence{Field: FieldTag, Value: "region=us", MatchMode: ModeContains}, false},
		{Silence{Field: FieldAll, Value: "*", MatchMode: ModeExact}, true},
	}
	for _, c := range cases {
		if got := c.rule.Matches(ev); got != c.want {
			t.Errorf("%s %s %q: got %v want %v", c.rule.Field, c.rule.MatchMode, c.rule.Value, got, c.want)
		}
	}
	// Empty event values never match a non-all rule.
	if (Silence{Field: FieldSource, Value: "x", MatchMode: ModeContains}).Matches(EventMatchInput{}) {
		t.Error("empty source matched")
	}
}

func TestMatchScopeExpiryAndOrder(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	ev := EventMatchInput{ProjectID: "prj_a", Title: "boom", Level: "error"}

	// Expired rules are ignored.
	mustCreate(t, st, Input{Field: "all", DurationSeconds: 60}, t0)
	if m, err := st.Match(ctx, ev, t0.Add(30*time.Second)); err != nil || m == nil {
		t.Fatalf("active timed rule should match: %v %v", m, err)
	}
	if m, _ := st.Match(ctx, ev, t0.Add(61*time.Second)); m != nil {
		t.Fatalf("expired rule matched: %+v", m)
	}
	// Another project's rule does not apply; this project's beats the global one.
	later := t0.Add(2 * time.Minute)
	mustCreate(t, st, Input{ProjectID: "prj_b", Field: "title", Value: "boom"}, later)
	if m, _ := st.Match(ctx, ev, later); m != nil {
		t.Fatalf("other project's rule matched: %+v", m)
	}
	global := mustCreate(t, st, Input{Field: "level", Value: "error"}, later)
	scoped := mustCreate(t, st, Input{ProjectID: "prj_a", Field: "title", Value: "boom"}, later.Add(time.Second))
	m, err := st.Match(ctx, ev, later.Add(2*time.Second))
	if err != nil || m == nil || m.ID != scoped.ID {
		t.Fatalf("scoped rule should win: %+v %v (global %s)", m, err, global.ID)
	}
	// Project-wide mute via field=all.
	allB := mustCreate(t, st, Input{ProjectID: "prj_b", Field: "all", Value: "*"}, later)
	if m, _ := st.Match(ctx, EventMatchInput{ProjectID: "prj_b", Title: "anything"}, later); m == nil || m.ID != allB.ID {
		t.Fatalf("project mute: %+v", m)
	}
}

func TestListAndPrune(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	perm := mustCreate(t, st, Input{Field: "title", Value: "a"}, t0)
	timed := mustCreate(t, st, Input{Field: "title", Value: "b", DurationSeconds: 60}, t0.Add(time.Second))
	now := t0.Add(2 * time.Minute)
	active, err := st.ListAt(ctx, false, now)
	if err != nil || len(active) != 1 || active[0].ID != perm.ID {
		t.Fatalf("active list = %+v %v", active, err)
	}
	all, _ := st.ListAt(ctx, true, now)
	if len(all) != 2 || all[0].ID != timed.ID || all[0].Active || !all[1].Active {
		t.Fatalf("all list (newest first, with active flags) = %+v", all)
	}
	if n, err := st.PruneExpired(ctx, t0); err != nil || n != 0 {
		t.Fatalf("prune before expiry removed %d (%v)", n, err)
	}
	if n, err := st.PruneExpired(ctx, now); err != nil || n != 1 {
		t.Fatalf("prune removed %d (%v)", n, err)
	}
	if _, err := st.Get(ctx, timed.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("pruned rule still there: %v", err)
	}
	if _, err := st.Get(ctx, perm.ID); err != nil {
		t.Errorf("permanent rule pruned: %v", err)
	}
}
