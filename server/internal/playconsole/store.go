package playconsole

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/chrisgreg/boop/server/internal/database"
	"github.com/chrisgreg/boop/server/internal/ids"
)

// Errors returned by Store.
var (
	ErrNotFound = errors.New("play console app not found")
	ErrInvalid  = errors.New("invalid play console app")
	ErrConflict = errors.New("play console app already exists")
)

// Validation limits.
const (
	MinPollInterval = 5
	MaxPollInterval = 1440
	MaxAppName      = 100
)

var (
	packageRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$`)
	bucketRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,220}[a-z0-9]$`)
)

// ValidPackageName reports whether s is an Android application id.
func ValidPackageName(s string) bool { return len(s) <= 255 && packageRe.MatchString(s) }

// ValidBucket reports whether s is a usable Cloud Storage bucket name.
func ValidBucket(s string) bool {
	return bucketRe.MatchString(s) && !strings.Contains(s, "..")
}

// App is an Android app whose Play Console activity is routed into a project.
type App struct {
	ID                  string `json:"id"`
	ProjectID           string `json:"project_id"`
	PackageName         string `json:"package_name"`
	AppName             string `json:"app_name"`
	Enabled             bool   `json:"enabled"`
	RTDNEnabled         bool   `json:"rtdn_enabled"`
	ReviewsEnabled      bool   `json:"reviews_enabled"`
	TracksEnabled       bool   `json:"tracks_enabled"`
	ReportsEnabled      bool   `json:"reports_enabled"`
	GCSBucket           string `json:"gcs_bucket"`
	PollIntervalMinutes int    `json:"poll_interval_minutes"`
	LastReportDate      string `json:"last_report_date"`
	LastPolledAt        string `json:"last_polled_at,omitempty"`
	LastError           string `json:"last_error"`
	// ReviewsBaselined is true once the first reviews poll recorded a baseline.
	ReviewsBaselined bool `json:"reviews_baselined"`
	// ReviewsTracked is how many review ids the state remembers.
	ReviewsTracked int `json:"reviews_tracked"`
	// TracksBaselined is true once a release tracks snapshot exists.
	TracksBaselined bool   `json:"tracks_baselined"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`

	reviews          reviewsState
	tracksSnapshot   string
	tracksRev        int
	tracksBaselineID string
	reportSales      map[string]reportSalesEntry
}

// reportSalesEntry tracks the last emitted sales digest and reconciliation
// revision for a daily report date so repeated transitions (e.g. 1 -> 2 -> 1)
// and corrections back to zero each produce a distinct, retry-safe event key.
type reportSalesEntry struct {
	Digest   string `json:"digest"`
	Revision int    `json:"rev"`
}

// reviewsState is stored in reviews_state_json. A row with "{}" has no
// baseline yet; the first reviews poll sets BaselinedAt, even with no reviews,
// so the first real review afterwards is alerted rather than absorbed.
type reviewsState struct {
	BaselinedAt string                 `json:"baselined_at,omitempty"`
	Reviews     map[string]reviewStamp `json:"reviews,omitempty"`
}

// reviewStamp is a review's lastModified time at full precision. It is stored
// as "<seconds>.<nanos>" (nine digits); a bare number of seconds is accepted.
type reviewStamp struct {
	Sec   int64
	Nanos int32
}

// after reports whether r is later than o (compared as a (seconds, nanos) tuple).
func (r reviewStamp) after(o reviewStamp) bool {
	return r.Sec > o.Sec || (r.Sec == o.Sec && r.Nanos > o.Nanos)
}

func (r reviewStamp) String() string { return fmt.Sprintf("%d.%09d", r.Sec, r.Nanos) }

func (r reviewStamp) MarshalJSON() ([]byte, error) { return json.Marshal(r.String()) }

func (r *reviewStamp) UnmarshalJSON(b []byte) error {
	text := strings.Trim(string(b), `"`)
	sec, frac, _ := strings.Cut(text, ".")
	n, err := strconv.ParseInt(sec, 10, 64)
	if err != nil {
		return err
	}
	r.Sec, r.Nanos = n, 0
	if frac != "" {
		f, err := strconv.ParseInt((frac + "000000000")[:9], 10, 32)
		if err != nil {
			return err
		}
		r.Nanos = int32(f)
	}
	return nil
}

// Input is the writable subset of an App. Nil fields are left unchanged.
type Input struct {
	ProjectID           *string `json:"project_id"`
	PackageName         *string `json:"package_name"`
	AppName             *string `json:"app_name"`
	Enabled             *bool   `json:"enabled"`
	RTDNEnabled         *bool   `json:"rtdn_enabled"`
	ReviewsEnabled      *bool   `json:"reviews_enabled"`
	TracksEnabled       *bool   `json:"tracks_enabled"`
	ReportsEnabled      *bool   `json:"reports_enabled"`
	GCSBucket           *string `json:"gcs_bucket"`
	PollIntervalMinutes *int    `json:"poll_interval_minutes"`
}

// Store persists apps.
type Store struct {
	db *sql.DB
}

// NewStore returns a Store.
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

const appCols = `id, project_id, package_name, app_name, enabled, rtdn_enabled, reviews_enabled, tracks_enabled, reports_enabled,
	gcs_bucket, poll_interval_minutes, reviews_state_json, tracks_snapshot_json, tracks_snapshot_rev, tracks_baseline_id, last_report_date, report_sales_state_json, COALESCE(last_polled_at, ''), last_error, created_at, updated_at`

func scanApp(row interface{ Scan(...any) error }) (App, error) {
	var a App
	var en, rtdn, rev, tr, rep int
	var state, salesState string
	err := row.Scan(&a.ID, &a.ProjectID, &a.PackageName, &a.AppName, &en, &rtdn, &rev, &tr, &rep,
		&a.GCSBucket, &a.PollIntervalMinutes, &state, &a.tracksSnapshot, &a.tracksRev, &a.tracksBaselineID, &a.LastReportDate, &salesState, &a.LastPolledAt, &a.LastError, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return a, err
	}
	a.Enabled, a.RTDNEnabled, a.ReviewsEnabled, a.TracksEnabled, a.ReportsEnabled = en == 1, rtdn == 1, rev == 1, tr == 1, rep == 1
	_ = json.Unmarshal([]byte(state), &a.reviews)
	if a.reviews.Reviews == nil {
		a.reviews.Reviews = map[string]reviewStamp{}
	}
	if strings.TrimSpace(salesState) != "" {
		if err := json.Unmarshal([]byte(salesState), &a.reportSales); err != nil {
			return a, fmt.Errorf("decode report_sales_state_json: %w", err)
		}
	}
	if a.reportSales == nil {
		a.reportSales = map[string]reportSalesEntry{}
	}
	a.ReviewsBaselined = a.reviews.BaselinedAt != ""
	a.ReviewsTracked = len(a.reviews.Reviews)
	a.TracksBaselined = a.tracksSnapshot != ""
	return a, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// apply validates in and copies it onto a.
func (s *Store) apply(ctx context.Context, a *App, in Input) error {
	if in.ProjectID != nil {
		pid := strings.TrimSpace(*in.ProjectID)
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE id = ?`, pid).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: project_id does not name a project", ErrInvalid)
		}
		a.ProjectID = pid
	}
	if in.PackageName != nil {
		pkg := strings.TrimSpace(*in.PackageName)
		if !ValidPackageName(pkg) {
			return fmt.Errorf("%w: package_name must be an Android application id such as com.example.app", ErrInvalid)
		}
		a.PackageName = pkg
	}
	if in.AppName != nil {
		a.AppName = strings.TrimSpace(*in.AppName)
	}
	if len([]rune(a.AppName)) > MaxAppName {
		return fmt.Errorf("%w: app_name must be %d characters or fewer", ErrInvalid, MaxAppName)
	}
	if a.AppName == "" {
		a.AppName = a.PackageName
	}
	for _, f := range []struct {
		in  *bool
		out *bool
	}{{in.Enabled, &a.Enabled}, {in.RTDNEnabled, &a.RTDNEnabled}, {in.ReviewsEnabled, &a.ReviewsEnabled}, {in.TracksEnabled, &a.TracksEnabled}, {in.ReportsEnabled, &a.ReportsEnabled}} {
		if f.in != nil {
			*f.out = *f.in
		}
	}
	if in.GCSBucket != nil {
		b := strings.TrimSpace(*in.GCSBucket)
		b = strings.TrimSuffix(strings.TrimPrefix(b, "gs://"), "/")
		if b != "" && !ValidBucket(b) {
			return fmt.Errorf("%w: gcs_bucket must be a Cloud Storage bucket name (3-222 characters: a-z, 0-9, '.', '_', '-')", ErrInvalid)
		}
		a.GCSBucket = b
	}
	if in.PollIntervalMinutes != nil {
		a.PollIntervalMinutes = *in.PollIntervalMinutes
	}
	if a.PollIntervalMinutes < MinPollInterval || a.PollIntervalMinutes > MaxPollInterval {
		return fmt.Errorf("%w: poll_interval_minutes must be between %d and %d", ErrInvalid, MinPollInterval, MaxPollInterval)
	}
	return nil
}

// Create validates and stores a new app.
func (s *Store) Create(ctx context.Context, in Input) (App, error) {
	if in.ProjectID == nil || strings.TrimSpace(*in.ProjectID) == "" {
		return App{}, fmt.Errorf("%w: project_id is required", ErrInvalid)
	}
	if in.PackageName == nil {
		return App{}, fmt.Errorf("%w: package_name is required", ErrInvalid)
	}
	now := ids.Now()
	// Track polling is opt-in: reading tracks opens an edit, and Google Play
	// allows one active edit per app per API user, so it would invalidate an
	// open publishing edit of a CI pipeline that shares the service account.
	a := App{ID: ids.New("pca"), Enabled: true, RTDNEnabled: true, ReviewsEnabled: true, TracksEnabled: false, ReportsEnabled: true,
		PollIntervalMinutes: 15, CreatedAt: now, UpdatedAt: now, reviews: reviewsState{Reviews: map[string]reviewStamp{}}}
	if err := s.apply(ctx, &a, in); err != nil {
		return App{}, err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO play_console_apps
		(id, project_id, package_name, app_name, enabled, rtdn_enabled, reviews_enabled, tracks_enabled, reports_enabled, gcs_bucket, poll_interval_minutes, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.ProjectID, a.PackageName, a.AppName, b2i(a.Enabled), b2i(a.RTDNEnabled), b2i(a.ReviewsEnabled), b2i(a.TracksEnabled), b2i(a.ReportsEnabled),
		a.GCSBucket, a.PollIntervalMinutes, a.CreatedAt, a.UpdatedAt)
	if database.IsUniqueViolation(err) {
		return App{}, fmt.Errorf("%w: package_name %s is already configured", ErrConflict, a.PackageName)
	}
	if err != nil {
		return App{}, err
	}
	return s.Get(ctx, a.ID)
}

// Update applies in to the app id. Changing package_name resets the review,
// track and report baselines in the same statement, so no poller write for
// the old package can survive the change; otherwise the poller's state is
// left untouched. Callers that may race a poll use Service.UpdateApp.
func (s *Store) Update(ctx context.Context, id string, in Input) (App, error) {
	a, err := s.Get(ctx, id)
	if err != nil {
		return App{}, err
	}
	if err := s.apply(ctx, &a, in); err != nil {
		return App{}, err
	}
	// SET expressions see the row as it was, so package_name <> ? compares
	// the stored (old) package with the new one.
	_, err = s.db.ExecContext(ctx, `UPDATE play_console_apps SET
		reviews_state_json = CASE WHEN package_name <> ? THEN '{}' ELSE reviews_state_json END,
		tracks_snapshot_json = CASE WHEN package_name <> ? THEN '' ELSE tracks_snapshot_json END,
		tracks_snapshot_rev = CASE WHEN package_name <> ? THEN 0 ELSE tracks_snapshot_rev END,
		tracks_baseline_id = CASE WHEN package_name <> ? THEN '' ELSE tracks_baseline_id END,
		last_report_date = CASE WHEN package_name <> ? THEN '' ELSE last_report_date END,
		report_sales_state_json = CASE WHEN package_name <> ? THEN '{}' ELSE report_sales_state_json END,
		project_id=?, package_name=?, app_name=?, enabled=?, rtdn_enabled=?, reviews_enabled=?,
		tracks_enabled=?, reports_enabled=?, gcs_bucket=?, poll_interval_minutes=?, updated_at=? WHERE id=?`,
		a.PackageName, a.PackageName, a.PackageName, a.PackageName, a.PackageName, a.PackageName,
		a.ProjectID, a.PackageName, a.AppName, b2i(a.Enabled), b2i(a.RTDNEnabled), b2i(a.ReviewsEnabled), b2i(a.TracksEnabled), b2i(a.ReportsEnabled),
		a.GCSBucket, a.PollIntervalMinutes, ids.Now(), id)
	if database.IsUniqueViolation(err) {
		return App{}, fmt.Errorf("%w: package_name %s is already configured", ErrConflict, a.PackageName)
	}
	if err != nil {
		return App{}, err
	}
	return s.Get(ctx, id)
}

// Get returns one app.
func (s *Store) Get(ctx context.Context, id string) (App, error) {
	a, err := scanApp(s.db.QueryRowContext(ctx, `SELECT `+appCols+` FROM play_console_apps WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return App{}, ErrNotFound
	}
	return a, err
}

// ByPackage returns the app for a package name.
func (s *Store) ByPackage(ctx context.Context, pkg string) (App, error) {
	a, err := scanApp(s.db.QueryRowContext(ctx, `SELECT `+appCols+` FROM play_console_apps WHERE package_name = ?`, pkg))
	if errors.Is(err, sql.ErrNoRows) {
		return App{}, ErrNotFound
	}
	return a, err
}

// List returns every app, ordered by name.
func (s *Store) List(ctx context.Context) ([]App, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+appCols+` FROM play_console_apps ORDER BY app_name COLLATE NOCASE, package_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []App{}
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Delete removes an app.
func (s *Store) Delete(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM play_console_apps WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Due returns the enabled apps whose last poll is older than their interval.
func (s *Store) Due(ctx context.Context, now time.Time) ([]App, error) {
	apps, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []App
	for _, a := range apps {
		if !a.Enabled {
			continue
		}
		if a.LastPolledAt == "" {
			out = append(out, a)
			continue
		}
		t, err := ids.Parse(a.LastPolledAt)
		if err != nil || !now.Before(t.Add(time.Duration(a.PollIntervalMinutes)*time.Minute)) {
			out = append(out, a)
		}
	}
	return out, nil
}

// The save functions write poller state only while the row still has the
// package the poll ran for: a package change in between wins.

func (s *Store) saveReviews(ctx context.Context, a App, st reviewsState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE play_console_apps SET reviews_state_json = ? WHERE id = ? AND package_name = ?`, string(b), a.ID, a.PackageName)
	return err
}

func (s *Store) saveTracks(ctx context.Context, a App, snapshot string, rev int, baselineID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE play_console_apps SET tracks_snapshot_json = ?, tracks_snapshot_rev = ?, tracks_baseline_id = ? WHERE id = ? AND package_name = ?`,
		snapshot, rev, baselineID, a.ID, a.PackageName)
	return err
}

func (s *Store) saveReportDate(ctx context.Context, a App, date string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE play_console_apps SET last_report_date = ? WHERE id = ? AND package_name = ?`, date, a.ID, a.PackageName)
	return err
}

// saveReportCheckpoint commits last_report_date and report_sales_state_json in
// one statement so a stop or error can never advance the date without saving
// its reconciliation baseline.
func (s *Store) saveReportCheckpoint(ctx context.Context, a App, date string, sales map[string]reportSalesEntry) error {
	b, err := json.Marshal(sales)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE play_console_apps SET last_report_date = ?, report_sales_state_json = ? WHERE id = ? AND package_name = ?`,
		date, string(b), a.ID, a.PackageName)
	return err
}

func (s *Store) saveReportSales(ctx context.Context, a App, sales map[string]reportSalesEntry) error {
	b, err := json.Marshal(sales)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE play_console_apps SET report_sales_state_json = ? WHERE id = ? AND package_name = ?`, string(b), a.ID, a.PackageName)
	return err
}

// recordSalesRevisionIntent stores the trusted, unredacted digest and dedupe
// key before emitting a daily summary (revision 0) or sales reconciliation
// update (revision >= 1). Scoped to (project_id, package_name, report_date,
// revision) — the same lifetime as event_dedupe — so deleting and recreating
// an app preserves committed revision 0+ baselines. An already-committed
// revision (backed by event_dedupe) is never overwritten.
func (s *Store) recordSalesRevisionIntent(ctx context.Context, a App, date string, rev int, digest, dedupeKey string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO play_sales_revisions (project_id, package_name, report_date, revision, digest, dedupe_key)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (project_id, package_name, report_date, revision) DO UPDATE SET
			digest = excluded.digest,
			dedupe_key = excluded.dedupe_key
		WHERE NOT EXISTS (
			SELECT 1 FROM event_dedupe d
			WHERE d.project_id = play_sales_revisions.project_id
			  AND d.dedupe_key = play_sales_revisions.dedupe_key
		)`,
		a.ProjectID, a.PackageName, date, rev, digest, dedupeKey)
	return err
}

// latestCommittedSalesRevision recovers the highest committed revision
// (revision 0 for the daily summary or >= 1 for play.sales_update) whose
// dedupe_key actually committed into event_dedupe. Because it reads from the
// internal play_sales_revisions table joined to event_dedupe rather than
// events.payload_json, it is immune to both user-configured payload redaction
// (e.g. redact_keys=net) and spoofed project events.
func (s *Store) latestCommittedSalesRevision(ctx context.Context, a App, date string) (reportSalesEntry, bool, error) {
	var e reportSalesEntry
	err := s.db.QueryRowContext(ctx, `SELECT r.digest, r.revision
		FROM play_sales_revisions r
		JOIN event_dedupe d ON d.project_id = r.project_id AND d.dedupe_key = r.dedupe_key
		WHERE r.project_id = ? AND r.package_name = ? AND r.report_date = ?
		ORDER BY r.revision DESC
		LIMIT 1`,
		a.ProjectID, a.PackageName, date).Scan(&e.Digest, &e.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return reportSalesEntry{}, false, nil
	}
	if err != nil {
		return reportSalesEntry{}, false, err
	}
	return e, true, nil
}

// committedSalesRevisionsSince returns the highest committed revision per
// report_date (>= cutoff) for this project and package, so a recreated app
// still reconciles previously reported days 8–14 past the 7-day daily backfill.
func (s *Store) committedSalesRevisionsSince(ctx context.Context, a App, cutoff string) (map[string]reportSalesEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.report_date, r.digest, r.revision
		FROM play_sales_revisions r
		JOIN event_dedupe d ON d.project_id = r.project_id AND d.dedupe_key = r.dedupe_key
		WHERE r.project_id = ? AND r.package_name = ? AND r.report_date >= ?
		ORDER BY r.report_date ASC, r.revision ASC`,
		a.ProjectID, a.PackageName, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]reportSalesEntry{}
	for rows.Next() {
		var date, digest string
		var rev int
		if err := rows.Scan(&date, &digest, &rev); err != nil {
			return nil, err
		}
		out[date] = reportSalesEntry{Digest: digest, Revision: rev}
	}
	return out, rows.Err()
}

// pruneSalesRevisions removes revision ledger rows older than cutoff for this
// project and package, including any abandoned uncommitted intent rows.
func (s *Store) pruneSalesRevisions(ctx context.Context, a App, cutoff string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM play_sales_revisions WHERE project_id = ? AND package_name = ? AND report_date < ?`,
		a.ProjectID, a.PackageName, cutoff)
	return err
}

func (s *Store) recordPoll(ctx context.Context, id string, at time.Time, errText string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE play_console_apps SET last_polled_at = ?, last_error = ? WHERE id = ?`, ids.Format(at), errText, id)
	return err
}
