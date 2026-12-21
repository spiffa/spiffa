package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
)

// url prints both links to a page as get_link gives them, or the API's
// JSON, as the owner or an agent; publish, promote and open add the remote
// link while remote access is up, and are as they were while it is not.
func TestURLPrintsBothLinks(t *testing.T) {
	t.Parallel()
	metrics := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/quicktunnel" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"hostname":"spiffa-test.trycloudflare.com"}`))
	}))
	defer metrics.Close()
	const remote = "https://spiffa-test.trycloudflare.com"
	e := newEnv(t)
	r := stack(t)
	e.dir = r.Dir
	hero := filepath.Join(e.writeFiles("hero.png"), "hero.png")
	e.vars = append(e.vars, "SPIFFA_TUNNEL_METRICS="+metrics.URL)
	claude := e.with("CLAUDECODE=1")
	// the owner's server: one that an agent starts has no remote access by the
	// environment alone
	e.ok("start")
	both := func(path string) string { return e.url() + path + " · remote: " + remote + path }

	if out, want := claude.ok("publish", "char-06", "--kind", "image", "--file", "image="+hero), "Published char-06 v1: "+both("/p/repo/a/char-06/v/1")+"\n"; out != want {
		t.Errorf("publish: %q, want %q", out, want)
	}
	if out, want := claude.ok("publish", "char-06", "--file", "image="+hero, "--draft"), "Published char-06 v2 as a draft: "+both("/p/repo/a/char-06/v/2")+"\n"; out != want {
		t.Errorf("publish --draft: %q, want %q", out, want)
	}
	if out, want := claude.ok("promote", "char-06", "2"), "char-06 v2 is the newest version: "+both("/p/repo/a/char-06/v/2")+"\n"; out != want {
		t.Errorf("promote: %q, want %q", out, want)
	}
	if out, want := claude.ok("open", "--no-browser", "--base", "main", "part-1", "part-2"), "part-1 → part-2\n"+both("/p/repo/a/repo/part-1")+"\nreview repo/part-1, 0 open threads\n"; out != want {
		t.Errorf("open: %q, want %q", out, want)
	}

	var th api.Thread
	e.call(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"version": 1, "body": "the hat"}, &th)
	for _, c := range []struct {
		as   *env
		args []string
		path string
	}{
		{e, []string{"url"}, "/p/repo/"},
		{claude, []string{"url"}, "/p/repo/"},
		{claude, []string{"url", "char-06"}, "/p/repo/a/char-06"},
		{claude, []string{"url", "char-06", "2"}, "/p/repo/a/char-06/v/2"},
		{claude, []string{"url", "char-06", "--thread", th.ID[:6]}, "/p/repo/a/char-06/v/1#t-" + th.ID[:8]},
		{claude, []string{"url", "--thread", th.ID}, "/p/repo/a/char-06/v/1#t-" + th.ID[:8]},
	} {
		want := "Local: " + e.url() + c.path + "\nRemote: " + remote + c.path + " (paired devices only)\n"
		if out := c.as.ok(c.args...); out != want {
			t.Errorf("spiffa %v: %q, want %q", c.args, out, want)
		}
	}
	var got api.LinkAnswer
	if err := json.Unmarshal([]byte(claude.ok("url", "char-06", "2", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if want := (api.LinkAnswer{Links: api.Links{Local: e.url() + "/p/repo/a/char-06/v/2", Remote: remote + "/p/repo/a/char-06/v/2"}, State: "up"}); got != want {
		t.Errorf("url --json: %+v, want %+v", got, want)
	}
	const usage = "spiffa: usage: spiffa url [ASSET [N]] [--thread ID] [--json]\n"
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"url", "char-07"}, "spiffa: no asset char-07\n"},
		{[]string{"url", "char-06", "3"}, "spiffa: no v3 of char-06\n"},
		{[]string{"url", "char-06", "--thread", "abcdef12"}, "spiffa: no thread abcdef12\n"},
		{[]string{"url", "char-06", "first"}, usage},
		{[]string{"url", "char-06", "1", "2"}, usage},
	} {
		if got := claude.fails(c.args...); got != c.want {
			t.Errorf("spiffa %v: %q, want %q", c.args, got, c.want)
		}
	}

	// no cloudflared tells the tunnel's address
	down := newEnv(t)
	down.dir = r.Dir
	down.publishFrom(filepath.Dir(hero))
	if out, want := down.ok("publish", "char-06", "--kind", "image", "--file", "image="+hero), "Published char-06 v1: "+down.url()+"/p/repo/a/char-06/v/1\n"; out != want {
		t.Errorf("publish without a tunnel: %q, want %q", out, want)
	}
	if out, want := down.ok("url", "char-06"), "Local: "+down.url()+"/p/repo/a/char-06\nRemote: the quick tunnel is not running or restarting\n"; out != want {
		t.Errorf("url without a tunnel: %q, want %q", out, want)
	}
	got = api.LinkAnswer{}
	if err := json.Unmarshal([]byte(down.ok("url", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if want := (api.LinkAnswer{Links: api.Links{Local: down.url() + "/p/repo/"}, State: "down", Why: "the quick tunnel is not running or restarting"}); got != want {
		t.Errorf("url --json without a tunnel: %+v, want %+v", got, want)
	}
}

// spiffa status and spiffa url ask GET /api/link, which reads the tunnel's
// address again first (at most once in 5 seconds): a tunnel that restarted
// at a new address with no failed read in between shows at its new one
// once 5 seconds have passed since the last read, though health still
// tells the old one until the watcher's next read, 30 seconds on.
func TestStatusAndURLReadTheTunnelsAddressAgain(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	host := "first-spiffa.trycloudflare.com"
	metrics := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = w.Write([]byte(`{"hostname":"` + host + `"}`))
	}))
	defer metrics.Close()
	e := newEnv(t)
	e.vars = append(e.vars, "SPIFFA_TUNNEL_METRICS="+metrics.URL)
	if out := e.ok("url"); out != "Local: "+e.url()+"/projects\nRemote: https://first-spiffa.trycloudflare.com/projects (paired devices only)\n" {
		t.Fatalf("url: %q", out)
	}
	mu.Lock()
	host = "second-spiffa.trycloudflare.com"
	mu.Unlock()
	time.Sleep(5100 * time.Millisecond)
	if status := e.ok("status"); !strings.HasSuffix(status, string(filepath.Separator)+"server.log\nremote: https://second-spiffa.trycloudflare.com (quick tunnel)\n") {
		t.Errorf("status after the tunnel moved: %q", status)
	}
	if out := e.ok("url"); out != "Local: "+e.url()+"/projects\nRemote: https://second-spiffa.trycloudflare.com/projects (paired devices only)\n" {
		t.Errorf("url after the tunnel moved: %q", out)
	}
	if h := e.health(); h == nil || h.Remote.Host != "second-spiffa.trycloudflare.com" {
		t.Errorf("health after status read the new address: %+v", h)
	}
}

// When GET /api/link fails after a promote (or a publish, or an open) is
// done, the command prints the local link and succeeds, and says on stderr
// in one line why there is no remote link, rather than drop it.
func TestRemoteLinkUnavailableIsSaid(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ln := e.listen()
	defer ln.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Health{OK: true, Version: e.version, Home: e.home, Local: true})
	})
	mux.HandleFunc("POST /api/assets/char-06/-/versions/2/promote", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"number":2}`))
	})
	mux.HandleFunc("GET /api/link", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"the database is busy"}`))
	})
	srv := &http.Server{Handler: mux}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	defer func() {
		_ = srv.Close()
		<-served
	}()
	out, errOut, code := e.run("promote", "char-06", "2")
	if want := "char-06 v2 is the newest version: " + e.url() + "/a/char-06/v/2\n"; code != 0 || out != want {
		t.Errorf("promote: %d %q, want 0 %q", code, out, want)
	}
	if want := "spiffa: remote link unavailable: the database is busy\n"; errOut != want {
		t.Errorf("promote's stderr: %q, want %q", errOut, want)
	}
}
