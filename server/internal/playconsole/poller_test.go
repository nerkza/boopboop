package playconsole

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"time"
	"unicode/utf16"

	"github.com/chrisgreg/boop/server/internal/config"
)

func TestReviewsCollector(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, true, false, false)

	// First poll: existing reviews become the baseline without alerts.
	h.fake.set(func(f *fakeGoogle) {
		f.reviewPages = [][]map[string]any{{review("r1", 5, 1000, "Great")}, {review("r2", 1, 1001, "Bad")}}
	})
	if res := h.poll(t); res.Emitted != 0 || res.App.LastError != "" || !res.App.ReviewsBaselined || res.App.ReviewsTracked != 2 {
		t.Fatalf("baseline: %+v", res)
	}
	if got := h.rec.take(); len(got) != 0 {
		t.Fatalf("baseline emitted %d events", len(got))
	}

	// A new review and an edited one alert; an unchanged one does not.
	h.fake.set(func(f *fakeGoogle) {
		f.reviewPages = [][]map[string]any{{review("r1", 5, 1000, "Great"), review("r2", 2, 2000, "Bad, a bit better")}, {review("r3", 3, 1500, "Okay")}}
	})
	res := h.poll(t)
	got := h.rec.take()
	if res.Emitted != 2 || len(got) != 2 {
		t.Fatalf("emitted %d / %d", res.Emitted, len(got))
	}
	byFP := map[string]int{}
	for i, in := range got {
		byFP[in.Fingerprint] = i
	}
	upd := got[byFP["play:review:r2"]]
	if upd.Level != "warning" || !strings.Contains(upd.Title, "★★☆☆☆ Updated review") || upd.Tags["rating"] != "2" || upd.Tags["category"] != "review" ||
		!strings.Contains(upd.Body, "Bad, a bit better") || !strings.Contains(upd.Body, "Ada") || !strings.Contains(upd.Body, "v1.4.0 (142)") || !strings.Contains(upd.Body, "Google Pixel 6") ||
		!strings.HasPrefix(upd.ExternalID, "play:review:") {
		t.Errorf("updated review: %+v", upd)
	}
	nw := got[byFP["play:review:r3"]]
	if nw.Level != "info" || !strings.Contains(nw.Title, "New review") || nw.Tags["package"] != "com.example.uini" || nw.Tags["store"] != "google-play" || len(nw.Actions) != 2 ||
		!strings.HasPrefix(nw.ExternalID, "play:review:") || nw.ExternalID == upd.ExternalID {
		t.Errorf("new review: %+v", nw)
	}
	var data map[string]any
	_ = json.Unmarshal(upd.Data, &data)
	if data["updated"] != true || data["star_rating"] != float64(2) {
		t.Errorf("data = %v", data)
	}

	// Same data again: nothing new.
	if res := h.poll(t); res.Emitted != 0 {
		t.Errorf("repeat poll emitted %d", res.Emitted)
	}

	// Rating levels.
	for rating, lvl := range map[int]string{1: "warning", 2: "warning", 3: "info", 4: "success", 5: "success"} {
		if got := reviewLevel(rating); got != lvl {
			t.Errorf("rating %d: %s, want %s", rating, got, lvl)
		}
	}
}

func TestReviewsEmptyBaselineThenFirstReviewAlerts(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, true, false, false)
	if res := h.poll(t); res.Emitted != 0 || !res.App.ReviewsBaselined {
		t.Fatalf("empty baseline: %+v", res)
	}
	h.fake.set(func(f *fakeGoogle) { f.reviewPages = [][]map[string]any{{review("r1", 4, 10, "Nice")}} })
	if res := h.poll(t); res.Emitted != 1 {
		t.Fatalf("first review after an empty baseline must alert: %+v", res)
	}
	if got := h.rec.take(); got[0].Level != "success" {
		t.Errorf("level %s", got[0].Level)
	}
}

func TestReviewsEmitFailureRetries(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, true, false, false)
	h.poll(t) // baseline
	h.fake.set(func(f *fakeGoogle) { f.reviewPages = [][]map[string]any{{review("r9", 1, 50, "Crash")}} })
	h.rec.err = errors.New("db down")
	if res := h.poll(t); res.Emitted != 0 || !strings.Contains(res.App.LastError, "db down") {
		t.Fatalf("failed emit: %+v", res)
	}
	h.rec.err = nil
	if res := h.poll(t); res.Emitted != 1 || res.App.LastError != "" {
		t.Fatalf("retry: %+v", res)
	}
}

func TestPruneReviews(t *testing.T) {
	m := map[string]reviewStamp{}
	for i := 0; i < MaxTrackedReviews+20; i++ {
		m[string(rune('a'+i%26))+strings.Repeat("x", i)] = reviewStamp{Sec: int64(i)}
	}
	pruneReviews(m)
	if len(m) != MaxTrackedReviews {
		t.Fatalf("len = %d", len(m))
	}
	for _, v := range m {
		if v.Sec < 20 {
			t.Fatalf("oldest entries should go, kept %d", v.Sec)
		}
	}
}

func track(name string, releases ...map[string]any) map[string]any {
	return map[string]any{"track": name, "releases": releases}
}

func rel(name, status string, fraction float64, codes ...string) map[string]any {
	r := map[string]any{"name": name, "status": status, "versionCodes": codes}
	if fraction > 0 {
		r["userFraction"] = fraction
	}
	return r
}

func TestTracksCollector(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, false, true, false)
	h.fake.set(func(f *fakeGoogle) {
		f.tracks = []map[string]any{track("production", rel("1.3.0", "completed", 0, "130")), track("internal", rel("1.4.0", "completed", 0, "142"))}
	})
	if res := h.poll(t); res.Emitted != 0 || !res.App.TracksBaselined || res.App.LastError != "" {
		t.Fatalf("baseline: %+v", res)
	}
	h.fake.get(func(f *fakeGoogle) {
		if f.editCreates != 1 || len(f.editDeletes) != 1 || f.editDeletes[0] != "edit-1" {
			t.Errorf("edit lifecycle: created %d deleted %v", f.editCreates, f.editDeletes)
		}
	})

	// Staged rollout starts on production.
	h.fake.set(func(f *fakeGoogle) {
		f.tracks = []map[string]any{track("production", rel("1.3.0", "completed", 0, "130"), rel("1.4.0", "inProgress", 0.1, "142")),
			track("internal", rel("1.4.0", "completed", 0, "142"))}
	})
	res := h.poll(t)
	got := h.rec.take()
	if res.Emitted != 1 || len(got) != 1 {
		t.Fatalf("added: %d", res.Emitted)
	}
	if e := got[0]; e.Level != "info" || e.Tags["track"] != "production" || e.Tags["category"] != "release" ||
		!strings.Contains(e.Title, "Production: 1.4.0 (142) rolling out to 10%") || !strings.HasPrefix(e.ExternalID, "play:track:") || len(e.ExternalID) != len("play:track:")+64 {
		t.Errorf("added event: %+v", e)
	}

	// Rollout increase, then halt, then completion.
	steps := []struct {
		release map[string]any
		level   string
		text    string
	}{
		{rel("1.4.0", "inProgress", 0.5, "142"), "info", "Rollout: 10% → 50%"},
		{rel("1.4.0", "halted", 0.5, "142"), "warning", "Status: inProgress → halted"},
		{rel("1.4.0", "completed", 0, "142"), "success", "Status: halted → completed"},
		{rel("1.4.0", "completed", 0, "142", "143"), "success", "Version codes: 142 → 142, 143"},
	}
	for _, st := range steps {
		h.fake.set(func(f *fakeGoogle) {
			f.tracks = []map[string]any{track("production", rel("1.3.0", "completed", 0, "130"), st.release), track("internal", rel("1.4.0", "completed", 0, "142"))}
		})
		h.poll(t)
		got := h.rec.take()
		if len(got) != 1 || got[0].Level != st.level || !strings.Contains(got[0].Body, st.text) {
			t.Errorf("step %q: %+v", st.text, got)
		}
	}
	// Unchanged: nothing.
	if res := h.poll(t); res.Emitted != 0 {
		t.Errorf("unchanged emitted %d", res.Emitted)
	}
}

func TestTracksEditDeletedOnError(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, false, true, false)
	h.fake.set(func(f *fakeGoogle) { f.tracksStatus = 500 })
	res := h.poll(t)
	if !strings.Contains(res.App.LastError, "tracks:") || res.App.TracksBaselined {
		t.Fatalf("error not recorded: %+v", res.App)
	}
	h.fake.get(func(f *fakeGoogle) {
		if f.editCreates != 1 || len(f.editDeletes) != 1 {
			t.Errorf("edit must be deleted even on error: created %d deleted %v", f.editCreates, f.editDeletes)
		}
	})
}

const installsCSV = "Date,Package Name,Current Device Installs,Daily Device Installs,Daily Device Uninstalls,Daily Device Upgrades,Current User Installs,Total User Installs,Daily User Installs,Daily User Uninstalls,Active Device Installs\n" +
	"2026-11-24,com.example.uini,1000,10,2,5,900,1500,9,1,1100\n"

const salesCSV = "Order Number,Order Charged Date,Order Charged Timestamp,Financial Status,Device Model,Product Title,Product ID,Product Type,SKU ID,Currency of Sale,Item Price,Taxes Collected,Charged Amount,City of Buyer,State of Buyer,Postal Code of Buyer,Country of Buyer\n" +
	"GPA.1,2026-11-25,1795000000,Charged,oriole,Pro,com.example.uini,subscription,pro_monthly,GBP,4.16,0.83,4.99,,,,GB\n" +
	"GPA.2,2026-11-25,1795000001,Charged,oriole,Pro,com.example.uini,subscription,pro_monthly,GBP,4.16,0.83,4.99,,,,GB\n" +
	"GPA.3,2026-11-25,1795000002,Refund,oriole,Pro,com.example.uini,subscription,pro_monthly,GBP,-4.16,-0.83,-4.99,,,,GB\n" +
	"GPA.4,2026-11-25,1795000003,Charged,oriole,Coins,com.example.uini,inapp,coins,USD,\"1,000.00\",0,\"1,000.00\",,,,US\n" +
	"GPA.5,2026-11-25,1795000004,Charged,x,Other,com.other.app,inapp,coins,USD,9.99,0,9.99,,,,US\n" +
	"GPA.6,2026-11-24,1795000005,Charged,x,Pro,com.example.uini,inapp,coins,USD,9.99,0,9.99,,,,US\n"

// setReportDate moves the app's daily-summary cursor.
func (h *harness) setReportDate(t *testing.T, date string) {
	t.Helper()
	if _, err := h.svc.Store.db.Exec(`UPDATE play_console_apps SET last_report_date = ? WHERE id = ?`, date, h.app.ID); err != nil {
		t.Fatal(err)
	}
}

const installsObj = "pubsite_prod_rev_123/stats/installs/installs_com.example.uini_202611_overview.csv"
const salesObj = "pubsite_prod_rev_123/sales/salesreport_202611.zip"

// installsFor builds an installs CSV with one row per date.
func installsFor(dates ...string) string {
	out := strings.SplitN(installsCSV, "\n", 2)[0] + "\n"
	for i, d := range dates {
		out += fmt.Sprintf("%s,com.example.uini,1000,%d,1,0,900,1500,%d,0,1100\n", d, 10+i, 9+i)
	}
	return out
}

// salesThrough is a sales CSV whose latest row (another app) is charged on date.
func salesThrough(date string) string {
	return strings.SplitN(salesCSV, "\n", 2)[0] + "\n" + "GPA.9," + date + ",1,Charged,x,Other,com.other.app,inapp,coins,USD,1.00,0,1.00,,,,US\n"
}

func TestReportsCollector(t *testing.T) {
	h := newHarness(t, nil) // now = 2026-11-26, so yesterday = 2026-11-25
	h.only(t, false, false, true)
	h.setReportDate(t, "2026-11-24")

	// Report not published at all: warning, cursor not advanced.
	res := h.poll(t)
	if res.Emitted != 0 || res.App.LastReportDate != "2026-11-24" || len(res.Warnings) != 1 || res.App.LastError != "" {
		t.Fatalf("missing report: %+v", res)
	}
	// Published, but yesterday's row is not there yet (UTF-16LE with BOM).
	h.fake.set(func(f *fakeGoogle) { f.objects[installsObj] = utf16LE(installsCSV) })
	res = h.poll(t)
	if res.Emitted != 0 || res.App.LastReportDate != "2026-11-24" || !strings.Contains(strings.Join(res.Warnings, ";"), "installs for 2026-11-25") {
		t.Fatalf("missing day: %+v", res)
	}
	// Yesterday's row and the sales ZIP appear.
	h.fake.set(func(f *fakeGoogle) {
		f.objects[installsObj] = utf16LE(installsCSV + "2026-11-25,com.example.uini,1008,12,3,4,905,1512,11,2,1105\n")
		f.objects[salesObj] = zipOf(t, "salesreport_202611.csv", salesCSV)
	})
	res = h.poll(t)
	got := h.rec.take()
	if res.Emitted != 1 || len(got) != 1 || res.App.LastReportDate != "2026-11-25" || res.App.LastError != "" {
		t.Fatalf("summary: %+v", res)
	}
	e := got[0]
	if !strings.HasPrefix(e.ExternalID, "play:daily:") || len(e.ExternalID) != len("play:daily:")+64 || e.Level != "success" || e.Tags["category"] != "daily-summary" || e.Tags["date"] != "2026-11-25" {
		t.Errorf("event: %+v", e)
	}
	for _, s := range []string{"Installs: 12 devices, 11 users", "Uninstalls: 3", "Active devices: 1,105", "GBP 4.99 net (2 orders, 1 refund 4.99)", "USD 1000.00 net (1 order)"} {
		if !strings.Contains(e.Body, s) {
			t.Errorf("body %q missing %q", e.Body, s)
		}
	}
	var data struct {
		Sales       []CurrencySales `json:"sales"`
		SalesStatus string          `json:"sales_status"`
	}
	_ = json.Unmarshal(e.Data, &data)
	if len(data.Sales) != 2 || data.Sales[0].Currency != "GBP" || data.Sales[0].Gross != "9.98" || data.Sales[0].Refunded != "4.99" || data.Sales[0].Net != "4.99" || data.SalesStatus != "provisional" {
		t.Errorf("sales = %+v", data)
	}

	// Once per day.
	if res := h.poll(t); res.Emitted != 0 {
		t.Errorf("second poll emitted %d", res.Emitted)
	}
}

// Installs published two days late: the missed days are sent in order once
// they appear. A new app starts at most 7 days back.
func TestReportsCatchUpDelayedInstalls(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, false, false, true)
	h.setReportDate(t, "2026-11-22")
	h.fake.set(func(f *fakeGoogle) {
		f.objects[installsObj] = utf16LE(installsFor("2026-11-21", "2026-11-22"))
		f.objects[salesObj] = zipOf(t, "s.csv", salesThrough("2026-11-22"))
	})
	if res := h.poll(t); res.Emitted != 0 || res.App.LastReportDate != "2026-11-22" {
		t.Fatalf("nothing published yet: %+v", res)
	}
	h.clk.Add(48 * time.Hour) // 2026-11-28 09:00
	h.fake.set(func(f *fakeGoogle) {
		f.objects[installsObj] = utf16LE(installsFor("2026-11-22", "2026-11-23", "2026-11-24", "2026-11-25", "2026-11-26", "2026-11-27"))
		f.objects[salesObj] = zipOf(t, "s.csv", salesThrough("2026-11-27"))
	})
	res := h.poll(t)
	got := h.rec.take()
	if res.Emitted != 5 || len(got) != 5 || res.App.LastReportDate != "2026-11-27" {
		t.Fatalf("catch-up: %+v", res)
	}
	for i, d := range []string{"2026-11-23", "2026-11-24", "2026-11-25", "2026-11-26", "2026-11-27"} {
		if got[i].Tags["date"] != d || !strings.Contains(got[i].Body, "Sales: none reported yet (provisional)") {
			t.Errorf("event %d: date %s body %q", i, got[i].Tags["date"], got[i].Body)
		}
	}

	// A new app with a whole month of history gets at most 7 summaries.
	h2 := newHarness(t, nil)
	h2.only(t, false, false, true)
	var month []string
	for d := 1; d <= 25; d++ {
		month = append(month, fmt.Sprintf("2026-11-%02d", d))
	}
	h2.fake.set(func(f *fakeGoogle) {
		f.objects[installsObj] = utf16LE(installsFor(month...))
		f.objects[salesObj] = zipOf(t, "s.csv", salesThrough("2026-11-25"))
	})
	res = h2.poll(t)
	got = h2.rec.take()
	if res.Emitted != 7 || got[0].Tags["date"] != "2026-11-19" || got[6].Tags["date"] != "2026-11-25" {
		t.Fatalf("new app backfill: emitted %d first %v", res.Emitted, got)
	}
}

// Sales may lag installs: the summary waits up to two days for them, then
// goes out marked pending. A published report without the app's rows is "0
// orders", not pending.
func TestReportsPendingSales(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, false, false, true)
	h.setReportDate(t, "2026-11-24")
	h.fake.set(func(f *fakeGoogle) { f.objects[installsObj] = utf16LE(installsFor("2026-11-25")) })
	// No sales ZIP for the month yet.
	res := h.poll(t)
	if res.Emitted != 0 || res.App.LastReportDate != "2026-11-24" || !strings.Contains(strings.Join(res.Warnings, ";"), "sales for 2026-11-25") {
		t.Fatalf("should wait for sales: %+v", res)
	}
	// The ZIP exists but only covers earlier days: still pending.
	h.fake.set(func(f *fakeGoogle) { f.objects[salesObj] = zipOf(t, "s.csv", salesThrough("2026-11-24")) })
	if res := h.poll(t); res.Emitted != 0 {
		t.Fatalf("stale ZIP must not finalise: %+v", res)
	}
	// Two days after the day ended: sent, clearly marked pending.
	h.clk.Add(40 * time.Hour) // 2026-11-28 01:00, 49h after 2026-11-25 ended
	res = h.poll(t)
	got := h.rec.take()
	if res.Emitted != 1 || len(got) != 1 || !strings.Contains(got[0].Body, "Sales: pending (not yet published)") || strings.Contains(got[0].Body, "0 orders") {
		t.Fatalf("pending summary: %+v %+v", res, got)
	}
	var data map[string]any
	_ = json.Unmarshal(got[0].Data, &data)
	if data["sales_status"] != "pending" || got[0].Level != "info" {
		t.Errorf("data = %v level %s", data, got[0].Level)
	}

	// Covered but no rows for this app: provisional until reconciliation, sent at once.
	h2 := newHarness(t, nil)
	h2.only(t, false, false, true)
	h2.setReportDate(t, "2026-11-24")
	h2.fake.set(func(f *fakeGoogle) {
		f.objects[installsObj] = []byte("\xEF\xBB\xBF" + installsFor("2026-11-25")) // UTF-8 with BOM
		f.objects[salesObj] = zipOf(t, "s.csv", salesThrough("2026-11-25"))
	})
	res = h2.poll(t)
	got = h2.rec.take()
	if res.Emitted != 1 || got[0].Level != "info" || !strings.Contains(got[0].Body, "Sales: none reported yet (provisional)") {
		t.Fatalf("no sales: %+v %+v", res, got)
	}

	h3 := newHarness(t, func(c *config.PlayConsole) { c.GCSBucket = "" })
	h3.only(t, false, false, true)
	res = h3.poll(t)
	if res.Emitted != 0 || res.App.LastError != "" || len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "no GCS bucket") {
		t.Errorf("no bucket: %+v", res)
	}
}

// UTF-16LE (with surrogate pairs) streams through the CSV reader unchanged.
func TestReportReaderStreamsUTF16(t *testing.T) {
	text := "Date,Name\n2026-11-25,Café 🚀 ünï\n"
	for _, enc := range [][]byte{utf16LE(text), append([]byte{0xFE, 0xFF}, utf16BE(text)...), []byte("\xEF\xBB\xBF" + text), []byte(text)} {
		// A 1-byte reader forces every split point.
		out, err := io.ReadAll(NewReportReader(iotest.OneByteReader(bytes.NewReader(enc))))
		if err != nil || string(out) != text {
			t.Errorf("decoded %q err=%v", out, err)
		}
	}
	var names []string
	err := forEachRow(context.Background(), bytes.NewReader(utf16LE(text)), func(row map[string]string) bool {
		names = append(names, row["name"])
		return true
	})
	if err != nil || len(names) != 1 || names[0] != "Café 🚀 ünï" {
		t.Errorf("rows %q err=%v", names, err)
	}
	// Unpaired surrogate and odd trailing byte do not break decoding.
	bad := []byte{0xFF, 0xFE, 'a', 0, 0x00, 0xD8, 'b', 0, 'c'}
	if out, _ := io.ReadAll(NewReportReader(bytes.NewReader(bad))); string(out) != "a\uFFFDb" {
		t.Errorf("bad input decoded to %q", out)
	}
}

// One shared uncompressed budget covers every CSV in a sales ZIP.
func TestParseSalesZipBudget(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	row := strings.Repeat("x", 1023) + "\n"
	big := strings.Repeat(row, (maxZipExpansion/2)/len(row)+64) // just over half the budget each
	for _, name := range []string{"a.csv", "b.csv"} {
		w, _ := zw.Create(name)
		_, _ = io.WriteString(w, "Order Charged Date\n"+big)
	}
	_ = zw.Close()
	if buf.Len() > 1<<20 {
		t.Fatalf("test ZIP should compress well: %d bytes", buf.Len())
	}
	if _, err := ParseSales(context.Background(), buf.Bytes(), "com.example.uini", "2026-11-25"); err == nil || !strings.Contains(err.Error(), "expands beyond") {
		t.Fatalf("budget not enforced across entries: %v", err)
	}
	// A single entry under the budget parses.
	if _, err := ParseSales(context.Background(), zipOf(t, "s.csv", salesCSV), "com.example.uini", "2026-11-25"); err != nil {
		t.Fatal(err)
	}
}

// A cancelled context stops a long parse within a few hundred rows.
func TestParseStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	rows := 0
	src := strings.NewReader("Date\n" + strings.Repeat("2026-11-01\n", 100000))
	err := forEachRow(ctx, src, func(map[string]string) bool {
		rows++
		if rows == 10 {
			cancel()
		}
		return true
	})
	if !errors.Is(err, context.Canceled) || rows > ctxCheckRows {
		t.Fatalf("err=%v rows=%d", err, rows)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if _, err := ParseSales(ctx2, zipOf(t, "s.csv", salesCSV), "com.example.uini", "2026-11-25"); !errors.Is(err, context.Canceled) {
		t.Errorf("sales with cancelled ctx: %v", err)
	}
}

func utf16BE(s string) []byte {
	var b []byte
	for _, c := range utf16.Encode([]rune(s)) {
		b = append(b, byte(c>>8), byte(c))
	}
	return b
}

func TestParseInstallsUTF16(t *testing.T) {
	d, ok, err := ParseInstalls(context.Background(), bytes.NewReader(utf16LE(installsCSV)), "2026-11-24")
	if err != nil || !ok || *d.DailyDeviceInstalls != 10 || *d.DailyDeviceUninstalls != 2 || *d.ActiveDeviceInstalls != 1100 || *d.DailyUserInstalls != 9 {
		t.Fatalf("d=%+v ok=%v err=%v", d, ok, err)
	}
	if _, ok, _ := ParseInstalls(context.Background(), bytes.NewReader(utf16LE(installsCSV)), "2026-11-25"); ok {
		t.Error("missing day found")
	}
}

func TestPollDueAndNotConfigured(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, true, false, false)
	ctx := context.Background()
	h.svc.PollDue(ctx, h.rec.emit)
	a, _ := h.svc.Store.Get(ctx, h.app.ID)
	if a.LastPolledAt == "" {
		t.Fatal("due app not polled")
	}
	due, _ := h.svc.Store.Due(ctx, h.clk.Now().Add(14*time.Minute))
	if len(due) != 0 {
		t.Errorf("polled app due again after 14 min: %d", len(due))
	}
	due, _ = h.svc.Store.Due(ctx, h.clk.Now().Add(15*time.Minute))
	if len(due) != 1 {
		t.Errorf("app not due after its 15 min interval")
	}
	off := false
	_, _ = h.svc.Store.Update(ctx, h.app.ID, Input{Enabled: &off})
	if due, _ := h.svc.Store.Due(ctx, h.clk.Now().Add(time.Hour)); len(due) != 0 {
		t.Error("disabled app is due")
	}

	dormant := New(Options{DB: nil})
	if _, err := dormant.PollApp(ctx, a.ID, h.rec.emit); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("err = %v", err)
	}
	// Busy lock.
	if !h.svc.tryLock(a.ID) {
		t.Fatal("lock")
	}
	if _, err := h.svc.PollApp(ctx, a.ID, h.rec.emit); !errors.Is(err, ErrBusy) {
		t.Errorf("busy: %v", err)
	}
	h.svc.unlock(a.ID)
}

func TestStoreValidation(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	s := func(v string) *string { return &v }
	i := func(v int) *int { return &v }
	pid := h.app.ProjectID
	bad := []Input{
		{ProjectID: &pid, PackageName: s("noDots")},
		{ProjectID: &pid, PackageName: s("1com.example")},
		{ProjectID: &pid, PackageName: s("com..example")},
		{ProjectID: &pid, PackageName: s("com.example.ok"), PollIntervalMinutes: i(4)},
		{ProjectID: &pid, PackageName: s("com.example.ok"), PollIntervalMinutes: i(1441)},
		{ProjectID: &pid, PackageName: s("com.example.ok"), GCSBucket: s("Bad_Bucket!")},
		{ProjectID: s("prj_missing"), PackageName: s("com.example.ok")},
		{PackageName: s("com.example.ok")},
	}
	for _, in := range bad {
		if _, err := h.svc.Store.Create(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: err = %v", in, err)
		}
	}
	if _, err := h.svc.Store.Create(ctx, Input{ProjectID: &pid, PackageName: s("com.example.uini")}); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate package: %v", err)
	}
	a, err := h.svc.Store.Create(ctx, Input{ProjectID: &pid, PackageName: s("com.example.other_app"), GCSBucket: s("gs://pubsite_prod_rev_9/"), PollIntervalMinutes: i(60)})
	if err != nil || a.GCSBucket != "pubsite_prod_rev_9" || a.AppName != "com.example.other_app" || a.PollIntervalMinutes != 60 || !a.Enabled {
		t.Fatalf("create: %+v %v", a, err)
	}

	// Changing the package resets baselines.
	h.only(t, true, false, false)
	h.poll(t)
	got, _ := h.svc.Store.Get(ctx, h.app.ID)
	if !got.ReviewsBaselined {
		t.Fatal("baseline")
	}
	got, err = h.svc.Store.Update(ctx, h.app.ID, Input{PackageName: s("com.example.renamed")})
	if err != nil || got.ReviewsBaselined || got.PackageName != "com.example.renamed" {
		t.Errorf("rename: %+v %v", got, err)
	}
	if err := h.svc.Store.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Store.Delete(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}
}

func TestPollUsesAccessToken(t *testing.T) {
	h := newHarness(t, nil)
	h.only(t, true, false, false)
	h.poll(t)
	h.poll(t)
	h.fake.get(func(f *fakeGoogle) {
		if f.tokenCalls != 1 {
			t.Errorf("token fetched %d times, want 1 (cached)", f.tokenCalls)
		}
		for _, a := range f.authHeaders {
			if a != "Bearer ya29.tok-1" {
				t.Errorf("auth header %q", a)
			}
		}
	})
}
