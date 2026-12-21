package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
)

// Agents file requests locally; the owner lists and decides them, and
// brings archived assets back, locally and from a paired device.
func TestRequestRoutes(t *testing.T) {
	s := newTestServer(t)
	agent := s.agent("claude-code")
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	agent.publishImage("char-06")
	s.newThread("char-06", map[string]any{"body": "the cap"})

	var archived api.Archived
	agent.json(http.MethodPost, "/api/assets/char-06/-/archive", map[string]any{"reason": "old"}, http.StatusOK, &archived)
	asked := archived.Request
	if archived.Archived || asked == nil || asked.Kind != "archive" || asked.Status != "pending" || asked.Reason != "old" {
		t.Fatalf("the agent's archive of the owner's asset = %+v", archived)
	}
	for name, who := range map[string]interface {
		json(method string, path string, body any, status int, out any)
	}{"the owner": s, "the agent": agent, "the paired device": paired} {
		var list []api.Request
		who.json(http.MethodGet, "/api/requests", nil, http.StatusOK, &list)
		if len(list) != 1 || list[0].ID != asked.ID || list[0].What != "archive char-06" {
			t.Errorf("%s's GET /api/requests = %+v", name, list)
		}
	}

	var purge api.Request
	agent.json(http.MethodPost, "/api/requests", map[string]any{"kind": "purge", "asset": "char-06", "version": 1}, http.StatusCreated, &purge)
	if purge.Status != "pending" || purge.What != "remove the files of char-06 v1" || purge.URL != s.cfg.URL()+"/requests#r-"+purge.ID[:8] {
		t.Errorf("POST /api/requests = %+v", purge)
	}
	var allowed api.Request
	paired.json(http.MethodPost, "/api/requests/"+purge.ID+"/allow", nil, http.StatusOK, &allowed)
	if allowed.Status != "allowed" || allowed.DecidedBy != "You" {
		t.Errorf("the paired device's allow = %+v", allowed)
	}
	if msg := agent.errorOf(http.MethodPost, "/api/requests/"+asked.ID+"/deny", nil, http.StatusForbidden); msg != "only the owner can decide requests" {
		t.Errorf("the agent's deny: %q", msg)
	}
	if res, body := paired.do(http.MethodPost, "/api/requests", map[string]any{"kind": "archive", "asset": "char-06"}); res.StatusCode != http.StatusNotFound {
		t.Errorf("the paired device's POST /api/requests: %d %s, want 404", res.StatusCode, body)
	}

	var decisions api.Decisions
	s.json(http.MethodPost, "/api/requests/allow", map[string]any{"ids": []string{asked.ID}}, http.StatusOK, &decisions)
	if decisions.Allowed != 1 || decisions.Denied != 0 || len(decisions.Failed) != 0 {
		t.Errorf("POST /api/requests/allow = %+v", decisions)
	}
	paired.json(http.MethodPost, "/api/requests/deny", map[string]any{"ids": []string{purge.ID}}, http.StatusOK, &decisions)
	if decisions.Denied != 0 || len(decisions.Failed) != 1 || decisions.Failed[0].Error != "request "+purge.ID[:8]+" is allowed already" {
		t.Errorf("POST /api/requests/deny of an allowed request = %+v", decisions)
	}
	var decided []api.Request
	s.json(http.MethodGet, "/api/requests?status=decided", nil, http.StatusOK, &decided)
	if len(decided) != 2 {
		t.Errorf("GET /api/requests?status=decided = %+v, want 2", decided)
	}

	var list []api.AssetSummary
	s.json(http.MethodGet, "/api/assets?archived=1", nil, http.StatusOK, &list)
	if len(list) != 1 || list[0].Slug != "char-06" || list[0].Archived == "" {
		t.Errorf("GET /api/assets?archived=1 = %+v", list)
	}
	var ok map[string]bool
	paired.json(http.MethodPost, "/api/assets/char-06/-/unarchive", nil, http.StatusOK, &ok)
	if !ok["ok"] {
		t.Errorf("the paired device's unarchive answered %v", ok)
	}
	s.json(http.MethodGet, "/api/assets", nil, http.StatusOK, &list)
	if len(list) != 1 || list[0].Slug != "char-06" || list[0].Archived != "" {
		t.Errorf("GET /api/assets after bringing char-06 back = %+v", list)
	}

	for name, do := range map[string]func(method string, path string, body any) (*http.Response, []byte){"the local listener": s.do, "the remote listener": paired.do} {
		if res, _ := do(http.MethodGet, "/requests", nil); res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
			t.Errorf("GET /requests on %s: %d %s", name, res.StatusCode, res.Header.Get("Content-Type"))
		}
	}
	if msg := s.errorOf(http.MethodGet, "/api/requests?status=x", nil, http.StatusBadRequest); msg != "status: give pending, decided or all" {
		t.Errorf("GET /api/requests?status=x: %q", msg)
	}
}

// The owner allows a project's settings from a paired device, as
// locally, one or with Allow all; a device that is not paired gets a 401,
// and an agent a 403.
func TestPairedDeviceAllowsSettings(t *testing.T) {
	s := newTestServer(t)
	agent := s.agent("claude-code")
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	stranger := s.device("203.0.113.9")
	ask := func() api.Project {
		t.Helper()
		r := gittest.New(t)
		r.Commit("spiffa.json", `{"assets": "art/assets.json"}`, "settings")
		var p api.Project
		s.json(http.MethodPost, "/api/projects/check", map[string]string{"folder": r.Dir}, http.StatusOK, &p)
		return p
	}
	mine, theirs := ask(), ask()

	if msg := stranger.errorOf(http.MethodPost, "/api/requests/"+mine.SettingsRequest+"/allow", nil, http.StatusUnauthorized); msg != notPaired {
		t.Errorf("an unpaired device's allow: %q", msg)
	}
	if msg := stranger.errorOf(http.MethodPost, "/api/requests/allow", map[string]any{"ids": []string{mine.SettingsRequest}}, http.StatusUnauthorized); msg != notPaired {
		t.Errorf("an unpaired device's Allow all: %q", msg)
	}
	if msg := agent.errorOf(http.MethodPost, "/api/requests/"+mine.SettingsRequest+"/allow", nil, http.StatusForbidden); msg != "only the owner can decide requests" {
		t.Errorf("the agent's allow: %q", msg)
	}
	var allowed api.Request
	paired.json(http.MethodPost, "/api/requests/"+mine.SettingsRequest+"/allow", nil, http.StatusOK, &allowed)
	if allowed.Status != "allowed" || allowed.What != "change the settings of "+mine.Handle || allowed.DecidedBy != "You" {
		t.Errorf("the paired device's allow = %+v", allowed)
	}
	var decisions api.Decisions
	paired.json(http.MethodPost, "/api/requests/allow", map[string]any{"ids": []string{theirs.SettingsRequest}}, http.StatusOK, &decisions)
	if decisions.Allowed != 1 || len(decisions.Failed) != 0 {
		t.Errorf("the paired device's Allow all = %+v", decisions)
	}
	var pending []api.Request
	s.json(http.MethodGet, "/api/requests", nil, http.StatusOK, &pending)
	if len(pending) != 0 {
		t.Errorf("the requests left pending: %+v", pending)
	}
}
