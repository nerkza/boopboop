package playconsole

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/chrisgreg/boop/server/internal/events"
	"github.com/chrisgreg/boop/server/internal/events/levels"
)

// Report size limits. A download is buffered (a ZIP needs random access) but
// capped by maxObjectDownload; everything after that streams row by row.
const (
	// maxZipExpansion is the total uncompressed budget shared by every CSV in
	// one sales ZIP, so many entries cannot add up past it.
	maxZipExpansion = 64 << 20
	// ctxCheckRows is how often (in rows) a parse checks for cancellation.
	ctxCheckRows = 256
)

// ErrReportTooLarge is returned when a report expands beyond its budget.
var ErrReportTooLarge = errors.New("report expands beyond the size limit")

// NewReportReader converts a Play Console CSV export to UTF-8 while it is
// read. Google writes most exports as UTF-16LE with a byte-order mark; some
// are UTF-8 (with or without a BOM). Memory use is constant.
func NewReportReader(r io.Reader) io.Reader {
	br := bufio.NewReader(r)
	bom, _ := br.Peek(3)
	switch {
	case len(bom) >= 2 && bom[0] == 0xFF && bom[1] == 0xFE:
		_, _ = br.Discard(2)
		return &utf16Reader{src: br}
	case len(bom) >= 2 && bom[0] == 0xFE && bom[1] == 0xFF:
		_, _ = br.Discard(2)
		return &utf16Reader{src: br, bigEndian: true}
	case len(bom) >= 3 && bom[0] == 0xEF && bom[1] == 0xBB && bom[2] == 0xBF:
		_, _ = br.Discard(3)
	}
	return br
}

// utf16Reader decodes UTF-16 code units from src into UTF-8, a few bytes at
// a time. Unpaired surrogates become U+FFFD; a trailing odd byte is dropped.
type utf16Reader struct {
	src       *bufio.Reader
	bigEndian bool
	buf       []byte // decoded bytes not yet returned
	pending   rune   // a high surrogate waiting for its pair, or -1
	err       error
	init      bool
}

func (u *utf16Reader) unit() (rune, error) {
	a, err := u.src.ReadByte()
	if err != nil {
		return 0, err
	}
	b, err := u.src.ReadByte()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return 0, io.EOF // odd trailing byte
		}
		return 0, err
	}
	if u.bigEndian {
		return rune(a)<<8 | rune(b), nil
	}
	return rune(b)<<8 | rune(a), nil
}

func (u *utf16Reader) Read(p []byte) (int, error) {
	if !u.init {
		u.pending, u.init = -1, true
	}
	for len(u.buf) < len(p) && u.err == nil {
		c, err := u.unit()
		if err != nil {
			u.err = err
			if u.pending >= 0 {
				u.buf = utf8.AppendRune(u.buf, utf8.RuneError)
				u.pending = -1
			}
			break
		}
		switch {
		case utf16.IsSurrogate(c) && c < 0xDC00: // high surrogate
			if u.pending >= 0 {
				u.buf = utf8.AppendRune(u.buf, utf8.RuneError)
			}
			u.pending = c
		case utf16.IsSurrogate(c): // low surrogate
			if u.pending >= 0 {
				u.buf = utf8.AppendRune(u.buf, utf16.DecodeRune(u.pending, c))
				u.pending = -1
			} else {
				u.buf = utf8.AppendRune(u.buf, utf8.RuneError)
			}
		default:
			if u.pending >= 0 {
				u.buf = utf8.AppendRune(u.buf, utf8.RuneError)
				u.pending = -1
			}
			u.buf = utf8.AppendRune(u.buf, c)
		}
	}
	n := copy(p, u.buf)
	u.buf = u.buf[n:]
	if n == 0 && u.err != nil {
		return 0, u.err
	}
	return n, nil
}

// DecodeReportText converts a whole export to UTF-8 (small inputs and tests).
func DecodeReportText(b []byte) (string, error) {
	out, err := io.ReadAll(NewReportReader(bytes.NewReader(b)))
	return string(out), err
}

// forEachRow streams a CSV with a header row, calling fn with each row keyed
// by lower-case header. fn returns false to stop. ctx is checked every
// ctxCheckRows rows.
func forEachRow(ctx context.Context, r io.Reader, fn func(map[string]string) bool) error {
	cr := csv.NewReader(NewReportReader(r))
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	cr.ReuseRecord = true
	header, err := cr.Read()
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	header = append([]string(nil), header...)
	for i := range header {
		header[i] = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(header[i], "\uFEFF")))
	}
	row := make(map[string]string, len(header))
	for n := 1; ; n++ {
		if n%ctxCheckRows == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		clear(row)
		for i, v := range rec {
			if i < len(header) {
				row[header[i]] = strings.TrimSpace(v)
			}
		}
		if !fn(row) {
			return nil
		}
	}
}

// budgetReader fails once the shared byte budget is spent.
type budgetReader struct {
	r    io.Reader
	left *int64
}

func (b *budgetReader) Read(p []byte) (int, error) {
	if *b.left <= 0 {
		// Probe one byte: an entry that ends exactly at the budget is fine.
		var one [1]byte
		if n, err := b.r.Read(one[:]); n > 0 {
			return 0, ErrReportTooLarge
		} else if err != nil {
			return 0, err
		}
		return 0, nil
	}
	if int64(len(p)) > *b.left {
		p = p[:*b.left]
	}
	n, err := b.r.Read(p)
	*b.left -= int64(n)
	return n, err
}

// InstallsDay is one day of the installs overview report.
type InstallsDay struct {
	Date                  string `json:"date"`
	DailyDeviceInstalls   *int64 `json:"daily_device_installs,omitempty"`
	DailyDeviceUninstalls *int64 `json:"daily_device_uninstalls,omitempty"`
	ActiveDeviceInstalls  *int64 `json:"active_device_installs,omitempty"`
	DailyUserInstalls     *int64 `json:"daily_user_installs,omitempty"`
}

// ParseInstalls finds date's row in an installs overview CSV, streaming it.
// found is false when the report does not contain that day.
func ParseInstalls(ctx context.Context, r io.Reader, date string) (InstallsDay, bool, error) {
	d, found, _, err := parseInstalls(ctx, r, date)
	return d, found, err
}

// parseInstalls is ParseInstalls that also returns the latest date in the
// report, which tells "not published yet" from "no row for that day".
func parseInstalls(ctx context.Context, r io.Reader, date string) (InstallsDay, bool, string, error) {
	var d InstallsDay
	found, latest := false, ""
	err := forEachRow(ctx, r, func(row map[string]string) bool {
		if row["date"] > latest {
			latest = row["date"]
		}
		if row["date"] != date {
			return true
		}
		d = InstallsDay{Date: date}
		d.DailyDeviceInstalls = intCol(row, "daily device installs")
		d.DailyDeviceUninstalls = intCol(row, "daily device uninstalls")
		d.ActiveDeviceInstalls = intCol(row, "active device installs")
		d.DailyUserInstalls = intCol(row, "daily user installs")
		found = true
		return false
	})
	if err != nil {
		return InstallsDay{}, false, "", fmt.Errorf("parse installs CSV: %w", err)
	}
	return d, found, latest, nil
}

func intCol(row map[string]string, col string) *int64 {
	v, ok := row[col]
	if !ok || v == "" {
		return nil
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(v, ",", ""), 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

// CurrencySales totals one currency's sales for a day.
type CurrencySales struct {
	Currency string `json:"currency"`
	Orders   int    `json:"orders"`
	Refunds  int    `json:"refunds"`
	Gross    string `json:"gross"`
	Refunded string `json:"refunded"`
	Net      string `json:"net"`

	gross, refunded *big.Rat
}

// SalesDay is a sales report's result for one package and date.
type SalesDay struct {
	Sales []CurrencySales
	// Published is true when the monthly sales ZIP exists and holds at least
	// one valid CSV export (even with zero transaction rows).
	Published bool
	// HasRows is true when any CSV in the ZIP contained at least one data row.
	HasRows bool
	// Covered is true when the report holds rows charged on or after the
	// date (for any package), i.e. that day's sales are definitely included.
	Covered bool
}

// ParseSales sums a sales report ZIP's rows for pkg on date, per currency,
// streaming each CSV. Every entry shares one uncompressed budget of
// maxZipExpansion bytes. Charged rows count as orders; rows with a negative
// amount (or a refund status) count as refunds and reduce the net.
func ParseSales(ctx context.Context, zipBytes []byte, pkg, date string) (SalesDay, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return SalesDay{}, fmt.Errorf("open sales ZIP: %w", err)
	}
	budget := int64(maxZipExpansion)
	var day SalesDay
	by := map[string]*CurrencySales{}
	for _, f := range zr.File {
		if !strings.HasSuffix(strings.ToLower(f.Name), ".csv") {
			continue
		}
		if err := ctx.Err(); err != nil {
			return SalesDay{}, err
		}
		rc, err := f.Open()
		if err != nil {
			return SalesDay{}, err
		}
		day.Published = true
		err = forEachRow(ctx, &budgetReader{r: rc, left: &budget}, func(row map[string]string) bool {
			day.HasRows = true
			charged := row["order charged date"]
			if charged >= date {
				day.Covered = true
			}
			id := row["package id"]
			if id == "" {
				id = row["product id"] // Play sales reports put the package name here
			}
			if id != pkg || charged != date {
				return true
			}
			cur := strings.ToUpper(row["currency of sale"])
			if cur == "" {
				return true
			}
			amtText := row["charged amount"]
			if amtText == "" {
				amtText = row["item price"]
			}
			amt, ok := new(big.Rat).SetString(strings.ReplaceAll(amtText, ",", ""))
			if !ok {
				return true
			}
			cs := by[cur]
			if cs == nil {
				cs = &CurrencySales{Currency: cur, gross: new(big.Rat), refunded: new(big.Rat)}
				by[cur] = cs
			}
			status := strings.ToLower(row["financial status"])
			if amt.Sign() < 0 || strings.Contains(status, "refund") || strings.Contains(status, "chargeback") {
				cs.Refunds++
				cs.refunded.Add(cs.refunded, new(big.Rat).Abs(amt))
			} else {
				cs.Orders++
				cs.gross.Add(cs.gross, amt)
			}
			return true
		})
		rc.Close()
		if errors.Is(err, ErrReportTooLarge) {
			return SalesDay{}, fmt.Errorf("sales ZIP expands beyond %d MiB", maxZipExpansion>>20)
		}
		if err != nil {
			return SalesDay{}, fmt.Errorf("parse sales CSV: %w", err)
		}
	}
	out := make([]CurrencySales, 0, len(by))
	for _, cs := range by {
		cs.Gross = cs.gross.FloatString(2)
		cs.Refunded = cs.refunded.FloatString(2)
		cs.Net = new(big.Rat).Sub(cs.gross, cs.refunded).FloatString(2)
		out = append(out, *cs)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Currency < out[j].Currency })
	day.Sales = out
	return day, nil
}

// Daily summary catch-up limits.
const (
	// maxReportBackfill bounds how many past days a poll walks back when the
	// app has no (or a very old) last_report_date.
	maxReportBackfill = 7
	// maxSalesReconcileDays is how many days back we re-check emitted daily
	// summaries against the monthly sales ZIP so late Google Play transactions
	// or refunds trigger a reconciliation update.
	maxSalesReconcileDays = 14
	// salesGrace is how long after a day ends the summary waits for its sales
	// before it is sent as provisional/pending.
	salesGrace = 48 * time.Hour
)

// reportFiles caches one poll's downloads (per month).
type reportFiles struct {
	s      *Service
	bucket string
	pkg    string
	inst   map[string][]byte // month -> CSV, nil when not published
	sales  map[string][]byte // month -> ZIP, nil when not published
}

func (f *reportFiles) get(ctx context.Context, cache map[string][]byte, month, object string) ([]byte, error) {
	if b, ok := cache[month]; ok {
		return b, nil
	}
	b, err := f.s.Client.Download(ctx, f.bucket, object)
	if errors.Is(err, ErrObjectNotFound) {
		cache[month] = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cache[month] = b
	return b, nil
}

// hasLaterInstalls reports whether any month strictly after month up through
// yesterday already has a published installs report. Used to distinguish an
// absent historical month (e.g. before an app launched) from a recent
// publication delay.
func (f *reportFiles) hasLaterInstalls(ctx context.Context, month string, day, yesterday time.Time) (bool, error) {
	seen := map[string]bool{month: true}
	for d := day.AddDate(0, 0, 1); !d.After(yesterday); d = d.AddDate(0, 0, 1) {
		m := d.Format("200601")
		if seen[m] {
			continue
		}
		seen[m] = true
		b, err := f.get(ctx, f.inst, m, "stats/installs/installs_"+f.pkg+"_"+m+"_overview.csv")
		if err != nil {
			return false, err
		}
		if b != nil {
			return true, nil
		}
	}
	return false, nil
}

// collectReports sends one summary per finished UTC day, walking forward from
// the day after last_report_date (at most maxReportBackfill days back) to
// yesterday. A day waits until its installs row is published (absent older
// months are skipped once a newer month is published); its sales may lag, so
// the summary waits up to salesGrace for them, then treats a published CSV
// with no matching rows as 0 orders and an unpublished ZIP as "Sales: pending".
func (s *Service) collectReports(ctx context.Context, app App, emit Emitter, res *PollResult) error {
	bucket := app.GCSBucket
	if bucket == "" {
		bucket = s.cfg.GCSBucket
	}
	if bucket == "" {
		res.Warnings = append(res.Warnings, "reports: no GCS bucket configured; daily summary skipped")
		return nil
	}
	now := s.now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	yesterday := today.AddDate(0, 0, -1)
	first := today.AddDate(0, 0, -maxReportBackfill)
	if last, err := time.Parse("2006-01-02", app.LastReportDate); err == nil && !last.Before(first) {
		first = last.AddDate(0, 0, 1)
	}
	files := &reportFiles{s: s, bucket: bucket, pkg: app.PackageName, inst: map[string][]byte{}, sales: map[string][]byte{}}
	salesState := map[string]reportSalesEntry{}
	for k, v := range app.reportSales {
		salesState[k] = v
	}
	failedSalesMonths := map[string]bool{}

	// Reconcile previously emitted summaries (within maxSalesReconcileDays)
	// before walking new days: Google Play can post late transactions, refunds
	// or zero corrections several days after a day's first summary went out.
	// Per-month GCS/ZIP failures warn and skip that month so new days progress.
	if err := s.reconcileRecentSales(ctx, app, files, today, salesState, failedSalesMonths, emit, res); err != nil {
		return err
	}

	for day := first; !day.After(yesterday); day = day.AddDate(0, 0, 1) {
		if err := ctx.Err(); err != nil {
			return err
		}
		date, month := day.Format("2006-01-02"), day.Format("200601")
		raw, err := files.get(ctx, files.inst, month, "stats/installs/installs_"+app.PackageName+"_"+month+"_overview.csv")
		if err != nil {
			return err
		}
		if raw == nil {
			later, err := files.hasLaterInstalls(ctx, month, day, yesterday)
			if err != nil {
				return err
			}
			if later {
				// A newer month's export already exists, so this older month
				// never existed for the app (e.g. launched this month). Skip it.
				if err := s.Store.saveReportDate(context.WithoutCancel(ctx), app, date); err != nil {
					return err
				}
				continue
			}
			res.Warnings = append(res.Warnings, "reports: installs report for "+month+" is not published yet")
			return nil
		}
		inst, found, latest, err := parseInstalls(ctx, bytes.NewReader(raw), date)
		if err != nil {
			return err
		}
		if !found {
			laterMonth := false
			if latest <= date {
				laterMonth, err = files.hasLaterInstalls(ctx, month, day, yesterday)
				if err != nil {
					return err
				}
			}
			if latest > date || laterMonth {
				// Later days or a later month are published but this day has no
				// row (e.g. before the app's first install): nothing to report.
				if err := s.Store.saveReportDate(context.WithoutCancel(ctx), app, date); err != nil {
					return err
				}
				continue
			}
			res.Warnings = append(res.Warnings, "reports: installs for "+date+" are not published yet")
			return nil
		}
		var sd SalesDay
		salesFailed := failedSalesMonths[month]
		if !salesFailed {
			zipBytes, err := files.get(ctx, files.sales, month, "sales/salesreport_"+month+".zip")
			if err != nil {
				if ctx.Err() != nil {
					return err
				}
				failedSalesMonths[month] = true
				salesFailed = true
				res.Warnings = append(res.Warnings, "reports: sales for "+month+": "+err.Error())
			} else if zipBytes != nil {
				if sd, err = ParseSales(ctx, zipBytes, app.PackageName, date); err != nil {
					if ctx.Err() != nil {
						return err
					}
					failedSalesMonths[month] = true
					salesFailed = true
					res.Warnings = append(res.Warnings, "reports: sales for "+month+": "+err.Error())
				}
			}
		}
		inGrace := now.Before(day.AddDate(0, 0, 1).Add(salesGrace))
		if !sd.Covered && inGrace {
			if !salesFailed {
				res.Warnings = append(res.Warnings, "reports: sales for "+date+" are not published yet; the summary waits for them")
			}
			return nil
		}
		// Sales exports can receive late transactions for several days, so
		// published summaries are marked "provisional" and tracked for
		// reconciliation; unpublished/stale/corrupt ZIPs past grace are
		// "pending" so newer days and months can still progress.
		pending := !sd.Covered && !(sd.Published && !sd.HasRows)
		daily := dailyEvent(app, inst, sd.Sales, pending)
		curDigest := salesDigest(sd.Sales)
		baseline := curDigest
		if pending {
			baseline = salesDigestPending
		}
		if err := s.Store.recordSalesRevisionIntent(context.WithoutCancel(ctx), app, date, 0, baseline, daily.ExternalID); err != nil {
			return err
		}
		dup, err := emit(ctx, app.ProjectID, daily)
		if err != nil {
			return fmt.Errorf("emit daily summary: %w", err)
		}
		if !dup {
			res.Emitted++
		}
		entry := reportSalesEntry{Digest: baseline, Revision: 0}
		if existing, ok := salesState[date]; ok && existing.Revision >= entry.Revision {
			entry = existing
		}
		if committed, ok, err := s.Store.latestCommittedSalesRevision(ctx, app, date); err != nil {
			return err
		} else if ok && (committed.Revision > entry.Revision || (committed.Revision == 0 && entry.Revision == 0)) {
			entry = committed
		}
		salesState[date] = entry
		if err := s.Store.saveReportCheckpoint(context.WithoutCancel(ctx), app, date, salesState); err != nil {
			return err
		}
		// If a retry deduped against an older daily summary whose committed
		// baseline already differs from the current covered export, reconcile at once.
		covered := sd.Covered || (sd.Published && !sd.HasRows)
		if dup && !salesFailed && (covered || len(sd.Sales) > 0) && curDigest != entry.Digest {
			nextRev := entry.Revision + 1
			upd := salesReconcileEvent(app, date, sd.Sales, nextRev, curDigest)
			if err := s.Store.recordSalesRevisionIntent(context.WithoutCancel(ctx), app, date, nextRev, curDigest, upd.ExternalID); err != nil {
				return err
			}
			dupUpdate, err := emit(ctx, app.ProjectID, upd)
			if err != nil {
				return fmt.Errorf("emit sales update: %w", err)
			}
			if !dupUpdate {
				res.Emitted++
			}
			salesState[date] = reportSalesEntry{Digest: curDigest, Revision: nextRev}
			if err := s.Store.saveReportSales(context.WithoutCancel(ctx), app, salesState); err != nil {
				return err
			}
		}
	}
	return nil
}

const salesDigestPending = "pending"

func salesDigest(sales []CurrencySales) string {
	if len(sales) == 0 {
		return ""
	}
	return string(mustJSON(sales))
}

func (s *Service) reconcileRecentSales(ctx context.Context, app App, files *reportFiles, today time.Time, state map[string]reportSalesEntry, failedMonths map[string]bool, emit Emitter, res *PollResult) error {
	cutoff := today.AddDate(0, 0, -maxSalesReconcileDays).Format("2006-01-02")
	stateChanged := false
	for d := range state {
		if d < cutoff {
			delete(state, d)
			stateChanged = true
			continue
		}
		if _, err := time.Parse("2006-01-02", d); err != nil {
			delete(state, d)
			stateChanged = true
			continue
		}
	}
	// Seed state with any committed revisions from the ledger within the full
	// 14-day reconciliation window (e.g. after deleting and recreating an app
	// whose daily backfill only covers the last 7 days).
	committed, err := s.Store.committedSalesRevisionsSince(ctx, app, cutoff)
	if err != nil {
		return err
	}
	for d, entry := range committed {
		if cur, ok := state[d]; !ok || entry.Revision > cur.Revision {
			state[d] = entry
			stateChanged = true
		}
	}
	if stateChanged {
		if err := s.Store.saveReportSales(context.WithoutCancel(ctx), app, state); err != nil {
			return err
		}
	}
	if err := s.Store.pruneSalesRevisions(context.WithoutCancel(ctx), app, cutoff); err != nil {
		return err
	}
	var dates []string
	for d := range state {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	for _, date := range dates {
		if err := ctx.Err(); err != nil {
			return err
		}
		t, _ := time.Parse("2006-01-02", date)
		month := t.Format("200601")
		if failedMonths[month] {
			continue
		}
		zipBytes, err := files.get(ctx, files.sales, month, "sales/salesreport_"+month+".zip")
		if err != nil {
			if ctx.Err() != nil {
				return err
			}
			failedMonths[month] = true
			res.Warnings = append(res.Warnings, "reports: reconcile sales for "+month+": "+err.Error())
			continue
		}
		if zipBytes == nil {
			continue
		}
		sd, err := ParseSales(ctx, zipBytes, app.PackageName, date)
		if err != nil {
			if ctx.Err() != nil {
				return err
			}
			failedMonths[month] = true
			res.Warnings = append(res.Warnings, "reports: reconcile sales for "+month+": "+err.Error())
			continue
		}
		covered := sd.Covered || (sd.Published && !sd.HasRows)
		if !covered && len(sd.Sales) == 0 {
			continue
		}
		prev := state[date]
		if committed, ok, err := s.Store.latestCommittedSalesRevision(ctx, app, date); err != nil {
			return err
		} else if ok && committed.Revision > prev.Revision {
			prev = committed
			state[date] = prev
			if err := s.Store.saveReportSales(context.WithoutCancel(ctx), app, state); err != nil {
				return err
			}
		}
		cur := salesDigest(sd.Sales)
		if cur == prev.Digest {
			continue
		}
		nextRev := prev.Revision + 1
		upd := salesReconcileEvent(app, date, sd.Sales, nextRev, cur)
		if err := s.Store.recordSalesRevisionIntent(context.WithoutCancel(ctx), app, date, nextRev, cur, upd.ExternalID); err != nil {
			return err
		}
		dup, err := emit(ctx, app.ProjectID, upd)
		if err != nil {
			return fmt.Errorf("emit sales update: %w", err)
		}
		if !dup {
			res.Emitted++
		}
		state[date] = reportSalesEntry{Digest: cur, Revision: nextRev}
		if err := s.Store.saveReportSales(context.WithoutCancel(ctx), app, state); err != nil {
			return err
		}
	}
	return nil
}

func fmtCount(p *int64) string {
	if p == nil {
		return "–"
	}
	s := strconv.FormatInt(*p, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func dailyEvent(app App, inst InstallsDay, sales []CurrencySales, salesPending bool) events.Input {
	lines := []string{
		"Installs: " + fmtCount(inst.DailyDeviceInstalls) + " devices, " + fmtCount(inst.DailyUserInstalls) + " users",
		"Uninstalls: " + fmtCount(inst.DailyDeviceUninstalls),
		"Active devices: " + fmtCount(inst.ActiveDeviceInstalls),
	}
	level := levels.Info
	switch {
	case salesPending:
		lines = append(lines, "Sales: pending (not yet published)")
	case len(sales) == 0:
		lines = append(lines, "Sales: none reported yet (provisional)")
	}
	for _, cs := range sales {
		l := fmt.Sprintf("Revenue: %s %s net (%s", cs.Currency, cs.Net, plural(cs.Orders, "order", "orders"))
		if cs.Refunds > 0 {
			l += ", " + plural(cs.Refunds, "refund", "refunds") + " " + cs.Refunded
		}
		lines = append(lines, l+")")
		if r, ok := new(big.Rat).SetString(cs.Net); ok && r.Sign() > 0 {
			level = levels.Success
		}
	}
	if sales == nil {
		sales = []CurrencySales{}
	}
	salesStatus := "provisional"
	if salesPending {
		salesStatus = "pending"
	}
	data := map[string]any{"package_name": app.PackageName, "date": inst.Date, "installs": inst, "sales": sales, "sales_status": salesStatus}
	dh := sha256.New()
	_, _ = fmt.Fprintf(dh, "daily\x00%s\x00%s", app.PackageName, inst.Date)
	return events.Input{
		ExternalID:  "play:daily:" + hex.EncodeToString(dh.Sum(nil)),
		Source:      Source,
		Type:        "play.daily_summary",
		Level:       level,
		Title:       truncate("Daily summary "+inst.Date+" — "+app.AppName, events.MaxTitle),
		Body:        strings.Join(lines, "\n"),
		Fingerprint: truncate("play:daily:"+app.PackageName, 200),
		OccurredAt:  inst.Date + "T23:59:59Z",
		Data:        mustJSON(data),
		Tags:        map[string]string{"store": "google-play", "package": app.PackageName, "category": "daily-summary", "date": inst.Date},
		Actions:     []events.Action{{Label: "Open Play Console", URL: ConsoleURL}},
	}
}

func salesReconcileKey(pkg, date string, rev int, digest string) string {
	rh := sha256.New()
	_, _ = fmt.Fprintf(rh, "sales-reconcile\x00%s\x00%s\x00%d\x00%s", pkg, date, rev, digest)
	return "play:sales:" + hex.EncodeToString(rh.Sum(nil))
}

func salesReconcileEvent(app App, date string, sales []CurrencySales, rev int, digest string) events.Input {
	lines := []string{"Updated Google Play sales report for " + date + ":"}
	level := levels.Info
	if len(sales) == 0 {
		lines = append(lines, "Revenue: none (0 orders)")
		sales = []CurrencySales{}
	}
	for _, cs := range sales {
		l := fmt.Sprintf("Revenue: %s %s net (%s", cs.Currency, cs.Net, plural(cs.Orders, "order", "orders"))
		if cs.Refunds > 0 {
			l += ", " + plural(cs.Refunds, "refund", "refunds") + " " + cs.Refunded
		}
		lines = append(lines, l+")")
		if r, ok := new(big.Rat).SetString(cs.Net); ok && r.Sign() > 0 {
			level = levels.Success
		}
	}
	data := map[string]any{"package_name": app.PackageName, "date": date, "sales": sales, "sales_status": "reconciled", "revision": rev}
	return events.Input{
		ExternalID:  salesReconcileKey(app.PackageName, date, rev, digest),
		Source:      Source,
		Type:        "play.sales_update",
		Level:       level,
		Title:       truncate("Sales updated "+date+" — "+app.AppName, events.MaxTitle),
		Body:        strings.Join(lines, "\n"),
		Fingerprint: truncate("play:daily:"+app.PackageName, 200),
		OccurredAt:  date + "T23:59:59Z",
		Data:        mustJSON(data),
		Tags:        map[string]string{"store": "google-play", "package": app.PackageName, "category": "daily-summary", "date": date},
		Actions:     []events.Action{{Label: "Open Play Console", URL: ConsoleURL}},
	}
}
