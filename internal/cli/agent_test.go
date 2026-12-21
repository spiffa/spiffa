package cli

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// last is a thread's newest comment.
func last(th api.Thread) api.Comment {
	return th.Comments[len(th.Comments)-1]
}

// writeFiles writes files of the given names into a new folder, which agents
// may publish from (SPIFFA_ROOTS), and returns it.
func (e *env) writeFiles(names ...string) string {
	e.t.Helper()
	dir := testenv.TempDir(e.t)
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("the bytes of "+name), 0o644); err != nil {
			e.t.Fatal(err)
		}
	}
	e.publishFrom(dir)
	return dir
}

// publishFrom has the owner's settings let agents publish from dirs
// (SPIFFA_ROOTS in spiffa.env).
func (e *env) publishFrom(dirs ...string) {
	e.t.Helper()
	if _, err := config.WriteSettings(e.home, map[string]string{"SPIFFA_ROOTS": strings.Join(dirs, string(os.PathListSeparator))}, nil); err != nil {
		e.t.Fatal(err)
	}
}

// The agent a command runs as: --as, else SPIFFA_AGENT, else AI_AGENT, else
// the agent whose marker is set, such as claude-code in Claude Code, else
// none, the owner; CODEX_HOME is a user's setting, not a marker. An agent's
// reply answers the thread that awaited it; its token is made once and kept
// in a file only its user reads.
func TestAgentIdentityFromEnv(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := stack(t)
	e.dir = r.Dir
	id := reviewID(t, e.ok("open", "--no-browser", "--base", "main", "part-1"))
	var root api.Thread
	e.call(http.MethodPost, "/api/assets/"+id+"/-/threads", map[string]any{"body": "why?"}, &root)
	for i, c := range []struct {
		vars     []string
		as       []string
		author   string
		kind     string
		awaiting bool
	}{
		{nil, nil, "You", "owner", true},
		{[]string{"CLAUDECODE=1"}, nil, "Claude Code", "agent", false},
		{nil, nil, "You", "owner", true},
		{[]string{"CODEX_HOME=/home/x/.codex"}, nil, "You", "owner", true},
		{[]string{"CODEX_SANDBOX=seccomp"}, nil, "Codex", "agent", false},
		{[]string{"CODEX_THREAD_ID=019b0f6e-5a1c-7d42-9e8b-3c2a1f0e9d8c"}, nil, "Codex", "agent", false},
		{[]string{"CLAUDECODE=1", "SPIFFA_AGENT=bot-1"}, nil, "bot-1", "agent", false},
		{[]string{"SPIFFA_AGENT=bot-1"}, []string{"--as", "bot-2"}, "bot-2", "agent", false},
		{[]string{"CLAUDECODE=0", "CODEX_HOME="}, nil, "You", "owner", true},
		{[]string{"GEMINI_CLI=1"}, nil, "Gemini CLI", "agent", false},
		{[]string{"AI_AGENT=cursor"}, nil, "Cursor", "agent", false},
	} {
		body := fmt.Sprint("answer ", i)
		e.with(c.vars...).ok(append([]string{"reply", root.ID[:8], body}, c.as...)...)
		th := threads(e, id)[0]
		if got := last(th); got.Body != body || got.Author != c.author || got.AuthorKind != c.kind || th.AwaitingAgent != c.awaiting {
			t.Errorf("reply with %v %v: %s by %s (%s), awaiting %t; want by %s (%s), awaiting %t",
				c.vars, c.as, got.Body, got.Author, got.AuthorKind, th.AwaitingAgent, c.author, c.kind, c.awaiting)
		}
	}

	// resolving and reopening are the agent's too
	claude := e.with("CLAUDECODE=1")
	claude.ok("resolve", root.ID[:8])
	claude.ok("reopen", root.ID[:8])
	var events []api.Event
	e.call(http.MethodGet, "/api/events?asset="+id, nil, &events)
	var changes []string
	for _, ev := range events {
		if strings.HasPrefix(ev.Type, "thread.re") {
			changes = append(changes, ev.Actor+" "+ev.Type)
		}
	}
	if want := []string{"claude-code thread.resolved", "claude-code thread.reopened"}; !slices.Equal(changes, want) {
		t.Errorf("the thread's changes %q, want %q", changes, want)
	}

	// a token file per agent, which only its user reads, and the lock that
	// commands making one take
	agents := filepath.Join(e.home, "agents")
	if info, err := os.Stat(agents); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("%s: %v %v, want a folder of mode 0700", agents, info, err)
	}
	entries, err := os.ReadDir(agents)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
		info, err := entry.Info()
		if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v, want mode 0600", entry.Name(), info, err)
		}
	}
	if want := []string{".lock", "bot-1.token", "bot-2.token", "claude-code.token", "codex.token", "cursor.token", "gemini-cli.token"}; !slices.Equal(names, want) {
		t.Errorf("token files %q, want %q", names, want)
	}
	var tokens []api.Token
	e.call(http.MethodGet, "/api/tokens", nil, &tokens)
	if len(tokens) != 6 {
		t.Errorf("%d tokens were made, want one per agent: %+v", len(tokens), tokens)
	}

	// a name that is not an agent's names no file
	if got := e.fails("reply", root.ID[:8], "x", "--as", "../evil"); got != "spiffa: agent \"../evil\": use at most 40 lowercase letters, digits and '-', starting with a letter\n" {
		t.Errorf("--as ../evil: %q", got)
	}
	if got := e.with("SPIFFA_AGENT=Bot").fails("list"); !strings.HasPrefix(got, `spiffa: agent "Bot": `) {
		t.Errorf("SPIFFA_AGENT=Bot: %q", got)
	}
}

// token --headers-json prints the header an MCP client sends, with the
// agent's token, made once; token list and revoke manage the tokens and
// never print one.
func TestTokenHeadersJSON(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	out := e.ok("token", "--headers-json", "--agent", "claude-code")
	var headers map[string]string
	if err := json.Unmarshal([]byte(out), &headers); err != nil || len(headers) != 1 || !strings.HasPrefix(headers["Authorization"], "Bearer ") {
		t.Fatalf("token --headers-json: %v %q", err, out)
	}
	token := strings.TrimPrefix(headers["Authorization"], "Bearer ")
	if again := e.ok("token", "--headers-json", "--agent", "claude-code"); again != out {
		t.Errorf("a second token --headers-json: %q, want %q", again, out)
	}
	path := filepath.Join(e.home, "agents", "claude-code.token")
	if data, err := os.ReadFile(path); err != nil || strings.TrimSpace(string(data)) != token {
		t.Errorf("%s holds %q (%v), want the token", path, data, err)
	}
	list := e.ok("token", "list", "--owner")
	if !regexp.MustCompile(`^[0-9a-f-]{36}  claude-code  made \d{4}-\d\d-\d\d \d\d:\d\d  never used\n$`).MatchString(list) || strings.Contains(list, token) {
		t.Errorf("token list:\n%s", list)
	}
	// the token is claude-code's, which may not manage tokens
	req, err := http.NewRequest(http.MethodGet, e.url()+"/api/tokens", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("GET /api/tokens with the token: %v %v, want 403", res, err)
	}
	if got := e.with("CLAUDECODE=1").fails("token", "list"); got != "spiffa: only the owner can manage tokens\n" {
		t.Errorf("token list by an agent: %q", got)
	}
	var tokens []api.Token
	e.call(http.MethodGet, "/api/tokens", nil, &tokens)
	// an agent without a token is refused before it gets one
	codexAgent := e.with("SPIFFA_AGENT=codex")
	for _, args := range [][]string{{"token", "list"}, {"token", "revoke", tokens[0].ID}} {
		if got := codexAgent.fails(args...); got != "spiffa: only the owner can manage tokens\n" {
			t.Errorf("%s by codex: %q", strings.Join(args, " "), got)
		}
	}
	if _, err := os.Stat(filepath.Join(e.home, "agents", "codex.token")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("token list and revoke by codex made its token: %v", err)
	}
	if out := e.ok("token", "revoke", tokens[0].ID, "--owner"); out != "token "+tokens[0].ID+" revoked\n" {
		t.Errorf("token revoke: %q", out)
	}
	if list := e.ok("token", "list", "--owner"); !strings.Contains(list, "  revoked ") {
		t.Errorf("token list after revoking:\n%s", list)
	}
	want := "spiffa: unknown token: the token of claude-code in " + path + " is revoked or unknown; delete that file and spiffa makes a new one\n"
	if got := e.with("CLAUDECODE=1").fails("list"); got != want {
		t.Errorf("a command with the revoked token: %q, want %q", got, want)
	}

	// commands that need codex's first token at once make one
	// the goroutines report what went wrong, and leave stopping the test to it
	var wg sync.WaitGroup
	outs := make([]string, 6)
	for i := range outs {
		wg.Go(func() {
			out, err := e.tryOK("token", "--headers-json", "--agent", "codex")
			if err != nil {
				t.Error(err)
			}
			outs[i] = out
		})
	}
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}
	e.call(http.MethodGet, "/api/tokens", nil, &tokens)
	codex := 0
	for _, tok := range tokens {
		if tok.Agent == "codex" {
			codex++
		}
	}
	if codex != 1 || slices.ContainsFunc(outs, func(out string) bool { return out != outs[0] }) {
		t.Errorf("%d tokens for codex, and the headers %q; want one", codex, outs)
	}

	for args, want := range map[string]string{
		"token":                "spiffa: usage: spiffa token --headers-json --agent NAME | spiffa token list | spiffa token revoke ID\n",
		"token revoke --owner": "spiffa: usage: spiffa token --headers-json --agent NAME | spiffa token list | spiffa token revoke ID\n",
		"token --headers-json": "spiffa: token --headers-json needs --agent NAME\n",
	} {
		if got := e.fails(strings.Fields(args)...); got != want {
			t.Errorf("spiffa %s: %q, want %q", args, got, want)
		}
	}
}

// publish adds a version from local files, as the agent, in the
// project of the checkout it runs in; a draft is promoted later. versions
// lists them, and link links two assets.
func TestPublishFilesAndDraft(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := gittest.New(t)
	e.dir = r.Dir
	files := e.writeFiles("front.png")
	if err := os.WriteFile(filepath.Join(r.Dir, "hero.png"), []byte("a hero"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.publishFrom(files, r.Dir)
	claude := e.with("CLAUDECODE=1")
	front := filepath.Join(files, "front.png")

	out := claude.ok("publish", "char-06", "--kind", "image", "--name", "Hero 06", "--file", "image=hero.png", "--file", "render:front="+front,
		"--note", "first look", "--label", "A")
	if want := "Published char-06 v1: " + e.in() + "/a/char-06/v/1\n"; out != want {
		t.Fatalf("publish: %q, want %q", out, want)
	}
	var v api.VersionDetail
	e.call(http.MethodGet, "/api/assets/char-06/-/versions/1", nil, &v)
	var got []string
	for _, f := range v.Files {
		got = append(got, f.Role+" "+f.Name)
	}
	if !slices.Equal(got, []string{"image hero.png", "render:front front.png"}) || v.Note != "first look" || v.Label != "A" ||
		v.Author != "Claude Code" || v.AuthorKind != "agent" || v.Draft {
		t.Errorf("v1 is %+v with files %q", v.VersionBrief, got)
	}
	var asset api.AssetDetail
	e.call(http.MethodGet, "/api/assets/char-06", nil, &asset)
	project, err := filepath.EvalSymlinks(filepath.Join(r.Dir, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	if asset.Kind != "image" || asset.Name != "Hero 06" || asset.Project != project {
		t.Errorf("char-06 is a %s named %q in project %q; want an image named Hero 06 in %s", asset.Kind, asset.Name, asset.Project, project)
	}

	if out := claude.ok("publish", "char-06", "--file", "image=hero.png", "--draft"); out != "Published char-06 v2 as a draft: "+e.in()+"/a/char-06/v/2\n" {
		t.Errorf("publish --draft: %q", out)
	}
	e.call(http.MethodGet, "/api/assets/char-06", nil, &asset)
	if asset.Latest == nil || asset.Latest.Number != 1 {
		t.Errorf("after a draft the latest version is %+v, want v1", asset.Latest)
	}
	if out := claude.ok("promote", "char-06", "2"); out != "char-06 v2 is the newest version: "+e.in()+"/a/char-06/v/2\n" {
		t.Errorf("promote: %q", out)
	}

	// a version answers the owner's threads, and links its asset
	claude.ok("publish", "hero", "--kind", "model", "--file", "model=hero.png")
	var th api.Thread
	e.call(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the cap is too yellow"}, &th)
	claude.ok("publish", "char-06", "--file", "image=hero.png", "--answers", th.ID[:8], "--link", "part_of=hero")
	if answered := last(threads(e, "char-06")[0]); answered.Body != "Answered in v3" || answered.Author != "Claude Code" {
		t.Errorf("the thread's last comment %+v, want Answered in v3 by Claude Code", answered)
	}
	if out := claude.ok("link", "char-06", "related", "hero"); !regexp.MustCompile(`^Link \d+: char-06 related hero\.\n$`).MatchString(out) {
		t.Errorf("link: %q", out)
	}
	e.call(http.MethodGet, "/api/assets/char-06", nil, &asset)
	var links []string
	for _, l := range asset.Links {
		links = append(links, l.From+" "+l.Type+" "+l.To)
	}
	if !slices.Equal(links, []string{"char-06 part_of hero", "char-06 related hero"}) {
		t.Errorf("char-06's links %q", links)
	}

	versions := claude.ok("versions", "char-06")
	want := regexp.MustCompile(`^# Hero 06\n` + regexp.QuoteMeta(e.in()) + `/a/char-06\n\n` +
		`v3 in_review · Claude Code · \d{4}-\d\d-\d\d \d\d:\d\d\n` +
		`v2 superseded · Claude Code · \d{4}-\d\d-\d\d \d\d:\d\d\n` +
		`v1 superseded · Claude Code · \d{4}-\d\d-\d\d \d\d:\d\d · A · first look\n$`)
	if !want.MatchString(versions) {
		t.Errorf("versions:\n%s", versions)
	}
	if heads := claude.ok("heads", "char-06"); heads != versions {
		t.Errorf("heads:\n%s\nwant what versions prints:\n%s", heads, versions)
	}

	for args, want := range map[string]string{
		"publish":                         "spiffa: usage: spiffa publish ASSET --file ROLE=PATH [--file ROLE=PATH]... [--file-meta NAME=JSON]... [--kind KIND] [--name NAME] [--note TEXT] [--label LABEL] [--draft] [--answers ID,ID] [--link TYPE=ASSET]... [--source-json JSON] [--profile ID[:BUILD] [--copy NAME] [--arg NAME=VALUE]...] [--lod KEY=FILE[:NODES][@FROM|%SIZE]]... [--lod-json FILE|-] [--category CATEGORY] [--scene-style NAME] | spiffa publish ASSET --git FILE [--branch BRANCH] [--name NAME] [--category CATEGORY]\n",
		"publish char-06 --file hero.png": "spiffa: --file needs ROLE=PATH: hero.png\n",
		"publish char-06 --file image=x --link hero": "spiffa: --link needs TYPE=ASSET: hero\n",
		"promote char-06":      "spiffa: usage: spiffa promote ASSET N\n",
		"promote char-06 two":  "spiffa: usage: spiffa promote ASSET N\n",
		"link char-06 related": "spiffa: usage: spiffa link FROM TYPE TO\n",
		"publish char-07 --kind image --file image=" + testenv.SystemFile(): "spiffa: " + testenv.SystemFile() + " is outside the allowed folders; this project publishes from its checkouts, " +
			"the roots its spiffa.json gives (none) and SPIFFA_ROOTS (" + files + ", " + r.Dir + ")\n",
	} {
		if got := claude.fails(strings.Fields(args)...); got != want {
			t.Errorf("spiffa %s: %q, want %q", args, got, want)
		}
	}
}

// threads prints the threads of any asset, each spot in words, and
// comments is the same command.
func TestThreadsPrintsAnchorsInWords(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("hero.glb", "front.png", "plan.md", "clip.mp4", "hum.wav")
	// a passage's quote is in its text
	if err := os.WriteFile(filepath.Join(files, "plan.md"), []byte("Notes.\nthe hat\nis red\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.ok("publish", "char-06", "--kind", "model", "--name", "Hero 06", "--file", "model="+filepath.Join(files, "hero.glb"),
		"--file", "render:front="+filepath.Join(files, "front.png"), "--file", "text="+filepath.Join(files, "plan.md"),
		"--file", "video="+filepath.Join(files, "clip.mp4"), "--file", "audio="+filepath.Join(files, "hum.wav"))
	post := func(thread map[string]any) api.Thread {
		t.Helper()
		var th api.Thread
		e.call(http.MethodPost, "/api/assets/char-06/-/threads", thread, &th)
		return th
	}
	general := post(map[string]any{"body": "the whole hero"})
	point := post(map[string]any{"fileRole": "render:front", "anchor": map[string]any{"kind": "image", "name": "front.png", "point": []float64{0.25, 0.5}},
		"body": "this seam"})
	box := post(map[string]any{"fileRole": "render:front", "anchor": map[string]any{"kind": "image", "name": "front.png", "rect": []float64{0.1, 0.2, 0.3, 0.45}},
		"body": "this area"})
	pin := post(map[string]any{"fileRole": "model", "body": "the ear", "anchor": map[string]any{"kind": "model",
		"pin": map[string]any{"point": []float64{0.02, 1.61, 0.11}, "normal": []float64{0, 0, 1}, "node": "figure/head_L", "mesh": "head_L",
			"triangle": 12, "barycentric": []float64{0.2, 0.3, 0.5}, "file": "original"},
		"camera": map[string]any{"position": []float64{1, 1.6, 1}, "target": []float64{0, 1.6, 0}, "projection": "perspective"}}})
	video := post(map[string]any{"fileRole": "video", "anchor": map[string]any{"kind": "video", "frames": []int{3193, 3252}, "rate": []int{24, 1}}, "body": "the jump"})
	audio := post(map[string]any{"anchor": map[string]any{"kind": "audio", "start": 12, "end": 14.5, "low": 200, "high": 800}, "body": "the hum"})
	text := post(map[string]any{"fileRole": "text", "anchor": map[string]any{"kind": "text", "name": "plan.md", "quote": "the hat\nis red"}, "body": "which red?"})
	scene := post(map[string]any{"anchor": map[string]any{"kind": "scene", "point": []float64{1, 2, 3}}, "body": "here"})
	e.call(http.MethodPatch, "/api/threads/"+general.ID, map[string]any{"resolved": true}, nil)
	e.with("CLAUDECODE=1").ok("reply", scene.ID[:8], "looking")

	head := "# Hero 06\n" + e.in() + "/a/char-06\n\n"
	thread := func(th api.Thread, words, state string, comments ...string) string {
		return "### " + words + " [" + th.ID[:8] + "] · v1" + state + "\n" + strings.Join(comments, "\n") + "\n\n"
	}
	waiting := " · awaiting an agent"
	want := head +
		thread(point, "front.png (render:front) at 25%, 50%", waiting, "Current on v1", "- You: this seam") +
		thread(box, "front.png (render:front) from 10%, 20% to 40%, 65%", waiting, "Current on v1", "- You: this area") +
		thread(pin, "surface: head_L at (0.020, -0.110, 1.610) Blender, camera front-3/4 left", waiting, "Current on v1", "- You: the ear") +
		thread(video, "02:13.042–02:15.500 (frames 3193–3252 at 24 fps) on its video file", waiting, "Current on v1",
			"- You: the jump") +
		thread(audio, "00:12.000–00:14.500, 200–800 Hz", waiting, "Current on v1", "- You: the hum") +
		thread(text, `plan.md lines 2–3 "the hat is red"`, waiting, "Quote, as the source has it:\n> the hat\n> is red", "Current on v1", "- You: which red?") +
		thread(scene, `{"kind":"scene","point":[1,2,3]}`, "", "- You: here", "- Claude Code: looking")
	if out := e.ok("threads", "char-06"); out != want {
		t.Errorf("threads:\n%s\nwant:\n%s", out, want)
	}
	if out := e.ok("comments", "char-06"); out != want {
		t.Errorf("comments:\n%s\nwant what threads prints", out)
	}
	all := e.ok("threads", "char-06", "--all")
	if !strings.HasPrefix(all, head+thread(general, "general comment", " · resolved", "- You: the whole hero")) {
		t.Errorf("threads --all:\n%s", all)
	}
	awaiting := e.ok("threads", "char-06", "--awaiting")
	if strings.Contains(awaiting, scene.ID[:8]) || !strings.Contains(awaiting, text.ID[:8]) {
		t.Errorf("threads --awaiting:\n%s", awaiting)
	}
	var asJSON []api.Thread
	if err := json.Unmarshal([]byte(e.ok("threads", "char-06", "--json")), &asJSON); err != nil || len(asJSON) != 7 {
		t.Errorf("threads --json: %v, %d threads", err, len(asJSON))
	}

	e.ok("publish", "char-06", "--file", "model="+filepath.Join(files, "hero.glb"))
	var later api.Thread
	e.call(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"version": 2, "body": "better"}, &later)
	if out := e.ok("threads", "char-06", "--version", "2"); out != head+"### general comment ["+later.ID[:8]+"] · v2"+waiting+"\n- You: better\n\n" {
		t.Errorf("threads --version 2:\n%s", out)
	}
	if out := e.ok("threads", "char-06", "--version", "2", "--awaiting", "--all"); !strings.Contains(out, later.ID[:8]) {
		t.Errorf("threads --version 2 --awaiting --all:\n%s", out)
	}
	// the number as the server takes it, however it was written
	for _, n := range []string{"02", "+2"} {
		if out := e.ok("threads", "char-06", "--version", n); !strings.Contains(out, later.ID[:8]) {
			t.Errorf("threads --version %s:\n%s", n, out)
		}
	}
	if got := e.fails("threads", "char-06", "--version", "x"); got != "spiffa: --version must be a version number\n" {
		t.Errorf("threads --version x: %q", got)
	}
}

// hook runs spiffa inbox --brief --hook --as claude-code as Claude Code's
// SessionStart hook does, with the hook's JSON on stdin; it must exit 0 and
// write nothing to stderr.
func (e *env) hook(session, cwd string) string {
	e.t.Helper()
	data, err := json.Marshal(map[string]string{"session_id": session, "cwd": cwd, "hook_event_name": "SessionStart", "source": "startup"})
	if err != nil {
		e.t.Fatal(err)
	}
	h := *e
	h.stdin = string(data)
	out, errOut, code := h.run("inbox", "--brief", "--hook", "--as", "claude-code")
	if code != 0 || errOut != "" {
		e.t.Fatalf("spiffa inbox --brief --hook: exit %d\n%s%s", code, out, errOut)
	}
	return out
}

// hookStdinOpen is hook from a caller that writes the hook's JSON and keeps
// stdin open until the hook ends.
func (e *env) hookStdinOpen(session, cwd string) string {
	e.t.Helper()
	cmd := e.command("inbox", "--brief", "--hook", "--as", "claude-code")
	stdin, err := cmd.StdinPipe() // closed once the hook ends
	if err != nil {
		e.t.Fatal(err)
	}
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	if err := json.NewEncoder(stdin).Encode(map[string]string{"session_id": session, "cwd": cwd}); err != nil {
		e.t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil || stderr.Len() > 0 {
		e.t.Fatalf("spiffa inbox --brief --hook with stdin open: %v\n%s%s", err, stdout.String(), stderr.String())
	}
	return stdout.String()
}

// The SessionStart hook prints what awaits an agent in the project of the
// session's folder, and what of it is new to that session; nothing when
// nothing awaits.
func TestInboxHookSilentWhenNothingAwaits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("hero.png")
	game, tools := gittest.New(t), gittest.New(t)
	claude := e.with("CLAUDECODE=1")
	claude.dir = game.Dir
	claude.ok("publish", "char-06", "--kind", "image", "--file", "image="+filepath.Join(files, "hero.png"))
	claude.dir = tools.Dir
	claude.ok("publish", "plan", "--kind", "text", "--file", "text="+filepath.Join(files, "hero.png"))

	if out := e.hook("s1", game.Dir); out != "" {
		t.Errorf("the hook with nothing awaiting: %q", out)
	}
	// feedback in another project is not this session's
	e.call(http.MethodPost, "/api/assets/plan/-/threads", map[string]any{"body": "a plan note"}, nil)
	if out := e.hook("s1", game.Dir); out != "" {
		t.Errorf("the hook with feedback in another project: %q", out)
	}
	var th api.Thread
	e.call(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the hat"}, &th)
	// JSON it cannot read keeps the hook silent, in either format, even in a
	// folder where a thread awaits its agent
	bad := e.with()
	bad.dir, bad.stdin = game.Dir, "not json"
	for _, format := range []string{"text", "json"} {
		if out, errOut, code := bad.run("inbox", "--brief", "--hook", "--as", "claude-code", "--format", format); code != 0 || out != "" || errOut != "" {
			t.Errorf("the hook with bad JSON, --format %s: exit %d %q %q", format, code, out, errOut)
		}
	}
	if out := e.hook("s1", game.Dir); out != "Spiffa: 1 thread awaits an agent's answer (1 new for this session).\n- char-06: 1 thread (1 new)\n" {
		t.Errorf("the hook with a thread awaiting: %q", out)
	}
	if out := e.hook("s1", game.Dir); out != "Spiffa: 1 thread awaits an agent's answer.\n- char-06: 1 thread\n" {
		t.Errorf("the hook again in the same session: %q", out)
	}
	if out := e.hook("s2", filepath.Join(game.Dir, ".git")); !strings.Contains(out, "(1 new for this session)") {
		t.Errorf("the hook in another session: %q", out)
	}
	// the hook's JSON is all it reads: it never waits for the end of stdin
	if out := e.hookStdinOpen("s3", game.Dir); !strings.Contains(out, "(1 new for this session)") {
		t.Errorf("the hook with stdin left open: %q", out)
	}
	claude.ok("reply", th.ID[:8], "smaller now")
	if out := e.hook("s1", game.Dir); out != "" {
		t.Errorf("the hook once the agent answered: %q", out)
	}
	if out := e.hook("s1", t.TempDir()); out != "" {
		t.Errorf("the hook outside git: %q", out)
	}
}

// The hook never starts the server, never holds up the session for long,
// and never fails it.
func TestInboxHookSilentWhenServerDown(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := gittest.New(t)
	start := time.Now()
	if out := e.hook("s1", r.Dir); out != "" {
		t.Errorf("the hook with no server: %q", out)
	}
	// the hook gives up after 2 seconds; the process around it, under -race
	// and among the parallel tests, takes some more
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the hook with no server took %s", took)
	}
	if h := e.health(); h != nil {
		t.Errorf("the hook started the server: %+v", h)
	}

	// a program on the port that never answers
	ln := e.listen()
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
		}
	}()
	start = time.Now()
	if out := e.hook("s1", r.Dir); out != "" {
		t.Errorf("the hook with a program that does not answer: %q", out)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the hook with a program that does not answer took %s", took)
	}
}

// The hook prints its text as it is, or as a SessionStart hook's JSON with
// the text as its additional context; nothing for no text.
func TestHookOutput(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ text, format, want string }{
		{"a\nb", "text", "a\nb"},
		{"a\nb", "json", `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"a\nb"}}`},
		{`<a & "b">`, "json", `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"<a & \"b\">"}}`},
		{"", "text", ""},
		{"", "json", ""},
	} {
		if got, err := hookOutput(c.text, c.format); err != nil || got != c.want {
			t.Errorf("hookOutput(%q, %q) = %q, %v; want %q", c.text, c.format, got, err, c.want)
		}
	}
	for _, text := range []string{"x", ""} {
		if got, err := hookOutput(text, "xml"); err == nil {
			t.Errorf("hookOutput(%q, xml) = %q, want an error", text, got)
		}
	}
}

// awaitingHook is an env whose checkout has one thread that awaits an
// agent's answer, with the JSON a client gives its session-start hook there
// on stdin.
func awaitingHook(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.dir = gittest.New(t).Dir
	files := e.writeFiles("hero.png")
	e.ok("publish", "char-06", "--kind", "image", "--file", "image="+filepath.Join(files, "hero.png"), "--as", "claude-code")
	e.call(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the hat"}, nil)
	cwd, err := json.Marshal(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	e.stdin = `{"session_id":"s1","cwd":` + string(cwd) + `,"hook_event_name":"SessionStart","source":"startup","timestamp":"2026-12-19T10:00:00Z"}`
	return e
}

// Gemini CLI's hook gets a SessionStart hook's JSON, with what awaits its
// agent as the additional context.
func TestInboxHookAsGeminiCLI(t *testing.T) {
	t.Parallel()
	e := awaitingHook(t)
	out, errOut, code := e.run("inbox", "--brief", "--hook", "--as", "gemini-cli", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("the hook as gemini-cli: exit %d\n%s%s", code, out, errOut)
	}
	var got struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil || dec.More() {
		t.Fatalf("the hook as gemini-cli printed no single hook JSON: %v\n%s", err, out)
	}
	if got.HookSpecificOutput.HookEventName != "SessionStart" ||
		got.HookSpecificOutput.AdditionalContext != "Spiffa: 1 thread awaits an agent's answer (1 new for this session).\n- char-06: 1 thread (1 new)" {
		t.Errorf("the hook as gemini-cli: %+v", got)
	}
}

// A hook that runs as no agent, neither named by --as nor by the
// environment, prints nothing, in either format, and reads nothing.
func TestInboxHookWithoutAnAgentSaysNothing(t *testing.T) {
	t.Parallel()
	e := awaitingHook(t)
	for _, args := range [][]string{{"inbox", "--brief", "--hook"}, {"inbox", "--brief", "--hook", "--format", "json"}} {
		if out, errOut, code := e.run(args...); code != 0 || out != "" || errOut != "" {
			t.Errorf("spiffa %s with no agent: exit %d %q %q", strings.Join(args, " "), code, out, errOut)
		}
	}
	// the thread awaits, and is still new to the session
	if out, _, _ := e.run("inbox", "--brief", "--hook", "--as", "codex"); !strings.Contains(out, "(1 new for this session)") {
		t.Errorf("the hook as codex after the hooks with no agent: %q", out)
	}
}

// --format is the hook's: inbox without --hook refuses it.
func TestInboxFormatGoesWithHook(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, args := range [][]string{{"inbox", "--format", "json"}, {"inbox", "--brief", "--format", "text"}} {
		if got := e.fails(args...); got != "spiffa: --format goes with --hook\n" {
			t.Errorf("spiffa %s: %q", strings.Join(args, " "), got)
		}
	}
}

// Codex's hook prints the text as it is.
func TestInboxHookAsCodexIsText(t *testing.T) {
	t.Parallel()
	e := awaitingHook(t)
	out, errOut, code := e.run("inbox", "--brief", "--hook", "--as", "codex")
	if code != 0 || errOut != "" || out != "Spiffa: 1 thread awaits an agent's answer (1 new for this session).\n- char-06: 1 thread (1 new)\n" {
		t.Errorf("the hook as codex: exit %d %q %q", code, out, errOut)
	}
	if again, _, _ := e.run("inbox", "--brief", "--hook", "--as", "codex", "--format", "text"); again != "Spiffa: 1 thread awaits an agent's answer.\n- char-06: 1 thread\n" {
		t.Errorf("the hook as codex again, --format text: %q", again)
	}
}

// pair prints a pairing link for the remote address and its QR code; only
// the owner makes one, and without a quick tunnel it says how to start it.
func TestPairPrintsLinkWhenTunnelUp(t *testing.T) {
	t.Parallel()
	metrics := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/quicktunnel" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"hostname":"spiffa-test.trycloudflare.com"}`))
	}))
	defer metrics.Close()
	e := newEnv(t)
	e.vars = append(e.vars, "SPIFFA_TUNNEL_METRICS="+metrics.URL)

	out := e.ok("pair", "--owner")
	m := regexp.MustCompile(`^(https://spiffa-test\.trycloudflare\.com/pair#([A-Za-z0-9_-]{20,}))\n`).FindStringSubmatch(out)
	if m == nil || !strings.Contains(out, "█") || !regexp.MustCompile(`\n\nOpen the link on a device of yours by \d\d:\d\d; it works once\.\n$`).MatchString(out) {
		t.Fatalf("pair:\n%s", out)
	}
	// the code pairs a device on the remote listener
	body := strings.NewReader(`{"code":"` + m[2] + `","label":"paired"}`)
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/pair", e.tunnelPort), body)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "spiffa-test.trycloudflare.com"
	req.Header.Set("X-Spiffa", "1")
	req.Header.Set("Origin", "https://spiffa-test.trycloudflare.com")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != http.StatusOK {
		t.Errorf("claiming the code: %v %v", res, err)
	}
	if status := e.ok("status"); !strings.HasSuffix(status, string(filepath.Separator)+"server.log\nremote: https://spiffa-test.trycloudflare.com (quick tunnel)\n") {
		t.Errorf("status with the tunnel up: %q", status)
	}

	for _, vars := range [][]string{{"CLAUDECODE=1"}, {"GEMINI_CLI=1"}, {"CODEX_SANDBOX=seccomp"}, {"CODEX_THREAD_ID=019b0f6e"}, {"SPIFFA_AGENT=bot"}, {"AI_AGENT=bot"}} {
		if got := e.with(vars...).fails("pair"); got != "spiffa: pairing links are made by the owner only: run spiffa pair in your own terminal\n" {
			t.Errorf("pair with %v: %q", vars, got)
		}
	}
	if got := e.fails("pair", "--as", "bot"); got != "spiffa: pairing links are made by the owner only: run spiffa pair in your own terminal\n" {
		t.Errorf("pair --as bot: %q", got)
	}

	// no cloudflared tells the tunnel's address
	down := newEnv(t)
	start := fmt.Sprintf("(start cloudflared: cloudflared tunnel --no-autoupdate --metrics 127.0.0.1:9 --url http://127.0.0.1:%d)", down.tunnelPort)
	if got, want := down.fails("pair", "--owner"), "spiffa: the quick tunnel is not running or restarting "+start+"\n"; got != want {
		t.Errorf("pair without a tunnel: %q, want %q", got, want)
	}
}

// wait waits for the owner's feedback that is new to the session, as MCP's
// wait_for_feedback does, and prints it in words.
func TestWaitPrintsTheOwnersFeedback(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("hero.png")
	claude := e.with("CLAUDECODE=1")
	claude.ok("publish", "char-06", "--kind", "image", "--file", "image="+filepath.Join(files, "hero.png"))
	start := time.Now()
	if out := claude.ok("wait", "char-06", "--timeout", "1"); out != "no feedback yet\n" {
		t.Errorf("wait with no feedback: %q", out)
	}
	if took := time.Since(start); took < time.Second {
		t.Errorf("wait --timeout 1 returned after %s", took)
	}

	type result struct {
		out  string
		code int
		err  error
	}
	// the goroutine sends back a spiffa that could not run, as only the test's
	// goroutine may end the test
	waited := make(chan result, 1)
	go func() {
		out, _, code, err := claude.tryRun("wait", "--timeout", "30")
		waited <- result{out, code, err}
	}()
	var th api.Thread
	e.call(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the hat\nis too big"}, &th)
	got := <-waited
	if got.err != nil {
		t.Fatal(got.err)
	}
	want := "The owner started thread " + th.ID + " on char-06 v1.\n\n### general comment [" + th.ID[:8] + "] · v1 · awaiting an agent\n- You: the hat\n  is too big\n"
	if got.code != 0 || got.out != want {
		t.Errorf("wait: exit %d\n%s\nwant:\n%s", got.code, got.out, want)
	}
	// the session has it now; another that never looked waits from now on
	if out := claude.ok("wait", "--timeout", "1"); out != "no feedback yet\n" {
		t.Errorf("a second wait: %q", out)
	}
	if out := claude.ok("wait", "--session", "other", "--timeout", "1"); out != "no feedback yet\n" {
		t.Errorf("a wait in another session: %q", out)
	}
	e.call(http.MethodPost, "/api/assets/char-06/-/versions/1/verdict", map[string]any{"value": "changes_requested", "body": "redo the hat"}, nil)
	if out := claude.ok("wait", "--timeout", "5"); out != "The owner requested changes on char-06 v1: "+e.in()+"/a/char-06/v/1\nredo the hat\n" {
		t.Errorf("wait for a verdict: %q", out)
	}
	// a decline, with its reason; spiffa versions shows the version declined
	e.call(http.MethodPost, "/api/assets/char-06/-/versions/1/verdict", map[string]any{"value": "declined", "body": "not this direction"}, nil)
	if out := claude.ok("wait", "--timeout", "5"); out != "The owner declined char-06 v1: "+e.in()+"/a/char-06/v/1\nnot this direction\n" {
		t.Errorf("wait for a decline: %q", out)
	}
	if out := claude.ok("versions", "char-06"); !strings.Contains(out, "\nv1 declined · ") {
		t.Errorf("spiffa versions after a decline: %q", out)
	}
	for args, want := range map[string]string{
		"wait nope":         "spiffa: no asset nope\n",
		"wait --timeout x":  "spiffa: --timeout must be a whole number of seconds\n",
		"wait --timeout -1": "spiffa: --timeout must be a whole number of seconds\n",
	} {
		if got := claude.fails(strings.Fields(args)...); got != want {
			t.Errorf("spiffa %s: %q, want %q", args, got, want)
		}
	}
}

// wait without an asset waits for the feedback of this checkout's project
// (or --repo's), as inbox counts it; the feedback of another project that the
// session's cursor passes is kept for a wait there. With an asset, the asset
// of this checkout's project is the scope: another project's is not found.
func TestWaitKeepsToThisCheckoutsProject(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("hero.png")
	game, tools := gittest.New(t), gittest.New(t)
	inGame := e.with("CLAUDECODE=1")
	inGame.dir = game.Dir
	inTools := e.with("CLAUDECODE=1")
	inTools.dir = tools.Dir
	image := "image=" + filepath.Join(files, "hero.png")
	inGame.ok("publish", "char-06", "--kind", "image", "--file", image)
	inTools.ok("publish", "tool-icon", "--kind", "image", "--file", image)

	thread := func(slug string) api.Thread {
		var th api.Thread
		e.call(http.MethodPost, "/api/assets/"+slug+"/-/threads", map[string]any{"body": "look at " + slug}, &th)
		return th
	}
	started := func(th api.Thread, slug string) string {
		return "The owner started thread " + th.ID + " on " + slug + " v1.\n"
	}
	icon, hero := thread("tool-icon"), thread("char-06")
	if out := inGame.ok("wait", "--timeout", "5"); !strings.HasPrefix(out, started(hero, "char-06")) {
		t.Errorf("a wait in game: %q, want the thread on char-06 %s", out, hero.ID)
	}
	if out := inTools.ok("wait", "--timeout", "5"); !strings.HasPrefix(out, started(icon, "tool-icon")) {
		t.Errorf("a wait in tools after one in game: %q, want the thread on tool-icon %s", out, icon.ID)
	}
	if out := inGame.ok("wait", "--timeout", "1"); out != "no feedback yet\n" {
		t.Errorf("a second wait in game: %q", out)
	}

	icon = thread("tool-icon")
	if out := inGame.ok("wait", "--repo", tools.Dir, "--timeout", "5"); !strings.HasPrefix(out, started(icon, "tool-icon")) {
		t.Errorf("a wait with --repo of tools: %q, want the thread on tool-icon %s", out, icon.ID)
	}
	if got := inGame.fails("wait", "tool-icon", "--timeout", "1"); got != "spiffa: no asset tool-icon\n" {
		t.Errorf("a wait for tool-icon in game: %q, want no asset tool-icon", got)
	}
	icon = thread("tool-icon")
	if out := inTools.ok("wait", "tool-icon", "--timeout", "5"); !strings.HasPrefix(out, started(icon, "tool-icon")) {
		t.Errorf("a wait for tool-icon in tools: %q, want the thread on tool-icon %s", out, icon.ID)
	}
}

// inbox prints what awaits an agent in this checkout's project, every
// asset of it.
func TestInboxPrintsWhatAwaits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("hero.png")
	r := gittest.New(t)
	claude := e.with("CLAUDECODE=1")
	claude.dir = r.Dir
	if out := claude.ok("inbox"); out != "Nothing awaits an agent's answer.\n" {
		t.Errorf("inbox with nothing: %q", out)
	}
	for i := range 11 {
		slug := fmt.Sprintf("char-%02d", i)
		e.call(http.MethodPost, "/api/assets/"+slug+"/-/versions", map[string]any{"kind": "image", "project": filepath.Join(r.Dir, ".git"),
			"files": []map[string]string{{"path": filepath.Join(files, "hero.png"), "role": "image"}}}, nil)
		e.call(http.MethodPost, "/api/assets/"+slug+"/-/threads", map[string]any{"body": "the hat"}, nil)
	}
	out := claude.ok("inbox", "--session", "s1")
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 12 || lines[0] != "Spiffa: 11 threads await an agent's answer (11 new for this session)." || lines[11] != "- char-10: 1 thread (1 new)" {
		t.Errorf("inbox:\n%s", out)
	}
	brief := claude.ok("inbox", "--brief", "--session", "s2")
	if lines := strings.Split(strings.TrimSpace(brief), "\n"); len(lines) != 10 || lines[9] != "- and 3 more assets" {
		t.Errorf("inbox --brief:\n%s", brief)
	}

	// only a folder in no repository has no project: git failing otherwise
	// is an error
	broken := gittest.New(t)
	if err := os.WriteFile(filepath.Join(broken.Dir, ".git", "config"), []byte("[[[\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	claude.dir = broken.Dir
	for _, args := range [][]string{{"inbox"}, {"wait", "--timeout", "1"}} {
		if got := claude.fails(args...); got != "spiffa: fatal: bad config line 1 in file .git/config\n" {
			t.Errorf("%s in a repository git cannot read: %q", args[0], got)
		}
	}
	claude.dir = t.TempDir()
	if out := claude.ok("inbox"); !strings.HasPrefix(out, "Spiffa: 11 threads await") {
		t.Errorf("inbox outside a repository:\n%s", out)
	}
	// and so it is when git speaks German
	german := claude.with("PATH="+gittest.German(t)+string(os.PathListSeparator)+os.Getenv("PATH"),
		"LC_ALL=", "LC_MESSAGES=", "LANG=de_DE.UTF-8", "LANGUAGE=de")
	for _, args := range [][]string{{"inbox"}, {"wait", "--timeout", "1"}} {
		if out, errOut, code := german.run(args...); code != 0 || errOut != "" {
			t.Errorf("%s outside a repository, with git in German: exit %d\n%s%s", args[0], code, out, errOut)
		}
	}
}

// resolve and reply --resolve name the version that fixed the thread with
// --fixed-in, as MCP's resolve does; --fixed-in goes with resolving only.
func TestResolveFixedIn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("hero.png")
	codex := e.with("CODEX_THREAD_ID=019b0f6e")
	image := "image=" + filepath.Join(files, "hero.png")
	codex.ok("publish", "char-06", "--kind", "image", "--file", image)
	codex.ok("publish", "char-06", "--file", image)
	newThread := func() api.Thread {
		var th api.Thread
		e.call(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the hat", "version": 1}, &th)
		return th
	}
	thread := func(id string) api.Thread {
		for _, th := range threads(e, "char-06") {
			if th.ID == id {
				return th
			}
		}
		t.Fatalf("no thread %s", id)
		return api.Thread{}
	}

	a := newThread()
	codex.ok("resolve", a.ID[:8], "--fixed-in", "2")
	if got := thread(a.ID); got.Status != "resolved" || got.ResolvedIn != 2 {
		t.Errorf("resolve --fixed-in 2: %s in v%d", got.Status, got.ResolvedIn)
	}
	b := newThread()
	codex.ok("reply", b.ID[:8], "smaller in v2", "--resolve", "--fixed-in", "2")
	if got := thread(b.ID); got.Status != "resolved" || got.ResolvedIn != 2 || last(got).Body != "smaller in v2" {
		t.Errorf("reply --resolve --fixed-in 2: %s in v%d, last %q", got.Status, got.ResolvedIn, last(got).Body)
	}

	c := newThread()
	for _, args := range [][]string{
		{"reply", c.ID[:8], "smaller", "--fixed-in", "2"},
		{"reopen", a.ID[:8], "--fixed-in", "2"},
	} {
		if got := codex.fails(args...); got != "spiffa: --fixed-in goes with resolving the thread: give --resolve, or spiffa resolve ID --fixed-in N\n" {
			t.Errorf("spiffa %s: %q", strings.Join(args, " "), got)
		}
	}
	for _, n := range []string{"0", "two", "-1"} {
		if got := codex.fails("resolve", c.ID[:8], "--fixed-in", n); got != "spiffa: --fixed-in: give a version number, such as 2\n" {
			t.Errorf("resolve --fixed-in %s: %q", n, got)
		}
	}
	if got := codex.fails("resolve", c.ID[:8], "--fixed-in", "3"); !strings.Contains(got, "3") {
		t.Errorf("resolve --fixed-in 3, a version char-06 does not have: %q", got)
	}
	if got := thread(c.ID); got.Status != "open" || len(got.Comments) != 1 {
		t.Errorf("the refused commands changed the thread: %s, %d comments", got.Status, len(got.Comments))
	}
}

// homeStore opens the store of the env's home beside its server, for the
// rows only the import wrote: withdrawn versions and missing files.
func (e *env) homeStore() *store.Store {
	e.t.Helper()
	st, err := store.Open(e.home)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { st.Close() })
	return st
}

// importRows adds, as the import did, a missing file to version n of
// slug when reason is given, and then a withdrawn version.
func (e *env) importRows(slug string, n int, missing store.File, reason string) {
	e.t.Helper()
	st := e.homeStore()
	ctx := e.t.Context()
	a, err := st.AssetBySlug(ctx, "", slug)
	if err != nil {
		e.t.Fatal(err)
	}
	v, err := st.VersionByNumber(ctx, a.ID, n)
	if err != nil {
		e.t.Fatal(err)
	}
	err = st.Write(ctx, func(tx *store.Tx) error {
		if reason != "" {
			missing.VersionID = v.ID
			if _, err := tx.AddMissingFile(missing, reason); err != nil {
				return err
			}
		}
		_, err := tx.AddVersion(store.Version{AssetID: a.ID, Source: json.RawMessage(`{"tool":"viewer-import"}`), Withdrawn: store.Now()})
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

// sourceOf is the commit, else the tool, a version's source names.
func sourceOf(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var source struct{ Commit, Tool string }
	if err := json.Unmarshal(raw, &source); err != nil {
		t.Fatalf("source %s: %v", raw, err)
	}
	return cmp.Or(source.Commit, source.Tool)
}

// --source-json gives a version where it came from, a JSON object, which
// its source keeps; one naming the import's tool is refused, as only the
// import writes it.
func TestPublishSourceJSON(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("draw.json")
	claude := e.with("CLAUDECODE=1")
	scene := "scene:7=" + filepath.Join(files, "draw.json")
	claude.ok("publish", "scene-test", "--kind", "scene", "--file", scene, "--source-json", `{"commit":"abc"}`)
	var v api.VersionDetail
	e.call(http.MethodGet, "/api/assets/scene-test/-/versions/1", nil, &v)
	if got := sourceOf(t, v.Source); got != "abc" {
		t.Errorf("v1's source %s, want commit abc", v.Source)
	}
	for _, bad := range []string{"[1]", "null", `"abc"`, "{"} {
		if got := claude.fails("publish", "scene-test", "--file", scene, "--source-json", bad); got != "spiffa: give --source-json a JSON object\n" {
			t.Errorf("publish --source-json %s: %q", bad, got)
		}
	}
	// a source copied from an imported version's names the import's tool
	const imported = "spiffa: the source's tool viewer-import marks the versions the import brought in, " +
		"and only the import writes it: give your own tool, or none\n"
	// a name given twice: Go keeps the last, SQLite's json_extract the
	// first; Go takes a name in any letters; and a number too large for a
	// float64 before the tool is valid JSON, which both read the tool past
	for _, source := range []string{`{"tool":"viewer-import","build":"b1"}`, `{"tool":"viewer-import","build":"b1","tool":"mine"}`,
		`{"tool":"mine","build":"b1","tool":"viewer-import"}`, `{"TOOL":"viewer-import"}`, `{"x":1e400,"tool":"viewer-import"}`} {
		if got := claude.fails("publish", "scene-test", "--file", scene, "--source-json", source); got != imported {
			t.Errorf("publish with the source %s: %q, want %q", source, got, imported)
		}
	}
	var a api.AssetDetail
	e.call(http.MethodGet, "/api/assets/scene-test", nil, &a)
	if len(a.Versions) != 1 {
		t.Errorf("%d versions after the refused publishes, want 1", len(a.Versions))
	}
}

// --file-meta NAME=JSON gives the file named NAME its meta, a JSON object,
// such as the model roles a flow map paints; a NAME no --file gives, a NAME
// two files share and a value that is not an object are refused, naming
// it, and nothing is published.
func TestPublishFileMeta(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("a.glb", "a.png")
	other := e.t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "a.png"), []byte("another a.png"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.publishFrom(files, other)
	claude := e.with("CLAUDECODE=1")
	model, flow := "model="+filepath.Join(files, "a.glb"), "flow="+filepath.Join(files, "a.png")
	claude.ok("publish", "x", "--kind", "model", "--file", model, "--file", flow, "--file-meta", `a.png={"models":["model"]}`)
	var v api.VersionDetail
	e.call(http.MethodGet, "/api/assets/x/-/versions/1", nil, &v)
	var got []string
	for _, f := range v.Files {
		got = append(got, f.Role+" "+string(f.Meta))
	}
	if !slices.Equal(got, []string{"model {}", `flow {"models":["model"]}`}) {
		t.Errorf("v1's files and meta %q", got)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--file", flow, "--file-meta", `b.png={"models":["model"]}`}, "spiffa: --file-meta b.png: no --file is named b.png\n"},
		{[]string{"--file", flow, "--file", "texture:a=" + filepath.Join(other, "a.png"), "--file-meta", `a.png={"models":["model"]}`},
			"spiffa: --file-meta a.png: two files are named a.png\n"},
		{[]string{"--file", flow, "--file-meta", `a.png=["model"]`}, "spiffa: --file-meta a.png: give a JSON object\n"},
		{[]string{"--file", flow, "--file-meta", `a.png={"models":`}, "spiffa: --file-meta a.png: give a JSON object\n"},
		{[]string{"--file", flow, "--file-meta", `a.png={}`, "--file-meta", `a.png={}`}, "spiffa: --file-meta a.png is given twice\n"},
		{[]string{"--file", flow, "--file-meta", `{}`}, "spiffa: --file-meta needs NAME=JSON: {}\n"},
	} {
		if got := claude.fails(append([]string{"publish", "x"}, c.args...)...); got != c.want {
			t.Errorf("publish %q: %q, want %q", c.args, got, c.want)
		}
	}
	var a api.AssetDetail
	e.call(http.MethodGet, "/api/assets/x", nil, &a)
	if len(a.Versions) != 1 {
		t.Errorf("%d versions after the refused publishes, want 1", len(a.Versions))
	}

	// a video's UI zones, as its publisher read them from the project's own source, which spiffa threads gives
	if err := os.WriteFile(filepath.Join(files, "clip.mp4"), []byte("a video"), 0o644); err != nil {
		t.Fatal(err)
	}
	clip := "video=" + filepath.Join(files, "clip.mp4")
	zones := `{"uiZones":[{"name":"caption","top":0.8,"bottom":0.95,"left":0.05,"right":0.95}]}`
	claude.ok("publish", "clip-01", "--kind", "video", "--file", clip, "--file-meta", "clip.mp4="+zones)
	var clipV api.VersionDetail
	e.call(http.MethodGet, "/api/assets/clip-01/-/versions/1", nil, &clipV)
	if len(clipV.Files) != 1 || string(clipV.Files[0].Meta) != zones {
		t.Errorf("clip-01 v1's files %+v, want its meta %s", clipV.Files, zones)
	}
	if out := claude.ok("threads", "clip-01"); !strings.Contains(out, "\nUI zones of video (clip.mp4) on v1, read from the project's source, as parts of the frame from its top left:\n"+
		"- caption: left 5% to right 95%, top 80% to bottom 95%\n") {
		t.Errorf("threads of a video with UI zones does not give them:\n%s", out)
	}
	upsideDown := `{"uiZones":[{"name":"caption","top":0.95,"bottom":0.8,"left":0.05,"right":0.95}]}`
	if got := claude.fails("publish", "clip-01", "--file", clip, "--file-meta", "clip.mp4="+upsideDown); !strings.Contains(got, "caption") {
		t.Errorf("publish with a zone upside down: %q, want a refusal naming caption", got)
	}
}

// versions --json prints the versions as the API answers them, newest
// first, drafts and withdrawn ones too, each with its source; the lines
// mark a withdrawn one.
func TestVersionsJSONHasSource(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("front.png")
	claude := e.with("CLAUDECODE=1")
	image := "image=" + filepath.Join(files, "front.png")
	claude.ok("publish", "char-06", "--kind", "image", "--file", image, "--source-json", `{"commit":"abc"}`)
	claude.ok("publish", "char-06", "--file", image, "--draft")
	e.importRows("char-06", 2, store.File{}, "")

	var got []api.VersionBrief
	if out := claude.ok("versions", "char-06", "--json"); json.Unmarshal([]byte(out), &got) != nil {
		t.Fatalf("versions --json printed %s", out)
	}
	if len(got) != 3 || got[0].Number != 3 || !got[0].Withdrawn || sourceOf(t, got[0].Source) != "viewer-import" ||
		got[1].Number != 2 || !got[1].Draft || got[1].Withdrawn || got[2].Number != 1 || sourceOf(t, got[2].Source) != "abc" ||
		got[2].Status != "in_review" {
		t.Errorf("versions --json = %+v, want v3 withdrawn from the import, the draft v2, and v1 from commit abc, in review", got)
	}
	want := regexp.MustCompile(`^# char-06\n` + regexp.QuoteMeta(e.in()) + `/a/char-06\n\n` +
		`v3 in_review \(withdrawn\) · \d{4}-\d\d-\d\d \d\d:\d\d\n` +
		`v2 in_review \(draft\) · Claude Code · \d{4}-\d\d-\d\d \d\d:\d\d\n` +
		`v1 in_review · Claude Code · \d{4}-\d\d-\d\d \d\d:\d\d\n$`)
	if out := claude.ok("versions", "char-06"); !want.MatchString(out) {
		t.Errorf("versions:\n%s", out)
	}
}

// version prints a version's files, one line each, or that it has none,
// or with --json the version as the API answers it, each file's hash and a
// missing file's reason included; without N, the newest version that is
// not withdrawn, a draft too, else the newest. Bare, it prints spiffa's own
// version, as ever.
func TestVersionJSONHasFiles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	files := e.writeFiles("front.png", "side.png")
	claude := e.with("CLAUDECODE=1")
	front, side := filepath.Join(files, "front.png"), filepath.Join(files, "side.png")
	claude.ok("publish", "char-06", "--kind", "image", "--file", "image="+front, "--file", "render:side="+side)
	claude.ok("publish", "char-06", "--file", "image="+front, "--draft")
	e.importRows("char-06", 2, store.File{Role: "model", Name: "hero.glb", Meta: json.RawMessage(`{"path":"/old/hero.glb"}`), Ord: 1}, "not found when it was imported")
	hash := func(path string) (string, int64) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:]), int64(len(data))
	}
	frontHash, frontSize := hash(front)
	sideHash, sideSize := hash(side)
	type file struct {
		role, name, hash string
		size             int64
		meta, missing    string
	}
	filesOf := func(args ...string) api.VersionDetail {
		t.Helper()
		var v api.VersionDetail
		if out := claude.ok(append([]string{"version", "char-06"}, args...)...); json.Unmarshal([]byte(out), &v) != nil {
			t.Fatalf("version %s printed %s", strings.Join(args, " "), out)
		}
		return v
	}
	listed := func(v api.VersionDetail) []file {
		var out []file
		for _, f := range v.Files {
			var meta bytes.Buffer // as written, not as printed
			if err := json.Compact(&meta, f.Meta); err != nil {
				t.Fatal(err)
			}
			out = append(out, file{f.Role, f.Name, f.Hash, f.Size, meta.String(), f.Missing})
		}
		return out
	}

	newest := filesOf("--json")
	if want := []file{{"image", "front.png", frontHash, frontSize, "{}", ""}, {"model", "hero.glb", "", 0, `{"path":"/old/hero.glb"}`, "not found when it was imported"}}; newest.Number != 2 ||
		!newest.Draft || !slices.Equal(listed(newest), want) {
		t.Errorf("version --json = v%d (draft %t) with %+v, want the draft v2 with %+v", newest.Number, newest.Draft, listed(newest), want)
	}
	if v1, want := filesOf("1", "--json"), []file{{"image", "front.png", frontHash, frontSize, "{}", ""}, {"render:side", "side.png", sideHash, sideSize, "{}", ""}}; v1.Number != 1 ||
		!slices.Equal(listed(v1), want) {
		t.Errorf("version 1 --json = v%d with %+v, want %+v", v1.Number, listed(v1), want)
	}
	if v3 := filesOf("3", "--json"); v3.Number != 3 || !v3.Withdrawn || len(v3.Files) != 0 {
		t.Errorf("version 3 --json = %+v, want the withdrawn v3, without files", v3)
	}
	if out := claude.ok("version", "char-06", "3"); out != "v3 has no files\n" {
		t.Errorf("version 3: %q, want that it has no files", out)
	}
	err := e.homeStore().Write(t.Context(), func(tx *store.Tx) error {
		a, err := tx.CreateAsset(store.Asset{Slug: "char-07", Kind: "model", Name: "Hero 07"})
		for range 2 {
			if err == nil {
				_, err = tx.AddVersion(store.Version{AssetID: a.ID, Source: json.RawMessage(`{"tool":"viewer-import"}`), Withdrawn: store.Now()})
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if out := claude.ok("version", "char-07"); out != "v2 has no files\n" {
		t.Errorf("version of an asset whose versions are all withdrawn: %q, want its newest, v2, without files", out)
	}
	if out, want := claude.ok("version", "char-06"), "image · front.png · "+frontHash+fmt.Sprintf(" · %d bytes\n", frontSize)+
		"model · hero.glb · missing: not found when it was imported\n"; out != want {
		t.Errorf("version:\n%s\nwant:\n%s", out, want)
	}

	if out := e.ok("version"); out != "spiffa 1.0.0\n" {
		t.Errorf("version without an asset: %q, want spiffa's own version", out)
	}
	for _, args := range [][]string{{"version", "char-06", "two"}, {"version", "char-06", "1", "2"}, {"version", "char-06", "0"}} {
		if got := claude.fails(args...); got != "spiffa: usage: spiffa version ASSET [N] [--json]\n" {
			t.Errorf("spiffa %s: %q", strings.Join(args, " "), got)
		}
	}
}
