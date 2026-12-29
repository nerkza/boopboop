package events

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/chrisgreg/boop/server/internal/events/redact"
)

func TestGroupKeyRules(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	r := redact.New()
	cases := []struct {
		name string
		in   Input
		want string
	}{
		{"explicit group_key wins", Input{Title: "Signup", Source: "mc", Type: "signup", Fingerprint: "mc:signup:2026-12-12 13:47:33", GroupKey: "  signups  "}, "signups"},
		{"fingerprint next", Input{Title: "Signup", Source: "mc", Type: "signup", Fingerprint: "fp-1"}, "fp-1"},
		{"source|type|title last", Input{Title: " Low fuel ", Source: "petrolpal", Type: "alert"}, "petrolpal|alert|Low fuel"},
		{"all empty but title", Input{Title: "Hello"}, "||Hello"},
	}
	for _, c := range cases {
		e, err := s.Create(ctx, "prj_a", c.in, r)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if e.GroupKey != c.want {
			t.Errorf("%s: group_key = %q, want %q", c.name, e.GroupKey, c.want)
		}
		got, err := s.Get(ctx, e.ID)
		if err != nil || got.GroupKey != c.want {
			t.Errorf("%s: stored group_key = %q (%v), want %q", c.name, got.GroupKey, err, c.want)
		}
	}
	_, err := s.Create(ctx, "prj_a", Input{Title: "x", GroupKey: strings.Repeat("g", 201)}, r)
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("201-character group_key: err = %v, want ErrInvalid", err)
	}
}

func TestParseLevels(t *testing.T) {
	for in, want := range map[string]string{"": "", "error": "error", " Error , critical ": "error,critical", "info,": "info"} {
		got, err := ParseLevels(in)
		if err != nil || got != want {
			t.Errorf("ParseLevels(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"bogus", "error,bogus", ","} {
		if _, err := ParseLevels(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseLevels(%q): err = %v, want ErrInvalid", in, err)
		}
	}
}
