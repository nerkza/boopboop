// Package events validates, redacts, stores and lists events.
package events

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chrisgreg/boop/server/internal/events/levels"
	"github.com/chrisgreg/boop/server/internal/events/redact"
	"github.com/chrisgreg/boop/server/internal/ids"
)

// ErrNotFound is returned for unknown event ids.
var ErrNotFound = errors.New("event not found")

// ErrInvalid wraps validation failures.
var ErrInvalid = errors.New("invalid event")

// Limits.
const (
	MaxTitle       = 200
	MaxBody        = 4000
	MaxDataSize    = 256 * 1024
	MaxLimit       = 200
	MaxActions     = 3
	MaxActionLabel = 40
	MaxActionURL   = 2048
	MaxTags        = 50
	MaxTagKey      = 100
	MaxTagValue    = 256
	MaxDedupeKey   = 255
)

// Suppression reasons recorded in events.suppressed_reason when an event is
// stored but not pushed.
const (
	SuppressedSilence         = "silence"
	SuppressedQuietHours      = "quiet_hours"
	SuppressedCooldown        = "cooldown"
	SuppressedProjectDisabled = "project_disabled"
	SuppressedBelowMinLevel   = "below_min_level"
)

// Action is a button attached to an event: on the phone it appears on the
// notification and in the event detail; on the web in the event detail.
type Action struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// blockedSchemes are never allowed in action URLs.
var blockedSchemes = map[string]bool{"javascript": true, "data": true, "file": true, "vbscript": true}

// validateActions normalises and checks a list of actions.
func validateActions(in []Action) ([]Action, error) {
	if len(in) > MaxActions {
		return nil, fmt.Errorf("%w: at most %d actions are allowed", ErrInvalid, MaxActions)
	}
	out := make([]Action, 0, len(in))
	for _, a := range in {
		a.Label = strings.TrimSpace(a.Label)
		a.URL = strings.TrimSpace(a.URL)
		if a.Label == "" {
			return nil, fmt.Errorf("%w: action label is required", ErrInvalid)
		}
		if len(a.Label) > MaxActionLabel {
			return nil, fmt.Errorf("%w: action label must be %d characters or fewer", ErrInvalid, MaxActionLabel)
		}
		if a.URL == "" {
			return nil, fmt.Errorf("%w: action url is required", ErrInvalid)
		}
		if len(a.URL) > MaxActionURL {
			return nil, fmt.Errorf("%w: action url must be %d characters or fewer", ErrInvalid, MaxActionURL)
		}
		u, err := url.Parse(a.URL)
		if err != nil || u.Scheme == "" {
			return nil, fmt.Errorf("%w: action url must be absolute (https://... or an app scheme)", ErrInvalid)
		}
		if blockedSchemes[strings.ToLower(u.Scheme)] {
			return nil, fmt.Errorf("%w: action url scheme %q is not allowed", ErrInvalid, u.Scheme)
		}
		out = append(out, a)
	}
	return out, nil
}

// Input is the inbound event envelope.
type Input struct {
	ExternalID  string `json:"external_id"`
	Source      string `json:"source"`
	Type        string `json:"type"`
	Level       string `json:"level"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Fingerprint string `json:"fingerprint"`
	// GroupKey is what grouped listings collapse on. When empty the server
	// uses the fingerprint, else source|type|title.
	GroupKey   string          `json:"group_key"`
	OccurredAt string          `json:"occurred_at"`
	Data       json.RawMessage `json:"data"`
	Actions    []Action        `json:"actions"`
	// Tags are flat key/value labels. Scalar values under data.tags are merged
	// in too; these top-level tags win on a key collision.
	Tags map[string]string `json:"tags"`
	// DedupeKey, when set, makes ingestion idempotent per project: a second
	// event with the same key returns the first one and stores nothing. It is
	// never read from JSON; callers set it explicitly (Sentry event ids, Play
	// Console keys, or native events that opt in). A bare ExternalID is only
	// a reference and never de-duplicates on its own.
	DedupeKey string `json:"-"`
}

// Event is a stored event.
type Event struct {
	ID          string `json:"id"`
	ExternalID  string `json:"external_id,omitempty"`
	ProjectID   string `json:"project_id"`
	ProjectName string `json:"project_name"`
	ProjectSlug string `json:"project_slug"`
	ProjectIcon string `json:"project_icon"`
	// ProjectColor is the project's #RRGGBB accent, "" when unset.
	ProjectColor string `json:"project_color"`
	// ProjectLogoVersion is the version of the project's uploaded logo, "" when none.
	ProjectLogoVersion string          `json:"project_logo_version"`
	Source             string          `json:"source"`
	Type               string          `json:"type"`
	Level              string          `json:"level"`
	Title              string          `json:"title"`
	Body               string          `json:"body"`
	Fingerprint        string          `json:"fingerprint"`
	GroupKey           string          `json:"group_key"`
	Data               json.RawMessage `json:"data"`
	Actions            []Action        `json:"actions,omitempty"`
	OccurredAt         string          `json:"occurred_at"`
	CreatedAt          string          `json:"created_at"`
	// SilenceID is set when a silence rule stopped this event from being pushed.
	SilenceID string `json:"silence_id,omitempty"`
	Silenced  bool   `json:"silenced"`
	// SuppressedReason says why the event was stored without a push ("" = pushed or queued).
	SuppressedReason string            `json:"suppressed_reason,omitempty"`
	ReadAt           string            `json:"read_at,omitempty"`
	Read             bool              `json:"read"`
	Tags             map[string]string `json:"tags,omitempty"`
	// Group is set on every row of a grouped listing: this event is the latest
	// of Count occurrences sharing (project, group_key).
	Group *GroupInfo `json:"group,omitempty"`
	// DeliveryPending is true while the event still awaits push dispatch.
	DeliveryPending bool `json:"-"`
}

// GroupInfo summarises the occurrences behind a grouped row.
type GroupInfo struct {
	Count     int    `json:"count"`
	FirstSeen string `json:"first_seen"`
	LastSeen  string `json:"last_seen"`
	// Unread is how many of the Count occurrences are unread.
	Unread int `json:"unread"`
}

// Filter narrows List.
type Filter struct {
	ProjectID string
	// Level is one level or a comma-separated list (see ParseLevels).
	Level       string
	Source      string
	Fingerprint string
	GroupKey    string
	Before      string // cursor: id of the last event seen
	Limit       int
	Silenced    *bool  // nil = any
	Since       string // created_at >= (TimeLayout or RFC 3339)
	Until       string // created_at < (TimeLayout or RFC 3339)
	// Query is a case-insensitive substring match over title, body, source,
	// fingerprint and the data payload.
	Query string
	// Grouped collapses events sharing a group_key within a project into one
	// row (the latest occurrence) annotated with Group.
	Grouped bool
	Type    string
	// Tags requires every entry: "key=value" (exact value) or "key" (tag present).
	Tags   []string
	Unread *bool // nil = any
}

// Page is a page of events plus the cursor for the next page ("" when exhausted).
type Page struct {
	Events     []Event `json:"events"`
	NextCursor string  `json:"next_cursor,omitempty"`
	// UnreadCount is the total number of unread events (all projects), set by the API.
	UnreadCount int `json:"unread_count"`
}

// Store persists events.
type Store struct {
	db *sql.DB
}

// New returns a Store.
func New(db *sql.DB) *Store { return &Store{db: db} }

// Validate normalises in, returning the redacted data ready for storage.
func Validate(in Input, r *redact.Redactor) (Input, []byte, error) {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return in, nil, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	if len(in.Title) > MaxTitle {
		return in, nil, fmt.Errorf("%w: title must be %d characters or fewer", ErrInvalid, MaxTitle)
	}
	if len(in.Body) > MaxBody {
		return in, nil, fmt.Errorf("%w: body must be %d characters or fewer", ErrInvalid, MaxBody)
	}
	if in.Level == "" {
		in.Level = levels.Info
	}
	in.Level = strings.ToLower(in.Level)
	if !levels.Valid(in.Level) {
		return in, nil, fmt.Errorf("%w: level must be one of %s", ErrInvalid, strings.Join(levels.All, ", "))
	}
	in.DedupeKey = strings.TrimSpace(in.DedupeKey)
	if len(in.DedupeKey) > MaxDedupeKey {
		return in, nil, fmt.Errorf("%w: the de-duplication key must be %d characters or fewer", ErrInvalid, MaxDedupeKey)
	}
	for _, f := range []*string{&in.ExternalID, &in.Source, &in.Type, &in.Fingerprint, &in.GroupKey} {
		*f = strings.TrimSpace(*f)
		if len(*f) > 200 {
			return in, nil, fmt.Errorf("%w: external_id, source, type, fingerprint and group_key must be 200 characters or fewer", ErrInvalid)
		}
	}
	if in.OccurredAt == "" {
		in.OccurredAt = ids.Now()
	} else {
		t, err := ids.Parse(in.OccurredAt)
		if err != nil {
			return in, nil, fmt.Errorf("%w: occurred_at must be an RFC 3339 timestamp", ErrInvalid)
		}
		in.OccurredAt = ids.Format(t)
	}

	actions, err := validateActions(in.Actions)
	if err != nil {
		return in, nil, err
	}
	in.Actions = actions

	tags, err := validateTags(in.Tags)
	if err != nil {
		return in, nil, err
	}

	data := []byte("{}")
	if len(in.Data) > 0 && string(in.Data) != "null" {
		if len(in.Data) > MaxDataSize {
			return in, nil, fmt.Errorf("%w: data must be %d bytes or fewer", ErrInvalid, MaxDataSize)
		}
		var v map[string]any
		if err := json.Unmarshal(in.Data, &v); err != nil {
			return in, nil, fmt.Errorf("%w: data must be a JSON object", ErrInvalid)
		}
		redacted := r.Apply(v).(map[string]any)
		var err error
		data, err = json.Marshal(redacted)
		if err != nil {
			return in, nil, err
		}
		tags = mergeDataTags(tags, redacted["tags"])
	}
	for k := range tags {
		if r.Sensitive(k) {
			tags[k] = redact.Placeholder
		}
	}
	in.Tags = tags
	return in, data, nil
}

// validateTags checks explicit top-level tags strictly.
func validateTags(in map[string]string) (map[string]string, error) {
	out := map[string]string{}
	if len(in) > MaxTags {
		return nil, fmt.Errorf("%w: at most %d tags are allowed", ErrInvalid, MaxTags)
	}
	for k, v := range in {
		k = strings.TrimSpace(k)
		if k == "" || strings.Contains(k, "=") || len(k) > MaxTagKey {
			return nil, fmt.Errorf("%w: tag keys must be 1-%d characters without \"=\"", ErrInvalid, MaxTagKey)
		}
		if len(v) > MaxTagValue {
			return nil, fmt.Errorf("%w: tag values must be %d characters or fewer", ErrInvalid, MaxTagValue)
		}
		out[k] = strings.TrimSpace(v)
	}
	return out, nil
}

// mergeDataTags adds scalar values of a data.tags object to tags, without
// overriding explicit tags. Unusable keys are skipped and long values clipped,
// since this data comes from arbitrary payloads (e.g. Sentry).
func mergeDataTags(tags map[string]string, raw any) map[string]string {
	obj, ok := raw.(map[string]any)
	if !ok {
		return tags
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, rawKey := range keys {
		k := strings.TrimSpace(rawKey)
		if k == "" || strings.Contains(k, "=") || len(k) > MaxTagKey {
			continue
		}
		if _, exists := tags[k]; exists {
			continue
		}
		if len(tags) >= MaxTags {
			break
		}
		var v string
		switch t := obj[rawKey].(type) {
		case string:
			v = t
		case float64:
			v = strconv.FormatFloat(t, 'f', -1, 64)
		case bool:
			v = strconv.FormatBool(t)
		default:
			continue // nested values and null are not tags
		}
		v = strings.TrimSpace(v)
		if len(v) > MaxTagValue {
			v = strings.ToValidUTF8(v[:MaxTagValue], "") // never split a character
		}
		tags[k] = v
	}
	return tags
}

// Create validates, redacts and stores an event for projectID. A repeated
// in.DedupeKey returns the event already stored for it.
func (s *Store) Create(ctx context.Context, projectID string, in Input, r *redact.Redactor) (Event, error) {
	e, _, err := s.CreateOrGet(ctx, projectID, in, r)
	return e, err
}

// CreateOrGet is Create that also reports whether in.DedupeKey was already
// stored for the project, in which case nothing is inserted and the existing
// event is returned. The check and insert share one transaction. Without a
// DedupeKey every call inserts a new event.
//
// A new event is stored with delivery_pending = 1 in the same transaction, so
// a push decision cut short (request cancelled, process restarted) is resumed
// from the database. The delivery pipeline clears it.
func (s *Store) CreateOrGet(ctx context.Context, projectID string, in Input, r *redact.Redactor) (Event, bool, error) {
	in, data, err := Validate(in, r)
	if err != nil {
		return Event{}, false, err
	}
	e := Event{
		ID:          ids.New("evt"),
		ExternalID:  in.ExternalID,
		ProjectID:   projectID,
		Source:      in.Source,
		Type:        in.Type,
		Level:       in.Level,
		Title:       in.Title,
		Body:        in.Body,
		Fingerprint: in.Fingerprint,
		GroupKey:    GroupKeyFor(in),
		Data:        data,
		Actions:     in.Actions,
		OccurredAt:  in.OccurredAt,
		CreatedAt:   ids.Now(),
	}
	actionsJSON := "[]"
	if len(e.Actions) > 0 {
		b, err := json.Marshal(e.Actions)
		if err != nil {
			return Event{}, false, err
		}
		actionsJSON = string(b)
	}
	tagsJSON := "{}"
	if len(in.Tags) > 0 {
		b, err := json.Marshal(in.Tags)
		if err != nil {
			return Event{}, false, err
		}
		tagsJSON = string(b)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Event{}, false, err
	}
	defer tx.Rollback()
	if in.DedupeKey != "" {
		var existing string
		err := tx.QueryRowContext(ctx, `SELECT event_id FROM event_dedupe WHERE project_id = ? AND dedupe_key = ?`, projectID, in.DedupeKey).Scan(&existing)
		if err == nil {
			if err := tx.Commit(); err != nil {
				return Event{}, false, err
			}
			got, err := s.Get(context.WithoutCancel(ctx), existing)
			return got, true, err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Event{}, false, err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO events
		(id, external_id, project_id, source, type, level, title, body, fingerprint, group_key, payload_json, actions_json, tags_json, occurred_at, created_at, delivery_pending)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,1)`,
		e.ID, nullable(e.ExternalID), e.ProjectID, e.Source, e.Type, e.Level, e.Title, e.Body, e.Fingerprint, e.GroupKey, string(e.Data), actionsJSON, tagsJSON, e.OccurredAt, e.CreatedAt)
	if err != nil {
		return Event{}, false, err
	}
	if in.DedupeKey != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO event_dedupe (project_id, dedupe_key, event_id, created_at) VALUES (?,?,?,?)`,
			projectID, in.DedupeKey, e.ID, e.CreatedAt); err != nil {
			return Event{}, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Event{}, false, err
	}
	got, err := s.Get(context.WithoutCancel(ctx), e.ID)
	return got, false, err
}

const selectCols = `e.id, COALESCE(e.external_id, ''), e.project_id, p.name, p.slug, p.icon, e.source, e.type, e.level, e.title, e.body, e.fingerprint, e.payload_json, e.actions_json, e.occurred_at, e.created_at, COALESCE(e.silence_id, ''),
	p.color, e.suppressed_reason, COALESCE(e.read_at, ''), e.tags_json, e.delivery_pending, e.group_key, COALESCE(pl.version, '')`

const fromClause = ` FROM events e JOIN projects p ON p.id = e.project_id LEFT JOIN project_logos pl ON pl.project_id = e.project_id`

func scan(row interface{ Scan(...any) error }, extra ...any) (Event, error) {
	var e Event
	var data, actions, tags string
	var pending int
	dest := []any{&e.ID, &e.ExternalID, &e.ProjectID, &e.ProjectName, &e.ProjectSlug, &e.ProjectIcon, &e.Source, &e.Type, &e.Level, &e.Title, &e.Body, &e.Fingerprint, &data, &actions, &e.OccurredAt, &e.CreatedAt, &e.SilenceID,
		&e.ProjectColor, &e.SuppressedReason, &e.ReadAt, &tags, &pending, &e.GroupKey, &e.ProjectLogoVersion}
	dest = append(dest, extra...)
	err := row.Scan(dest...)
	e.Data = json.RawMessage(data)
	e.Silenced = e.SilenceID != ""
	e.Read = e.ReadAt != ""
	e.DeliveryPending = pending == 1
	if tags != "" && tags != "{}" {
		_ = json.Unmarshal([]byte(tags), &e.Tags)
	}
	if actions != "" && actions != "[]" {
		_ = json.Unmarshal([]byte(actions), &e.Actions)
	}
	return e, err
}

// Get returns one event.
func (s *Store) Get(ctx context.Context, id string) (Event, error) {
	e, err := scan(s.db.QueryRowContext(ctx, `SELECT `+selectCols+fromClause+` WHERE e.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	return e, err
}

// filterClause builds the WHERE fragments for f (cursor excluded) against
// the events table aliased as alias.
func filterClause(f Filter, alias string) (where []string, args []any) {
	a := alias + "."
	if f.ProjectID != "" {
		// p is the joined projects row; only the outer query has it.
		if alias == "e" {
			where = append(where, "("+a+"project_id = ? OR p.slug = ?)")
			args = append(args, f.ProjectID, f.ProjectID)
		} else {
			where = append(where, "("+a+"project_id = ? OR "+a+"project_id IN (SELECT id FROM projects WHERE slug = ?))")
			args = append(args, f.ProjectID, f.ProjectID)
		}
	}
	if f.Level != "" {
		// Invalid entries are rejected by the caller (ParseLevels); here they
		// simply match nothing.
		lv := splitLevels(f.Level)
		where = append(where, a+"level IN ("+placeholders(len(lv))+")")
		for _, l := range lv {
			args = append(args, l)
		}
	}
	if f.Source != "" {
		where = append(where, a+"source = ?")
		args = append(args, f.Source)
	}
	if f.Fingerprint != "" {
		where = append(where, a+"fingerprint = ?")
		args = append(args, f.Fingerprint)
	}
	if f.GroupKey != "" {
		where = append(where, a+"group_key = ?")
		args = append(args, f.GroupKey)
	}
	if f.Silenced != nil {
		if *f.Silenced {
			where = append(where, a+"silence_id IS NOT NULL")
		} else {
			where = append(where, a+"silence_id IS NULL")
		}
	}
	if f.Since != "" {
		where = append(where, a+"created_at >= ?")
		args = append(args, f.Since)
	}
	if f.Until != "" {
		where = append(where, a+"created_at < ?")
		args = append(args, f.Until)
	}
	if f.Query != "" {
		q := strings.ToLower(strings.TrimSpace(f.Query))
		where = append(where, "(instr(lower("+a+"title), ?) > 0 OR instr(lower("+a+"body), ?) > 0 OR instr(lower("+a+"source), ?) > 0 OR instr(lower("+a+"fingerprint), ?) > 0 OR instr(lower("+a+"type), ?) > 0 OR instr(lower("+a+"payload_json), ?) > 0 OR instr(lower("+a+"tags_json), ?) > 0)")
		args = append(args, q, q, q, q, q, q, q)
	}
	if f.Type != "" {
		where = append(where, a+"type = ?")
		args = append(args, f.Type)
	}
	for _, t := range f.Tags {
		key, value, hasValue := strings.Cut(t, "=")
		if hasValue {
			where = append(where, "EXISTS (SELECT 1 FROM json_each("+a+"tags_json) jt WHERE jt.key = ? AND jt.value = ?)")
			args = append(args, strings.TrimSpace(key), strings.TrimSpace(value))
		} else {
			where = append(where, "EXISTS (SELECT 1 FROM json_each("+a+"tags_json) jt WHERE jt.key = ?)")
			args = append(args, strings.TrimSpace(key))
		}
	}
	if f.Unread != nil {
		if *f.Unread {
			where = append(where, a+"read_at IS NULL")
		} else {
			where = append(where, a+"read_at IS NOT NULL")
		}
	}
	return where, args
}

// normaliseTime accepts TimeLayout or RFC 3339 and returns TimeLayout, so
// string comparison against created_at is chronological.
func normaliseTime(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	t, err := ids.Parse(s)
	if err != nil {
		return "", fmt.Errorf("%w: timestamps must be RFC 3339", ErrInvalid)
	}
	return ids.Format(t), nil
}

// List returns events newest-first using keyset pagination on (created_at, id).
//
// With f.Grouped, events that share a group_key within a project collapse
// into their latest occurrence (respecting the other filters), and every row
// carries Group with the occurrence count, unread count and first/last seen.
func (s *Store) List(ctx context.Context, f Filter) (Page, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > MaxLimit {
		f.Limit = MaxLimit
	}
	var err error
	if f.Since, err = normaliseTime(f.Since); err != nil {
		return Page{}, err
	}
	if f.Until, err = normaliseTime(f.Until); err != nil {
		return Page{}, err
	}
	where, args := filterClause(f, "e")
	where = append([]string{"1=1"}, where...)

	cols := selectCols
	if f.Grouped {
		// The same filters apply inside the group so that, say, level=error
		// shows the latest *error* of a group and counts only errors.
		gw, ga := filterClause(f, "x")
		gw = append([]string{"x.project_id = e.project_id", "x.group_key = e.group_key"}, gw...)
		g := strings.Join(gw, " AND ")
		where = append(where, "e.id = (SELECT x.id FROM events x WHERE "+g+" ORDER BY x.created_at DESC, x.id DESC LIMIT 1)")
		// One aggregate subquery per row, packed into a string; the
		// correlated select comes before the WHERE clause in the SQL text.
		cols += `, (SELECT COUNT(*) || '|' || SUM(x.read_at IS NULL) || '|' || MIN(x.created_at) || '|' || MAX(x.created_at) FROM events x WHERE ` + g + `)`
		var all []any
		all = append(all, ga...)
		all = append(all, args...)
		all = append(all, ga...)
		args = all
	}
	if f.Before != "" {
		var createdAt string
		err := s.db.QueryRowContext(ctx, `SELECT created_at FROM events WHERE id = ?`, f.Before).Scan(&createdAt)
		if errors.Is(err, sql.ErrNoRows) {
			return Page{}, fmt.Errorf("%w: unknown cursor", ErrInvalid)
		}
		if err != nil {
			return Page{}, err
		}
		where = append(where, "(e.created_at < ? OR (e.created_at = ? AND e.id < ?))")
		args = append(args, createdAt, createdAt, f.Before)
	}
	args = append(args, f.Limit+1)
	rows, err := s.db.QueryContext(ctx, `SELECT `+cols+fromClause+` WHERE `+strings.Join(where, " AND ")+` ORDER BY e.created_at DESC, e.id DESC LIMIT ?`, args...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	page := Page{Events: []Event{}}
	for rows.Next() {
		var e Event
		if f.Grouped {
			var agg string
			e, err = scan(rows, &agg)
			if err == nil {
				e.Group, err = parseGroup(agg)
			}
		} else {
			e, err = scan(rows)
		}
		if err != nil {
			return Page{}, err
		}
		page.Events = append(page.Events, e)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	if len(page.Events) > f.Limit {
		page.Events = page.Events[:f.Limit]
		page.NextCursor = page.Events[len(page.Events)-1].ID
	}
	return page, nil
}

// parseGroup reads the "count|unread|first|last" aggregate of a grouped row.
func parseGroup(agg string) (*GroupInfo, error) {
	parts := strings.SplitN(agg, "|", 4)
	if len(parts) != 4 {
		return nil, fmt.Errorf("bad group aggregate %q", agg)
	}
	var g GroupInfo
	var err error
	if g.Count, err = strconv.Atoi(parts[0]); err != nil {
		return nil, err
	}
	if g.Unread, err = strconv.Atoi(parts[1]); err != nil {
		return nil, err
	}
	g.FirstSeen, g.LastSeen = parts[2], parts[3]
	return &g, nil
}

// GroupKeyFor returns the group_key stored for a validated input: the
// sender's group_key, else the fingerprint, else source|type|title.
func GroupKeyFor(in Input) string {
	if in.GroupKey != "" {
		return in.GroupKey
	}
	if in.Fingerprint != "" {
		return in.Fingerprint
	}
	return in.Source + "|" + in.Type + "|" + in.Title
}

// splitLevels splits a comma-separated level list, trimming and lowercasing
// each entry and dropping empty ones.
func splitLevels(s string) []string {
	var out []string
	for _, l := range strings.Split(s, ",") {
		if l = strings.ToLower(strings.TrimSpace(l)); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// ParseLevels validates a level filter: one level or a comma-separated list.
// It returns the normalised list joined by commas ("" for an empty filter).
func ParseLevels(s string) (string, error) {
	if strings.TrimSpace(s) == "" {
		return "", nil
	}
	lv := splitLevels(s)
	if len(lv) == 0 {
		return "", fmt.Errorf("%w: level must be one or more of %s, separated by commas", ErrInvalid, strings.Join(levels.All, ", "))
	}
	for _, l := range lv {
		if !levels.Valid(l) {
			return "", fmt.Errorf("%w: level %q is not one of %s", ErrInvalid, l, strings.Join(levels.All, ", "))
		}
	}
	return strings.Join(lv, ","), nil
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// SetSilence records which rule silenced an event. The push decision is
// final, so the event leaves the pending delivery queue.
func (s *Store) SetSilence(ctx context.Context, eventID, silenceID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE events SET silence_id = ?, suppressed_reason = 'silence', delivery_pending = 0 WHERE id = ?`, silenceID, eventID)
	return err
}

// ClearSilence removes the silenced flag (and the matching suppression reason) from an event.
func (s *Store) ClearSilence(ctx context.Context, eventID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE events SET silence_id = NULL,
		suppressed_reason = CASE WHEN suppressed_reason = 'silence' THEN '' ELSE suppressed_reason END WHERE id = ?`, eventID)
	return err
}

// SetSuppressed records why an event was stored without a push and takes it
// out of the pending delivery queue.
func (s *Store) SetSuppressed(ctx context.Context, eventID, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE events SET suppressed_reason = ?, delivery_pending = 0 WHERE id = ?`, reason, eventID)
	return err
}

// ClearPending marks an event's push as done (sent, failed or skipped).
func (s *Store) ClearPending(ctx context.Context, eventID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE events SET delivery_pending = 0 WHERE id = ?`, eventID)
	return err
}

// Pending returns the ids of events whose push was not finished, oldest first.
func (s *Store) Pending(ctx context.Context, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM events WHERE delivery_pending = 1 ORDER BY created_at, id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// IsPending reports whether an event still waits for its push.
func (s *Store) IsPending(ctx context.Context, eventID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT delivery_pending FROM events WHERE id = ?`, eventID).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return n == 1, err
}

// MarkRead sets read_at (keeping an earlier read time) and returns the event.
func (s *Store) MarkRead(ctx context.Context, id string, now time.Time) (Event, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE events SET read_at = COALESCE(read_at, ?) WHERE id = ?`, ids.Format(now), id)
	if err != nil {
		return Event{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Event{}, ErrNotFound
	}
	return s.Get(ctx, id)
}

// MarkUnread clears read_at and returns the event.
func (s *Store) MarkUnread(ctx context.Context, id string) (Event, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE events SET read_at = NULL WHERE id = ?`, id)
	if err != nil {
		return Event{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Event{}, ErrNotFound
	}
	return s.Get(ctx, id)
}

// ReadAllFilter narrows ReadAll. Empty fields match everything.
type ReadAllFilter struct {
	ProjectID string `json:"project_id"` // id or slug
	// Level is one level or a comma-separated list.
	Level string `json:"level"`
	// GroupKey marks one group read; it needs ProjectID.
	GroupKey string `json:"group_key"`
	// Before is an RFC 3339 timestamp (events created before it) or an event
	// id (that event and every older one).
	Before string `json:"before"`
}

// ReadAll marks every matching unread event read and returns how many changed.
func (s *Store) ReadAll(ctx context.Context, f ReadAllFilter, now time.Time) (int64, error) {
	where := []string{"read_at IS NULL"}
	var args []any
	if f.ProjectID != "" {
		where = append(where, "(project_id = ? OR project_id IN (SELECT id FROM projects WHERE slug = ?))")
		args = append(args, f.ProjectID, f.ProjectID)
	}
	if f.Level != "" {
		lv, err := ParseLevels(f.Level)
		if err == nil && lv == "" {
			err = fmt.Errorf("%w: level must be one or more of %s, separated by commas", ErrInvalid, strings.Join(levels.All, ", "))
		}
		if err != nil {
			return 0, err
		}
		list := splitLevels(lv)
		where = append(where, "level IN ("+placeholders(len(list))+")")
		for _, l := range list {
			args = append(args, l)
		}
	}
	if f.GroupKey != "" && strings.TrimSpace(f.GroupKey) == "" {
		return 0, fmt.Errorf("%w: group_key must not be blank", ErrInvalid)
	}
	if f.GroupKey = strings.TrimSpace(f.GroupKey); f.GroupKey != "" {
		if f.ProjectID == "" {
			return 0, fmt.Errorf("%w: group_key needs a project_id", ErrInvalid)
		}
		where = append(where, "group_key = ?")
		args = append(args, f.GroupKey)
	}
	if f.Before != "" {
		if t, err := ids.Parse(f.Before); err == nil {
			where = append(where, "created_at < ?")
			args = append(args, ids.Format(t))
		} else {
			var createdAt string
			err := s.db.QueryRowContext(ctx, `SELECT created_at FROM events WHERE id = ?`, f.Before).Scan(&createdAt)
			if errors.Is(err, sql.ErrNoRows) {
				return 0, fmt.Errorf("%w: before must be an RFC 3339 timestamp or a known event id", ErrInvalid)
			}
			if err != nil {
				return 0, err
			}
			where = append(where, "(created_at < ? OR (created_at = ? AND id <= ?))")
			args = append(args, createdAt, createdAt, f.Before)
		}
	}
	args = append([]any{ids.Format(now)}, args...)
	res, err := s.db.ExecContext(ctx, `UPDATE events SET read_at = ? WHERE `+strings.Join(where, " AND "), args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// UnreadCount returns the number of unread events overall and per project id.
func (s *Store) UnreadCount(ctx context.Context) (int, map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project_id, COUNT(*) FROM events WHERE read_at IS NULL GROUP BY project_id`)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	total, by := 0, map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return 0, nil, err
		}
		by[id] = n
		total += n
	}
	return total, by, rows.Err()
}

// UnreadByLevel returns the number of unread events per level. Every level
// is present, with 0 when it has no unread events.
func (s *Store) UnreadByLevel(ctx context.Context) (map[string]int, error) {
	by := map[string]int{}
	for _, l := range levels.All {
		by[l] = 0
	}
	rows, err := s.db.QueryContext(ctx, `SELECT level, COUNT(*) FROM events WHERE read_at IS NULL GROUP BY level`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var l string
		var n int
		if err := rows.Scan(&l, &n); err != nil {
			return nil, err
		}
		if _, ok := by[l]; ok {
			by[l] = n
		}
	}
	return by, rows.Err()
}

// TagCount is one distinct tag pair seen in recent events.
type TagCount struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Count int    `json:"count"`
}

// RecentTags returns distinct tag pairs from the latest scan events, most
// frequent first, at most max pairs.
func (s *Store) RecentTags(ctx context.Context, scan, max int) ([]TagCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT jt.key, CAST(jt.value AS TEXT), COUNT(*) AS n
		FROM (SELECT tags_json FROM events ORDER BY created_at DESC, id DESC LIMIT ?) e, json_each(e.tags_json) jt
		GROUP BY jt.key, jt.value ORDER BY n DESC, jt.key, jt.value LIMIT ?`, scan, max)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TagCount{}
	for rows.Next() {
		var t TagCount
		if err := rows.Scan(&t.Key, &t.Value, &t.Count); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CountSilenced returns how many stored events were silenced.
func (s *Store) CountSilenced(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE silence_id IS NOT NULL`).Scan(&n)
	return n, err
}

// Count returns the total number of stored events.
func (s *Store) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events`).Scan(&n)
	return n, err
}

// Prune deletes events created more than days ago. days <= 0 disables pruning.
func (s *Store) Prune(ctx context.Context, days int, now time.Time) (int64, error) {
	if days <= 0 {
		return 0, nil
	}
	cutoff := ids.Format(now.Add(-time.Duration(days) * 24 * time.Hour))
	res, err := s.db.ExecContext(ctx, `DELETE FROM events WHERE created_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
