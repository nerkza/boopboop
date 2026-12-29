package projects

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // registers the JPEG decoder for DecodeConfig
	_ "image/png"  // registers the PNG decoder for DecodeConfig

	"github.com/chrisgreg/boop/server/internal/ids"
)

// Logo limits.
const (
	MaxLogoBytes  = 512 * 1024
	MaxLogoPixels = 1024 // per side
)

// ErrNoLogo is returned when a project has no uploaded logo.
var ErrNoLogo = errors.New("project has no logo")

// ErrLogoTooLarge is returned for a logo over MaxLogoBytes.
var ErrLogoTooLarge = fmt.Errorf("%w: the logo must be %d KiB or smaller", ErrInvalid, MaxLogoBytes/1024)

// Logo is an uploaded project logo.
type Logo struct {
	ContentType string
	Data        []byte
	Version     string
}

// logoContentTypes maps image.DecodeConfig format names to content types.
var logoContentTypes = map[string]string{"png": "image/png", "jpeg": "image/jpeg"}

// CheckLogo inspects the real image content (never a client header) and
// returns its content type. Only PNG and JPEG up to MaxLogoPixels per side
// and MaxLogoBytes are accepted.
func CheckLogo(data []byte) (string, error) {
	if len(data) > MaxLogoBytes {
		return "", ErrLogoTooLarge
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	ct, ok := logoContentTypes[format]
	if err != nil || !ok {
		return "", fmt.Errorf("%w: the logo must be a PNG or JPEG image", ErrInvalid)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxLogoPixels || cfg.Height > MaxLogoPixels {
		return "", fmt.Errorf("%w: the logo must be at most %d x %d pixels", ErrInvalid, MaxLogoPixels, MaxLogoPixels)
	}
	return ct, nil
}

// LogoVersion is the first 16 hex characters of the SHA-256 of data.
func LogoVersion(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:16]
}

// SetLogo validates data and stores it as the project's logo, replacing any
// earlier one. It returns the updated project.
func (s *Store) SetLogo(ctx context.Context, id string, data []byte) (Project, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return Project{}, err
	}
	ct, err := CheckLogo(data)
	if err != nil {
		return Project{}, err
	}
	v := LogoVersion(data)
	_, err = s.db.ExecContext(ctx, `INSERT INTO project_logos (project_id, content_type, data, version, updated_at) VALUES (?,?,?,?,?)
		ON CONFLICT(project_id) DO UPDATE SET content_type = excluded.content_type, data = excluded.data, version = excluded.version, updated_at = excluded.updated_at`,
		p.ID, ct, data, v, ids.Now())
	if err != nil {
		return Project{}, err
	}
	p.LogoVersion = v
	return p, nil
}

// DeleteLogo removes the project's logo (a no-op when it has none) and
// returns the updated project.
func (s *Store) DeleteLogo(ctx context.Context, id string) (Project, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return Project{}, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM project_logos WHERE project_id = ?`, p.ID); err != nil {
		return Project{}, err
	}
	p.LogoVersion = ""
	return p, nil
}

// GetLogo returns the project's logo, ErrNotFound for an unknown project or
// ErrNoLogo when it has none.
func (s *Store) GetLogo(ctx context.Context, id string) (Logo, error) {
	var l Logo
	err := s.db.QueryRowContext(ctx, `SELECT content_type, data, version FROM project_logos WHERE project_id = ?`, id).Scan(&l.ContentType, &l.Data, &l.Version)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := s.Get(ctx, id); err != nil {
			return Logo{}, err
		}
		return Logo{}, ErrNoLogo
	}
	return l, err
}
