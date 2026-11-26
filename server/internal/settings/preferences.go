package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/chrisgreg/boop/server/internal/events/levels"
)

// Preference keys. Each holds JSON (or an integer for the cooldown).
const (
	KeyQuietHours             = "quiet_hours"
	KeyDefaultCooldownSeconds = "default_cooldown_seconds"
	KeyLevelPushConfig        = "level_push_config"
	KeyCustomLevelColors      = "custom_level_colors"
)

// ErrInvalid wraps preference validation failures.
var ErrInvalid = errors.New("invalid preferences")

// MaxCooldownSeconds bounds every push cooldown (one day).
const MaxCooldownSeconds = 86400

// Push sounds. "default" is the system sound, "none" is silent, the others are
// bundled with the iOS app as <name>.caf.
const (
	SoundDefault = "default"
	SoundNone    = "none"
)

// Sounds lists the valid push sound names.
var Sounds = []string{SoundDefault, SoundNone, "bell", "chime", "ping", "urgent"}

// Interruption levels. "auto" defers to the next layer (project -> level -> built-in).
const (
	InterruptionAuto          = "auto"
	InterruptionPassive       = "passive"
	InterruptionActive        = "active"
	InterruptionTimeSensitive = "time-sensitive"
)

// InterruptionLevels lists the valid interruption levels.
var InterruptionLevels = []string{InterruptionAuto, InterruptionPassive, InterruptionActive, InterruptionTimeSensitive}

// ValidSound reports whether s is a known sound name.
func ValidSound(s string) bool { return in(Sounds, s) }

// ValidInterruptionLevel reports whether s is a known interruption level.
func ValidInterruptionLevel(s string) bool { return in(InterruptionLevels, s) }

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// ValidHexColor reports whether c is a #RRGGBB colour.
func ValidHexColor(c string) bool { return hexColor.MatchString(c) }

// QuietHours stops pushes during a daily window, in a given time zone. Events
// at or above BypassLevel still push; BypassLevel "" lets nothing through.
type QuietHours struct {
	Enabled     bool   `json:"enabled"`
	Start       string `json:"start"` // HH:MM, inclusive
	End         string `json:"end"`   // HH:MM, exclusive
	Timezone    string `json:"timezone"`
	BypassLevel string `json:"bypass_level"`
}

// DefaultQuietHours is used until the user saves their own.
func DefaultQuietHours() QuietHours {
	return QuietHours{Enabled: false, Start: "22:00", End: "07:00", Timezone: "UTC", BypassLevel: levels.Critical}
}

func parseClock(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil || len(s) != 5 {
		return 0, fmt.Errorf("%w: quiet hours times must be HH:MM (24-hour)", ErrInvalid)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// Validate checks the window, time zone and bypass level.
func (q QuietHours) Validate() error {
	start, err := parseClock(q.Start)
	if err != nil {
		return err
	}
	end, err := parseClock(q.End)
	if err != nil {
		return err
	}
	if start == end {
		return fmt.Errorf("%w: quiet hours start and end must differ", ErrInvalid)
	}
	if q.Timezone == "" {
		return fmt.Errorf("%w: quiet hours timezone is required (IANA name, e.g. Europe/London)", ErrInvalid)
	}
	if _, err := time.LoadLocation(q.Timezone); err != nil {
		return fmt.Errorf("%w: unknown quiet hours timezone %q", ErrInvalid, q.Timezone)
	}
	if q.BypassLevel != "" && !levels.Valid(q.BypassLevel) {
		return fmt.Errorf("%w: bypass_level must be empty or one of %s", ErrInvalid, strings.Join(levels.All, ", "))
	}
	return nil
}

// IsActive reports whether now falls inside the window. Same-day windows
// (13:00-14:00) cover start <= t < end; overnight windows (23:00-07:00) wrap
// past midnight. Invalid settings are never active.
func (q QuietHours) IsActive(now time.Time) bool {
	if !q.Enabled || q.Validate() != nil {
		return false
	}
	loc, _ := time.LoadLocation(q.Timezone)
	local := now.In(loc)
	m := local.Hour()*60 + local.Minute()
	start, _ := parseClock(q.Start)
	end, _ := parseClock(q.End)
	if start < end {
		return m >= start && m < end
	}
	return m >= start || m < end
}

// Bypasses reports whether an event at level pushes despite quiet hours.
func (q QuietHours) Bypasses(level string) bool {
	return q.BypassLevel != "" && levels.AtLeast(level, q.BypassLevel)
}

// LevelPush is the sound and interruption level used for one event level.
type LevelPush struct {
	Sound             string `json:"sound"`
	InterruptionLevel string `json:"interruption_level"`
}

// LevelColor overrides the colours the clients use for one level. Empty
// fields keep the built-in colour.
type LevelColor struct {
	Fill   string `json:"fill"`
	Strong string `json:"strong"`
}

// Preferences are the user-facing notification settings that a paired phone
// may change as well as the web UI.
type Preferences struct {
	QuietHours             QuietHours            `json:"quiet_hours"`
	DefaultCooldownSeconds int                   `json:"default_cooldown_seconds"`
	LevelPushConfig        map[string]LevelPush  `json:"level_push_config"`
	CustomLevelColors      map[string]LevelColor `json:"custom_level_colors"`
}

// PreferencesInput is a partial update: each non-nil field replaces the stored value.
type PreferencesInput struct {
	QuietHours             *QuietHours            `json:"quiet_hours"`
	DefaultCooldownSeconds *int                   `json:"default_cooldown_seconds"`
	LevelPushConfig        *map[string]LevelPush  `json:"level_push_config"`
	CustomLevelColors      *map[string]LevelColor `json:"custom_level_colors"`
}

// Empty reports whether the input changes nothing.
func (in PreferencesInput) Empty() bool {
	return in.QuietHours == nil && in.DefaultCooldownSeconds == nil && in.LevelPushConfig == nil && in.CustomLevelColors == nil
}

// DefaultLevelPushConfig returns the built-in per-level push behaviour.
func DefaultLevelPushConfig() map[string]LevelPush {
	out := map[string]LevelPush{}
	for _, l := range levels.All {
		out[l] = LevelPush{Sound: SoundDefault, InterruptionLevel: InterruptionAuto}
	}
	return out
}

// Preferences reads the stored preferences, filling in defaults.
func (s *Store) Preferences(ctx context.Context) (Preferences, error) {
	p := Preferences{QuietHours: DefaultQuietHours(), LevelPushConfig: DefaultLevelPushConfig(), CustomLevelColors: map[string]LevelColor{}}
	if v, err := s.Get(ctx, KeyQuietHours, ""); err != nil {
		return p, err
	} else if v != "" {
		// Decode over the defaults so missing keys keep them while an explicit
		// "bypass_level": "" is honoured.
		_ = json.Unmarshal([]byte(v), &p.QuietHours)
	}
	n, err := s.GetInt(ctx, KeyDefaultCooldownSeconds, 0)
	if err != nil {
		return p, err
	}
	p.DefaultCooldownSeconds = n
	if v, err := s.Get(ctx, KeyLevelPushConfig, ""); err != nil {
		return p, err
	} else if v != "" {
		var m map[string]LevelPush
		if json.Unmarshal([]byte(v), &m) == nil {
			for k, lp := range m {
				if levels.Valid(k) {
					p.LevelPushConfig[k] = lp
				}
			}
		}
	}
	if v, err := s.Get(ctx, KeyCustomLevelColors, ""); err != nil {
		return p, err
	} else if v != "" {
		_ = json.Unmarshal([]byte(v), &p.CustomLevelColors)
		if p.CustomLevelColors == nil {
			p.CustomLevelColors = map[string]LevelColor{}
		}
	}
	return p, nil
}

// NormalizePreferences validates in and returns it with defaults applied
// (empty sound -> default, empty interruption -> auto). Nothing is stored.
func NormalizePreferences(in PreferencesInput) (PreferencesInput, error) {
	if in.QuietHours != nil {
		q := *in.QuietHours
		q.Start, q.End, q.Timezone = strings.TrimSpace(q.Start), strings.TrimSpace(q.End), strings.TrimSpace(q.Timezone)
		q.BypassLevel = strings.ToLower(strings.TrimSpace(q.BypassLevel))
		if err := q.Validate(); err != nil {
			return in, err
		}
		in.QuietHours = &q
	}
	if in.DefaultCooldownSeconds != nil {
		if n := *in.DefaultCooldownSeconds; n < 0 || n > MaxCooldownSeconds {
			return in, fmt.Errorf("%w: default_cooldown_seconds must be between 0 (off) and %d", ErrInvalid, MaxCooldownSeconds)
		}
	}
	if in.LevelPushConfig != nil {
		out := map[string]LevelPush{}
		for k, lp := range *in.LevelPushConfig {
			k = strings.ToLower(strings.TrimSpace(k))
			if !levels.Valid(k) {
				return in, fmt.Errorf("%w: level_push_config keys must be levels (%s)", ErrInvalid, strings.Join(levels.All, ", "))
			}
			if lp.Sound == "" {
				lp.Sound = SoundDefault
			}
			if lp.InterruptionLevel == "" {
				lp.InterruptionLevel = InterruptionAuto
			}
			if !ValidSound(lp.Sound) {
				return in, fmt.Errorf("%w: sound must be one of %s", ErrInvalid, strings.Join(Sounds, ", "))
			}
			if !ValidInterruptionLevel(lp.InterruptionLevel) {
				return in, fmt.Errorf("%w: interruption_level must be one of %s", ErrInvalid, strings.Join(InterruptionLevels, ", "))
			}
			out[k] = lp
		}
		in.LevelPushConfig = &out
	}
	if in.CustomLevelColors != nil {
		out := map[string]LevelColor{}
		for k, c := range *in.CustomLevelColors {
			k = strings.ToLower(strings.TrimSpace(k))
			if !levels.Valid(k) {
				return in, fmt.Errorf("%w: custom_level_colors keys must be levels (%s)", ErrInvalid, strings.Join(levels.All, ", "))
			}
			c.Fill, c.Strong = strings.TrimSpace(c.Fill), strings.TrimSpace(c.Strong)
			for _, v := range []string{c.Fill, c.Strong} {
				if v != "" && !ValidHexColor(v) {
					return in, fmt.Errorf("%w: level colours must be #RRGGBB", ErrInvalid)
				}
			}
			if c.Fill == "" && c.Strong == "" {
				continue // no override
			}
			out[k] = c
		}
		in.CustomLevelColors = &out
	}
	return in, nil
}

// UpdatePreferences validates in and stores the fields it sets.
func (s *Store) UpdatePreferences(ctx context.Context, in PreferencesInput) (Preferences, error) {
	in, err := NormalizePreferences(in)
	if err != nil {
		return Preferences{}, err
	}
	put := func(key string, v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return s.Set(ctx, key, string(b))
	}
	if in.QuietHours != nil {
		if err := put(KeyQuietHours, *in.QuietHours); err != nil {
			return Preferences{}, err
		}
	}
	if in.DefaultCooldownSeconds != nil {
		if err := s.Set(ctx, KeyDefaultCooldownSeconds, strconv.Itoa(*in.DefaultCooldownSeconds)); err != nil {
			return Preferences{}, err
		}
	}
	if in.LevelPushConfig != nil {
		if err := put(KeyLevelPushConfig, *in.LevelPushConfig); err != nil {
			return Preferences{}, err
		}
	}
	if in.CustomLevelColors != nil {
		if err := put(KeyCustomLevelColors, *in.CustomLevelColors); err != nil {
			return Preferences{}, err
		}
	}
	return s.Preferences(ctx)
}

func in(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
