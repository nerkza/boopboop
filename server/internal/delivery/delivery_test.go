package delivery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/chrisgreg/boop/server/internal/apns"
	"github.com/chrisgreg/boop/server/internal/database"
	"github.com/chrisgreg/boop/server/internal/devices"
	"github.com/chrisgreg/boop/server/internal/events"
	"github.com/chrisgreg/boop/server/internal/events/redact"
	"github.com/chrisgreg/boop/server/internal/projects"
	"github.com/chrisgreg/boop/server/internal/settings"
)

func newDispatcher(t *testing.T) *Dispatcher {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "boop.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`INSERT INTO projects (id, name, slug, api_key_hash, created_at, updated_at) VALUES ('prj_a','A','a','h','','')`); err != nil {
		t.Fatal(err)
	}
	return New(db, devices.New(db), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

var base = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

func TestGateOrder(t *testing.T) {
	d := newDispatcher(t)
	ctx := context.Background()
	p := projects.Project{ID: "prj_a", Notify: true, MinLevel: "warning"}
	prefs := settings.Preferences{QuietHours: settings.QuietHours{Enabled: true, Start: "11:00", End: "13:00", Timezone: "UTC", BypassLevel: "error"}}
	check := func(name string, e events.Event, p projects.Project, want string) {
		t.Helper()
		got, err := d.Gate(ctx, e, p, prefs, base)
		if err != nil || got != want {
			t.Errorf("%s: got %q (%v) want %q", name, got, err, want)
		}
	}
	off := p
	off.Notify = false
	check("disabled", events.Event{Level: "critical"}, off, events.SuppressedProjectDisabled)
	check("below min", events.Event{Level: "info"}, p, events.SuppressedBelowMinLevel)
	check("quiet", events.Event{Level: "warning"}, p, events.SuppressedQuietHours)
	check("quiet bypass", events.Event{Level: "error"}, p, "")
	prefs.QuietHours.BypassLevel = ""
	check("no bypass", events.Event{Level: "critical"}, p, events.SuppressedQuietHours)
	prefs.QuietHours.Enabled = false
	check("push", events.Event{Level: "warning"}, p, "")
}

func TestGateCooldown(t *testing.T) {
	d := newDispatcher(t)
	ctx := context.Background()
	p := projects.Project{ID: "prj_a", Notify: true, MinLevel: "info"}
	prefs := settings.Preferences{DefaultCooldownSeconds: 600}
	gate := func(level, fp string, at time.Time) string {
		t.Helper()
		r, err := d.Gate(ctx, events.Event{Level: level, Fingerprint: fp}, p, prefs, at)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := gate("error", "fp1", base); r != "" {
		t.Fatalf("first push suppressed: %q", r)
	}
	if r := gate("error", "fp1", base.Add(5*time.Minute)); r != events.SuppressedCooldown {
		t.Fatalf("repeat within window: %q", r)
	}
	if r := gate("error", "fp2", base.Add(5*time.Minute)); r != "" {
		t.Fatalf("other fingerprint suppressed: %q", r)
	}
	if r := gate("error", "", base.Add(5*time.Minute)); r != "" {
		t.Fatalf("no fingerprint is never cooled down: %q", r)
	}
	// Escalation to critical pushes once, then critical is cooled down too.
	if r := gate("critical", "fp1", base.Add(6*time.Minute)); r != "" {
		t.Fatalf("critical escalation suppressed: %q", r)
	}
	if r := gate("critical", "fp1", base.Add(7*time.Minute)); r != events.SuppressedCooldown {
		t.Fatalf("second critical within window: %q", r)
	}
	// The window restarts from the last push (06:00): 15:59 later is still inside.
	if r := gate("error", "fp1", base.Add(15*time.Minute+59*time.Second)); r != events.SuppressedCooldown {
		t.Fatalf("still in window: %q", r)
	}
	if r := gate("error", "fp1", base.Add(16*time.Minute)); r != "" {
		t.Fatalf("after window: %q", r)
	}
	// A project cooldown overrides the default.
	p.CooldownSeconds = 30
	if r := gate("error", "fp2", base.Add(5*time.Minute+31*time.Second)); r != "" {
		t.Fatalf("project cooldown should be 30s: %q", r)
	}
	// Disabled cooldown never suppresses.
	p.CooldownSeconds, prefs.DefaultCooldownSeconds = 0, 0
	for i := 0; i < 3; i++ {
		if r := gate("error", "fp3", base); r != "" {
			t.Fatalf("cooldown off: %q", r)
		}
	}
	if err := d.PruneCooldowns(ctx, base.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.db.QueryRow(`SELECT COUNT(*) FROM push_cooldowns`).Scan(&n); err != nil || n != 0 {
		t.Errorf("prune left %d rows", n)
	}
}

func TestResolveSoundAndInterruption(t *testing.T) {
	prefs := settings.Preferences{LevelPushConfig: map[string]settings.LevelPush{
		"error":    {Sound: "bell", InterruptionLevel: "time-sensitive"},
		"info":     {Sound: "none", InterruptionLevel: "passive"},
		"critical": {Sound: "default", InterruptionLevel: "auto"},
	}}
	auto := projects.Project{PushSound: "default", InterruptionLevel: "auto"}
	custom := projects.Project{PushSound: "chime", InterruptionLevel: "active"}
	cases := []struct {
		p             projects.Project
		level         string
		sound, level2 string
	}{
		{auto, "error", "bell", "time-sensitive"},
		{auto, "info", "none", "passive"},
		{auto, "critical", "default", "time-sensitive"},
		{auto, "warning", "default", "active"},
		{custom, "error", "chime", "active"},
		{custom, "critical", "chime", "active"},
		{projects.Project{}, "success", "default", "active"},
	}
	for _, c := range cases {
		if got := ResolveSound(c.p, prefs, c.level); got != c.sound {
			t.Errorf("sound %+v %s = %q want %q", c.p, c.level, got, c.sound)
		}
		if got := ResolveInterruptionLevel(c.p, prefs, c.level); got != c.level2 {
			t.Errorf("interruption %+v %s = %q want %q", c.p, c.level, got, c.level2)
		}
	}
}

type failSender struct{ calls int }

func (f *failSender) Send(context.Context, string, apns.Notification) (string, error) {
	f.calls++
	return "", errors.New("apns down")
}

func addPhone(t *testing.T, d *Dispatcher) {
	t.Helper()
	if _, err := d.db.Exec(`INSERT INTO devices (id, name, device_token, credential_hash, created_at, updated_at) VALUES ('dev_1','phone','tok','c','','')`); err != nil {
		t.Fatal(err)
	}
}

// A cooldown slot whose push reached no device is given back, but only when
// it is still this attempt's own claim.
func TestCooldownReleasedWhenEveryDeliveryFails(t *testing.T) {
	d := newDispatcher(t)
	addPhone(t, d)
	fs := &failSender{}
	d.sender = fs
	ctx := context.Background()
	p := projects.Project{ID: "prj_a", Name: "A", Notify: true, MinLevel: "info"}
	prefs := settings.Preferences{DefaultCooldownSeconds: 600}
	e := events.Event{ID: "evt_1", ProjectID: "prj_a", Level: "error", Fingerprint: "fp", Title: "x"}
	reason, claim, err := d.gate(ctx, e, p, prefs, base)
	if err != nil || reason != "" || claim == nil {
		t.Fatalf("gate: %q %v %v", reason, claim, err)
	}
	d.deliver(ctx, e, p, claim)
	if fs.calls != 1 {
		t.Fatalf("send calls = %d", fs.calls)
	}
	var n int
	if err := d.db.QueryRow(`SELECT COUNT(*) FROM push_cooldowns`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("cooldown kept after total failure: %d %v", n, err)
	}
	// The next occurrence may push again right away.
	if r, err := d.Gate(ctx, events.Event{ID: "evt_2", Level: "error", Fingerprint: "fp"}, p, prefs, base.Add(time.Minute)); err != nil || r != "" {
		t.Fatalf("after release: %q %v", r, err)
	}
	// A newer claim by another event is never removed by an older attempt.
	d.releaseCooldown(ctx, *claim)
	if err := d.db.QueryRow(`SELECT COUNT(*) FROM push_cooldowns WHERE last_event_id = 'evt_2'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("newer claim deleted: %d %v", n, err)
	}
}

// A resumed delivery of the same event re-claims its own cooldown slot
// instead of being suppressed by itself.
func TestCooldownReclaimBySameEvent(t *testing.T) {
	d := newDispatcher(t)
	ctx := context.Background()
	p := projects.Project{ID: "prj_a", Notify: true, MinLevel: "info"}
	prefs := settings.Preferences{DefaultCooldownSeconds: 600}
	e := events.Event{ID: "evt_1", Level: "error", Fingerprint: "fp"}
	if r, _ := d.Gate(ctx, e, p, prefs, base); r != "" {
		t.Fatalf("first: %q", r)
	}
	if r, _ := d.Gate(ctx, e, p, prefs, base.Add(time.Minute)); r != "" {
		t.Fatalf("same event re-gated: %q", r)
	}
	if r, _ := d.Gate(ctx, events.Event{ID: "evt_2", Level: "error", Fingerprint: "fp"}, p, prefs, base.Add(2*time.Minute)); r != events.SuppressedCooldown {
		t.Fatalf("other event: %q", r)
	}
}

// Project cooldown_seconds = -1 is off even with a global default.
func TestGateProjectCooldownOff(t *testing.T) {
	d := newDispatcher(t)
	ctx := context.Background()
	p := projects.Project{ID: "prj_a", Notify: true, MinLevel: "info", CooldownSeconds: -1}
	prefs := settings.Preferences{DefaultCooldownSeconds: 600}
	for i := 0; i < 3; i++ {
		if r, err := d.Gate(ctx, events.Event{ID: fmt.Sprint("evt_", i), Level: "error", Fingerprint: "fp"}, p, prefs, base); err != nil || r != "" {
			t.Fatalf("call %d: %q %v", i, r, err)
		}
	}
}

// Dispatch with an already-cancelled context still delivers and clears the
// pending flag.
func TestDispatchIgnoresCancelledContext(t *testing.T) {
	d := newDispatcher(t)
	addPhone(t, d)
	ok := &okSender{}
	d.sender = ok
	ev, err := d.events.Create(context.Background(), "prj_a", events.Input{Title: "boom", Level: "error"}, redact.New())
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(context.Background())
	defer func() { stop(); d.Wait() }()
	d.Start(runCtx) // nothing to recover? the event above is pending and gets recovered here
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d.Dispatch(ctx, ev, projects.Project{ID: "prj_a", Name: "A", Notify: true, MinLevel: "info"}, base)
	deadline := time.Now().Add(2 * time.Second)
	for {
		pending, _ := d.events.IsPending(context.Background(), ev.ID)
		if !pending && ok.count() >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pending=%v sends=%d", pending, ok.count())
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if ok.count() != 1 {
		t.Errorf("sends = %d, want exactly 1 (recovery and Dispatch must not both push)", ok.count())
	}
}

type okSender struct {
	mu sync.Mutex
	n  int
}

func (o *okSender) Send(context.Context, string, apns.Notification) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.n++
	return "id", nil
}

func (o *okSender) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.n
}

// If recovery resumes an event after one device already succeeded before a
// crash, only devices without a recorded sent delivery receive a push — and
// even if that earlier recipient later lost its push token while remaining
// devices fail, the cooldown slot is kept rather than falsely released.
func TestRecoverSkipsAlreadySentDevices(t *testing.T) {
	d := newDispatcher(t)
	addPhone(t, d)
	if _, err := d.db.Exec(`INSERT INTO devices (id, name, device_token, credential_hash, created_at, updated_at) VALUES ('dev_2','iPad','tok_ipad','c2','','')`); err != nil {
		t.Fatal(err)
	}
	proj := projects.Project{ID: "prj_a", Name: "A", Notify: true, MinLevel: "info"}
	ev, _, err := d.events.CreateOrGet(context.Background(), proj.ID, events.Input{Title: "Partial crash", Level: "error", Fingerprint: "fp-crash"}, redact.New())
	if err != nil {
		t.Fatal(err)
	}
	// Record that dev_1 already got the push before the simulated crash.
	if _, err := d.db.Exec(`INSERT INTO deliveries (id, event_id, device_id, status, apns_id, error, attempted_at, created_at) VALUES ('dlv_prev', ?, 'dev_1', 'sent', 'apns_1', '', '2026-11-26T18:00:00Z', '2026-11-26T18:00:00Z')`,
		ev.ID); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var sentTo []string
	d.sender = senderFunc(func(_ context.Context, tok string, _ apns.Notification) (string, error) {
		mu.Lock()
		sentTo = append(sentTo, tok)
		mu.Unlock()
		return "apns_2", nil
	})
	runCtx, stop := context.WithCancel(context.Background())
	defer func() { stop(); d.Wait() }()
	d.Start(runCtx)
	deadline := time.Now().Add(2 * time.Second)
	for {
		pending, _ := d.events.IsPending(context.Background(), ev.ID)
		if !pending {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Recover did not finish pending event")
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	got := append([]string(nil), sentTo...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "tok_ipad" {
		t.Fatalf("sentTo = %v, want [tok_ipad]", got)
	}

	// Now verify cooldown retention when the previously-sent device lost its
	// token before recovery and the only remaining device fails.
	d2 := newDispatcher(t)
	addPhone(t, d2)
	if _, err := d2.db.Exec(`INSERT INTO devices (id, name, device_token, credential_hash, created_at, updated_at) VALUES ('dev_2','iPad','tok_ipad','c2','','')`); err != nil {
		t.Fatal(err)
	}
	ev2, _, err := d2.events.CreateOrGet(context.Background(), proj.ID, events.Input{Title: "Cooldown keep", Level: "error", Fingerprint: "fp-keep"}, redact.New())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d2.db.Exec(`INSERT INTO deliveries (id, event_id, device_id, status, apns_id, error, attempted_at, created_at) VALUES ('dlv_prev2', ?, 'dev_1', 'sent', 'apns_1', '', '2026-11-26T18:00:00Z', '2026-11-26T18:00:00Z')`,
		ev2.ID); err != nil {
		t.Fatal(err)
	}
	// dev_1 is no longer pushable (token cleared), while dev_2 fails.
	if _, err := d2.db.Exec(`UPDATE devices SET device_token = NULL WHERE id = 'dev_1'`); err != nil {
		t.Fatal(err)
	}
	prefs := settings.Preferences{DefaultCooldownSeconds: 600}
	reason, claim, err := d2.gate(context.Background(), ev2, proj, prefs, base)
	if err != nil || reason != "" || claim == nil {
		t.Fatalf("gate: %q %v %v", reason, claim, err)
	}
	d2.sender = &failSender{}
	d2.deliver(context.Background(), ev2, proj, claim)
	var cooldownRows int
	if err := d2.db.QueryRow(`SELECT COUNT(*) FROM push_cooldowns WHERE fingerprint = 'fp-keep'`).Scan(&cooldownRows); err != nil || cooldownRows != 1 {
		t.Fatalf("cooldown must remain after prior sent delivery: rows=%d err=%v", cooldownRows, err)
	}
}

type senderFunc func(context.Context, string, apns.Notification) (string, error)

func (f senderFunc) Send(ctx context.Context, token string, n apns.Notification) (string, error) {
	return f(ctx, token, n)
}
