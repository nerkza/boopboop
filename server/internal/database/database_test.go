package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	_ "modernc.org/sqlite"

	"github.com/chrisgreg/boop/server/migrations"
)

func columns(t *testing.T, db *sql.DB, table string) map[string]bool {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out[n] = true
	}
	return out
}

func TestMigrate0004FreshDatabase(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "boop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for table, want := range map[string][]string{
		"projects":       {"color", "tags_json", "push_sound", "interruption_level", "cooldown_seconds"},
		"silences":       {"match_mode", "expires_at"},
		"events":         {"read_at", "tags_json", "suppressed_reason", "delivery_pending"},
		"event_dedupe":   {"project_id", "dedupe_key", "event_id", "created_at"},
		"push_cooldowns": {"project_id", "fingerprint", "last_pushed_at", "last_level", "last_event_id"},
		"tag_styles":     {"id", "tag_key", "tag_value", "color", "label", "created_at", "updated_at"},
	} {
		cols := columns(t, db, table)
		for _, c := range want {
			if !cols[c] {
				t.Errorf("%s.%s missing", table, c)
			}
		}
	}
	for _, idx := range []string{"events_read_at", "events_type", "events_project_external_id", "events_delivery_pending"} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?`, idx).Scan(&n); err != nil || n != 1 {
			t.Errorf("index %s: n=%d err=%v", idx, n, err)
		}
	}
	// Re-running is a no-op.
	if err := Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
}

// TestMigrate0004OnV13Database builds a v1.3.0 database (migrations 0001-0003)
// with real rows, including repeated external_ids, then upgrades it.
func TestMigrate0004OnV13Database(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "boop.db")
	raw, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	old := fstest.MapFS{}
	for _, name := range []string{"0001_initial.sql", "0002_silences.sql", "0003_actions_groups.sql"} {
		b, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: b}
	}
	if err := MigrateFS(ctx, raw, old); err != nil {
		t.Fatal(err)
	}
	if columns(t, raw, "events")["read_at"] {
		t.Fatal("old schema should not have read_at yet")
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := raw.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO projects (id, name, slug, icon, api_key_hash, notify, min_level, created_at, updated_at) VALUES ('prj_1','Uini','uini','',  'h1', 1, 'info', '2026-01-01T00:00:00.000000000Z', '2026-01-01T00:00:00.000000000Z')`)
	exec(`INSERT INTO silences (id, project_id, field, value, note, created_at) VALUES ('sil_1', NULL, 'title', 'Noisy', '', '2026-01-01T00:00:00.000000000Z')`)
	ins := `INSERT INTO events (id, external_id, project_id, title, occurred_at, created_at, silence_id) VALUES (?,?,?,?,?,?,?)`
	exec(ins, "evt_a", "dup-1", "prj_1", "first", "2026-01-01T00:00:01.000000000Z", "2026-01-01T00:00:01.000000000Z", nil)
	exec(ins, "evt_b", "dup-1", "prj_1", "second", "2026-01-01T00:00:02.000000000Z", "2026-01-01T00:00:02.000000000Z", nil)
	exec(ins, "evt_c", "dup-1", "prj_1", "third", "2026-01-01T00:00:03.000000000Z", "2026-01-01T00:00:03.000000000Z", "sil_1")
	exec(ins, "evt_d", nil, "prj_1", "no id", "2026-01-01T00:00:04.000000000Z", "2026-01-01T00:00:04.000000000Z", nil)
	exec(ins, "evt_e", "", "prj_1", "empty id", "2026-01-01T00:00:05.000000000Z", "2026-01-01T00:00:05.000000000Z", nil)
	raw.Close()

	db, err := Open(path) // applies 0004
	if err != nil {
		t.Fatalf("upgrade failed: %v", err)
	}
	defer db.Close()

	var color, tags, sound, interruption string
	var cooldown int
	if err := db.QueryRow(`SELECT color, tags_json, push_sound, interruption_level, cooldown_seconds FROM projects WHERE id='prj_1'`).Scan(&color, &tags, &sound, &interruption, &cooldown); err != nil {
		t.Fatal(err)
	}
	if color != "" || tags != "[]" || sound != "default" || interruption != "auto" || cooldown != 0 {
		t.Errorf("project defaults: %q %q %q %q %d", color, tags, sound, interruption, cooldown)
	}
	var mode string
	var expires sql.NullString
	if err := db.QueryRow(`SELECT match_mode, expires_at FROM silences WHERE id='sil_1'`).Scan(&mode, &expires); err != nil || mode != "exact" || expires.Valid {
		t.Errorf("silence defaults: %q %v %v", mode, expires, err)
	}
	var events, unread int
	if err := db.QueryRow(`SELECT COUNT(*), SUM(read_at IS NULL) FROM events`).Scan(&events, &unread); err != nil || events != 5 || unread != 0 {
		t.Errorf("events kept=%d unread=%d err=%v (history should be marked read)", events, unread, err)
	}
	var reason, etags string
	if err := db.QueryRow(`SELECT suppressed_reason, tags_json FROM events WHERE id='evt_c'`).Scan(&reason, &etags); err != nil || reason != "silence" || etags != "{}" {
		t.Errorf("silenced event: reason=%q tags=%q err=%v", reason, etags, err)
	}
	// No historical external_id is turned into a dedupe key: v1.3 senders may
	// reuse external_id as a plain reference.
	var dedupeRows, pending int
	if err := db.QueryRow(`SELECT COUNT(*) FROM event_dedupe`).Scan(&dedupeRows); err != nil || dedupeRows != 0 {
		t.Errorf("dedupe rows = %d err=%v (no backfill expected)", dedupeRows, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM events WHERE delivery_pending <> 0`).Scan(&pending); err != nil || pending != 0 {
		t.Errorf("history must not be queued for delivery: pending=%d err=%v", pending, err)
	}
	if !columns(t, db, "push_cooldowns")["last_event_id"] {
		t.Error("push_cooldowns.last_event_id missing")
	}
	// Cascade: deleting the project removes its dedupe rows.
	if _, err := db.Exec(`INSERT INTO event_dedupe (project_id, dedupe_key, event_id, created_at) VALUES ('prj_1','sentry:x','evt_a','2026-01-01T00:00:01.000000000Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM projects WHERE id='prj_1'`); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM event_dedupe`).Scan(&dedupeRows); err != nil || dedupeRows != 0 {
		t.Errorf("dedupe rows after project delete = %d", dedupeRows)
	}
}

// TestMigrate0005PlayConsole upgrades a 0001-0004 database with data in it and
// checks the new table, its defaults, the unique package and the cascade.
func TestMigrate0005PlayConsole(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "boop.db")
	raw, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	old := fstest.MapFS{}
	for _, name := range []string{"0001_initial.sql", "0002_silences.sql", "0003_actions_groups.sql", "0004_customization_muting_reads.sql"} {
		b, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: b}
	}
	if err := MigrateFS(ctx, raw, old); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO projects (id, name, slug, icon, api_key_hash, notify, min_level, created_at, updated_at) VALUES ('prj_1','Uini','uini','','h1',1,'info','2026-01-01T00:00:00.000000000Z','2026-01-01T00:00:00.000000000Z')`); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade failed: %v", err)
	}
	defer db.Close()
	cols := columns(t, db, "play_console_apps")
	for _, c := range []string{"id", "project_id", "package_name", "app_name", "enabled", "rtdn_enabled", "reviews_enabled", "tracks_enabled", "reports_enabled",
		"gcs_bucket", "poll_interval_minutes", "reviews_state_json", "tracks_snapshot_json", "tracks_snapshot_rev", "last_report_date", "last_polled_at", "last_error", "created_at", "updated_at"} {
		if !cols[c] {
			t.Errorf("play_console_apps.%s missing", c)
		}
	}
	ins := `INSERT INTO play_console_apps (id, project_id, package_name, app_name, created_at, updated_at) VALUES (?, 'prj_1', ?, 'Uini', 'x', 'x')`
	if _, err := db.Exec(ins, "pca_1", "com.example.uini"); err != nil {
		t.Fatal(err)
	}
	var en, tracks, rev, interval int
	var state, snap string
	var polled sql.NullString
	if err := db.QueryRow(`SELECT enabled, tracks_enabled, tracks_snapshot_rev, poll_interval_minutes, reviews_state_json, tracks_snapshot_json, last_polled_at FROM play_console_apps`).Scan(&en, &tracks, &rev, &interval, &state, &snap, &polled); err != nil ||
		en != 1 || tracks != 0 || rev != 0 || interval != 15 || state != "{}" || snap != "" || polled.Valid {
		t.Errorf("defaults: en=%d tracks=%d rev=%d %d %q %q %v %v", en, tracks, rev, interval, state, snap, polled, err)
	}
	if _, err := db.Exec(ins, "pca_2", "com.example.uini"); !IsUniqueViolation(err) {
		t.Errorf("duplicate package_name: %v", err)
	}
	if _, err := db.Exec(ins, "pca_3", "com.example.orphan"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO play_console_apps (id, project_id, package_name, app_name, created_at, updated_at) VALUES ('pca_4','prj_missing','com.x.y','x','x','x')`); err == nil {
		t.Error("foreign key not enforced")
	}
	if _, err := db.Exec(`DELETE FROM projects WHERE id='prj_1'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM play_console_apps`).Scan(&n); err != nil || n != 0 {
		t.Errorf("apps after project delete = %d", n)
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
}

// TestMigrate0006From0005 verifies that an existing 0005 database upgrades
// cleanly with the additive report_sales_state_json column and default '{}'.
func TestMigrate0006From0005(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "boop.db")
	raw, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	old := fstest.MapFS{}
	for _, name := range []string{"0001_initial.sql", "0002_silences.sql", "0003_actions_groups.sql", "0004_customization_muting_reads.sql", "0005_play_console.sql"} {
		b, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: b}
	}
	if err := MigrateFS(ctx, raw, old); err != nil {
		t.Fatal(err)
	}
	if columns(t, raw, "play_console_apps")["report_sales_state_json"] {
		t.Fatal("0005 schema should not have report_sales_state_json yet")
	}
	if _, err := raw.Exec(`INSERT INTO projects (id, name, slug, icon, api_key_hash, notify, min_level, created_at, updated_at) VALUES ('prj_1','Uini','uini','','h1',1,'info','x','x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO play_console_apps (id, project_id, package_name, app_name, created_at, updated_at) VALUES ('pca_1','prj_1','com.example.uini','Uini','x','x')`); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade 0005->0006 failed: %v", err)
	}
	defer db.Close()
	if !columns(t, db, "play_console_apps")["report_sales_state_json"] {
		t.Fatal("report_sales_state_json missing after 0006")
	}
	if !columns(t, db, "play_sales_revisions")["dedupe_key"] {
		t.Fatal("play_sales_revisions missing after 0006")
	}
	var state string
	if err := db.QueryRow(`SELECT report_sales_state_json FROM play_console_apps WHERE id = 'pca_1'`).Scan(&state); err != nil || state != "{}" {
		t.Fatalf("report_sales_state_json = %q err=%v", state, err)
	}
}

func TestMigrate0007From0006(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "boop.db")
	raw, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	old := fstest.MapFS{}
	for _, name := range []string{"0001_initial.sql", "0002_silences.sql", "0003_actions_groups.sql", "0004_customization_muting_reads.sql", "0005_play_console.sql", "0006_play_sales_reconcile.sql"} {
		b, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: b}
	}
	if err := MigrateFS(ctx, raw, old); err != nil {
		t.Fatal(err)
	}
	if columns(t, raw, "events")["group_key"] {
		t.Fatal("0006 schema should not have group_key yet")
	}
	if _, err := raw.Exec(`INSERT INTO projects (id, name, slug, icon, api_key_hash, notify, min_level, created_at, updated_at) VALUES ('prj_1','Uini','uini','','h1',1,'info','x','x')`); err != nil {
		t.Fatal(err)
	}
	for _, ev := range [][4]string{
		{"evt_1", "fp-1", "sentry", "error"},
		{"evt_2", "", "petrolpal", "signup"},
		{"evt_3", "", "", ""},
	} {
		if _, err := raw.Exec(`INSERT INTO events (id, project_id, fingerprint, source, type, title, occurred_at, created_at) VALUES (?, 'prj_1', ?, ?, ?, 'Title', 'x', 'x')`, ev[0], ev[1], ev[2], ev[3]); err != nil {
			t.Fatal(err)
		}
	}
	raw.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade 0006->0007 failed: %v", err)
	}
	defer db.Close()
	want := map[string]string{"evt_1": "fp-1", "evt_2": "petrolpal|signup|Title", "evt_3": "||Title"}
	for id, w := range want {
		var got string
		if err := db.QueryRow(`SELECT group_key FROM events WHERE id = ?`, id).Scan(&got); err != nil || got != w {
			t.Errorf("%s group_key = %q (%v), want %q", id, got, err, w)
		}
	}
	if !columns(t, db, "project_logos")["version"] {
		t.Fatal("project_logos missing after 0007")
	}
	var plan string
	rows, err := db.Query(`EXPLAIN QUERY PLAN SELECT id FROM events WHERE project_id = 'prj_1' AND group_key = 'fp-1' ORDER BY created_at DESC LIMIT 1`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan += detail + "\n"
	}
	rows.Close()
	if !strings.Contains(plan, "events_group_key") {
		t.Errorf("group lookup should use events_group_key:\n%s", plan)
	}
	// Deleting a project removes its logo (foreign keys are on).
	if _, err := db.Exec(`INSERT INTO project_logos (project_id, content_type, data, version, updated_at) VALUES ('prj_1','image/png',x'00','v','x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM projects WHERE id = 'prj_1'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM project_logos`).Scan(&n); err != nil || n != 0 {
		t.Errorf("logo rows after project delete = %d (%v), want 0", n, err)
	}
}
