package playconsole

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chrisgreg/boop/server/internal/events"
)

// A track returning to a state it had before (halted -> inProgress ->
// halted) alerts again, while a retry of one transition still de-duplicates.
func TestTracksRepeatedTransitionsAlert(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, false, true, false)
	set := func(status string, fraction float64) {
		h.fake.set(func(f *fakeGoogle) {
			f.tracks = []map[string]any{track("production", rel("1.4.0", status, fraction, "142"))}
		})
	}
	set("inProgress", 0.2)
	h.poll(t) // baseline
	var keys []string
	for _, st := range []string{"halted", "inProgress", "halted"} {
		set(st, 0.2)
		h.poll(t)
		got := h.rec.take()
		if len(got) != 1 || !strings.Contains(got[0].Body, "→ "+st) {
			t.Fatalf("%s: %+v", st, got)
		}
		keys = append(keys, got[0].ExternalID)
	}
	if keys[0] == keys[2] || keys[0] == keys[1] || !strings.HasPrefix(keys[0], "play:track:") || len(keys[0]) != len("play:track:")+64 {
		t.Errorf("keys must differ per transition and be hashed: %v", keys)
	}
	// A failed emit keeps the revision: the retry reuses the same key.
	h.rec.err = errFake
	set("completed", 0)
	h.poll(t)
	h.rec.err = nil
	h.poll(t)
	got := h.rec.take()
	if len(got) != 1 || !strings.HasPrefix(got[0].ExternalID, "play:track:") || got[0].ExternalID == keys[0] || got[0].ExternalID == keys[2] {
		t.Fatalf("retry: %+v", got)
	}
	a, _ := h.svc.Store.Get(context.Background(), h.app.ID)
	if a.tracksRev != 4 || a.tracksBaselineID == "" {
		t.Errorf("rev = %d baseline = %q", a.tracksRev, a.tracksBaselineID)
	}
	// Unchanged polls do not bump the revision.
	h.poll(t)
	if a, _ := h.svc.Store.Get(context.Background(), h.app.ID); a.tracksRev != 4 {
		t.Errorf("rev after unchanged poll = %d", a.tracksRev)
	}
}

type fakeErr string

func (e fakeErr) Error() string { return string(e) }

const errFake = fakeErr("db down")

// Track polling opens a Play edit, so it must be switched on explicitly.
func TestTracksOffByDefault(t *testing.T) {
	h := newHarness(t, nil)
	if h.app.TracksEnabled || !h.app.ReviewsEnabled || !h.app.ReportsEnabled {
		t.Fatalf("defaults: %+v", h.app)
	}
	h.poll(t)
	h.fake.get(func(f *fakeGoogle) {
		if f.editCreates != 0 {
			t.Errorf("an edit was opened with tracks off: %d", f.editCreates)
		}
	})
}

// A package change waits for an in-flight poll and then resets the baselines
// in one statement; the poll cannot overwrite the new package's state.
func TestUpdateWaitsForPollAndResetsBaseline(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, true, false, false)
	gate := make(chan struct{})
	h.fake.set(func(f *fakeGoogle) {
		f.reviewPages = [][]map[string]any{{review("r1", 5, 100, "ok")}}
		f.gatePath, f.gate = "/reviews", gate
	})
	ctx := context.Background()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := h.svc.PollApp(ctx, h.app.ID, h.rec.emit); err != nil {
			t.Error(err)
		}
	}()
	h.fake.waitGate(t) // the poll loaded the row and is fetching reviews
	renamed := "com.example.renamed"
	updated := make(chan App, 1)
	go func() {
		a, err := h.svc.UpdateApp(ctx, h.app.ID, Input{PackageName: &renamed})
		if err != nil {
			t.Error(err)
		}
		updated <- a
	}()
	select {
	case <-updated:
		t.Fatal("update did not wait for the in-flight poll")
	case <-time.After(100 * time.Millisecond):
	}
	// Polls refused while the lock is held.
	if _, err := h.svc.PollApp(ctx, h.app.ID, h.rec.emit); err != ErrBusy {
		t.Errorf("second poll: %v", err)
	}
	close(gate)
	wg.Wait()
	a := <-updated
	if a.PackageName != renamed || a.ReviewsBaselined || a.ReviewsTracked != 0 {
		t.Fatalf("after update: %+v", a)
	}
	// A late write for the old package is ignored.
	old := h.app
	if err := h.svc.Store.saveReviews(ctx, old, reviewsState{BaselinedAt: "x", Reviews: map[string]reviewStamp{"r1": {Sec: 1}}}); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Store.saveTracks(ctx, old, "{}", 9, "trk_old"); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Store.saveReportDate(ctx, old, "2026-11-25"); err != nil {
		t.Fatal(err)
	}
	got, _ := h.svc.Store.Get(ctx, h.app.ID)
	if got.ReviewsBaselined || got.TracksBaselined || got.tracksRev != 0 || got.LastReportDate != "" {
		t.Errorf("stale writes landed: %+v rev=%d", got, got.tracksRev)
	}
	// Delete also waits for the lock and works afterwards.
	if err := h.svc.DeleteApp(ctx, h.app.ID); err != nil {
		t.Fatal(err)
	}
}

// Shutdown waits for in-flight polls, including the Play edit deletion, and
// refuses new ones. Collector and edit-delete failures are logged.
func TestWaitForInFlightPollAndLogs(t *testing.T) {
	h := newHarness(t, nil)
	var logs syncBuffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	h.svc.log, h.svc.Client.Log = logger, logger
	h.only(t, false, true, false)
	gate := make(chan struct{})
	h.fake.set(func(f *fakeGoogle) {
		f.tracksStatus = 500
		f.editDelStatus = 500
		f.gatePath, f.gate = "/tracks", gate
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = h.svc.PollApp(context.Background(), h.app.ID, h.rec.emit)
	}()
	h.fake.waitGate(t)
	waited := make(chan struct{})
	go func() { h.svc.Wait(); close(waited) }()
	select {
	case <-waited:
		t.Fatal("Wait returned while a poll was running")
	case <-time.After(100 * time.Millisecond):
	}
	close(gate)
	<-waited
	h.fake.get(func(f *fakeGoogle) {
		if len(f.editDeletes) != 1 {
			t.Errorf("edit delete must finish before Wait returns: %v", f.editDeletes)
		}
	})
	<-done
	if _, err := h.svc.PollApp(context.Background(), h.app.ID, h.rec.emit); err != ErrStopped {
		t.Errorf("poll after Wait: %v", err)
	}
	out := logs.String()
	if !strings.Contains(out, "play.collector_failed") || !strings.Contains(out, "collector=tracks") || !strings.Contains(out, "play.edit_delete_failed") {
		t.Errorf("logs: %s", out)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// Review edits within the same second are caught (nanosecond precision), and
// a review list cut at the page limit warns.
func TestReviewNanosAndPaginationWarning(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, true, false, false)
	withNanos := func(r map[string]any, n int) map[string]any {
		r["comments"].([]any)[0].(map[string]any)["userComment"].(map[string]any)["lastModified"].(map[string]any)["nanos"] = n
		return r
	}
	h.fake.set(func(f *fakeGoogle) {
		f.reviewPages = [][]map[string]any{{withNanos(review("r1", 2, 1000, "meh"), 100)}}
	})
	h.poll(t) // baseline
	h.fake.set(func(f *fakeGoogle) {
		f.reviewPages = [][]map[string]any{{withNanos(review("r1", 4, 1000, "better"), 500)}}
	})
	res := h.poll(t)
	got := h.rec.take()
	if res.Emitted != 1 || !strings.HasPrefix(got[0].ExternalID, "play:review:") || len(got[0].ExternalID) != len("play:review:")+64 {
		t.Fatalf("same-second edit: %+v %+v", res, got)
	}
	a, _ := h.svc.Store.Get(context.Background(), h.app.ID)
	if a.reviews.Reviews["r1"] != (reviewStamp{Sec: 1000, Nanos: 500}) {
		t.Errorf("stored stamp = %+v", a.reviews.Reviews["r1"])
	}
	var raw string
	_ = h.svc.Store.db.QueryRow(`SELECT reviews_state_json FROM play_console_apps WHERE id = ?`, h.app.ID).Scan(&raw)
	if !strings.Contains(raw, `"r1":"1000.000000500"`) {
		t.Errorf("state json = %s", raw)
	}
	// Older states stored a bare number of seconds.
	var s reviewStamp
	if err := s.UnmarshalJSON([]byte("12")); err != nil || s != (reviewStamp{Sec: 12}) {
		t.Errorf("bare seconds: %+v %v", s, err)
	}
	// More pages than the limit: a warning.
	pages := make([][]map[string]any, maxReviewPages+1)
	for i := range pages {
		pages[i] = []map[string]any{review("p"+string(rune('a'+i)), 5, 2000, "x")}
	}
	h.fake.set(func(f *fakeGoogle) { f.reviewPages = pages })
	res = h.poll(t)
	if !strings.Contains(strings.Join(res.Warnings, ";"), "more than 5 pages") || res.Emitted != maxReviewPages {
		t.Errorf("pagination: %+v", res)
	}
}

// An absent older installs month (e.g. a brand-new app launched on Dec 1) does
// not block newer months, and a published empty sales CSV after salesGrace
// reports 0 orders ("final") instead of false "pending".
func TestReportsSkipAbsentOlderMonthAndPublishedEmptySales(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, false, false, true)
	// Dec 4: 7-day backfill starts in late Nov (202611), which does not exist.
	// Dec 1 installs + empty Dec sales CSV exist; Dec 1 is past 48h salesGrace.
	h.clk.t = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	instHeader := "Date,Package Name,Daily Device Installs,Daily Device Uninstalls,Daily Device Upgrades,Total User Installs,Daily User Installs,Daily User Uninstalls,Active Device Installs\n"
	salesHeader := "Order Number,Order Charged Date,Order Charged Timestamp,Financial Status,Device Model,Product Title,Product ID,Product Type,SKU ID,Currency of Sale,Item Price,Taxes Collected,Charged Amount,City of Buyer,State of Buyer,Postal Code of Buyer,Country of Buyer\n"
	h.fake.set(func(f *fakeGoogle) {
		f.objects["pubsite_prod_rev_123/stats/installs/installs_com.example.uini_202612_overview.csv"] = utf16LE(instHeader +
			"2026-12-01,com.example.uini,5,0,0,5,5,0,5\n" +
			"2026-12-02,com.example.uini,3,1,0,8,3,1,7\n")
		f.objects["pubsite_prod_rev_123/sales/salesreport_202612.zip"] = zipOf(t, "salesreport_202612.csv", salesHeader)
	})

	res := h.poll(t)
	got := h.rec.take()
	// Dec 1 (past 48h grace) emits with provisional zero sales (empty published CSV);
	// Dec 2 (within 48h grace: Dec 3 00:00 + 48h = Dec 5 00:00) waits for sales.
	if res.Emitted != 1 || len(got) != 1 {
		t.Fatalf("expected Dec 1 emitted and Dec 2 waiting, got emitted=%d events=%+v warnings=%v", res.Emitted, got, res.Warnings)
	}
	if got[0].Tags["date"] != "2026-12-01" || !strings.Contains(got[0].Body, "Sales: none reported yet (provisional)") || strings.Contains(got[0].Body, "pending") {
		t.Errorf("Dec 1 summary should be provisional 0 orders, got: %+v", got[0])
	}

	// Later, Google Play posts a late transaction for Dec 1 into the monthly sales ZIP:
	// the next poll reconciles and emits a play.sales_update event.
	h.fake.set(func(f *fakeGoogle) {
		f.objects["pubsite_prod_rev_123/sales/salesreport_202612.zip"] = zipOf(t, "salesreport_202612.csv", salesHeader+
			"GPA.1,2026-12-01,1764590400,Charged,Pixel,Pro,com.example.uini,inapp,pro,GBP,4.99,0.00,4.99,London,,SW1,GB\n")
	})
	res = h.poll(t)
	got = h.rec.take()
	if res.Emitted != 1 || len(got) != 1 || got[0].Type != "play.sales_update" || !strings.Contains(got[0].Body, "GBP 4.99 net (1 order)") {
		t.Fatalf("expected reconciled sales update for Dec 1, got emitted=%d events=%+v", res.Emitted, got)
	}
	// Polling again with unchanged sales emits nothing.
	if res := h.poll(t); res.Emitted != 0 {
		t.Errorf("repeat poll after reconciliation emitted %d", res.Emitted)
	}

	// Oscillate 1 -> 2 -> 1 -> 0 (covered zero correction): every transition
	// emits a distinct revision key and zero correction reports 0 orders.
	key1 := got[0].ExternalID
	h.fake.set(func(f *fakeGoogle) {
		f.objects["pubsite_prod_rev_123/sales/salesreport_202612.zip"] = zipOf(t, "salesreport_202612.csv", salesHeader+
			"GPA.1,2026-12-01,1764590400,Charged,Pixel,Pro,com.example.uini,inapp,pro,GBP,4.99,0.00,4.99,London,,SW1,GB\n"+
			"GPA.2,2026-12-01,1764590500,Charged,Pixel,Pro,com.example.uini,inapp,pro,GBP,4.99,0.00,4.99,London,,SW1,GB\n")
	})
	res = h.poll(t)
	got2 := h.rec.take()
	if res.Emitted != 1 || len(got2) != 1 || got2[0].ExternalID == key1 || !strings.Contains(got2[0].Body, "2 orders") {
		t.Fatalf("expected rev 2 update, got emitted=%d events=%+v", res.Emitted, got2)
	}
	// Revert back to 1 order: must NOT reuse rev 1's key.
	h.fake.set(func(f *fakeGoogle) {
		f.objects["pubsite_prod_rev_123/sales/salesreport_202612.zip"] = zipOf(t, "salesreport_202612.csv", salesHeader+
			"GPA.1,2026-12-01,1764590400,Charged,Pixel,Pro,com.example.uini,inapp,pro,GBP,4.99,0.00,4.99,London,,SW1,GB\n")
	})
	res = h.poll(t)
	got3 := h.rec.take()
	if res.Emitted != 1 || len(got3) != 1 || got3[0].ExternalID == key1 || got3[0].ExternalID == got2[0].ExternalID {
		t.Fatalf("expected rev 3 update with fresh key, got emitted=%d events=%+v", res.Emitted, got3)
	}
	// Correct to zero orders (covered export with only header / another app's row): must emit 0 orders.
	h.fake.set(func(f *fakeGoogle) {
		f.objects["pubsite_prod_rev_123/sales/salesreport_202612.zip"] = zipOf(t, "salesreport_202612.csv", salesHeader)
	})
	res = h.poll(t)
	got4 := h.rec.take()
	if res.Emitted != 1 || len(got4) != 1 || !strings.Contains(got4[0].Body, "Revenue: none (0 orders)") {
		t.Fatalf("expected rev 4 zero correction, got emitted=%d events=%+v", res.Emitted, got4)
	}
}

// A corrupt prior-month sales ZIP warns and skips that month rather than
// blocking new-month daily summaries; and a retry after a crash between daily
// event emission and checkpointing uses the stored daily event as its baseline.
func TestReportsReconcileIsolatesCorruptMonthAndRecoversCrashBaseline(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, false, false, true)
	h.clk.t = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	instHeader := "Date,Package Name,Daily Device Installs,Daily Device Uninstalls,Daily Device Upgrades,Total User Installs,Daily User Installs,Daily User Uninstalls,Active Device Installs\n"
	salesHeader := "Order Number,Order Charged Date,Order Charged Timestamp,Financial Status,Device Model,Product Title,Product ID,Product Type,SKU ID,Currency of Sale,Item Price,Taxes Collected,Charged Amount,City of Buyer,State of Buyer,Postal Code of Buyer,Country of Buyer\n"

	// Seed a tracked prior-month date (Nov 29), an unreported Nov 30, and a
	// corrupt Nov sales ZIP: catch-up must emit Nov 30 as pending and still
	// reach Dec 1 in the new month.
	if _, err := h.svc.Store.db.Exec(`UPDATE play_console_apps SET last_report_date = '2026-11-29', report_sales_state_json = '{"2026-11-29":{"digest":"","rev":0}}' WHERE id = ?`, h.app.ID); err != nil {
		t.Fatal(err)
	}
	h.fake.set(func(f *fakeGoogle) {
		f.objects["pubsite_prod_rev_123/stats/installs/installs_com.example.uini_202611_overview.csv"] = utf16LE(instHeader +
			"2026-11-29,com.example.uini,4,0,0,4,4,0,4\n" +
			"2026-11-30,com.example.uini,6,0,0,10,6,0,10\n")
		f.objects["pubsite_prod_rev_123/sales/salesreport_202611.zip"] = []byte("not-a-valid-zip")
		f.objects["pubsite_prod_rev_123/stats/installs/installs_com.example.uini_202612_overview.csv"] = utf16LE(instHeader +
			"2026-12-01,com.example.uini,5,0,0,5,5,0,5\n")
		f.objects["pubsite_prod_rev_123/sales/salesreport_202612.zip"] = zipOf(t, "salesreport_202612.csv", salesHeader)
	})
	res := h.poll(t)
	got := h.rec.take()
	if res.Emitted != 2 || len(got) != 2 || got[0].Tags["date"] != "2026-11-30" || !strings.Contains(got[0].Body, "Sales: pending") || got[1].Tags["date"] != "2026-12-01" {
		t.Fatalf("corrupt Nov ZIP must emit Nov 30 pending and reach Dec 1: emitted=%d events=%+v warnings=%v", res.Emitted, got, res.Warnings)
	}
	if !strings.Contains(strings.Join(res.Warnings, ";"), "202611") {
		t.Errorf("expected warning for corrupt 202611 ZIP, got %v", res.Warnings)
	}
	dec1Event := got[1]

	// Simulate crash after Dec 1 daily summary was stored (with 0 sales),
	// before the checkpoint was saved: reset cursor & sales state back to Nov 30,
	// store the original Dec 1 daily summary in events+event_dedupe, and update
	// GCS Dec sales to include a late GBP 9.99 order.
	dailyKey := dec1Event.ExternalID
	if _, err := h.svc.Store.db.Exec(`INSERT INTO events (id, external_id, project_id, title, payload_json, occurred_at, created_at) VALUES ('evt_daily_dec1', ?, ?, 'Daily', ?, '2026-12-01T23:59:59Z', '2026-12-04T12:00:00Z')`,
		dailyKey, h.app.ProjectID, string(dec1Event.Data)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Store.db.Exec(`INSERT INTO event_dedupe (project_id, dedupe_key, event_id, created_at) VALUES (?, ?, 'evt_daily_dec1', '2026-12-04T12:00:00Z')`,
		h.app.ProjectID, dailyKey); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Store.db.Exec(`UPDATE play_console_apps SET last_report_date = '2026-11-30', report_sales_state_json = '{}' WHERE id = ?`, h.app.ID); err != nil {
		t.Fatal(err)
	}
	h.fake.set(func(f *fakeGoogle) {
		f.objects["pubsite_prod_rev_123/sales/salesreport_202612.zip"] = zipOf(t, "salesreport_202612.csv", salesHeader+
			"GPA.9,2026-12-01,1764590400,Charged,Pixel,Pro,com.example.uini,inapp,pro,GBP,9.99,0.00,9.99,London,,SW1,GB\n")
	})
	var emitted []events.Input
	dedupEmit := func(_ context.Context, _ string, in events.Input) (bool, error) {
		if in.ExternalID == dailyKey {
			return true, nil // already stored before the crash
		}
		emitted = append(emitted, in)
		return false, nil
	}
	res2, err := h.svc.PollApp(context.Background(), h.app.ID, dedupEmit)
	if err != nil {
		t.Fatalf("retry poll failed: %v", err)
	}
	if res2.Emitted != 1 || len(emitted) != 1 || emitted[0].Type != "play.sales_update" || !strings.Contains(emitted[0].Body, "GBP 9.99") {
		t.Fatalf("expected immediate reconciliation from stored daily baseline, got emitted=%d events=%+v", res2.Emitted, emitted)
	}

	// Simulate crash AFTER play.sales_update rev 1 (GBP 9.99) committed to
	// events + event_dedupe (with redact_keys=net redacting events.payload_json),
	// BEFORE report_sales_state_json was updated (still at rev 0 / ""), AND:
	// - an uncommitted rev 98 intent row exists (crashed before emit),
	// - a spoofed project event tries to forge rev 99 under ext:spoof,
	// - a spoofed play:sales:mismatch row exists in events+event_dedupe without a ledger entry,
	// - GCS reverts back to 0 orders before retry.
	// Recovery must ignore every spoof/uncommitted row, read the unredacted
	// rev 1 digest from play_sales_revisions JOIN event_dedupe, and emit rev 2 (0 orders).
	redactedPayload := strings.ReplaceAll(string(emitted[0].Data), `"4.99"`, `"[REDACTED]"`)
	redactedPayload = strings.ReplaceAll(redactedPayload, `"9.99"`, `"[REDACTED]"`)
	if _, err := h.svc.Store.db.Exec(`INSERT INTO events (id, external_id, project_id, type, title, payload_json, occurred_at, created_at) VALUES ('evt_upd_dec1_r1', ?, ?, 'play.sales_update', 'Sales updated', ?, '2026-12-01T23:59:59Z', '2026-12-04T12:01:00Z')`,
		emitted[0].ExternalID, h.app.ProjectID, redactedPayload); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Store.db.Exec(`INSERT INTO event_dedupe (project_id, dedupe_key, event_id, created_at) VALUES (?, ?, 'evt_upd_dec1_r1', '2026-12-04T12:01:00Z')`,
		h.app.ProjectID, emitted[0].ExternalID); err != nil {
		t.Fatal(err)
	}
	// Uncommitted intent (no event_dedupe row) must be ignored.
	if err := h.svc.Store.recordSalesRevisionIntent(context.Background(), h.app, "2026-12-01", 98, "", "play:sales:uncommitted"); err != nil {
		t.Fatal(err)
	}
	spoofPayload := `{"app_id":"` + h.app.ID + `","package_name":"com.example.uini","date":"2026-12-01","sales":[],"revision":99}`
	if _, err := h.svc.Store.db.Exec(`INSERT INTO events (id, external_id, project_id, type, title, payload_json, occurred_at, created_at) VALUES ('evt_spoof', 'ext:spoof', ?, 'play.sales_update', 'Spoof', ?, '2026-12-01T23:59:59Z', '2026-12-04T12:02:00Z')`,
		h.app.ProjectID, spoofPayload); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Store.db.Exec(`INSERT INTO event_dedupe (project_id, dedupe_key, event_id, created_at) VALUES (?, 'ext:spoof', 'evt_spoof', '2026-12-04T12:02:00Z')`,
		h.app.ProjectID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Store.db.Exec(`INSERT INTO events (id, external_id, project_id, type, title, payload_json, occurred_at, created_at) VALUES ('evt_spoof2', 'play:sales:deadbeef', ?, 'play.sales_update', 'Spoof2', ?, '2026-12-01T23:59:59Z', '2026-12-04T12:02:01Z')`,
		h.app.ProjectID, spoofPayload); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Store.db.Exec(`INSERT INTO event_dedupe (project_id, dedupe_key, event_id, created_at) VALUES (?, 'play:sales:deadbeef', 'evt_spoof2', '2026-12-04T12:02:01Z')`,
		h.app.ProjectID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Store.db.Exec(`UPDATE play_console_apps SET report_sales_state_json = '{"2026-12-01":{"digest":"","rev":0}}' WHERE id = ?`, h.app.ID); err != nil {
		t.Fatal(err)
	}
	h.fake.set(func(f *fakeGoogle) {
		f.objects["pubsite_prod_rev_123/sales/salesreport_202612.zip"] = zipOf(t, "salesreport_202612.csv", salesHeader)
	})
	res3 := h.poll(t)
	got3 := h.rec.take()
	if res3.Emitted != 1 || len(got3) != 1 || got3[0].Type != "play.sales_update" || !strings.Contains(got3[0].Body, "Revenue: none (0 orders)") || !strings.Contains(string(got3[0].Data), `"revision":2`) {
		t.Fatalf("expected rev 2 revert after interrupted rev 1 save (even with redacted payload and spoofs), got emitted=%d events=%+v", res3.Emitted, got3)
	}

	// Also exercise the new-day retry path with a higher stored revision (rev 1
	// committed, checkpoint still behind Dec 1): retry must advance from rev 1
	// and emit rev 2 rather than colliding on rev 1.
	if _, err := h.svc.Store.db.Exec(`UPDATE play_console_apps SET last_report_date = '2026-11-30', report_sales_state_json = '{}' WHERE id = ?`, h.app.ID); err != nil {
		t.Fatal(err)
	}
	var emittedNewDay []events.Input
	dedupEmit2 := func(_ context.Context, _ string, in events.Input) (bool, error) {
		if in.ExternalID == dailyKey {
			return true, nil
		}
		emittedNewDay = append(emittedNewDay, in)
		return false, nil
	}
	res4, err := h.svc.PollApp(context.Background(), h.app.ID, dedupEmit2)
	if err != nil {
		t.Fatalf("new-day higher-rev retry failed: %v", err)
	}
	if res4.Emitted != 1 || len(emittedNewDay) != 1 || !strings.Contains(string(emittedNewDay[0].Data), `"revision":2`) {
		t.Fatalf("expected new-day retry to emit rev 2 from stored rev 1, got emitted=%d events=%+v", res4.Emitted, emittedNewDay)
	}

	// Delete and recreate the Play app for the same project + package WITHOUT
	// touching last_report_date in SQL. Seed a committed ledger entry from 10
	// days earlier (2026-11-24, outside the 7-day daily backfill window but
	// inside the 14-day reconciliation window) plus a late Nov 24 sale in GCS:
	// the recreated app must reconcile both Nov 24 (days 8-14) and Dec 1.
	oldDate := "2026-11-24"
	oldKey := dailyEvent(h.app, InstallsDay{Date: oldDate}, nil, false).ExternalID
	if err := h.svc.Store.recordSalesRevisionIntent(context.Background(), h.app, oldDate, 0, "", oldKey); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Store.db.Exec(`INSERT INTO events (id, external_id, project_id, title, payload_json, occurred_at, created_at) VALUES ('evt_daily_nov24', ?, ?, 'Daily', '{}', '2026-11-24T23:59:59Z', '2026-11-25T12:00:00Z')`,
		oldKey, h.app.ProjectID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Store.db.Exec(`INSERT INTO event_dedupe (project_id, dedupe_key, event_id, created_at) VALUES (?, ?, 'evt_daily_nov24', '2026-11-25T12:00:00Z')`,
		h.app.ProjectID, oldKey); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.DeleteApp(context.Background(), h.app.ID); err != nil {
		t.Fatal(err)
	}
	en, rep, off := true, true, false
	app2, err := h.svc.Store.Create(context.Background(), Input{
		ProjectID: &h.app.ProjectID, PackageName: &h.app.PackageName,
		Enabled: &en, ReportsEnabled: &rep, ReviewsEnabled: &off, TracksEnabled: &off,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.fake.set(func(f *fakeGoogle) {
		f.objects["pubsite_prod_rev_123/sales/salesreport_202611.zip"] = zipOf(t, "salesreport_202611.csv", salesHeader+
			"GPA.24,2026-11-24,1763985600,Charged,Pixel,Pro,com.example.uini,inapp,pro,GBP,2.99,0.00,2.99,London,,SW1,GB\n")
	})
	var emittedRecreated []events.Input
	res5, err := h.svc.PollApp(context.Background(), app2.ID, func(_ context.Context, _ string, in events.Input) (bool, error) {
		if in.ExternalID == dailyKey {
			return true, nil
		}
		emittedRecreated = append(emittedRecreated, in)
		return false, nil
	})
	if err != nil {
		t.Fatalf("recreated app poll failed: %v", err)
	}
	var gotNov24, gotDec1 bool
	for _, ev := range emittedRecreated {
		if ev.Type == "play.sales_update" && ev.Tags["date"] == "2026-11-24" && strings.Contains(ev.Body, "GBP 2.99") {
			gotNov24 = true
		}
		if ev.Type == "play.sales_update" && ev.Tags["date"] == "2026-12-01" && strings.Contains(string(ev.Data), `"revision":2`) {
			gotDec1 = true
		}
	}
	if !gotNov24 || !gotDec1 {
		t.Fatalf("recreated app must reconcile day -10 (Nov 24) and Dec 1 rev 2 without SQL cursor tweak, got emitted=%d events=%+v", res5.Emitted, emittedRecreated)
	}

	// Malformed report_sales_state_json must return an error rather than silently losing state.
	if _, err := h.svc.Store.db.Exec(`UPDATE play_console_apps SET report_sales_state_json = '{broken' WHERE id = ?`, app2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Store.Get(context.Background(), app2.ID); err == nil {
		t.Fatal("expected error decoding malformed report_sales_state_json")
	}
}

// Recreating or retargeting an app creates a fresh tracksBaselineID so rev 1
// does not collide with retained dedupe keys from an earlier baseline.
func TestTracksBaselineIDPreventsCollisionOnRecreate(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, false, true, false)
	h.fake.set(func(f *fakeGoogle) {
		f.tracks = []map[string]any{track("production", rel("1.0", "draft", 0, "1"))}
	})
	h.poll(t) // baseline 1
	h.fake.set(func(f *fakeGoogle) {
		f.tracks = []map[string]any{track("production", rel("1.0", "halted", 0, "1"))}
	})
	h.poll(t)
	firstKey := h.rec.take()[0].ExternalID

	// Delete & recreate same package: baseline id must change.
	if err := h.svc.DeleteApp(context.Background(), h.app.ID); err != nil {
		t.Fatal(err)
	}
	en, tr, off := true, true, false
	app2, err := h.svc.Store.Create(context.Background(), Input{
		ProjectID: &h.app.ProjectID, PackageName: &h.app.PackageName,
		Enabled: &en, TracksEnabled: &tr, ReviewsEnabled: &off, ReportsEnabled: &off,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.app = app2
	h.fake.set(func(f *fakeGoogle) {
		f.tracks = []map[string]any{track("production", rel("1.0", "draft", 0, "1"))}
	})
	h.poll(t) // baseline 2
	h.fake.set(func(f *fakeGoogle) {
		f.tracks = []map[string]any{track("production", rel("1.0", "halted", 0, "1"))}
	})
	h.poll(t)
	secondKey := h.rec.take()[0].ExternalID
	if firstKey == secondKey {
		t.Fatalf("recreated app collided on release key: %s", firstKey)
	}
}
