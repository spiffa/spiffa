package server

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/store"
)

// addFolder registers a fake profile folder (derivetest.FakeFolder) as the
// unclaimed id, built by FakeBuild with {copy} main by default.
func (s *testServer) addFolder(id string) {
	s.t.Helper()
	s.putProfile(store.Profile{ID: id, Form: "folder", Path: derivetest.FakeFolder(s.t, "A"), BuildCommand: strings.Fields(derivetest.FakeBuild),
		ArgDefaults: map[string]string{"copy": "main"}, Out: derivetest.FakeOut, Entry: derivetest.FakeEntry})
}

// putProfile registers p as it is, as an older Spiffa registered profiles:
// unclaimed unless p names its project.
func (s *testServer) putProfile(p store.Profile) {
	s.t.Helper()
	if err := s.st.Write(s.t.Context(), func(tx *store.Tx) error {
		_, err := tx.PutProfile(p)
		return err
	}); err != nil {
		s.t.Fatal(err)
	}
}

// finished waits for a build of a profile to be done or failed.
func (s *testServer) finished(profile, id string) api.ProfileBuild {
	s.t.Helper()
	var b api.ProfileBuild
	derivetest.Eventually(s.t, "build "+id+" to finish", func() bool {
		s.json(http.MethodGet, "/api/profiles/"+profile+"/builds/"+id, nil, http.StatusOK, &b)
		return b.State == "done" || b.State == "failed"
	})
	return b
}

// text is the body of a GET that must answer 200.
func (s *testServer) text(path string) string {
	s.t.Helper()
	res, body := s.do(http.MethodGet, path, nil)
	if res.StatusCode != http.StatusOK {
		s.t.Fatalf("GET %s = %d %s", path, res.StatusCode, body)
	}
	return string(body)
}

// Asking for a build of a registered profile is open to agents and to the
// owner on both listeners; one of the same arguments that is queued is
// joined.
func TestBuildOpenToAgents(t *testing.T) {
	s := newTestServer(t)
	agent := s.agent("claude-code")
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	s.addFolder("fake")
	s.addModule("mine")

	var b api.ProfileBuild
	agent.json(http.MethodPost, "/api/profiles/fake/builds", map[string]any{"args": map[string]string{"copy": "try-x"}}, http.StatusAccepted, &b)
	if b.State != "queued" || b.Profile != "fake" || b.Args["copy"] != "try-x" || b.Build != "" {
		t.Errorf("an agent's build = %+v", b)
	}
	var joined api.ProfileBuild
	paired.json(http.MethodPost, "/api/profiles/fake/builds", map[string]any{"args": map[string]string{"copy": "try-x"}}, http.StatusAccepted, &joined)
	if joined.ID != b.ID {
		t.Errorf("the same build asked for remotely = %+v, want %s joined", joined, b.ID)
	}
	var main api.ProfileBuild
	s.json(http.MethodPost, "/api/profiles/fake/builds", nil, http.StatusAccepted, &main)
	if main.ID == b.ID || main.Args["copy"] != "main" {
		t.Errorf("the owner's build of the defaults = %+v", main)
	}

	if msg := agent.errorOf(http.MethodPost, "/api/profiles/nope/builds", nil, http.StatusNotFound); msg != "no profile nope" {
		t.Errorf("a build of no profile: %q", msg)
	}
	if msg := agent.errorOf(http.MethodPost, "/api/profiles/mine/builds", nil, http.StatusBadRequest); msg != "mine is a prebuilt module: it has nothing to build" {
		t.Errorf("a build of a prebuilt module: %q", msg)
	}
}

// Every argument value is checked before anything runs: a path, a capital,
// a shell's syntax or a name over 40 characters is refused, and no build
// sees it.
func TestArgValuesChecked(t *testing.T) {
	s := newTestServer(t)
	agent := s.agent("claude-code")
	s.addFolder("fake")
	refused := []string{"../x", "A", "a;b", strings.Repeat("a", 41)}
	for _, value := range refused {
		msg := agent.errorOf(http.MethodPost, "/api/profiles/fake/builds", map[string]any{"args": map[string]string{"copy": value}}, http.StatusBadRequest)
		if !strings.HasPrefix(msg, `copy="`+value+`": give a value of 1 to 40 lowercase letters`) {
			t.Errorf("copy=%q: %q", value, msg)
		}
	}
	var none []api.ProfileBuild
	s.json(http.MethodGet, "/api/profiles/fake/builds", nil, http.StatusOK, &none)
	if len(none) != 0 {
		t.Errorf("the refused builds were queued: %+v", none)
	}
	if left, _ := filepath.Glob(filepath.Join(s.cfg.Home, "tmp", "build-*")); len(left) != 0 {
		t.Errorf("the refused builds copied the folder: %v", left)
	}

	derivetest.RunBuilds(t, s.builds)
	var b api.ProfileBuild
	agent.json(http.MethodPost, "/api/profiles/fake/builds", map[string]any{"args": map[string]string{"copy": "try-1"}}, http.StatusAccepted, &b)
	done := s.finished("fake", b.ID)
	var all []api.ProfileBuild
	s.json(http.MethodGet, "/api/profiles/fake/builds", nil, http.StatusOK, &all)
	if done.State != "done" || len(all) != 1 || done.LogURL == "" {
		t.Fatalf("the build = %+v, of %d", done, len(all))
	}
	// the fake prints the arguments it ran with: one build ran, with these
	var argv []string
	for line := range strings.Lines(s.text(done.LogURL)) {
		if strings.HasPrefix(line, "argv ") {
			argv = append(argv, line)
		}
	}
	if len(argv) != 1 || argv[0] != `argv ["--copy","try-1"]`+"\n" {
		t.Errorf("the builds ran with %q, want one with --copy try-1", argv)
	}
}

// A build whose command fails is failed with words that send the reader to
// its log, which holds what the command said.
func TestBuildFailureGivesLog(t *testing.T) {
	t.Setenv("FAKE_BUILD_FAIL", "1")
	s := newTestServer(t)
	s.addFolder("fake")
	derivetest.RunBuilds(t, s.builds)
	var b api.ProfileBuild
	s.json(http.MethodPost, "/api/profiles/fake/builds", nil, http.StatusAccepted, &b)
	failed := s.finished("fake", b.ID)
	if failed.State != "failed" || failed.Error != "the build failed (exit 1): see the log" || failed.LogURL == "" || failed.Build != "" {
		t.Fatalf("the failed build = %+v", failed)
	}
	if log := s.text(failed.LogURL); !strings.Contains(log, "npm ERR! network") || !strings.Contains(log, "spiffa: the build failed (exit 1)\n") {
		t.Errorf("the failed build's log says %q", log)
	}
}
