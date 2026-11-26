// Package tagstyles stores display colours (and optional labels) for event
// tags, shared by the web UI and the iOS app. A style with an empty value
// applies to every value of its key.
package tagstyles

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/chrisgreg/boop/server/internal/events"
	"github.com/chrisgreg/boop/server/internal/ids"
	"github.com/chrisgreg/boop/server/internal/settings"
)

// ErrNotFound is returned for unknown style ids.
var ErrNotFound = errors.New("tag style not found")

// ErrInvalid wraps validation failures.
var ErrInvalid = errors.New("invalid tag style")

// MaxLabel bounds the label length.
const MaxLabel = 40

// Style is the look of one tag key (and optionally one value).
type Style struct {
	ID        string `json:"id"`
	TagKey    string `json:"tag_key"`
	TagValue  string `json:"tag_value"`
	Color     string `json:"color"`
	Label     string `json:"label"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Input upserts a style by (tag_key, tag_value).
type Input struct {
	TagKey   string `json:"tag_key"`
	TagValue string `json:"tag_value"`
	Color    string `json:"color"`
	Label    string `json:"label"`
}

// Store persists tag styles.
type Store struct {
	db *sql.DB
}

// New returns a Store.
func New(db *sql.DB) *Store { return &Store{db: db} }

const cols = `id, tag_key, tag_value, color, label, created_at, updated_at FROM tag_styles`

func scan(row interface{ Scan(...any) error }) (Style, error) {
	var s Style
	err := row.Scan(&s.ID, &s.TagKey, &s.TagValue, &s.Color, &s.Label, &s.CreatedAt, &s.UpdatedAt)
	return s, err
}

// List returns every style ordered by key then value.
func (st *Store) List(ctx context.Context) ([]Style, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT `+cols+` ORDER BY tag_key, tag_value`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Style{}
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Upsert creates or updates the style for (TagKey, TagValue) and reports
// whether it was created.
func (st *Store) Upsert(ctx context.Context, in Input) (Style, bool, error) {
	key := strings.TrimSpace(in.TagKey)
	value := strings.TrimSpace(in.TagValue)
	color := strings.ToLower(strings.TrimSpace(in.Color))
	label := strings.TrimSpace(in.Label)
	switch {
	case key == "" || len(key) > events.MaxTagKey || strings.Contains(key, "="):
		return Style{}, false, fmt.Errorf("%w: tag_key must be 1-%d characters without \"=\"", ErrInvalid, events.MaxTagKey)
	case len(value) > events.MaxTagValue:
		return Style{}, false, fmt.Errorf("%w: tag_value must be %d characters or fewer", ErrInvalid, events.MaxTagValue)
	case !settings.ValidHexColor(color):
		return Style{}, false, fmt.Errorf("%w: color must be #RRGGBB", ErrInvalid)
	case len(label) > MaxLabel:
		return Style{}, false, fmt.Errorf("%w: label must be %d characters or fewer", ErrInvalid, MaxLabel)
	}
	now := ids.Now()
	res, err := st.db.ExecContext(ctx, `INSERT INTO tag_styles (id, tag_key, tag_value, color, label, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?) ON CONFLICT(tag_key, tag_value) DO NOTHING`, ids.New("tst"), key, value, color, label, now, now)
	if err != nil {
		return Style{}, false, err
	}
	created := true
	if n, _ := res.RowsAffected(); n == 0 {
		created = false
		if _, err := st.db.ExecContext(ctx, `UPDATE tag_styles SET color = ?, label = ?, updated_at = ? WHERE tag_key = ? AND tag_value = ?`,
			color, label, now, key, value); err != nil {
			return Style{}, false, err
		}
	}
	s, err := scan(st.db.QueryRowContext(ctx, `SELECT `+cols+` WHERE tag_key = ? AND tag_value = ?`, key, value))
	return s, created, err
}

// Delete removes a style.
func (st *Store) Delete(ctx context.Context, id string) error {
	res, err := st.db.ExecContext(ctx, `DELETE FROM tag_styles WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
