package cli

import (
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
)

// asked is the line an agent's request prints, its id8 caught.
var asked = regexp.MustCompile(`^Asked the owner: request ([0-9a-f]{8}) · http://127\.0\.0\.1:\d+/p/[a-z0-9-]+/requests#r-[0-9a-f]{8}\n`)

// withFig06 is an env where claude-code published scratch and char-06, and
// the owner started a thread on char-06; it returns the env and the agent.
func withFig06(t *testing.T) (*env, *env) {
	t.Helper()
	e := newEnv(t)
	image := "image=" + filepath.Join(e.writeFiles("hero.png"), "hero.png")
	claude := e.with("SPIFFA_AGENT=claude-code")
	claude.ok("publish", "scratch", "--kind", "image", "--file", image)
	claude.ok("publish", "char-06", "--kind", "image", "--file", image)
	e.call(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the hat"}, nil)
	return e, claude
}

// An agent archives its own untouched asset at once, and asks the owner to
// archive any other; the owner archives at once.
func TestArchiveCommand(t *testing.T) {
	t.Parallel()
	e, claude := withFig06(t)
	if out := claude.ok("archive", "scratch"); out != "Archived scratch.\n" {
		t.Errorf("the agent's archive of its own asset: %q", out)
	}
	out := claude.ok("archive", "char-06", "--reason", "old round")
	if !asked.MatchString(out) || strings.Count(out, "\n") != 1 {
		t.Errorf("the agent's archive of char-06, which the owner touched: %q", out)
	}
	if out := e.ok("archive", "char-06", "--owner"); out != "Archived char-06.\n" {
		t.Errorf("the owner's archive: %q", out)
	}
	if out := claude.fails("archive"); out != "spiffa: usage: spiffa archive ASSET [--reason TEXT] [--session ID]\n" {
		t.Errorf("archive without an asset: %q", out)
	}
}

// An agent asks the owner to remove a version's files; asking again
// replaces the pending request. The owner purges at once.
func TestRequestPurgeCommand(t *testing.T) {
	t.Parallel()
	e, claude := withFig06(t)
	first := asked.FindStringSubmatch(claude.ok("request", "purge", "char-06", "1"))
	if first == nil {
		t.Fatal("the first request printed no asked line")
	}
	out := claude.ok("request", "purge", "char-06", "1", "--reason", "space")
	if m := asked.FindStringSubmatch(out); m == nil || m[1] == first[1] ||
		!strings.HasSuffix(out, "\nIt replaces request "+first[1]+", which was pending.\n") {
		t.Errorf("asking again: %q, want it to replace %s", out, first[1])
	}
	if out := claude.fails("request", "purge", "char-06"); out != "spiffa: usage: spiffa request purge ASSET N [--reason TEXT] [--session ID]\n" {
		t.Errorf("request purge without a version: %q", out)
	}
	if out := e.fails("request", "purge", "char-06", "1"); out != "spiffa: the owner purges at once: spiffa purge ASSET N\n" {
		t.Errorf("the owner's request: %q", out)
	}
}

// spiffa requests lists the requests waiting for the owner, and with --all
// the decided ones too.
func TestRequestsCommand(t *testing.T) {
	t.Parallel()
	e, claude := withFig06(t)
	if out := claude.ok("requests", "--all"); out != "No requests yet.\n" {
		t.Errorf("requests --all before any: %q", out)
	}
	claude.ok("archive", "char-06", "--reason", "old round")
	out := claude.ok("requests")
	if strings.Count(out, "\n") != 1 || !strings.Contains(out, "pending  archive char-06  by claude-code at ") ||
		!strings.HasSuffix(out, `  "old round"`+"\n") {
		t.Errorf("requests: %q", out)
	}
	var pending []api.Request
	e.call(http.MethodGet, "/api/requests", nil, &pending)
	if len(pending) != 1 {
		t.Fatalf("pending requests: %+v", pending)
	}
	e.call(http.MethodPost, "/api/requests/"+pending[0].ID+"/allow", nil, nil)
	if out := claude.ok("requests"); out != "No requests are waiting for the owner.\n" {
		t.Errorf("requests once allowed: %q", out)
	}
	if out := claude.ok("requests", "--all"); !strings.HasPrefix(out, pending[0].ID[:8]+"  allowed  archive char-06  by claude-code at ") {
		t.Errorf("requests --all: %q", out)
	}
}

func TestUsageNamesTheRequestCommands(t *testing.T) {
	t.Parallel()
	out := newEnv(t).ok("help")
	for _, want := range []string{"spiffa archive ASSET [--reason TEXT]", "spiffa request purge ASSET N", "spiffa requests [--all]"} {
		if !strings.Contains(out, want) {
			t.Errorf("spiffa help does not name %q", want)
		}
	}
}
