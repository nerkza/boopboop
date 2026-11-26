package settings

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/chrisgreg/boop/server/internal/database"
)

func at(t *testing.T, tz, clock string) time.Time {
	t.Helper()
	loc, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := time.ParseInLocation("2006-01-02 15:04", clock, loc)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

func TestQuietHoursOvernightWindow(t *testing.T) {
	q := QuietHours{Enabled: true, Start: "23:00", End: "07:00", Timezone: "UTC", BypassLevel: "critical"}
	for clock, want := range map[string]bool{
		"2026-11-26 22:59": false,
		"2026-11-26 23:00": true, // start is inclusive
		"2026-11-26 23:59": true,
		"2026-11-27 00:00": true, // across midnight
		"2026-11-27 03:30": true,
		"2026-11-27 06:59": true,
		"2026-11-27 07:00": false, // end is exclusive
		"2026-11-27 12:00": false,
	} {
		if got := q.IsActive(at(t, "UTC", clock)); got != want {
			t.Errorf("%s: active=%v want %v", clock, got, want)
		}
	}
}

func TestQuietHoursSameDayWindow(t *testing.T) {
	q := QuietHours{Enabled: true, Start: "13:00", End: "14:00", Timezone: "UTC"}
	for clock, want := range map[string]bool{
		"2026-11-26 12:59": false,
		"2026-11-26 13:00": true,
		"2026-11-26 13:59": true,
		"2026-11-26 14:00": false,
		"2026-11-26 00:30": false,
	} {
		if got := q.IsActive(at(t, "UTC", clock)); got != want {
			t.Errorf("%s: active=%v want %v", clock, got, want)
		}
	}
}

func TestQuietHoursTimezones(t *testing.T) {
	// 22:00-07:00 in New York. 03:30 UTC = 22:30 EST (previous day) -> quiet.
	ny := QuietHours{Enabled: true, Start: "22:00", End: "07:00", Timezone: "America/New_York"}
	if !ny.IsActive(at(t, "UTC", "2026-11-27 03:30")) {
		t.Error("03:30Z is 22:30 in New York: should be quiet")
	}
	if ny.IsActive(at(t, "UTC", "2026-11-26 13:00")) {
		t.Error("13:00Z is 08:00 in New York: should not be quiet")
	}
	// Tokyo has no DST: 23:00-07:00 JST. 15:00 UTC = 00:00 JST -> quiet.
	tk := QuietHours{Enabled: true, Start: "23:00", End: "07:00", Timezone: "Asia/Tokyo"}
	if !tk.IsActive(at(t, "UTC", "2026-11-26 15:00")) {
		t.Error("15:00Z is midnight in Tokyo")
	}
	if tk.IsActive(at(t, "UTC", "2026-11-26 22:00")) {
		t.Error("22:00Z is 07:00 in Tokyo (end exclusive)")
	}
	// London across the October DST change: 23:00-07:00 local. On 2026-10-25
	// clocks go back at 02:00 BST; 06:30 UTC is 06:30 GMT -> still quiet.
	ldn := QuietHours{Enabled: true, Start: "23:00", End: "07:00", Timezone: "Europe/London"}
	if !ldn.IsActive(at(t, "UTC", "2026-10-25 06:30")) {
		t.Error("06:30Z on 25 Oct is 06:30 GMT: quiet")
	}
	// The day before (BST, UTC+1) 06:30 UTC is 07:30 local: not quiet.
	if ldn.IsActive(at(t, "UTC", "2026-10-24 06:30")) {
		t.Error("06:30Z on 24 Oct is 07:30 BST: not quiet")
	}
	// Disabled never applies.
	off := ldn
	off.Enabled = false
	if off.IsActive(at(t, "UTC", "2026-10-25 01:00")) {
		t.Error("disabled quiet hours active")
	}
}

func TestQuietHoursBypass(t *testing.T) {
	q := QuietHours{BypassLevel: "error"}
	if !q.Bypasses("critical") || !q.Bypasses("error") || q.Bypasses("warning") {
		t.Error("bypass error: error and critical should bypass")
	}
	q.BypassLevel = ""
	if q.Bypasses("critical") {
		t.Error("empty bypass must let nothing through")
	}
}

func TestQuietHoursValidation(t *testing.T) {
	for name, q := range map[string]QuietHours{
		"bad start":  {Start: "25:00", End: "07:00", Timezone: "UTC"},
		"bad format": {Start: "7:00", End: "08:00", Timezone: "UTC"},
		"equal":      {Start: "07:00", End: "07:00", Timezone: "UTC"},
		"bad zone":   {Start: "22:00", End: "07:00", Timezone: "Mars/Olympus"},
		"no zone":    {Start: "22:00", End: "07:00"},
		"bad bypass": {Start: "22:00", End: "07:00", Timezone: "UTC", BypassLevel: "loud"},
	} {
		if err := q.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := (QuietHours{Start: "22:00", End: "07:00", Timezone: "Europe/London", BypassLevel: ""}).Validate(); err != nil {
		t.Errorf("valid: %v", err)
	}
}

func TestPreferencesRoundTrip(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "boop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db)
	ctx := context.Background()
	p, err := s.Preferences(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p.QuietHours != DefaultQuietHours() || p.DefaultCooldownSeconds != 0 || len(p.LevelPushConfig) != 5 || p.LevelPushConfig["error"].Sound != "default" || len(p.CustomLevelColors) != 0 {
		t.Fatalf("defaults = %+v", p)
	}
	qh := QuietHours{Enabled: true, Start: "23:00", End: "07:00", Timezone: "Europe/London", BypassLevel: ""}
	cd := 300
	lpc := map[string]LevelPush{"critical": {Sound: "urgent", InterruptionLevel: "time-sensitive"}, "info": {Sound: "none"}}
	colors := map[string]LevelColor{"error": {Fill: "#FFEEEE", Strong: "#cc0000"}, "info": {}}
	p, err = s.UpdatePreferences(ctx, PreferencesInput{QuietHours: &qh, DefaultCooldownSeconds: &cd, LevelPushConfig: &lpc, CustomLevelColors: &colors})
	if err != nil {
		t.Fatal(err)
	}
	if p.QuietHours != qh || p.QuietHours.BypassLevel != "" {
		t.Errorf("quiet hours (explicit empty bypass kept) = %+v", p.QuietHours)
	}
	if p.DefaultCooldownSeconds != 300 || p.LevelPushConfig["critical"].Sound != "urgent" || p.LevelPushConfig["info"].InterruptionLevel != "auto" || p.LevelPushConfig["warning"].Sound != "default" {
		t.Errorf("push config = %+v", p.LevelPushConfig)
	}
	if len(p.CustomLevelColors) != 1 || p.CustomLevelColors["error"].Strong != "#cc0000" {
		t.Errorf("colors = %+v", p.CustomLevelColors)
	}
	bad := []PreferencesInput{
		{DefaultCooldownSeconds: ptr(-1)},
		{DefaultCooldownSeconds: ptr(MaxCooldownSeconds + 1)},
		{LevelPushConfig: &map[string]LevelPush{"loud": {}}},
		{LevelPushConfig: &map[string]LevelPush{"info": {Sound: "trumpet"}}},
		{LevelPushConfig: &map[string]LevelPush{"info": {InterruptionLevel: "critical"}}},
		{CustomLevelColors: &map[string]LevelColor{"info": {Fill: "red"}}},
		{QuietHours: &QuietHours{Start: "22:00", End: "07:00", Timezone: "Nowhere/City"}},
	}
	for i, in := range bad {
		if _, err := s.UpdatePreferences(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("bad[%d]: %v", i, err)
		}
	}
}

func ptr[T any](v T) *T { return &v }
