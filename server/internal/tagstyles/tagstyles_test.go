package tagstyles

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/chrisgreg/boop/server/internal/database"
)

func TestUpsertListDelete(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "boop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := New(db)
	ctx := context.Background()
	s, created, err := st.Upsert(ctx, Input{TagKey: " env ", TagValue: "prod", Color: "#FF0000", Label: "Production"})
	if err != nil || !created || s.TagKey != "env" || s.Color != "#ff0000" || s.Label != "Production" {
		t.Fatalf("create: %+v %v %v", s, created, err)
	}
	s2, created, err := st.Upsert(ctx, Input{TagKey: "env", TagValue: "prod", Color: "#00ff00"})
	if err != nil || created || s2.ID != s.ID || s2.Color != "#00ff00" || s2.Label != "" {
		t.Fatalf("update: %+v %v %v", s2, created, err)
	}
	if _, _, err := st.Upsert(ctx, Input{TagKey: "env", Color: "#0000ff"}); err != nil {
		t.Fatal(err)
	}
	list, err := st.List(ctx)
	if err != nil || len(list) != 2 || list[0].TagValue != "" || list[1].TagValue != "prod" {
		t.Fatalf("list: %+v %v", list, err)
	}
	for name, in := range map[string]Input{
		"no key":     {Color: "#000000"},
		"eq in key":  {TagKey: "a=b", Color: "#000000"},
		"bad color":  {TagKey: "a", Color: "blue"},
		"long label": {TagKey: "a", Color: "#000000", Label: "0123456789012345678901234567890123456789x"},
	} {
		if _, _, err := st.Upsert(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := st.Delete(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, s.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}
