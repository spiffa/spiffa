package server

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
)

// glbFile writes a GLB of a glTF JSON chunk alone into a new folder.
func glbFile(t *testing.T, gltf string) string {
	t.Helper()
	for len(gltf)%4 != 0 {
		gltf += " "
	}
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, []uint32{0x46546C67, 2, uint32(12 + 8 + len(gltf)), uint32(len(gltf)), 0x4E4F534A})
	b.WriteString(gltf)
	path := filepath.Join(t.TempDir(), "bodies.glb")
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// A model version answers its levels; its author changes them with PUT
// …/lod, another agent may not, and a change gives exactly one of its
// forms.
func TestVersionLevelsRoute(t *testing.T) {
	s := newTestServer(t)
	author, other := s.agent("claude-code"), s.agent("codex")
	glb := glbFile(t, `{"asset": {"version": "2.0"}, "scene": 0, "scenes": [{"nodes": [0, 1, 2]}],
		"nodes": [{"name": "body", "mesh": 0}, {"name": "body_far", "mesh": 1}, {"name": "wheel_a", "mesh": 2}], "meshes": [{}, {}, {}]}`)
	body := map[string]any{"kind": "model", "files": []map[string]string{{"path": glb, "role": "model"}}}
	author.json(http.MethodPost, "/api/assets/bodies/-/versions", body, http.StatusCreated, nil)

	var v api.VersionDetail
	s.json(http.MethodGet, "/api/assets/bodies/-/versions/1", nil, http.StatusOK, &v)
	if v.LOD == nil || v.LOD.Source != "detected" || len(v.LOD.Levels) != 2 {
		t.Fatalf("the version's lod = %+v, want two detected levels", v.LOD)
	}

	route := "/api/assets/bodies/-/versions/1/lod"
	if e := other.errorOf(http.MethodPut, route, map[string]any{"keep": "detected"}, http.StatusForbidden); e != "only the owner or the version's author can change its levels" {
		t.Errorf("another agent's change: %q", e)
	}
	if e := author.errorOf(http.MethodPut, route, map[string]any{}, http.StatusBadRequest); e != "give exactly one of levels, keep, clear and from" {
		t.Errorf("a change of nothing: %q", e)
	}
	var got api.Levels
	author.json(http.MethodPut, route, map[string]any{"from": map[string]float64{"lod:far": 14}}, http.StatusOK, &got)
	if got.Source != "registered" || len(got.Levels) != 2 || got.Levels[1].From == nil || *got.Levels[1].From != 14 {
		t.Errorf("after the author's change = %+v", got)
	}
}
