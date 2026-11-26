package playconsole

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chrisgreg/boop/server/internal/events"
	"github.com/chrisgreg/boop/server/internal/events/levels"
	"github.com/chrisgreg/boop/server/internal/ids"
)

// PollTick is how often the background poller looks for due apps.
const PollTick = time.Minute

// MaxTrackedReviews bounds reviews_state_json.
const MaxTrackedReviews = 500

// ErrNotConfigured is returned when a poll needs the service account.
var ErrNotConfigured = errors.New("the Play Console service account is not configured (BOOP_PLAY_SERVICE_ACCOUNT_JSON or BOOP_PLAY_SERVICE_ACCOUNT_PATH)")

// ErrBusy is returned when a poll already runs for the app.
var ErrBusy = errors.New("a poll is already running for this app")

// PollResult summarises one app poll.
type PollResult struct {
	App      App      `json:"app"`
	Emitted  int      `json:"emitted_events"`
	Warnings []string `json:"warnings"`
}

// Run polls due apps every PollTick until ctx ends. It does nothing without a
// service account.
func (s *Service) Run(ctx context.Context, emit Emitter) {
	if s.Client == nil {
		s.log.Info("play.poller_dormant", "reason", "no service account")
		return
	}
	s.PollDue(ctx, emit)
	t := time.NewTicker(PollTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.PollDue(ctx, emit)
		}
	}
}

// PollDue polls every enabled app whose interval has elapsed.
func (s *Service) PollDue(ctx context.Context, emit Emitter) {
	apps, err := s.Store.Due(ctx, s.now())
	if err != nil {
		s.log.Error("play.poll_list_failed", "error", err.Error())
		return
	}
	for _, a := range apps {
		if ctx.Err() != nil {
			return
		}
		res, err := s.PollApp(ctx, a.ID, emit)
		if err != nil && !errors.Is(err, ErrBusy) {
			s.log.Error("play.poll_failed", "app_id", a.ID, "package", a.PackageName, "error", err.Error())
			continue
		}
		if res.App.LastError != "" {
			s.log.Warn("play.poll_errors", "app_id", a.ID, "package", a.PackageName, "error", res.App.LastError)
		}
		if len(res.Warnings) > 0 {
			s.log.Warn("play.poll_warnings", "app_id", a.ID, "package", a.PackageName, "warnings", strings.Join(res.Warnings, "; "))
		}
		if res.App.LastError == "" && res.Emitted > 0 {
			s.log.Info("play.poll_emitted", "app_id", a.ID, "package", a.PackageName, "events", res.Emitted)
		}
	}
}

// ErrStopped is returned for a poll requested after shutdown began.
var ErrStopped = errors.New("the Play Console poller is shutting down")

// PollApp runs the app's enabled collectors once and records last_polled_at
// and last_error. Collector failures are logged, reported in last_error and
// do not stop the other collectors. The app's lock is taken before its row is
// read, so a concurrent change (UpdateApp / DeleteApp) never interleaves with
// a poll working from the old row.
func (s *Service) PollApp(ctx context.Context, id string, emit Emitter) (PollResult, error) {
	empty := PollResult{Warnings: []string{}}
	if s.Client == nil {
		return empty, ErrNotConfigured
	}
	if !s.beginPoll() {
		return empty, ErrStopped
	}
	defer s.polls.Done()
	if !s.tryLock(id) {
		return empty, ErrBusy
	}
	defer s.unlock(id)
	app, err := s.Store.Get(ctx, id)
	if err != nil {
		return empty, err
	}
	empty.App = app
	pctx, cancel := context.WithTimeout(ctx, s.pollTimeout)
	defer cancel()

	res := PollResult{Warnings: []string{}}
	var errs []string
	run := func(name string, on bool, fn func(context.Context, App, Emitter, *PollResult) error) {
		if !on {
			return
		}
		if err := fn(pctx, app, emit, &res); err != nil {
			s.log.Warn("play.collector_failed", "app_id", app.ID, "package", app.PackageName, "collector", name, "error", err.Error())
			errs = append(errs, name+": "+err.Error())
		}
	}
	run("reviews", app.ReviewsEnabled, s.collectReviews)
	run("tracks", app.TracksEnabled, s.collectTracks)
	run("reports", app.ReportsEnabled, s.collectReports)

	lastErr := truncate(strings.Join(errs, "; "), 2000)
	if err := s.Store.recordPoll(context.WithoutCancel(ctx), app.ID, s.now(), lastErr); err != nil {
		return res, err
	}
	updated, err := s.Store.Get(context.WithoutCancel(ctx), app.ID)
	if err != nil {
		return res, err
	}
	res.App = updated
	return res, nil
}

// ---- reviews ----

func stars(n int) string {
	if n < 0 {
		n = 0
	}
	if n > 5 {
		n = 5
	}
	return strings.Repeat("★", n) + strings.Repeat("☆", 5-n)
}

func reviewLevel(rating int) string {
	switch {
	case rating <= 2:
		return levels.Warning
	case rating == 3:
		return levels.Info
	default:
		return levels.Success
	}
}

func stampOf(r Review) reviewStamp {
	return reviewStamp{Sec: r.LastModified, Nanos: r.LastModifiedNano}
}

func (s *Service) collectReviews(ctx context.Context, app App, emit Emitter, res *PollResult) error {
	reviews, truncated, err := s.Client.ListReviews(ctx, app.PackageName)
	if err != nil {
		return err
	}
	if truncated {
		res.Warnings = append(res.Warnings, fmt.Sprintf("reviews: more than %d pages of recent reviews; older changes in this poll were not read", maxReviewPages))
	}
	st := app.reviews
	if st.Reviews == nil {
		st.Reviews = map[string]reviewStamp{}
	}
	if st.BaselinedAt == "" {
		for _, r := range reviews {
			st.Reviews[r.ReviewID] = stampOf(r)
		}
		st.BaselinedAt = ids.Format(s.now())
		pruneReviews(st.Reviews)
		return s.Store.saveReviews(context.WithoutCancel(ctx), app, st)
	}
	var failed error
	for _, r := range reviews {
		prev, seen := st.Reviews[r.ReviewID]
		if seen && !stampOf(r).after(prev) {
			continue
		}
		if _, err := emit(ctx, app.ProjectID, reviewEvent(app, r, seen)); err != nil {
			failed = err // leave it out of the state so the next poll retries
			continue
		}
		res.Emitted++
		st.Reviews[r.ReviewID] = stampOf(r)
	}
	pruneReviews(st.Reviews)
	if err := s.Store.saveReviews(context.WithoutCancel(ctx), app, st); err != nil {
		return err
	}
	if failed != nil {
		return fmt.Errorf("emit review event: %w", failed)
	}
	return nil
}

// pruneReviews keeps the MaxTrackedReviews most recently modified reviews.
func pruneReviews(m map[string]reviewStamp) {
	if len(m) <= MaxTrackedReviews {
		return
	}
	type kv struct {
		id string
		t  reviewStamp
	}
	all := make([]kv, 0, len(m))
	for k, v := range m {
		all = append(all, kv{k, v})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].t != all[j].t {
			return all[i].t.after(all[j].t)
		}
		return all[i].id < all[j].id
	})
	for _, e := range all[MaxTrackedReviews:] {
		delete(m, e.id)
	}
}

func reviewEvent(app App, r Review, updated bool) events.Input {
	verb := "New"
	if updated {
		verb = "Updated"
	}
	author := r.AuthorName
	if author == "" {
		author = "A user"
	}
	var meta []string
	if r.AppVersionName != "" || r.AppVersionCode != 0 {
		v := "v" + r.AppVersionName
		if r.AppVersionName == "" {
			v = "version"
		}
		if r.AppVersionCode != 0 {
			v += " (" + strconv.FormatInt(r.AppVersionCode, 10) + ")"
		}
		meta = append(meta, v)
	}
	device := r.DeviceName
	if device == "" {
		device = r.Device
	}
	if device != "" {
		meta = append(meta, device)
	}
	if r.AndroidOSVersion != 0 {
		meta = append(meta, "Android API "+strconv.Itoa(r.AndroidOSVersion))
	}
	body := r.Text
	sig := "— " + author
	if len(meta) > 0 {
		sig += " · " + strings.Join(meta, " · ")
	}
	if body == "" {
		body = "(rating only, no text)"
	}
	body = truncate(body, events.MaxBody-len(sig)-2) + "\n" + sig
	data := map[string]any{
		"package_name": app.PackageName, "review_id": r.ReviewID, "author_name": r.AuthorName, "star_rating": r.StarRating,
		"text": r.Text, "last_modified": time.Unix(r.LastModified, int64(r.LastModifiedNano)).UTC().Format(time.RFC3339Nano), "updated": updated,
		"language": r.Language, "device": r.Device, "device_name": r.DeviceName, "android_os_version": r.AndroidOSVersion,
		"app_version_code": r.AppVersionCode, "app_version_name": r.AppVersionName, "developer_replied": r.DeveloperReplied,
	}
	rh := sha256.New()
	_, _ = fmt.Fprintf(rh, "review\x00%s\x00%s\x00%s", app.PackageName, r.ReviewID, stampOf(r).String())
	return events.Input{
		ExternalID:  "play:review:" + hex.EncodeToString(rh.Sum(nil)),
		Source:      Source,
		Type:        "play.review",
		Level:       reviewLevel(r.StarRating),
		Title:       truncate(fmt.Sprintf("%s %s review — %s", stars(r.StarRating), verb, app.AppName), events.MaxTitle),
		Body:        body,
		Fingerprint: truncate("play:review:"+r.ReviewID, 200),
		OccurredAt:  time.Unix(r.LastModified, int64(r.LastModifiedNano)).UTC().Format(time.RFC3339Nano),
		Data:        mustJSON(data),
		Tags: map[string]string{"store": "google-play", "package": app.PackageName, "category": "review",
			"rating": strconv.Itoa(max(1, min(5, r.StarRating)))},
		Actions: []events.Action{
			{Label: "Reply in Play Console", URL: ConsoleURL},
			{Label: "View on Google Play", URL: "https://play.google.com/store/apps/details?id=" + app.PackageName + "&reviewId=" + r.ReviewID},
		},
	}
}

// ---- release tracks ----

type snapRelease struct {
	Name         string   `json:"name"`
	Status       string   `json:"status"`
	VersionCodes []string `json:"versionCodes"`
	UserFraction float64  `json:"userFraction,omitempty"`
}

func (r snapRelease) key() string {
	if r.Name != "" {
		return "n:" + r.Name
	}
	return "v:" + strings.Join(r.VersionCodes, ",")
}

// normaliseTracks builds the snapshot: track -> releases, deterministic order.
func normaliseTracks(tracks []Track) map[string][]snapRelease {
	out := map[string][]snapRelease{}
	for _, t := range tracks {
		rels := []snapRelease{}
		for _, r := range t.Releases {
			codes := append([]string(nil), r.VersionCodes...)
			sort.Strings(codes)
			if codes == nil {
				codes = []string{}
			}
			rels = append(rels, snapRelease{Name: r.Name, Status: r.Status, VersionCodes: codes, UserFraction: r.UserFraction})
		}
		sort.Slice(rels, func(i, j int) bool { return rels[i].key() < rels[j].key() })
		out[t.Track] = rels
	}
	return out
}

func trackLevel(status string) string {
	switch status {
	case "completed":
		return levels.Success
	case "halted":
		return levels.Warning
	default:
		return levels.Info
	}
}

func (s *Service) collectTracks(ctx context.Context, app App, emit Emitter, res *PollResult) error {
	tracks, err := s.Client.ListTracks(ctx, app.PackageName)
	if err != nil {
		return err
	}
	snap := normaliseTracks(tracks)
	b, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	if app.tracksSnapshot == "" {
		baselineID := ids.New("trk")
		return s.Store.saveTracks(context.WithoutCancel(ctx), app, string(b), app.tracksRev, baselineID)
	}
	var prev map[string][]snapRelease
	if err := json.Unmarshal([]byte(app.tracksSnapshot), &prev); err != nil {
		// A corrupt snapshot: start a new baseline rather than alert on everything.
		baselineID := ids.New("trk")
		return s.Store.saveTracks(context.WithoutCancel(ctx), app, string(b), app.tracksRev, baselineID)
	}
	baselineID := app.tracksBaselineID
	if baselineID == "" {
		baselineID = ids.New("trk")
		if err := s.Store.saveTracks(context.WithoutCancel(ctx), app, app.tracksSnapshot, app.tracksRev, baselineID); err != nil {
			return err
		}
	}
	// Every transition gets the next revision, paired with the persistent
	// baseline id in the hashed dedupe key: a state seen before
	// (halted -> inProgress -> halted) alerts again, a recreated or retargeted
	// app never collides with retained events, and a retry of this same
	// transition (rev not yet saved) still de-duplicates.
	rev := app.tracksRev + 1
	changed := false
	names := make([]string, 0, len(snap))
	for t := range snap {
		names = append(names, t)
	}
	sort.Strings(names)
	var failed error
	for _, track := range names {
		old := map[string]snapRelease{}
		for _, r := range prev[track] {
			old[r.key()] = r
		}
		for _, r := range snap[track] {
			o, existed := old[r.key()]
			var change string
			switch {
			case !existed:
				change = "added"
			case o.Status != r.Status:
				change = "status"
			case strings.Join(o.VersionCodes, ",") != strings.Join(r.VersionCodes, ","):
				change = "versions"
			case o.UserFraction != r.UserFraction:
				change = "rollout"
			default:
				continue
			}
			var before *snapRelease
			if existed {
				before = &o
			}
			changed = true
			if _, err := emit(ctx, app.ProjectID, trackEvent(app, track, r, before, change, baselineID, rev)); err != nil {
				failed = err
				continue
			}
			res.Emitted++
		}
	}
	if failed != nil {
		// Keep the old snapshot and revision so the next poll retries with the
		// same keys; dedupe stops repeats of the events that did go out.
		return fmt.Errorf("emit release event: %w", failed)
	}
	if !changed {
		rev = app.tracksRev
	}
	return s.Store.saveTracks(context.WithoutCancel(ctx), app, string(b), rev, baselineID)
}

func trackTitle(track string) string {
	switch track {
	case "production":
		return "Production"
	case "beta":
		return "Open testing"
	case "alpha":
		return "Closed testing"
	case "internal":
		return "Internal testing"
	}
	return track
}

func rolloutPct(f float64) string {
	p := math.Round(f*10000) / 100
	return strconv.FormatFloat(p, 'f', -1, 64) + "%"
}

func trackEvent(app App, track string, r snapRelease, before *snapRelease, change, baselineID string, rev int) events.Input {
	label := r.Name
	if label == "" {
		label = "versions " + strings.Join(r.VersionCodes, ", ")
	} else if len(r.VersionCodes) > 0 {
		label += " (" + strings.Join(r.VersionCodes, ", ") + ")"
	}
	status := map[string]string{"draft": "draft", "inProgress": "rolling out", "halted": "halted", "completed": "released"}[r.Status]
	if status == "" {
		status = r.Status
	}
	headline := status
	if r.Status == "inProgress" && r.UserFraction > 0 {
		headline += " to " + rolloutPct(r.UserFraction)
	}
	var lines []string
	switch change {
	case "added":
		lines = append(lines, "New release on the "+trackTitle(track)+" track.")
	case "status":
		lines = append(lines, "Status: "+before.Status+" → "+r.Status)
	case "versions":
		lines = append(lines, "Version codes: "+strings.Join(before.VersionCodes, ", ")+" → "+strings.Join(r.VersionCodes, ", "))
	case "rollout":
		lines = append(lines, "Rollout: "+rolloutPct(before.UserFraction)+" → "+rolloutPct(r.UserFraction))
	}
	kh := sha256.New()
	_, _ = fmt.Fprintf(kh, "track\x00%s\x00%s\x00%s\x00%d\x00", app.PackageName, track, baselineID, rev)
	_, _ = kh.Write(mustJSON(r))
	data := map[string]any{"package_name": app.PackageName, "track": track, "change": change, "release": r}
	if before != nil {
		data["previous"] = before
	}
	return events.Input{
		ExternalID:  "play:track:" + hex.EncodeToString(kh.Sum(nil)),
		Source:      Source,
		Type:        "play.release",
		Level:       trackLevel(r.Status),
		Title:       truncate(fmt.Sprintf("%s: %s %s — %s", trackTitle(track), label, headline, app.AppName), events.MaxTitle),
		Body:        strings.Join(lines, "\n"),
		Fingerprint: truncate("play:track:"+app.PackageName+":"+track, 200),
		Data:        mustJSON(data),
		Tags:        map[string]string{"store": "google-play", "package": app.PackageName, "category": "release", "track": track},
		Actions:     []events.Action{{Label: "Open Play Console", URL: ConsoleURL}},
	}
}
