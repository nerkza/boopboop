// Package delivery fans an event out to every pushable device, records the
// outcome in the deliveries table, and logs push.sent / push.failed.
package delivery

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/chrisgreg/boop/server/internal/apns"
	"github.com/chrisgreg/boop/server/internal/devices"
	"github.com/chrisgreg/boop/server/internal/events"
	"github.com/chrisgreg/boop/server/internal/events/levels"
	"github.com/chrisgreg/boop/server/internal/ids"
	"github.com/chrisgreg/boop/server/internal/projects"
	"github.com/chrisgreg/boop/server/internal/settings"
	"github.com/chrisgreg/boop/server/internal/silences"
)

// Sender is the subset of *apns.Client the dispatcher needs.
type Sender interface {
	Send(ctx context.Context, deviceToken string, n apns.Notification) (string, error)
}

// Statuses recorded in deliveries.status.
const (
	StatusSent    = "sent"
	StatusFailed  = "failed"
	StatusSkipped = "skipped"
)

// Delivery is one attempt to push an event to a device.
type Delivery struct {
	ID          string `json:"id"`
	EventID     string `json:"event_id"`
	DeviceID    string `json:"device_id"`
	DeviceName  string `json:"device_name"`
	Status      string `json:"status"`
	APNSID      string `json:"apns_id,omitempty"`
	Error       string `json:"error,omitempty"`
	AttemptedAt string `json:"attempted_at"`
}

// Dispatcher decides whether stored events are pushed and sends them.
//
// Every new event is stored with delivery_pending = 1 (see
// events.Store.CreateOrGet). Dispatch makes the push decision without regard
// to the caller's cancellation, and the push itself runs on the worker with a
// background context; the flag is cleared only once the push is suppressed,
// sent, failed or skipped. Start resumes every event still pending, so a
// cancelled request or a restart never drops a push.
type Dispatcher struct {
	db       *sql.DB
	devices  *devices.Store
	events   *events.Store
	silences *silences.Store
	settings *settings.Store
	projects *projects.Store
	sender   Sender // nil when APNs is not configured
	log      *slog.Logger
	timeout  time.Duration
	// Clock is used by the startup recovery; nil means time.Now.
	Clock func() time.Time

	queue chan job
	wg    sync.WaitGroup

	mu       sync.Mutex
	inflight map[string]struct{} // event ids being dispatched or queued
}

type job struct {
	event   events.Event
	project projects.Project
	claim   *cooldownClaim
}

// cooldownClaim is the push_cooldowns row an event claimed in Gate. It is
// released when every device delivery of that event failed.
type cooldownClaim struct {
	projectID, fingerprint, at, eventID string
}

// New returns a Dispatcher. sender may be nil, in which case deliveries are
// recorded as skipped.
func New(db *sql.DB, d *devices.Store, sender Sender, log *slog.Logger) *Dispatcher {
	return &Dispatcher{db: db, devices: d, events: events.New(db), silences: silences.New(db), settings: settings.New(db), projects: projects.New(db),
		sender: sender, log: log, timeout: 10 * time.Second, queue: make(chan job, 1024), inflight: map[string]struct{}{}}
}

func (d *Dispatcher) now() time.Time {
	if d.Clock != nil {
		return d.Clock()
	}
	return time.Now()
}

// Start resumes every event left with delivery_pending = 1 (a push cut short
// by a restart), then runs the background worker until ctx is cancelled.
// Jobs still queued at shutdown stay pending in the database and are resumed
// by the next Start.
func (d *Dispatcher) Start(ctx context.Context) {
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case j := <-d.queue:
				d.deliver(context.Background(), j.event, j.project, j.claim)
				d.release(j.event.ID)
			}
		}
	}()
	d.Recover(ctx)
}

// Recover dispatches every event still marked delivery_pending, oldest first.
// Events already being dispatched in this process are skipped.
func (d *Dispatcher) Recover(ctx context.Context) int {
	ids, err := d.events.Pending(ctx, 10000)
	if err != nil {
		d.log.Error("push.recover_failed", "error", err.Error())
		return 0
	}
	n := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		if !d.acquire(id) {
			continue
		}
		e, err := d.events.Get(ctx, id)
		if err != nil {
			d.release(id)
			d.log.Error("push.recover_failed", "event_id", id, "error", err.Error())
			continue
		}
		p, err := d.projects.Get(ctx, e.ProjectID)
		if err != nil {
			d.release(id)
			_ = d.events.ClearPending(ctx, id)
			d.log.Error("push.recover_failed", "event_id", id, "error", err.Error())
			continue
		}
		d.log.Info("push.recovered", "event_id", id)
		d.dispatch(ctx, e, p, d.now())
		n++
	}
	return n
}

// acquire marks an event as being dispatched; false when it already is.
func (d *Dispatcher) acquire(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, busy := d.inflight[id]; busy {
		return false
	}
	d.inflight[id] = struct{}{}
	return true
}

func (d *Dispatcher) release(id string) {
	d.mu.Lock()
	delete(d.inflight, id)
	d.mu.Unlock()
}

// Wait blocks until the worker has stopped.
func (d *Dispatcher) Wait() { d.wg.Wait() }

// Enqueue schedules delivery without blocking the caller, skipping the push
// decision (Dispatch is the normal path). If the queue is full the event is
// delivered synchronously instead. An event already being dispatched is left
// alone.
func (d *Dispatcher) Enqueue(e events.Event, p projects.Project) {
	if d.acquire(e.ID) {
		d.enqueue(e, p, nil)
	}
}

func (d *Dispatcher) enqueue(e events.Event, p projects.Project, claim *cooldownClaim) {
	select {
	case d.queue <- job{event: e, project: p, claim: claim}:
	default:
		d.deliver(context.Background(), e, p, claim)
		d.release(e.ID)
	}
}

// Dispatch runs the push decision for a freshly stored event: silence rule,
// then Gate (project notify/min_level, quiet hours, cooldown). A suppressed
// event records its reason and leaves the pending queue; otherwise the push
// is queued on the worker. ctx cancellation is ignored: once the event is
// committed, a client that disconnects must not drop its push. The returned
// event carries the silence / suppression outcome.
func (d *Dispatcher) Dispatch(ctx context.Context, e events.Event, p projects.Project, now time.Time) events.Event {
	ctx = context.WithoutCancel(ctx)
	if !d.acquire(e.ID) {
		return e // a recovery pass already owns it
	}
	if pending, err := d.events.IsPending(ctx, e.ID); err == nil && !pending {
		// Already decided (for example by a recovery pass): never push twice.
		d.release(e.ID)
		if got, err := d.events.Get(ctx, e.ID); err == nil {
			return got
		}
		return e
	}
	return d.dispatch(ctx, e, p, now)
}

// dispatch is Dispatch for an event the caller has acquired.
func (d *Dispatcher) dispatch(ctx context.Context, e events.Event, p projects.Project, now time.Time) events.Event {
	ctx = context.WithoutCancel(ctx)
	if d.ApplySilence(ctx, &e, now) {
		d.release(e.ID)
		return e
	}
	prefs, err := d.settings.Preferences(ctx)
	if err != nil {
		d.log.Error("settings.read_failed", "error", err.Error())
	}
	reason, claim, err := d.gate(ctx, e, p, prefs, now)
	if err != nil {
		// Fail open: a broken cooldown table must not swallow alerts.
		d.log.Error("push.gate_failed", "event_id", e.ID, "error", err.Error())
		reason, claim = "", nil
	}
	if reason != "" {
		if err := d.events.SetSuppressed(ctx, e.ID, reason); err != nil {
			d.log.Error("event.suppress_record_failed", "error", err.Error())
		}
		e.SuppressedReason = reason
		d.log.Info("event.suppressed", "event_id", e.ID, "reason", reason)
		d.release(e.ID)
		return e
	}
	d.enqueue(e, p, claim)
	return e
}

// ApplySilence marks e as silenced when an active rule matches and reports
// whether it did. A silenced event leaves the pending delivery queue.
func (d *Dispatcher) ApplySilence(ctx context.Context, e *events.Event, now time.Time) bool {
	rule, err := d.silences.Match(ctx, silences.EventMatchInput{ProjectID: e.ProjectID, Fingerprint: e.Fingerprint, Title: e.Title,
		Source: e.Source, Type: e.Type, Level: e.Level, Tags: e.Tags}, now)
	if err != nil {
		d.log.Error("silence.match_failed", "error", err.Error())
		return false
	}
	if rule == nil {
		return false
	}
	if err := d.events.SetSilence(ctx, e.ID, rule.ID); err != nil {
		d.log.Error("silence.record_failed", "error", err.Error())
	}
	e.SilenceID, e.Silenced, e.SuppressedReason = rule.ID, true, events.SuppressedSilence
	d.log.Info("event.silenced", "event_id", e.ID, "silence_id", rule.ID)
	return true
}

// Deliver pushes e to every registered device synchronously and returns the
// recorded deliveries. It always clears the event's delivery_pending flag.
func (d *Dispatcher) Deliver(ctx context.Context, e events.Event, p projects.Project) []Delivery {
	return d.deliver(ctx, e, p, nil)
}

func (d *Dispatcher) deliver(ctx context.Context, e events.Event, p projects.Project, claim *cooldownClaim) []Delivery {
	defer func() {
		if err := d.events.ClearPending(context.WithoutCancel(ctx), e.ID); err != nil {
			d.log.Error("push.clear_pending_failed", "event_id", e.ID, "error", err.Error())
		}
	}()
	if !p.Notify || !levels.AtLeast(e.Level, p.MinLevel) {
		return nil
	}
	devs, err := d.devices.Pushable(ctx)
	if err != nil {
		d.log.Error("push.failed", "event_id", e.ID, "error", err.Error())
		return nil
	}
	prefs, err := d.settings.Preferences(ctx)
	if err != nil {
		d.log.Error("push.preferences_failed", "event_id", e.ID, "error", err.Error())
	}
	n := apns.Notification{
		Title:             p.Name + " · " + e.Title,
		Body:              e.Body,
		EventID:           e.ID,
		ProjectID:         p.ID,
		Prominent:         e.Level == levels.Critical,
		Sound:             ResolveSound(p, prefs, e.Level),
		InterruptionLevel: ResolveInterruptionLevel(p, prefs, e.Level),
		ThreadID:          p.ID,
		Level:             e.Level,
		ProjectName:       p.Name,
		ProjectColor:      p.Color,
		Tags:              e.Tags,
	}
	var unread int
	if err := d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE read_at IS NULL`).Scan(&unread); err == nil {
		n.Badge = &unread
	}
	for _, a := range e.Actions {
		n.Actions = append(n.Actions, apns.Action{Label: a.Label, URL: a.URL})
	}
	if n.Body == "" {
		n.Body = e.Title
		n.Title = p.Name
	}
	// Skip devices that already have a recorded sent delivery for this event
	// (e.g. when Recover resumes after a crash partway through the device list).
	alreadySent := map[string]bool{}
	if rows, err := d.db.QueryContext(ctx, `SELECT device_id FROM deliveries WHERE event_id = ? AND status = ?`, e.ID, StatusSent); err == nil {
		for rows.Next() {
			var did string
			if rows.Scan(&did) == nil {
				alreadySent[did] = true
			}
		}
		rows.Close()
	}
	var out []Delivery
	// Count previously sent deliveries (even if that device later lost its
	// push token) so recovery does not falsely release the cooldown when a
	// remaining device fails.
	sent, failed := len(alreadySent), 0
	for _, dev := range devs {
		if alreadySent[dev.ID] {
			continue
		}
		rec := Delivery{ID: ids.New("dlv"), EventID: e.ID, DeviceID: dev.ID, DeviceName: dev.Name, AttemptedAt: ids.Now()}
		if d.sender == nil {
			rec.Status = StatusSkipped
			rec.Error = "APNs is not configured"
		} else {
			sctx, cancel := context.WithTimeout(ctx, d.timeout)
			apnsID, err := d.sender.Send(sctx, *dev.DeviceToken, n)
			cancel()
			if err != nil {
				failed++
				rec.Status = StatusFailed
				rec.Error = err.Error()
				var ae *apns.Error
				if errors.As(err, &ae) && ae.Unregistered() {
					_ = d.devices.ClearToken(ctx, dev.ID)
				}
				d.log.Warn("push.failed", "event_id", e.ID, "device_id", dev.ID, "error", rec.Error)
			} else {
				sent++
				rec.Status = StatusSent
				rec.APNSID = apnsID
				d.log.Info("push.sent", "event_id", e.ID, "device_id", dev.ID, "apns_id", apnsID)
			}
		}
		if _, err := d.db.ExecContext(ctx, `INSERT INTO deliveries (id, event_id, device_id, status, apns_id, error, attempted_at, created_at) VALUES (?,?,?,?,?,?,?,?)`,
			rec.ID, rec.EventID, rec.DeviceID, rec.Status, rec.APNSID, rec.Error, rec.AttemptedAt, rec.AttemptedAt); err != nil {
			d.log.Error("delivery.record_failed", "error", err.Error())
		}
		out = append(out, rec)
	}
	if claim != nil && sent == 0 && failed > 0 {
		d.releaseCooldown(context.WithoutCancel(ctx), *claim)
	}
	return out
}

// releaseCooldown gives back a cooldown slot whose push reached no device, so
// the next occurrence is not held back by a push nobody received. Only this
// attempt's own claim is removed; a newer claim by another event stays.
func (d *Dispatcher) releaseCooldown(ctx context.Context, c cooldownClaim) {
	res, err := d.db.ExecContext(ctx, `DELETE FROM push_cooldowns WHERE project_id = ? AND fingerprint = ? AND last_pushed_at = ? AND last_event_id = ?`,
		c.projectID, c.fingerprint, c.at, c.eventID)
	if err != nil {
		d.log.Error("push.cooldown_release_failed", "event_id", c.eventID, "error", err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		d.log.Info("push.cooldown_released", "event_id", c.eventID, "fingerprint", c.fingerprint)
	}
}

// ResolveSound picks the push sound: the project's override, else the level's
// configured sound, else the system default.
func ResolveSound(p projects.Project, prefs settings.Preferences, level string) string {
	if p.PushSound != "" && p.PushSound != settings.SoundDefault {
		return p.PushSound
	}
	if lp, ok := prefs.LevelPushConfig[level]; ok && lp.Sound != "" {
		return lp.Sound
	}
	return settings.SoundDefault
}

// ResolveInterruptionLevel picks the interruption level: the project's
// override, else the level's configured value, else time-sensitive for
// critical events and active for the rest.
func ResolveInterruptionLevel(p projects.Project, prefs settings.Preferences, level string) string {
	if p.InterruptionLevel != "" && p.InterruptionLevel != settings.InterruptionAuto {
		return p.InterruptionLevel
	}
	if lp, ok := prefs.LevelPushConfig[level]; ok && lp.InterruptionLevel != "" && lp.InterruptionLevel != settings.InterruptionAuto {
		return lp.InterruptionLevel
	}
	if level == levels.Critical {
		return settings.InterruptionTimeSensitive
	}
	return settings.InterruptionActive
}

// Gate decides whether a freshly stored (and not silenced) event should be
// pushed. It returns "" to push, or the events.Suppressed* reason it was held
// back. Checks run in order: project notify, project min_level, quiet hours,
// then the fingerprint cooldown. Passing the cooldown claims it, so call Gate
// once per event, just before Enqueue.
//
// Project cooldown_seconds: 0 inherits the global default, -1 turns the
// cooldown off for the project, > 0 is the project's own window.
func (d *Dispatcher) Gate(ctx context.Context, e events.Event, p projects.Project, prefs settings.Preferences, now time.Time) (string, error) {
	reason, _, err := d.gate(ctx, e, p, prefs, now)
	return reason, err
}

func (d *Dispatcher) gate(ctx context.Context, e events.Event, p projects.Project, prefs settings.Preferences, now time.Time) (string, *cooldownClaim, error) {
	if !p.Notify {
		return events.SuppressedProjectDisabled, nil, nil
	}
	if !levels.AtLeast(e.Level, p.MinLevel) {
		return events.SuppressedBelowMinLevel, nil, nil
	}
	if prefs.QuietHours.IsActive(now) && !prefs.QuietHours.Bypasses(e.Level) {
		return events.SuppressedQuietHours, nil, nil
	}
	cooldown := p.CooldownSeconds
	switch {
	case cooldown < 0:
		cooldown = 0 // explicitly off for this project
	case cooldown == 0:
		cooldown = prefs.DefaultCooldownSeconds
	}
	if cooldown > 0 && e.Fingerprint != "" {
		ok, err := d.claimCooldown(ctx, p.ID, e.Fingerprint, e.Level, e.ID, time.Duration(cooldown)*time.Second, now)
		if err != nil {
			return "", nil, err
		}
		if !ok {
			return events.SuppressedCooldown, nil, nil
		}
		return "", &cooldownClaim{projectID: p.ID, fingerprint: e.Fingerprint, at: ids.Format(now), eventID: e.ID}, nil
	}
	return "", nil, nil
}

// claimCooldown atomically records a push for (project, fingerprint) unless
// one happened within window. A critical event still pushes when the last
// push for that fingerprint was below critical (escalation), and an event
// re-claims its own slot (a resumed delivery). It reports whether the push
// may go ahead.
func (d *Dispatcher) claimCooldown(ctx context.Context, projectID, fingerprint, level, eventID string, window time.Duration, now time.Time) (bool, error) {
	res, err := d.db.ExecContext(ctx, `INSERT INTO push_cooldowns (project_id, fingerprint, last_pushed_at, last_level, last_event_id) VALUES (?,?,?,?,?)
		ON CONFLICT(project_id, fingerprint) DO UPDATE SET last_pushed_at = excluded.last_pushed_at, last_level = excluded.last_level, last_event_id = excluded.last_event_id
		WHERE push_cooldowns.last_pushed_at <= ? OR (excluded.last_level = 'critical' AND push_cooldowns.last_level <> 'critical')
			OR (excluded.last_event_id <> '' AND push_cooldowns.last_event_id = excluded.last_event_id)`,
		projectID, fingerprint, ids.Format(now), level, eventID, ids.Format(now.Add(-window)))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// PruneCooldowns removes cooldown rows older than the longest possible window.
func (d *Dispatcher) PruneCooldowns(ctx context.Context, now time.Time) error {
	_, err := d.db.ExecContext(ctx, `DELETE FROM push_cooldowns WHERE last_pushed_at < ?`,
		ids.Format(now.Add(-settings.MaxCooldownSeconds*time.Second)))
	return err
}

// ForEvent lists deliveries recorded for an event.
func (d *Dispatcher) ForEvent(ctx context.Context, eventID string) ([]Delivery, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT dl.id, dl.event_id, dl.device_id, COALESCE(dv.name, ''), dl.status, dl.apns_id, dl.error, dl.attempted_at
		FROM deliveries dl LEFT JOIN devices dv ON dv.id = dl.device_id WHERE dl.event_id = ? ORDER BY dl.attempted_at DESC`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Delivery{}
	for rows.Next() {
		var r Delivery
		if err := rows.Scan(&r.ID, &r.EventID, &r.DeviceID, &r.DeviceName, &r.Status, &r.APNSID, &r.Error, &r.AttemptedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Last returns the most recent delivery attempt, if any.
func (d *Dispatcher) Last(ctx context.Context) (*Delivery, error) {
	var r Delivery
	err := d.db.QueryRowContext(ctx, `SELECT dl.id, dl.event_id, dl.device_id, COALESCE(dv.name, ''), dl.status, dl.apns_id, dl.error, dl.attempted_at
		FROM deliveries dl LEFT JOIN devices dv ON dv.id = dl.device_id ORDER BY dl.attempted_at DESC LIMIT 1`).
		Scan(&r.ID, &r.EventID, &r.DeviceID, &r.DeviceName, &r.Status, &r.APNSID, &r.Error, &r.AttemptedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}
