package modelanchor_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/spiffa/spiffa/internal/modelanchor"
	"github.com/spiffa/spiffa/internal/store"
)

// A view and a Screenshot's panel name the level they showed.
func TestAnchorKeepsLevel(t *testing.T) {
	raw := json.RawMessage(`{"kind": "model", "view": {"role": "model", "level": "lod:far"},
		"screenshot": {"image": [640, 360], "panels": [{"label": "A", "asset": "bodies", "version": 2, "role": "model", "level": "lod:far"}]}}`)
	a, err := modelanchor.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if a.View.Level != "lod:far" || a.Screenshot.Panels[0].Level != "lod:far" {
		t.Errorf("view.level %q, panels[0].level %q, want lod:far", a.View.Level, a.Screenshot.Panels[0].Level)
	}
	if err := modelanchor.Check(raw, false); err != nil {
		t.Errorf("Check: %v", err)
	}

	for _, bad := range []string{
		`{"kind": "model", "view": {"role": "model", "level": "far"}}`,
		`{"kind": "model", "screenshot": {"image": [640, 360], "panels": [{"level": "variant:a"}]}}`,
	} {
		if err := modelanchor.Check(json.RawMessage(bad), false); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("Check(%s) = %v, want a refusal", bad, err)
		}
	}
}
