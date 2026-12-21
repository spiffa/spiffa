package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/testenv"
	"github.com/spiffa/spiffa/skills"
)

func TestHelpVersionAndUnknownCommands(t *testing.T) {
	e := newEnv(t)
	for _, args := range [][]string{{}, {"help"}, {"open", "--help"}, {"list", "-h"}} {
		if out := e.ok(args...); !strings.HasPrefix(out, "Spiffa (spiffa 1.0.0): reviews of local git branches, like GitHub PRs, and of every asset agents publish") ||
			!strings.Contains(out, "spiffa compare COMMIT") || !strings.Contains(out, "spiffa publish ASSET") || !strings.Contains(out, "spiffa inbox") {
			t.Errorf("spiffa %v:\n%s", args, out)
		}
	}
	if out := e.ok("version"); out != "spiffa 1.0.0\n" {
		t.Errorf("version: %q", out)
	}
	if got := e.fails("nope"); !strings.HasPrefix(got, "spiffa: unknown command nope\n\nSpiffa (spiffa 1.0.0)") {
		t.Errorf("unknown command: %q", got)
	}
}

// spiffa install installs the program it is run as, with no checkout: this
// test binary, linked into ~/.local/bin, in a home whose systemd has no
// session, so no service runs the server. spiffa uninstall takes it back.
func TestInstallAndUninstall(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows' programs are found by no PATH, so none can stand in for them")
	t.Parallel()
	e := newEnv(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	// no node: install goes on without what it would download for the tools
	e = e.with("HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "SPIFFA_NODE="+filepath.Join(home, "no-node"), "SPIFFA_REMOTE=")
	if out := e.ok("uninstall"); out != "Nothing to uninstall: "+filepath.Join(e.home, "install.json")+" lists nothing.\n" {
		t.Errorf("uninstall with nothing installed: %q", out)
	}
	link := filepath.Join(home, ".local", "bin", "spiffa")
	// the tests' environment names the remote listener, which is the owner's to say
	out := e.ok("install", "--no-windows", "--agents", "none", "--owner")
	if target, err := os.Readlink(link); err != nil || target != exe {
		t.Errorf("%s leads to %q, %v; want %s\n%s", link, target, err, exe, out)
	}
	if !strings.Contains(out, "Spiffa starts when a command needs it") {
		t.Errorf("install without a systemd says:\n%s", out)
	}
	// last, so that it holds up nothing
	installed, warned := strings.Index(out, "Spiffa is installed from "), strings.Index(out, "\nwarning: thumbnails and previews of pictures, models and scenes, and captures are off: ")
	if installed < 0 || warned < installed || !strings.HasSuffix(out, " Once that is mended, run spiffa setup.\n") {
		t.Errorf("install without a node says:\n%s", out)
	}
	if out := e.ok("install", "--no-service", "--agents", "none", "--owner"); !strings.Contains(out, "No service runs the server (--no-service)") {
		t.Errorf("install --no-service says:\n%s", out)
	}
	e.ok("uninstall")
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Errorf("after uninstall %s: %v, want it gone", link, err)
	}
}

func TestFlagsNeedValues(t *testing.T) {
	e := newEnv(t)
	for args, want := range map[string]string{
		"open part-1 --base":              "spiffa: --base needs a value\n",
		"open part-1 --no-browser --repo": "spiffa: --repo needs a value\n",
		"open --title --no-browser":       "spiffa: --title needs a value\n",
		"compare abc --to":                "spiffa: --to needs a value\n",
		"compare abc --item --no-browser": "spiffa: --item needs a value\n",
		"comments --review":               "spiffa: --review needs a value\n",
	} {
		if got := e.fails(strings.Fields(args)...); got != want {
			t.Errorf("spiffa %s: %q, want %q", args, got, want)
		}
	}
	if e.health() != nil {
		t.Errorf("a command that failed on its flags started the server")
	}
}

// A mistyped flag is refused, never taken as a word of the text or
// ignored; a text that only starts with -- is still text.
func TestUnknownFlagsAreRefused(t *testing.T) {
	e := newEnv(t)
	for args, want := range map[string]string{
		"reply 1483b046 done --resolved":   "spiffa: unknown flag --resolved\n",
		"comment 1483b046 done --resolved": "spiffa: unknown flag --resolved\n",
		"install --no-window":              "spiffa: unknown flag --no-window\n",
		"comments --alll":                  "spiffa: unknown flag --alll\n",
		"publish a --note=x":               "spiffa: unknown flag --note=x\n",
	} {
		if got := e.fails(strings.Fields(args)...); got != want {
			t.Errorf("spiffa %s: %q, want %q", args, got, want)
		}
	}
	if e.health() != nil {
		t.Errorf("a command that failed on its flags started the server")
	}
	o, err := parse([]string{"reply", "1483b046", "--force is wrong", "--", "-x"})
	if err != nil || !slices.Equal(o.args, []string{"reply", "1483b046", "--force is wrong", "--", "-x"}) {
		t.Errorf("parse of a text that starts with --: %+v, %v", o, err)
	}
}

func TestReplyNeedsText(t *testing.T) {
	e := newEnv(t)
	for _, args := range [][]string{{"reply"}, {"reply", "1483b046"}, {"reply", "1483b046", " ", ""}, {"reply", "--resolve", "1483b046"}} {
		if got := e.fails(args...); got != "spiffa: usage: spiffa reply ID TEXT [--resolve [--fixed-in N]]\n" {
			t.Errorf("spiffa %v: %q", args, got)
		}
	}
	if got := e.fails("resolve"); got != "spiffa: thread id required\n" {
		t.Errorf("resolve: %q", got)
	}
}

func TestReviewWithAnAgent(t *testing.T) {
	e := newEnv(t)
	r := stack(t)
	e.dir = r.Dir

	out := e.ok("open", "--base", "main", "part-1", "part-2")
	m := regexp.MustCompile(`^part-1 → part-2\n(` + regexp.QuoteMeta(e.in()) + `/a/(repo/part-1))\nreview (repo/part-1), 0 open threads\n$`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("open printed:\n%s", out)
	}
	link, id := m[1], m[2]
	if got := e.opened(); len(got) != 1 || got[0] != link {
		t.Errorf("the browser opened %v, want %s", got, link)
	}
	if out := e.ok("comments"); out != "# part-1 → part-2\n"+link+"\n\nNo open comments.\n" {
		t.Errorf("comments with none:\n%s", out)
	}

	var line, general api.Thread
	e.call(http.MethodPost, "/api/assets/"+id+"/-/threads", map[string]any{"anchor": lineAnchor(0, "a.txt", "new", 2, "two"), "body": "Why two?\nExplain."}, &line)
	e.call(http.MethodPost, "/api/assets/"+id+"/-/threads", map[string]any{"anchor": map[string]any{"kind": "code", "item": 1}, "body": "Looks good"}, &general)
	sha1 := r.Git("rev-parse", "--short", "part-1")
	sha2 := r.Git("rev-parse", "--short", "part-2")
	want := fmt.Sprintf("# part-1 → part-2\n%s\n\n## 1. part-1 (main...part-1 at %s)\n\n### a.txt:2 (new line) [%s]\n```\ntwo\n```\n- You: Why two?\n  Explain.\n\n## 2. part-2 (part-1...part-2 at %s)\n\n### general [%s]\n- You: Looks good\n\n",
		link, sha1, line.ID[:8], sha2, general.ID[:8])
	if out := e.ok("comments"); out != want {
		t.Errorf("comments:\n%s\nwant:\n%s", out, want)
	}

	if out := e.ok("reply", line.ID[:8], "Because", "it", "is", "--resolve"); out != "thread "+line.ID[:8]+" updated\n" {
		t.Errorf("reply: %q", out)
	}
	e.ok("resolve", general.ID)
	if out := e.ok("comments", "--review", id); !strings.Contains(out, "No open comments.") {
		t.Errorf("comments after resolving:\n%s", out)
	}
	all := e.ok("comments", "--all")
	if !strings.Contains(all, "["+line.ID[:8]+"] resolved\n") || !strings.Contains(all, ": Because it is\n") {
		t.Errorf("comments --all:\n%s", all)
	}
	e.ok("reopen", line.ID[:8])

	// a new commit marks the thread as written on an older head
	r.Git("checkout", "-q", "part-1")
	r.Commit("a.txt", "zero\none\ntwo\n", "zero")
	if out := e.ok("comments"); !strings.Contains(out, fmt.Sprintf("(written on %s, now %s)", sha1, r.Git("rev-parse", "--short", "part-1"))) {
		t.Errorf("comments after a commit:\n%s", out)
	}

	var asJSON []api.Thread
	if err := json.Unmarshal([]byte(e.ok("comments", "--json")), &asJSON); err != nil || len(asJSON) != 1 || asJSON[0].ID != line.ID || len(asJSON[0].Comments) != 2 {
		t.Errorf("comments --json: %v %+v", err, asJSON)
	}
	if out := e.ok("list"); out != fmt.Sprintf("%s  1 open  part-1 → part-2  %s\n", id, r.Dir) {
		t.Errorf("list: %q", out)
	}
	if got := e.fails("list", "--repo", t.TempDir()); !strings.Contains(got, "not a git repository") {
		t.Errorf("list for a directory outside git: %q", got)
	}
	if out := e.ok("status"); !regexp.MustCompile(`^running on ` + regexp.QuoteMeta(e.url()) + ` \(pid \d+, version 1\.0\.0, reviews in ` + regexp.QuoteMeta(e.home) +
		`\)\nlog: ` + regexp.QuoteMeta(filepath.Join(e.home, "server.log")) + `\nremote: down: the quick tunnel is not running or restarting \(start cloudflared: cloudflared tunnel --no-autoupdate --metrics 127\.0\.0\.1:9 --url http://127\.0\.0\.1:\d+\); see ` + regexp.QuoteMeta(filepath.Join(e.home, "server.log")) + `\n$`).MatchString(out) {
		t.Errorf("status: %q", out)
	}
	if out := e.ok("stop"); out != "stopped\n" {
		t.Errorf("stop: %q", out)
	}
	if out := e.ok("status"); out != "not running\n" {
		t.Errorf("status after stop: %q", out)
	}
}

func TestParallelRepliesAreAllStored(t *testing.T) {
	e := newEnv(t)
	r := stack(t)
	e.dir = r.Dir
	id := reviewID(t, e.ok("open", "--no-browser", "part-1"))
	var root api.Thread
	e.call(http.MethodPost, "/api/assets/"+id+"/-/threads", map[string]any{"body": "root"}, &root)
	// the goroutines report what went wrong, and leave stopping the test to it
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if _, err := e.tryOK("reply", root.ID[:8], fmt.Sprint("parallel reply ", i)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}
	if got := threads(e, id); len(got) != 1 || len(got[0].Comments) != 9 {
		t.Errorf("threads %+v, want one with 9 comments", got)
	}
}

func TestAnEmptyThreadIDIsRefused(t *testing.T) {
	e := newEnv(t)
	r := stack(t)
	e.dir = r.Dir
	id := reviewID(t, e.ok("open", "--no-browser", "--base", "main", "part-1"))
	// the one thread, which every id starts like
	e.call(http.MethodPost, "/api/assets/"+id+"/-/threads", map[string]any{"body": "only"}, nil)
	for _, args := range [][]string{{"resolve", ""}, {"reopen", ""}, {"reply", "", "an answer"}} {
		if got := e.fails(args...); got != "spiffa: thread id required\n" {
			t.Errorf("spiffa %q: %q", args, got)
		}
	}
	if got := threads(e, id); len(got) != 1 || len(got[0].Comments) != 1 || got[0].Status != "open" {
		t.Errorf("the thread was changed: %+v", got)
	}
}

func TestEmptyFlagValuesCountAsNotGiven(t *testing.T) {
	e := newEnv(t)
	r := stack(t)
	e.dir = r.Dir
	id := reviewID(t, e.ok("open", "--no-browser", "--base", "main", "part-1"))
	other := stack(t)
	e.dir = other.Dir
	e.ok("open", "--no-browser", "--base", "main", "part-2")
	e.dir = r.Dir
	if out := e.ok("comments", "--review", ""); !strings.HasPrefix(out, "# part-1\n"+e.in()+"/a/"+id+"\n") {
		t.Errorf("comments --review '': %q", out)
	}
	e.dir = t.TempDir() // in no checkout, so no project scopes the list
	if out := e.ok("list", "--repo", ""); strings.Count(out, "\n") != 2 {
		t.Errorf("list --repo '' lists %q, want both reviews", out)
	}
}

func TestARelativeHomeIsTheSameHomeForTheServer(t *testing.T) {
	e := newEnv(t)
	r := stack(t)
	e.dir = r.Dir
	e.home = filepath.Join(filepath.Dir(r.Dir), "rel", "home")
	e.vars = append(e.vars, "SPIFFA_HOME=../rel/home")
	reviewID(t, e.ok("open", "--no-browser", "--base", "main", "part-1"))
	if _, err := os.Stat(filepath.Join(e.home, "spiffa.db")); err != nil {
		t.Errorf("the database is not in %s: %v", e.home, err)
	}
	if out := e.ok("status"); !strings.Contains(out, "reviews in "+e.home+")\n") {
		t.Errorf("status: %q", out)
	}
	e.ok("list")
	e.ok("stop")
}

func TestVersionAndHelpNeedNoServer(t *testing.T) {
	e := newEnv(t)
	if out := e.ok("--help"); !strings.HasPrefix(out, "Spiffa (spiffa 1.0.0)") {
		t.Errorf("--help: %q", out)
	}
}

// version needs no settings; a command that needs them says what is wrong.
func TestABadSettingFailsAllButVersion(t *testing.T) {
	bad := []string{"SPIFFA_PORT=abc"}
	if out, errOut, code := runHere(t, bad, "version"); code != 0 || out != "spiffa 1.0.0\n" || errOut != "" {
		t.Errorf("version with a bad SPIFFA_PORT: exit %d %q %q", code, out, errOut)
	}
	if out, errOut, code := runHere(t, bad, "status"); code != 1 || out != "" || errOut != "spiffa: SPIFFA_PORT is not a port number: abc\n" {
		t.Errorf("status with a bad SPIFFA_PORT: exit %d %q %q", code, out, errOut)
	}
	// the hook never fails the session
	if out, errOut, code := runHere(t, bad, "inbox", "--brief", "--hook"); code != 0 || out != "" || errOut != "" {
		t.Errorf("the hook with a bad SPIFFA_PORT: exit %d %q %q", code, out, errOut)
	}
}

// runHere runs spiffa in the test process, where the test binary's guard
// (refuseLive) does not run, so it takes settings that do not load only:
// settings that load, spare or the live install's, it refuses
// (refuseLoadingSettings), and a test that passes them fails before spiffa
// runs.
func TestRunHereRefusesSettingsThatLoad(t *testing.T) {
	t.Setenv("SPIFFA_HOME", t.TempDir())
	t.Setenv("SPIFFA_PORT", strconv.Itoa(freePort(t)))
	t.Setenv("SPIFFA_REMOTE", "quick-tunnel")
	t.Setenv("SPIFFA_REMOTE_LISTEN", "127.0.0.1:"+strconv.Itoa(freePort(t)))
	if err := refuseLoadingSettings(); !errors.Is(err, errSettingsLoad) {
		t.Errorf("spare settings that load: %v, want a refusal", err)
	}
	t.Setenv("SPIFFA_PORT", "abc")
	if err := refuseLoadingSettings(); err != nil {
		t.Errorf("a bad SPIFFA_PORT: %v, want none", err)
	}
}

// spiffa threads without an asset reads this checkout's code review only, so
// the help and the skill send an agent that looks for what awaits it to spiffa
// inbox first.
func TestThreadsHelpPointsToInbox(t *testing.T) {
	help := strings.Join(strings.Fields(usage(config.Config{Version: "1.0.0", Host: "127.0.0.1", Port: 7531, Home: "/h"})), " ")
	for _, want := range []string{
		"Without ASSET or --review SLUG: the code review of this checkout opened or written on last, and no other asset.",
		"What awaits you on every asset: spiffa inbox, then spiffa threads ASSET --awaiting.",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("the help does not say %q", want)
		}
	}
	skill, err := skills.FS.ReadFile("spiffa/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"`spiffa inbox` (what awaits you in this checkout's project, on every asset), then `spiffa threads ASSET --awaiting`",
		"`spiffa threads` without an asset reads only this checkout's code review",
	} {
		if !strings.Contains(string(skill), want) {
			t.Errorf("SKILL.md does not say %q", want)
		}
	}
}

// The help ends with where the reviews stay and who remote access lets in,
// and says nothing of it that holds for the quick tunnel alone.
func TestHelpSaysWhereReviewsStay(t *testing.T) {
	help := strings.Join(strings.Fields(usage(config.Config{Version: "1.0.0", Host: "127.0.0.1", Port: 7531, Home: "/h"})), " ")
	for _, want := range []string{
		"Your reviews stay on your machine, in /h.",
		"The server listens on http://127.0.0.1:7531;",
		"remote access lets in only the devices you pair.",
		"while remote access is up",
		"[--remote off|quick-tunnel|url|direct]",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("the help does not say %q", want)
		}
	}
	if strings.Contains(help, "while the tunnel runs") {
		t.Error("the help takes remote access for a tunnel")
	}
	if strings.Contains(help, "Everything stays") {
		t.Error(`the help still says "Everything stays"`)
	}
}

// spiffa serve brings the agents' skill in its home up to date as it
// starts, before it serves, and makes none where there was none.
func TestServeRefreshesTheSkill(t *testing.T) {
	e := newEnv(t)
	e.ok("list")
	if _, err := os.Lstat(filepath.Join(e.home, "skills")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("skills/ after a server started in a home without it: %v, want none made", err)
	}
	e.ok("stop")
	dir := skills.Dir(e.home)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"SKILL.md", "old.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("an older skill"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e.ok("list")
	want, err := skills.FS.ReadFile("spiffa/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "SKILL.md")); err != nil || string(got) != string(want) {
		t.Errorf("SKILL.md after the server started: %d bytes (%v), want the embedded skill's %d", len(got), err, len(want))
	}
	if _, err := os.Lstat(filepath.Join(dir, "old.md")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("old.md after the server started: %v, want it gone", err)
	}
}

// spiffa names the checkout it runs in as the project of every request,
// from any folder of it; outside a repository it names none.
func TestCLISendsTheCheckoutAsProject(t *testing.T) {
	e := newEnv(t)
	var mu sync.Mutex
	projects := map[string][]string{} // by path
	ln := e.listen()
	fake := &httptest.Server{Listener: ln, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/health" {
			_, _ = w.Write([]byte(`{"ok":true,"version":"1.0.0","pid":4242,"home":` + strconv.Quote(e.home) + `}`))
			return
		}
		mu.Lock()
		if q := r.URL.Query(); q.Has("project") {
			projects[r.URL.Path] = append(projects[r.URL.Path], q.Get("project"))
		} else {
			projects[r.URL.Path] = append(projects[r.URL.Path], "none")
		}
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/threads") {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`{"slug":"a","kind":"model","name":"A"}`))
	})}}
	fake.Start()
	defer fake.Close()
	r := gittest.New(t)
	sub := filepath.Join(r.Dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ dir, want string }{{sub, r.Dir}, {t.TempDir(), "none"}} {
		mu.Lock()
		clear(projects)
		mu.Unlock()
		e.dir = c.dir
		e.ok("threads", "a")
		mu.Lock()
		// the asset the fake answers is in no project, which the threads' request names (-:a)
		for _, path := range []string{"/api/assets/a", "/api/assets/-:a/-/threads"} {
			if got := projects[path]; !slices.Equal(got, []string{c.want}) {
				t.Errorf("spiffa threads a in %s: %s had the project %v, want %s", c.dir, path, got, c.want)
			}
		}
		mu.Unlock()
	}
}

// The SessionStart hook prints the brief inbox of the folder's project,
// then the project's guide when it has one, from one request.
func TestHookPrintsInboxThenGuide(t *testing.T) {
	e := newEnv(t)
	var mu sync.Mutex
	brief := `{"brief":"Spiffa: 1 thread awaits an agent's answer (1 new for this session).\n- char-06: 1 thread (1 new)","handle":"demo","guide":"# Guide\n\nKeep every brim at 4 cm.\n"}`
	ln := e.listen()
	fake := &httptest.Server{Listener: ln, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		answer := brief
		mu.Unlock()
		switch {
		case r.URL.Path == "/api/health":
			_, _ = w.Write([]byte(`{"ok":true,"version":"1.0.0","pid":4242,"home":` + strconv.Quote(e.home) + `}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/tokens":
			_, _ = w.Write([]byte(`{"token":"t0ken"}`))
		case r.URL.Path == "/api/inbox" && r.URL.Query().Get("brief") == "1":
			_, _ = w.Write([]byte(answer))
		default:
			http.Error(w, `{"error":"unexpected"}`, http.StatusTeapot)
		}
	})}}
	fake.Start()
	defer fake.Close()
	r := gittest.New(t)

	want := "Spiffa: 1 thread awaits an agent's answer (1 new for this session).\n- char-06: 1 thread (1 new)\n" +
		"Project demo: its guide (call get_project for its decisions, folders and looks):\n# Guide\n\nKeep every brim at 4 cm.\n"
	if out := e.hook("s1", r.Dir); out != want {
		t.Errorf("the hook with a guide:\n%q\nwant:\n%q", out, want)
	}
	mu.Lock()
	brief = `{"brief":"Spiffa: 1 thread awaits an agent's answer.\n- char-06: 1 thread","handle":"demo"}`
	mu.Unlock()
	if out := e.hook("s1", r.Dir); out != "Spiffa: 1 thread awaits an agent's answer.\n- char-06: 1 thread\n" {
		t.Errorf("the hook without a guide: %q", out)
	}
}
