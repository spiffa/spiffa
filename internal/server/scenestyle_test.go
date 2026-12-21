package server

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
)

// styledProject commits the scene styles, each name to its text, and a
// spiffa.json that names them, in a new repository, has the project's
// settings read and allows them; it answers the project's handle.
func (s *testServer) styledProject(styles map[string]string) string {
	s.t.Helper()
	r := gittest.New(s.t)
	named := ""
	for name, text := range styles {
		r.Commit(name+".json", text, name)
		if named != "" {
			named += ","
		}
		named += `"` + name + `":"` + name + `.json"`
	}
	r.Commit("spiffa.json", `{"sceneStyles":{`+named+`}}`, "settings")
	var p api.Project
	s.json(http.MethodPost, "/api/projects/check", map[string]string{"folder": r.Dir}, http.StatusOK, &p)
	s.json(http.MethodPost, "/api/requests/"+p.SettingsRequest+"/allow", nil, http.StatusOK, nil)
	return p.Handle
}

// styleOf is the scene style GET /api/scene-style answers for the project
// and the name, with its status.
func (s *testServer) styleOf(project, name string) (int, string) {
	res, body := s.do(http.MethodGet, "/api/scene-style?"+url.Values{"project": {project}, "name": {name}}.Encode(), nil)
	return res.StatusCode, string(body)
}

// Each project's scene styles are those of its allowed spiffa.json: a
// style by its name; with no name, the one style a project allows, else
// {}; an unknown name is a 404 naming the project's styles; a project, or
// no project, with no allowed settings is {}.
func TestSceneStylePerProject(t *testing.T) {
	s := newTestServer(t)
	const town, yard, lake = `{"shapes": {"crate": {"box": [1, 1, 1]}}}`, `{"tilts": ["fence"]}`, `{"turns": {"log": 90}}`
	one := s.styledProject(map[string]string{"town": town})
	two := s.styledProject(map[string]string{"yard": yard, "lake": lake})
	for _, c := range []struct{ project, name, want string }{
		{one, "town", town},
		{one, "", town},
		{two, "yard", yard},
		{two, "lake", lake},
		{two, "", "{}"},
		{"", "", "{}"},
	} {
		if status, got := s.styleOf(c.project, c.name); status != http.StatusOK || got != c.want {
			t.Errorf("%s's style %q: %d %s, want %s", c.project, c.name, status, got, c.want)
		}
	}
	if got := s.errorOf(http.MethodGet, "/api/scene-style?project="+two+"&name=town", nil, http.StatusNotFound); got !=
		"no scene style town in "+two+": its scene styles are lake, yard" {
		t.Errorf("an unknown style: %q", got)
	}
	bare := gittest.New(t)
	var p api.Project
	s.json(http.MethodPost, "/api/projects/check", map[string]string{"folder": bare.Dir}, http.StatusOK, &p)
	if status, got := s.styleOf(p.Handle, ""); status != http.StatusOK || got != "{}" {
		t.Errorf("a project with no settings: %d %s", status, got)
	}
}
