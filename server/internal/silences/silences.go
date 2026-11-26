// Package silences stores rules that stop matching events from triggering a push.
// Silenced events are still stored and shown; they just never reach a phone.
// A rule may be permanent or expire at a fixed time.
package silences

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/chrisgreg/boop/server/internal/events/levels"
	"github.com/chrisgreg/boop/server/internal/ids"
)

// ErrNotFound is returned for unknown silence ids.
var ErrNotFound = errors.New("silence not found")

// ErrInvalid wraps validation failures.
var ErrInvalid = errors.New("invalid silence")

// Fields a silence can match on.
const (
	FieldFingerprint = "fingerprint"
	FieldTitle       = "title"
	FieldSource      = "source"
	FieldType        = "type"
	FieldLevel       = "level"
	FieldTag         = "tag"
	FieldAll         = "all"
)

// Fields lists the supported match fields.
var Fields = []string{FieldFingerprint, FieldTitle, FieldSource, FieldType, FieldLevel, FieldTag, FieldAll}

// Match modes.
const (
	ModeExact    = "exact"
	ModeContains = "contains" // case-insensitive substring
)

// MatchModes lists the supported match modes.
var MatchModes = []string{ModeExact, ModeContains}

// MaxDurationSeconds bounds duration_seconds (one year).
const MaxDurationSeconds = 366 * 24 * 3600

// Silence is one rule. ProjectID empty means every project; ExpiresAt empty
// means permanent.
type Silence struct {
	ID          string `json:"id"`
	ProjectID   string `json:"project_id,omitempty"`
	ProjectName string `json:"project_name,omitempty"`
	Field       string `json:"field"`
	Value       string `json:"value"`
	MatchMode   string `json:"match_mode"`
	Note        string `json:"note"`
	ExpiresAt   string `json:"expires_at,omitempty"`
	Active      bool   `json:"active"`
	CreatedAt   string `json:"created_at"`
}

// Input creates a silence. Set ExpiresAt (RFC 3339, in the future) or
// DurationSeconds (> 0) for a timed rule; neither means permanent.
type Input struct {
	ProjectID       string `json:"project_id"`
	Field           string `json:"field"`
	Value           string `json:"value"`
	MatchMode       string `json:"match_mode"`
	Note            string `json:"note"`
	ExpiresAt       string `json:"expires_at"`
	DurationSeconds int    `json:"duration_seconds"`
}

// EventMatchInput is what Match compares rules against.
type EventMatchInput struct {
	ProjectID   string
	Fingerprint string
	Title       string
	Source      string
	Type        string
	Level       string
	Tags        map[string]string
}

// Store persists silences.
type Store struct {
	db *sql.DB
}

// New returns a Store.
func New(db *sql.DB) *Store { return &Store{db: db} }

const cols = `s.id, COALESCE(s.project_id, ''), COALESCE(p.name, ''), s.field, s.value, s.match_mode, s.note, COALESCE(s.expires_at, ''), s.created_at
	FROM silences s LEFT JOIN projects p ON p.id = s.project_id`

func scan(row interface{ Scan(...any) error }, now time.Time) (Silence, error) {
	var s Silence
	err := row.Scan(&s.ID, &s.ProjectID, &s.ProjectName, &s.Field, &s.Value, &s.MatchMode, &s.Note, &s.ExpiresAt, &s.CreatedAt)
	s.Active = s.ExpiresAt == "" || s.ExpiresAt > ids.Format(now)
	return s, err
}

// Create validates and inserts a rule, timing it from the current time.
func (st *Store) Create(ctx context.Context, in Input) (Silence, error) {
	return st.CreateAt(ctx, in, time.Now())
}

// CreateAt is Create with an explicit clock (tests).
func (st *Store) CreateAt(ctx context.Context, in Input, now time.Time) (Silence, error) {
	field := strings.ToLower(strings.TrimSpace(in.Field))
	if !contains(Fields, field) {
		return Silence{}, fmt.Errorf("%w: field must be one of %s", ErrInvalid, strings.Join(Fields, ", "))
	}
	mode := strings.ToLower(strings.TrimSpace(in.MatchMode))
	if mode == "" {
		mode = ModeExact
	}
	if !contains(MatchModes, mode) {
		return Silence{}, fmt.Errorf("%w: match_mode must be one of %s", ErrInvalid, strings.Join(MatchModes, ", "))
	}
	value := strings.TrimSpace(in.Value)
	switch field {
	case FieldAll:
		if value != "" && value != "*" {
			return Silence{}, fmt.Errorf("%w: value for field all must be \"*\" or empty", ErrInvalid)
		}
		value, mode = "*", ModeExact
	case FieldLevel:
		value = strings.ToLower(value)
		if !levels.Valid(value) {
			return Silence{}, fmt.Errorf("%w: level value must be one of %s", ErrInvalid, strings.Join(levels.All, ", "))
		}
		mode = ModeExact
	case FieldTag:
		key, _, _ := strings.Cut(value, "=")
		if strings.TrimSpace(key) == "" {
			return Silence{}, fmt.Errorf("%w: tag value must be \"key\" or \"key=value\"", ErrInvalid)
		}
	}
	if value == "" {
		return Silence{}, fmt.Errorf("%w: value is required", ErrInvalid)
	}
	if len(value) > 200 {
		return Silence{}, fmt.Errorf("%w: value must be 200 characters or fewer", ErrInvalid)
	}
	if len(in.Note) > 500 {
		return Silence{}, fmt.Errorf("%w: note must be 500 characters or fewer", ErrInvalid)
	}
	var expires any
	switch {
	case in.DurationSeconds < 0 || in.DurationSeconds > MaxDurationSeconds:
		return Silence{}, fmt.Errorf("%w: duration_seconds must be between 1 and %d", ErrInvalid, MaxDurationSeconds)
	case in.DurationSeconds > 0 && strings.TrimSpace(in.ExpiresAt) != "":
		return Silence{}, fmt.Errorf("%w: set expires_at or duration_seconds, not both", ErrInvalid)
	case in.DurationSeconds > 0:
		expires = ids.Format(now.Add(time.Duration(in.DurationSeconds) * time.Second))
	case strings.TrimSpace(in.ExpiresAt) != "":
		t, err := ids.Parse(strings.TrimSpace(in.ExpiresAt))
		if err != nil {
			return Silence{}, fmt.Errorf("%w: expires_at must be an RFC 3339 timestamp", ErrInvalid)
		}
		if !t.After(now) {
			return Silence{}, fmt.Errorf("%w: expires_at must be in the future", ErrInvalid)
		}
		expires = ids.Format(t)
	}
	s := Silence{ID: ids.New("sil"), ProjectID: strings.TrimSpace(in.ProjectID), Field: field, Value: value, MatchMode: mode, Note: strings.TrimSpace(in.Note), CreatedAt: ids.Format(now)}
	var project any
	if s.ProjectID != "" {
		project = s.ProjectID
	}
	_, err := st.db.ExecContext(ctx, `INSERT INTO silences (id, project_id, field, value, match_mode, note, expires_at, created_at) VALUES (?,?,?,?,?,?,?,?)`,
		s.ID, project, s.Field, s.Value, s.MatchMode, s.Note, expires, s.CreatedAt)
	if err != nil {
		if strings.Contains(err.Error(), "FOREIGN KEY") {
			return Silence{}, fmt.Errorf("%w: unknown project", ErrInvalid)
		}
		return Silence{}, err
	}
	return st.getAt(ctx, s.ID, now)
}

// Get returns one silence.
func (st *Store) Get(ctx context.Context, id string) (Silence, error) {
	return st.getAt(ctx, id, time.Now())
}

func (st *Store) getAt(ctx context.Context, id string, now time.Time) (Silence, error) {
	s, err := scan(st.db.QueryRowContext(ctx, `SELECT `+cols+` WHERE s.id = ?`, id), now)
	if errors.Is(err, sql.ErrNoRows) {
		return Silence{}, ErrNotFound
	}
	return s, err
}

// List returns active rules (or every rule with includeExpired), newest first.
func (st *Store) List(ctx context.Context, includeExpired bool) ([]Silence, error) {
	return st.ListAt(ctx, includeExpired, time.Now())
}

// ListAt is List with an explicit clock.
func (st *Store) ListAt(ctx context.Context, includeExpired bool, now time.Time) ([]Silence, error) {
	q := `SELECT ` + cols
	var args []any
	if !includeExpired {
		q += ` WHERE s.expires_at IS NULL OR s.expires_at > ?`
		args = append(args, ids.Format(now))
	}
	rows, err := st.db.QueryContext(ctx, q+` ORDER BY s.created_at DESC, s.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Silence{}
	for rows.Next() {
		s, err := scan(rows, now)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Delete removes a rule. Events it silenced keep their history.
func (st *Store) Delete(ctx context.Context, id string) error {
	res, err := st.db.ExecContext(ctx, `DELETE FROM silences WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PruneExpired deletes rules that expired before olderThan.
func (st *Store) PruneExpired(ctx context.Context, olderThan time.Time) (int64, error) {
	res, err := st.db.ExecContext(ctx, `DELETE FROM silences WHERE expires_at IS NOT NULL AND expires_at < ?`, ids.Format(olderThan))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Match returns the first active rule that applies to e, preferring
// project-scoped rules over global ones and older rules over newer. It
// returns nil when nothing matches.
func (st *Store) Match(ctx context.Context, e EventMatchInput, now time.Time) (*Silence, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT `+cols+` WHERE (s.project_id IS NULL OR s.project_id = ?)
		AND (s.expires_at IS NULL OR s.expires_at > ?)
		ORDER BY s.project_id IS NULL, s.created_at, s.id`, e.ProjectID, ids.Format(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		s, err := scan(rows, now)
		if err != nil {
			return nil, err
		}
		if s.Matches(e) {
			return &s, nil
		}
	}
	return nil, rows.Err()
}

// Matches reports whether the rule's field/value/mode match e. It does not
// check scope or expiry.
func (s Silence) Matches(e EventMatchInput) bool {
	cmp := func(have string, caseInsensitiveExact bool) bool {
		if have == "" {
			return false
		}
		if s.MatchMode == ModeContains {
			return strings.Contains(strings.ToLower(have), strings.ToLower(s.Value))
		}
		if caseInsensitiveExact {
			return strings.EqualFold(have, s.Value)
		}
		return have == s.Value
	}
	switch s.Field {
	case FieldAll:
		return true
	case FieldFingerprint:
		return cmp(e.Fingerprint, false)
	case FieldTitle:
		return cmp(e.Title, true)
	case FieldSource:
		return cmp(e.Source, false)
	case FieldType:
		return cmp(e.Type, false)
	case FieldLevel:
		return e.Level == s.Value
	case FieldTag:
		key, want, hasValue := strings.Cut(s.Value, "=")
		have, ok := e.Tags[strings.TrimSpace(key)]
		if !ok {
			return false
		}
		if !hasValue {
			return true
		}
		want = strings.TrimSpace(want)
		if s.MatchMode == ModeContains {
			return strings.Contains(strings.ToLower(have), strings.ToLower(want))
		}
		return have == want
	}
	return false
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
