package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/hub"
	"github.com/spiffa/spiffa/internal/livetest"
	"github.com/spiffa/spiffa/internal/logtest"
	spiffamcp "github.com/spiffa/spiffa/internal/mcp"
	"github.com/spiffa/spiffa/internal/server"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

func TestMain(m *testing.M) {
	gittest.Isolate()
	os.Exit(derivetest.Run(m))
}

// testPage is a page build, laid out as web.Page has it.
var testPage = fstest.MapFS{
	"placeholder.html": {Data: []byte("<!doctype html>\n<html><head><title>Spiffa</title>\n</head><body></body></html>\n")},
	"dist/.gitkeep":    {Data: []byte{}},
}

// tunnelHost is the quick tunnel's address the fake cloudflared tells.
const tunnelHost = "spiffa-test.trycloudflare.com"

// env is a Spiffa server's local listener on a port of its own, as agents
// reach it at 127.0.0.1, with a store in a home of its own and a fake
// cloudflared that tells the quick tunnel's address while up is true. It
// keeps what the server logs (logtest.Capture).
type env struct {
	t     *testing.T
	url   string // http://127.0.0.1:<port>
	cfg   config.Config
	st    *store.Store
	token string // claude-code's
	// dir is the agent's working directory, the project of its calls
	// unless a test names another: a folder in no repository, which is a
	// checkout and a project of its own, whose handle is work
	dir string
	up  *bool
	hub *hub.Hub
	log *logtest.Log // what the server logged
}

// newEnv is an env whose server makes no derived files and builds no
// render profiles.
func newEnv(t *testing.T) *env {
	t.Helper()
	return startEnv(t, false)
}

// newDerivingEnv is an env whose server makes models' stats with this
// checkout's derive tools (make derive) and builds render profiles, from
// the test's own folders and fixtures.mjs's files: its other derived
// files, of lanes it does not work, stay queued.
func newDerivingEnv(t *testing.T) *env {
	t.Helper()
	return startEnv(t, true)
}

func startEnv(t *testing.T, deriving bool) *env {
	t.Helper()
	logged := logtest.Capture(t)

	up := true
	cloudflared := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintf(w, `{"hostname":%q}`, tunnelHost)
	}))
	t.Cleanup(cloudflared.Close)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	cfg := config.Config{Version: "1.2.3", Home: home, Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port,
		Remote: config.Remote{Mode: config.RemoteQuickTunnel, Metrics: cloudflared.URL}, Roots: []string{filepath.Dir(home)}}
	if err := livetest.Refuse(cfg.Home, cfg.Port, cfg.Remote.ListenPort()); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fs, err := files.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	h := hub.New(st)
	t.Cleanup(h.Close)
	if deriving {
		cfg = withTools(t, cfg)
	}
	svc := service.New(cfg, st, fs)
	svc.UseHub(h)
	if deriving {
		derives(t, cfg, svc, st, fs)
	}
	srv, err := server.New(cfg, svc, h, testPage)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(srv)
	ts.Listener.Close()
	ts.Listener = ln
	ts.Start()
	t.Cleanup(ts.Close)

	var token string
	err = st.Write(t.Context(), func(tx *store.Tx) error {
		token, err = tx.NewToken("claude-code")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "work")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return &env{t: t, url: ts.URL, cfg: cfg, st: st, token: token, dir: dir, up: &up, hub: h, log: logged}
}

// withTools is cfg with this checkout's derive tools, the gltf and build
// lanes, and fixtures.mjs's files among the folders agents publish from.
func withTools(t *testing.T, cfg config.Config) config.Config {
	t.Helper()
	cfg.Roots = append(cfg.Roots, derivetest.Fixtures(t))
	cfg.Node, cfg.DeriveDir, cfg.BuildPath = testenv.Tool(t, "node"), derivetest.Dir(), derivetest.BuildPath(t)
	cfg.Cache, cfg.ViewCopyMin, cfg.DeriveLanes = derivetest.Cache(), 20<<20, []string{"gltf", derive.BuildLane}
	return cfg
}

// derives has svc make derived files and build render profiles with cfg's
// tools and lanes (withTools) until the test ends.
func derives(t *testing.T, cfg config.Config, svc *service.Service, st *store.Store, fs *files.Files) {
	t.Helper()
	queue := derive.New(st, fs, derive.ToolsFor(cfg), derive.Recipes(cfg)...)
	svc.UseDerive(queue)
	builds := derive.NewBuilds(st, fs, derive.ToolsFor(cfg))
	svc.UseBuilds(builds)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { queue.Run(ctx) })
	wg.Go(func() {
		if err := builds.Run(ctx); err != nil {
			t.Errorf("the build lane: %v", err)
		}
	})
	// the lanes end before the store closes
	t.Cleanup(func() {
		cancel()
		wg.Wait()
	})
}

// bearer sends every request with an agent's token.
type bearer struct {
	token string
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// connect is an MCP client session with the agent's token, on protocol
// version (the newest for "").
func (e *env) connect(version string, opts *mcp.ClientOptions) *mcp.ClientSession {
	e.t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, opts)
	transport := &mcp.StreamableClientTransport{Endpoint: e.url + "/mcp", HTTPClient: &http.Client{Transport: bearer{e.token}},
		DisableStandaloneSSE: true}
	cs, err := client.Connect(e.t.Context(), transport, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		e.t.Fatalf("connecting: %v", err)
	}
	e.t.Cleanup(func() { cs.Close() })
	return cs
}

// call calls a tool, which must answer without a protocol error.
func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

// ok calls a tool, which must succeed, and returns its text.
func ok(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	text, err := tryTool(t.Context(), cs, name, args)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// tryTool calls a tool and returns its text, or why it failed: ok for a
// goroutine, which must not stop the test itself.
func tryTool(ctx context.Context, cs *mcp.ClientSession, name string, args map[string]any) (string, error) {
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	if res.IsError {
		return "", fmt.Errorf("%s %v: %s", name, args, textOf(res))
	}
	return textOf(res), nil
}

// failure calls a tool, which must fail as a tool, and returns its message.
func failure(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res := call(t, cs, name, args)
	if !res.IsError {
		t.Fatalf("%s %v succeeded: %s", name, args, textOf(res))
	}
	return textOf(res)
}

// textOf is a result's text, its parts joined by newlines.
func textOf(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// owner sends a request as the page does: no token, X-Spiffa, and the
// server's Host. A body that is an io.Reader is sent as it is, any other as
// JSON. The answer must have status; it is decoded into out.
func (e *env) owner(method, path string, body any, status int, out any) {
	e.t.Helper()
	if err := e.tryOwner(method, path, body, status, out); err != nil {
		e.t.Fatal(err)
	}
}

// tryOwner is owner that returns what went wrong: ok for a goroutine.
func (e *env) tryOwner(method, path string, body any, status int, out any) error {
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case io.Reader:
		reader = b
	default:
		data, err := json.Marshal(b)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, e.url+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("X-Spiffa", "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != status {
		return fmt.Errorf("%s %s = %d %s, want %d", method, path, res.StatusCode, data, status)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("%s %s: %v in %s", method, path, err, data)
		}
	}
	return nil
}

// file writes a file into a new folder under the allowed roots and returns
// its path.
func (e *env) file(name string, data []byte) string {
	e.t.Helper()
	path := filepath.Join(e.t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		e.t.Fatal(err)
	}
	return path
}

// publish publishes v<n> of an image asset through MCP and returns the
// tool's text.
func (e *env) publish(cs *mcp.ClientSession, slug string, extra map[string]any) string {
	e.t.Helper()
	return ok(e.t, cs, "publish_version", e.publishArgs(slug, extra))
}

// publishArgs are publish_version's arguments for the next version of an
// image asset, in the project of the agent's working directory, with extra.
func (e *env) publishArgs(slug string, extra map[string]any) map[string]any {
	e.t.Helper()
	args := map[string]any{"asset": slug, "kind": "image", "project": e.dir,
		"files": []map[string]any{{"path": e.file("render.png", pngOf(4, 4)), "role": "image"}}}
	maps.Copy(args, extra)
	return args
}

// pngOf is a PNG of w×h pixels.
func pngOf(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		img.Set(x, 0, color.RGBA{R: 200, A: 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func TestMCPRequiresToken(t *testing.T) {
	e := newEnv(t)
	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`
	post := func(host, auth string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, e.url+"/mcp", strings.NewReader(initialize))
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.Header.Get("X-Frame-Options") != "DENY" || res.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("POST /mcp from %s without the security headers: %v", host, res.Header)
		}
		return res.StatusCode
	}
	local := e.cfg.HostPort()
	for name, c := range map[string]struct {
		host, auth string
		want       int
	}{
		// the owner has no token: MCP is for agents
		"no token":      {local, "", http.StatusUnauthorized},
		"unknown token": {local, "Bearer nope", http.StatusUnauthorized},
		"not Bearer":    {local, "Basic " + e.token, http.StatusUnauthorized},
		// a page on another site that reaches 127.0.0.1 by a name of its own
		"another host": {"evil.example:" + fmt.Sprint(e.cfg.Port), "Bearer " + e.token, http.StatusForbidden},
		// an agent's token stands in for X-Spiffa
		"the agent": {local, "Bearer " + e.token, http.StatusOK},
	} {
		if got := post(c.host, c.auth); got != c.want {
			t.Errorf("%s: POST /mcp = %d, want %d", name, got, c.want)
		}
	}
	// a revoked token stops working at once
	var tokens []api.Token
	e.owner(http.MethodGet, "/api/tokens", nil, http.StatusOK, &tokens)
	e.owner(http.MethodDelete, "/api/tokens/"+tokens[0].ID, nil, http.StatusOK, nil)
	if got := post(local, "Bearer "+e.token); got != http.StatusUnauthorized {
		t.Errorf("a revoked token: POST /mcp = %d, want 401", got)
	}
}

func TestMCPListsTools(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
	}
	want := []string{"archive_asset", "get_asset", "get_link", "get_project", "get_thread", "link_assets", "list_assets", "list_decisions",
		"list_requests", "list_threads", "new_thread", "open_code_review", "promote_version", "publish_version", "reopen", "reply",
		"request_cleanup", "resolve", "wait_for_feedback", "write_decision"}
	if slices.Sort(names); !slices.Equal(names, want) {
		t.Errorf("tools %v, want %v", names, want)
	}
}

// The server's instructions keep their core within 512 characters, which
// Codex reads, and all of them within 4096, which Claude Code reads.
func TestMCPInstructionsFit(t *testing.T) {
	e := newEnv(t)
	got := e.connect("", nil).InitializeResult().Instructions
	if got != spiffamcp.Instructions {
		t.Errorf("the server sends other instructions than instructions.md")
	}
	core, _, _ := strings.Cut(got, "\n\n")
	if n := utf8.RuneCountInString(core); n > 512 || n == 0 {
		t.Errorf("the core of the instructions has %d characters, want 1 to 512", n)
	}
	if n := utf8.RuneCountInString(got); n > 4096 {
		t.Errorf("the instructions have %d characters, want at most 4096", n)
	}
	for _, word := range []string{"publish_version", "draft", "fixed_in", "wait_for_feedback", "check Spiffa"} {
		if !strings.Contains(core, word) {
			t.Errorf("the core of the instructions does not say %q", word)
		}
	}
}

func TestMCPPublishThenListThreadsThenReply(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	got := e.publish(cs, "char-06", map[string]any{"name": "Hero 06", "note": "first try"})
	if want := "Published char-06 v1: " + e.url + "/p/work/a/char-06/v/1 · remote: https://" + tunnelHost + "/p/work/a/char-06/v/1"; got != want {
		t.Errorf("publish_version = %q, want %q", got, want)
	}

	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the hat is too big"}, http.StatusCreated, &th)
	awaiting := ok(t, cs, "list_threads", map[string]any{"project": e.dir, "asset": "char-06", "awaiting_only": true})
	for _, want := range []string{"Thread " + th.ID + " on char-06 v1", "awaiting an agent", e.url + "/p/work/a/char-06/v/1#t-" + th.ID[:8],
		"general comment", "Owner", "the hat is too big"} {
		if !strings.Contains(awaiting, want) {
			t.Errorf("list_threads does not say %q:\n%s", want, awaiting)
		}
	}
	if all := ok(t, cs, "list_threads", map[string]any{"project": e.dir}); !strings.Contains(all, th.ID) {
		t.Errorf("list_threads without an asset misses the thread:\n%s", all)
	}

	got = ok(t, cs, "reply", map[string]any{"thread": th.ID[:8], "text": "smaller in v2"})
	if !strings.HasPrefix(got, "Comment ") {
		t.Errorf("reply = %q", got)
	}
	if got := ok(t, cs, "list_threads", map[string]any{"project": e.dir, "asset": "char-06", "awaiting_only": true}); got != "No threads." {
		t.Errorf("list_threads after the reply = %q, want none awaiting", got)
	}
	thread := ok(t, cs, "get_thread", map[string]any{"id": th.ID[:6]})
	if !strings.Contains(thread, "Claude Code (agent)") || !strings.Contains(thread, "smaller in v2") {
		t.Errorf("get_thread does not show the reply:\n%s", thread)
	}

	// the agent resolves it with the version that fixed it, and the owner sees that
	e.publish(cs, "char-06", map[string]any{"answers": []string{th.ID}})
	if got := ok(t, cs, "resolve", map[string]any{"thread": th.ID, "fixed_in": 2}); got != "Thread "+th.ID+" is resolved, fixed in v2." {
		t.Errorf("resolve = %q", got)
	}
	var threads []api.Thread
	e.owner(http.MethodGet, "/api/assets/char-06/-/threads", nil, http.StatusOK, &threads)
	if threads[0].Status != "resolved" || threads[0].ResolvedIn != 2 || threads[0].Comments[1].Author != "Claude Code" {
		t.Errorf("the owner sees %+v", threads[0])
	}
	if got := ok(t, cs, "reopen", map[string]any{"thread": th.ID}); got != "Thread "+th.ID+" is open." {
		t.Errorf("reopen = %q", got)
	}

	asset := ok(t, cs, "get_asset", map[string]any{"project": e.dir, "asset": "char-06"})
	for _, want := range []string{"char-06 · image · Hero 06", e.url + "/p/work/a/char-06", "v2 in_review", "v1 superseded", "first try",
		"Approved: none", "1 open thread"} {
		if !strings.Contains(asset, want) {
			t.Errorf("get_asset does not say %q:\n%s", want, asset)
		}
	}
	if list := ok(t, cs, "list_assets", map[string]any{"project": e.dir, "kind": "image"}); !strings.Contains(list, "char-06 · image · v2 in_review") {
		t.Errorf("list_assets:\n%s", list)
	}
}

// publish_version gives a file its meta, a JSON object, as files[].meta.
func TestMCPPublishFileMeta(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "hero", map[string]any{"kind": "model", "files": []map[string]any{{"path": e.file("a.glb", []byte("glTF a")), "role": "model"},
		{"path": e.file("a.png", pngOf(4, 4)), "role": "flow", "meta": map[string]any{"models": []string{"model"}}}}})
	var v api.VersionDetail
	e.owner(http.MethodGet, "/api/assets/hero/-/versions/1", nil, http.StatusOK, &v)
	if len(v.Files) != 2 || string(v.Files[0].Meta) != "{}" || string(v.Files[1].Meta) != `{"models":["model"],"pixels":[4,4],"orientation":1}` {
		t.Errorf("v1's files %+v, want the flow map's meta kept, with its size in pixels and its orientation", v.Files)
	}
}

// get_asset shows each version's verdicts with their summaries and its
// picks with the files picked, so an agent reads what the owner asked for
// after the wait that gave it.
func TestMCPGetAssetShowsVerdictsAndPicks(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", nil)
	e.publish(cs, "char-06", map[string]any{"files": []map[string]any{
		{"path": e.file("a.png", pngOf(4, 4)), "role": "variant:a"}, {"path": e.file("b.png", pngOf(5, 4)), "role": "variant:b"}}})
	e.owner(http.MethodPost, "/api/assets/char-06/-/versions/1/verdict", map[string]any{"value": "changes_requested",
		"body": "hat too yellow,\nmake it ochre"}, http.StatusCreated, nil)
	var v2 api.VersionDetail
	e.owner(http.MethodGet, "/api/assets/char-06/-/versions/2", nil, http.StatusOK, &v2)
	e.owner(http.MethodPost, "/api/assets/char-06/-/versions/2/pick", map[string]any{"file": v2.Files[1].ID, "body": "B, but the ear is too low"},
		http.StatusCreated, nil)
	e.owner(http.MethodPost, "/api/assets/char-06/-/versions/2/verdict", map[string]any{"value": "approved"}, http.StatusCreated, nil)
	got := ok(t, cs, "get_asset", map[string]any{"project": e.dir, "asset": "char-06"})
	for _, want := range []string{
		"\n  Verdict changes_requested by the owner, ", ": hat too yellow,\n    make it ochre",
		"\n  Pick variant:b (b.png) by the owner, ", ": B, but the ear is too low",
		"\n  Verdict approved by the owner, ",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("get_asset does not say %q:\n%s", want, got)
		}
	}
	// each under its version: v2's first, the newest
	if v1, v2 := strings.Index(got, "- v1 "), strings.Index(got, "Pick variant:b"); v1 < 0 || v2 < 0 || v2 > v1 {
		t.Errorf("the pick is not under v2:\n%s", got)
	}
}

// A decline reaches a waiting agent as "The owner declined", with its
// reason, and get_asset lists it with the other verdicts.
func TestMCPDecline(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", map[string]any{"session": "s1"})
	e.owner(http.MethodPost, "/api/assets/char-06/-/versions/1/verdict", map[string]any{"value": "declined", "body": "wrong direction"},
		http.StatusCreated, nil)
	want := "The owner declined char-06 v1: " + e.url + "/p/work/a/char-06/v/1\nwrong direction"
	if got := ok(t, cs, "wait_for_feedback", map[string]any{"project": e.dir, "session": "s1", "timeout_s": 5}); got != want {
		t.Errorf("wait_for_feedback = %q, want %q", got, want)
	}
	got := ok(t, cs, "get_asset", map[string]any{"project": e.dir, "asset": "char-06"})
	for _, want := range []string{"- v1 declined", "\n  Verdict declined by the owner, ", ": wrong direction"} {
		if !strings.Contains(got, want) {
			t.Errorf("get_asset does not say %q:\n%s", want, got)
		}
	}
}

// get_asset lists a version as spiffa versions does (service.VersionLine): a
// withdrawn one marked, and an imported one, which has no author, without
// an empty author between its separators.
func TestMCPGetAssetMarksWithdrawnVersions(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", nil)
	var withdrawn store.Version
	err := e.st.Write(t.Context(), func(tx *store.Tx) error {
		a, err := tx.AssetBySlug("", "char-06")
		if err == nil {
			withdrawn, err = tx.AddVersion(store.Version{AssetID: a.ID, Source: json.RawMessage(`{"tool": "` + store.ImportTool + `"}`), Withdrawn: store.Now()})
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ok(t, cs, "get_asset", map[string]any{"project": e.dir, "asset": "char-06"}), "\n- v2 in_review (withdrawn) · "+withdrawn.Created+"\n- v1 in_review · Claude Code · "; !strings.Contains(got, want) {
		t.Errorf("get_asset does not say %q:\n%s", want, got)
	}
}

// list_threads with a project lists that project's threads only, as an
// inbox is scoped.
func TestMCPListThreadsOfAProject(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	game, other := gittest.New(t), gittest.New(t)
	e.publish(cs, "char-06", map[string]any{"project": game.Dir})
	e.publish(cs, "spiffa-selftest-readme", map[string]any{"project": other.Dir})
	ok(t, cs, "list_threads", map[string]any{"project": other.Dir, "since_cursor": true, "session": "s"}) // the session starts
	var gameThread, otherThread api.Thread
	e.owner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the hat"}, http.StatusCreated, &gameThread)
	e.owner(http.MethodPost, "/api/assets/spiffa-selftest-readme/-/threads", map[string]any{"body": "a typo"}, http.StatusCreated, &otherThread)
	for _, args := range []map[string]any{
		{"project": game.Dir, "awaiting_only": true},
		{"project": game.Dir + "//", "awaiting_only": true, "since_cursor": true, "session": "s"},
	} {
		got := ok(t, cs, "list_threads", args)
		if !strings.Contains(got, gameThread.ID) || strings.Contains(got, otherThread.ID) {
			t.Errorf("list_threads %v:\n%s\nwant the thread on char-06 only", args, got)
		}
	}
	// the look of s passed the other project's thread without listing it: still new to it
	if got := ok(t, cs, "list_threads", map[string]any{"project": other.Dir, "since_cursor": true, "session": "s"}); !strings.Contains(got, otherThread.ID) ||
		strings.Contains(got, gameThread.ID) {
		t.Errorf("list_threads since_cursor after the project's look:\n%s\nwant the thread on spiffa-selftest-readme only", got)
	}
	if got := failure(t, cs, "list_threads", map[string]any{"project": "game"}); !strings.Contains(got, "project") {
		t.Errorf("a relative project: %q", got)
	}
}

func TestMCPToolsActForTheAgent(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", nil)
	e.publish(cs, "char-05", nil)
	got := ok(t, cs, "new_thread", map[string]any{"project": e.dir, "asset": "char-06", "version": 1, "file_role": "image",
		"anchor": map[string]any{"kind": "image", "name": "render.png", "point": []float64{0.25, 0.5}}, "text": "Is this seam meant?"})
	id, _, found := strings.Cut(strings.TrimPrefix(got, "Thread "), " ")
	if !found || !strings.Contains(got, "started on char-06 v1") {
		t.Fatalf("new_thread = %q", got)
	}
	thread := ok(t, cs, "get_thread", map[string]any{"id": id})
	if !strings.Contains(thread, "\nAt: render.png at 1,2\n") {
		t.Errorf("get_thread does not describe the anchor:\n%s", thread)
	}
	// the schema tells the shape new_thread takes, not the older {kind: image, x, y}, which is refused
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name != "new_thread" {
			continue
		}
		schema, _ := json.Marshal(tool.InputSchema)
		for _, want := range []string{"{kind: image, name, point: [x, y]}", "{kind: image, name, rect: [x, y, w, h]}", "{kind: text, name, quote}"} {
			if !strings.Contains(string(schema), want) {
				t.Errorf("the new_thread anchor schema does not say %s: %s", want, schema)
			}
		}
		if strings.Contains(string(schema), "x, y}") {
			t.Errorf("the new_thread anchor schema still tells the older image shape: %s", schema)
		}
	}
	if got := ok(t, cs, "link_assets", map[string]any{"project": e.dir, "from": "char-06", "to": "char-05", "type": "made_from"}); !strings.HasSuffix(got, ": char-06 made_from char-05.") {
		t.Errorf("link_assets = %q", got)
	}
	if got := ok(t, cs, "get_asset", map[string]any{"project": e.dir, "asset": "char-06"}); !strings.Contains(got, "made_from char-05") {
		t.Errorf("get_asset does not list the link:\n%s", got)
	}
	e.publish(cs, "char-06", map[string]any{"draft": true})
	if got := ok(t, cs, "promote_version", map[string]any{"project": e.dir, "asset": "char-06", "version": 2}); !strings.HasPrefix(got, "char-06 v2 is the newest version: "+e.url+"/p/work/a/char-06/v/2") {
		t.Errorf("promote_version = %q", got)
	}
	var asset api.AssetDetail
	e.owner(http.MethodGet, "/api/assets/char-06", nil, http.StatusOK, &asset)
	if asset.Versions[0].Author != "Claude Code" || asset.Versions[0].Draft {
		t.Errorf("the owner sees %+v", asset.Versions[0])
	}
}

// A refusal is a tool error with the HTTP API's message, never a protocol
// error; nothing is stored, and nothing is logged, as the server did not
// fail.
func TestMCPRefusalsAreToolErrors(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	outside := testenv.SystemFile()
	if got := failure(t, cs, "publish_version", map[string]any{"project": e.dir, "asset": "x", "kind": "text",
		"files": []map[string]any{{"path": outside, "role": "text"}}}); !strings.Contains(got, "SPIFFA_ROOTS") {
		t.Errorf("a file outside the roots: %q", got)
	}
	if got := failure(t, cs, "get_asset", map[string]any{"project": e.dir, "asset": "x"}); got != "no asset x" {
		t.Errorf("an unknown asset: %q", got)
	}
	if got := failure(t, cs, "reply", map[string]any{"thread": "ab", "text": "x"}); !strings.Contains(got, "too short") {
		t.Errorf("a short thread id: %q", got)
	}
	if got := failure(t, cs, "list_threads", map[string]any{"project": e.dir, "status": "closed"}); !strings.Contains(got, "status") {
		t.Errorf("an unknown status: %q", got)
	}
	var list []api.AssetSummary
	e.owner(http.MethodGet, "/api/assets", nil, http.StatusOK, &list)
	if len(list) != 0 {
		t.Errorf("refused publishes stored %+v", list)
	}
	if logged := e.log.String(); strings.Contains(logged, "MCP ") {
		t.Errorf("refusals were logged as failures:\n%s", logged)
	}
}

func TestMCPImagesInThread(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", nil)
	var big, note, huge api.Blob
	e.owner(http.MethodPost, "/api/blobs?name=screenshot.png", bytes.NewReader(pngOf(2000, 600)), http.StatusCreated, &big)
	e.owner(http.MethodPost, "/api/blobs?name=notes.txt", strings.NewReader("see the hat"), http.StatusCreated, &note)
	// a picture of 20 megapixels, more than one picture may take decoded
	e.owner(http.MethodPost, "/api/blobs?name=poster.png", bytes.NewReader(spiffamcp.PNGClaiming(5000, 4000, 8, 6)), http.StatusCreated, &huge)
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "look here",
		"attachments": []map[string]any{{"hash": big.Hash}, {"hash": note.Hash, "role": "attachment", "meta": map[string]any{"name": "notes.txt"}}, {"hash": huge.Hash}}},
		http.StatusCreated, &th)
	if len(th.Comments[0].Attachments) != 3 {
		t.Fatalf("the thread's attachments: %+v", th.Comments[0].Attachments)
	}

	for _, res := range []*mcp.CallToolResult{
		call(t, cs, "get_thread", map[string]any{"id": th.ID}),
		call(t, cs, "list_threads", map[string]any{"project": e.dir, "asset": "char-06"}),
	} {
		var images []*mcp.ImageContent
		for _, c := range res.Content {
			if ic, ok := c.(*mcp.ImageContent); ok {
				images = append(images, ic)
			}
		}
		if res.IsError || len(images) != 1 || images[0].MIMEType != "image/png" {
			t.Fatalf("images %d, error %t: %s", len(images), res.IsError, textOf(res))
		}
		img, err := png.Decode(bytes.NewReader(images[0].Data))
		if err != nil {
			t.Fatal(err)
		}
		if size := img.Bounds().Size(); size.X != 1568 || size.Y != 470 {
			t.Errorf("the screenshot came back at %v, want 1568×470", size)
		}
		text := textOf(res)
		if !strings.Contains(text, e.url+"/api/blobs/"+note.Hash) || !strings.Contains(text, "text/plain") {
			t.Errorf("the text file is not described with its address:\n%s", text)
		}
		if !strings.Contains(text, "a picture too large to show here, image/png") || !strings.Contains(text, e.url+"/api/blobs/"+huge.Hash) {
			t.Errorf("the huge picture is not described with its address:\n%s", text)
		}
	}
}

// list_threads answers at most 50 threads, newest first, and says how many
// more there are; it sends the pictures of at most 10 threads, within a
// budget of bytes, and names the threads whose pictures it did not send.
func TestMCPListThreadsKeepsItsAnswerSmall(t *testing.T) {
	defer spiffamcp.SetPictureBudget(2 * len(pngOf(40, 30)))() // two pictures' worth
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", nil)
	var shot api.Blob
	e.owner(http.MethodPost, "/api/blobs?name=shot.png", bytes.NewReader(pngOf(40, 30)), http.StatusCreated, &shot)
	var ids []string // oldest first
	for i := range 55 {
		body := map[string]any{"body": fmt.Sprint("note ", i)}
		if i >= 40 {
			body["attachments"] = []map[string]any{{"hash": shot.Hash}}
		}
		var th api.Thread
		e.owner(http.MethodPost, "/api/assets/char-06/-/threads", body, http.StatusCreated, &th)
		ids = append(ids, th.ID)
	}

	res := call(t, cs, "list_threads", map[string]any{"project": e.dir})
	got := textOf(res)
	if !strings.Contains(got, "the newest 50 of 55 threads; 5 more") || !strings.Contains(got, "asset or awaiting_only") {
		t.Errorf("list_threads does not say how many more there are:\n%.600s", got)
	}
	if strings.Contains(got, ids[4]) || !strings.Contains(got, ids[5]) || strings.Index(got, "Thread "+ids[54]) > strings.Index(got, "Thread "+ids[53]) {
		t.Errorf("list_threads does not list the newest 50, newest first")
	}
	var images int
	for _, c := range res.Content {
		if _, ok := c.(*mcp.ImageContent); ok {
			images++
		}
	}
	// the budget takes two of the 15 threads with a picture
	if images != 2 {
		t.Errorf("list_threads sent %d pictures, want 2", images)
	}
	if !strings.Contains(got, "Pictures not sent here") || !strings.Contains(got, ids[52][:8]+" on char-06") ||
		strings.Contains(got, ids[54][:8]+" on char-06,") || !strings.Contains(got, "list_threads with that asset") {
		t.Errorf("list_threads does not name the threads whose pictures it did not send:\n%.1500s", got)
	}

	// without a budget in the way, the pictures of 10 threads at most
	spiffamcp.SetPictureBudget(8 << 20)
	res = call(t, cs, "list_threads", map[string]any{"project": e.dir, "asset": "char-06"})
	images = 0
	for _, c := range res.Content {
		if _, ok := c.(*mcp.ImageContent); ok {
			images++
		}
	}
	if images != 10 || !strings.Contains(textOf(res), ids[44][:8]+" on char-06") {
		t.Errorf("list_threads sent %d pictures, want 10, and names thread 44's as not sent:\n%.1500s", images, textOf(res))
	}
}

// With since_cursor, list_threads counts as shown only the 50 threads it
// answers with: the session keeps the others new, so the next call lists
// them, whether it looked before or never did; none is lost.
func TestMCPListThreadsSinceCursorKeepsWhatItCut(t *testing.T) {
	for _, lookedBefore := range []bool{false, true} {
		e := newEnv(t)
		cs := e.connect("", nil)
		e.publish(cs, "char-06", nil)
		since := map[string]any{"project": e.dir, "since_cursor": true, "session": "s1"}
		if lookedBefore {
			if got := ok(t, cs, "list_threads", since); got != "No threads." {
				t.Fatalf("the first look: %q", got)
			}
		}
		var ids []string // oldest first
		for i := range 60 {
			var th api.Thread
			e.owner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": fmt.Sprint("note ", i)}, http.StatusCreated, &th)
			ids = append(ids, th.ID)
		}
		listed := func(got string) []string {
			var in []string
			for _, id := range ids {
				if strings.Contains(got, "Thread "+id) {
					in = append(in, id)
				}
			}
			return in
		}
		first := ok(t, cs, "list_threads", since)
		if got := listed(first); !slices.Equal(got, ids[10:]) {
			t.Errorf("looked before %v: the first call listed %d threads, want the newest 50", lookedBefore, len(got))
		}
		if !strings.Contains(first, "the newest 50 of 60 threads; 10 more") || !strings.Contains(first, "since_cursor") {
			t.Errorf("looked before %v: the first call does not say there are 10 more:\n%.400s", lookedBefore, first)
		}
		second := ok(t, cs, "list_threads", since)
		if got := listed(second); !slices.Equal(got, ids[:10]) || strings.Contains(second, "more") {
			t.Errorf("looked before %v: the second call listed %d threads, want the 10 the first left out:\n%.400s", lookedBefore, len(got), second)
		}
		if got := ok(t, cs, "list_threads", since); got != "No threads." {
			t.Errorf("looked before %v: the third call: %.400s", lookedBefore, got)
		}
	}
}

func TestMCPWaitReturnsOnOwnerComment(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", map[string]any{"session": "s1"}) // the session starts
	// a note the session has not seen yet: publishing again does not hide it
	var old api.Thread
	e.owner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "an old note"}, http.StatusCreated, &old)
	e.publish(cs, "char-06", map[string]any{"session": "s1"})
	if got := ok(t, cs, "wait_for_feedback", map[string]any{"project": e.dir, "asset": "char-06", "session": "s1", "timeout_s": 5}); !strings.Contains(got, "The owner started thread "+old.ID) {
		t.Fatalf("the wait after publishing does not give the note:\n%s", got)
	}

	// the goroutine reports what went wrong rather than stop the test, so
	// that the test never waits on it for ever
	type thread struct {
		api.Thread
		err error
	}
	started := make(chan thread, 1)
	hero07 := e.publishArgs("char-07", nil)
	go func() {
		time.Sleep(time.Second)
		// an agent's comment and another asset's are not the owner's feedback on char-06
		var th thread
		_, th.err = tryTool(t.Context(), cs, "publish_version", hero07)
		if th.err == nil {
			_, th.err = tryTool(t.Context(), cs, "reply", map[string]any{"thread": old.ID, "text": "noted"})
		}
		if th.err == nil {
			th.err = e.tryOwner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the hat floats"}, http.StatusCreated, &th.Thread)
		}
		started <- th
	}()
	start := time.Now()
	got, err := tryTool(t.Context(), cs, "wait_for_feedback", map[string]any{"project": e.dir, "asset": "char-06", "session": "s1", "timeout_s": 5})
	waited := time.Since(start)
	th := <-started
	if th.err != nil || err != nil {
		t.Fatalf("the owner's thread: %v; the wait: %v", th.err, err)
	}
	if waited < time.Second || waited > 4*time.Second {
		t.Errorf("wait_for_feedback answered after %v", waited)
	}
	for _, want := range []string{"The owner started thread " + th.ID + " on char-06 v2", "the hat floats", e.url + "/p/work/a/char-06/v/2#t-"} {
		if !strings.Contains(got, want) {
			t.Errorf("wait_for_feedback does not say %q:\n%s", want, got)
		}
	}
	// the session's cursor moved past it
	if got := ok(t, cs, "wait_for_feedback", map[string]any{"project": e.dir, "asset": "char-06", "session": "s1", "timeout_s": 1}); got != "no feedback yet" {
		t.Errorf("a second wait = %q", got)
	}
	// a wait on every asset gets the owner's reply
	e.owner(http.MethodPost, "/api/threads/"+th.ID+"/comments", map[string]any{"body": "and the brim"}, http.StatusCreated, nil)
	got = ok(t, cs, "wait_for_feedback", map[string]any{"project": e.dir, "session": "s1", "timeout_s": 5})
	if !strings.Contains(got, "The owner replied on thread "+th.ID) || !strings.Contains(got, "and the brim") {
		t.Errorf("a reply:\n%s", got)
	}
}

// withChar06 publishes scratch and char-06 as the agent, and the owner starts
// a thread on char-06.
func (e *env) withChar06(cs *mcp.ClientSession) {
	e.t.Helper()
	e.publish(cs, "scratch", nil)
	e.publish(cs, "char-06", nil)
	e.owner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the hat"}, http.StatusCreated, nil)
}

// allow allows, as the owner, the pending request that does what, such as
// "archive char-06", and returns it.
func (e *env) allow(what string) api.Request {
	e.t.Helper()
	var pending []api.Request
	e.owner(http.MethodGet, "/api/requests", nil, http.StatusOK, &pending)
	for _, r := range pending {
		if r.What == what {
			e.owner(http.MethodPost, "/api/requests/"+r.ID+"/allow", nil, http.StatusOK, nil)
			return r
		}
	}
	e.t.Fatalf("no pending request to %s: %+v", what, pending)
	return api.Request{}
}

// An agent archives its own untouched asset, and asks the owner for the
// rest; list_requests lists what waits for the owner, or every request.
func TestMCPAsksTheOwner(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.withChar06(cs)
	if got := ok(t, cs, "archive_asset", map[string]any{"project": e.dir, "asset": "scratch"}); got != "Archived scratch." {
		t.Errorf("archive_asset of the agent's own asset = %q", got)
	}
	asked := regexp.MustCompile(`^Asked the owner: request [0-9a-f]{8} · ` + regexp.QuoteMeta(e.url) + `/p/work/requests#r-[0-9a-f]{8}$`)
	if got := ok(t, cs, "archive_asset", map[string]any{"project": e.dir, "asset": "char-06", "reason": "old round", "session": "s1"}); !asked.MatchString(got) {
		t.Errorf("archive_asset of char-06, which the owner touched = %q", got)
	}
	if got := ok(t, cs, "request_cleanup", map[string]any{"project": e.dir, "asset": "char-06", "version": 1, "session": "s1"}); !asked.MatchString(got) {
		t.Errorf("request_cleanup = %q", got)
	}
	list := ok(t, cs, "list_requests", map[string]any{"project": e.dir})
	if lines := strings.Split(list, "\n"); len(lines) != 2 || !strings.Contains(lines[0], "pending  remove the files of char-06 v1  by claude-code at ") ||
		!strings.Contains(lines[1], "pending  archive char-06  by claude-code at ") || !strings.HasSuffix(lines[1], `  "old round"`) {
		t.Errorf("list_requests:\n%s", list)
	}
	if got := failure(t, cs, "request_cleanup", map[string]any{"project": e.dir, "asset": "char-06", "version": 9}); got != "no v9 of char-06" {
		t.Errorf("request_cleanup of a version that is not there = %q", got)
	}
	e.allow("archive char-06")
	if got := ok(t, cs, "list_requests", map[string]any{"project": e.dir, "all": true}); strings.Count(got, "\n") != 1 ||
		!strings.Contains(got, "allowed  archive char-06  by claude-code at ") {
		t.Errorf("list_requests with all:\n%s", got)
	}
}

// wait_for_feedback answers the owner's decision on the session's request.
func TestMCPWaitAnswersADecision(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.withChar06(cs)
	ok(t, cs, "archive_asset", map[string]any{"project": e.dir, "asset": "char-06", "session": "s1"})
	r := e.allow("archive char-06")
	if got := ok(t, cs, "wait_for_feedback", map[string]any{"project": e.dir, "session": "s1", "timeout_s": 5}); got != "The owner allowed request "+r.ID[:8]+": archive char-06." {
		t.Errorf("wait_for_feedback = %q", got)
	}
}

func TestMCPWaitTimesOut(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	start := time.Now()
	if got := ok(t, cs, "wait_for_feedback", map[string]any{"project": e.dir, "timeout_s": 1}); got != "no feedback yet" {
		t.Errorf("wait_for_feedback = %q", got)
	}
	if waited := time.Since(start); waited < time.Second || waited > 3*time.Second {
		t.Errorf("waited %v for a 1 s timeout", waited)
	}
	if got := failure(t, cs, "wait_for_feedback", map[string]any{"project": e.dir, "asset": "nope", "timeout_s": 1}); got != "no asset nope" {
		t.Errorf("an unknown asset: %q", got)
	}
}

// A wait tells a client that asked for progress that it still waits.
func TestMCPWaitSendsProgress(t *testing.T) {
	defer spiffamcp.SetProgressEvery(200 * time.Millisecond)()
	e := newEnv(t)
	var mu sync.Mutex
	var progress []float64
	cs := e.connect("", &mcp.ClientOptions{ProgressNotificationHandler: func(_ context.Context, r *mcp.ProgressNotificationClientRequest) {
		mu.Lock()
		progress = append(progress, r.Params.Progress)
		mu.Unlock()
	}})
	params := &mcp.CallToolParams{Name: "wait_for_feedback", Arguments: map[string]any{"project": e.dir, "timeout_s": 1}}
	params.SetProgressToken("wait-1")
	if _, err := cs.CallTool(t.Context(), params); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(progress) < 3 || !slices.IsSorted(progress) {
		t.Errorf("progress %v, want one about every 200 ms, rising", progress)
	}
}

// get_link gives both links to a page: the Assets page, an asset at its
// newest, a version, a thread on its version or another; the remote one only
// while remote access is up, and never a link that pairs a device.
func TestMCPGetLink(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", nil)
	e.publish(cs, "char-06", nil)
	e.publish(cs, "char-05", nil)
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"version": 1, "body": "the hat"}, http.StatusCreated, &th)
	remote := "https://" + tunnelHost
	for _, c := range []struct {
		args map[string]any
		path string
	}{
		{nil, "/projects"},
		{map[string]any{"project": e.dir}, "/p/work/"},
		{map[string]any{"project": e.dir, "asset": "char-06"}, "/p/work/a/char-06"},
		{map[string]any{"project": e.dir, "asset": "char-06", "version": 2}, "/p/work/a/char-06/v/2"},
		{map[string]any{"project": e.dir, "asset": "char-06", "thread": th.ID[:6]}, "/p/work/a/char-06/v/1#t-" + th.ID[:8]},
		{map[string]any{"thread": th.ID}, "/p/work/a/char-06/v/1#t-" + th.ID[:8]},
		{map[string]any{"project": e.dir, "asset": "char-06", "version": 2, "thread": th.ID[:4]}, "/p/work/a/char-06/v/2#t-" + th.ID[:8]},
	} {
		want := "Local: " + e.url + c.path + "\nRemote: " + remote + c.path + " (paired devices only)"
		if got := ok(t, cs, "get_link", c.args); got != want {
			t.Errorf("get_link %v = %q, want %q", c.args, got, want)
		}
	}
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"asset": "char-06"}, "project: give any folder of your checkout: your working directory"},
		{map[string]any{"project": e.dir, "asset": "char-07"}, "no asset char-07"},
		{map[string]any{"project": e.dir, "asset": "char-06", "version": 3}, "no v3 of char-06"},
		{map[string]any{"project": e.dir, "asset": "char-06", "thread": "abcdef12"}, "no thread abcdef12"},
		{map[string]any{"project": e.dir, "asset": "char-06", "thread": "abc"}, `id "abc" is too short: give at least 4 characters`},
		{map[string]any{"project": e.dir, "asset": "char-05", "thread": th.ID}, "thread " + th.ID[:8] + " is on char-06, not char-05"},
		{map[string]any{"version": 1}, "version 1: give its asset too"},
		{map[string]any{"project": e.dir, "asset": "char-06", "version": -1}, "version: give a whole number of at least 1, or leave it out"},
	} {
		if got := failure(t, cs, "get_link", c.args); got != c.want {
			t.Errorf("get_link %v: %q, want %q", c.args, got, c.want)
		}
	}

	down := newEnv(t)
	*down.up = false
	if got, want := ok(t, down.connect("", nil), "get_link", nil), "Local: "+down.url+"/projects\nRemote: the quick tunnel is not running or restarting"; got != want {
		t.Errorf("get_link with cloudflared down = %q, want %q", got, want)
	}

	// the description tells agents to ask again, and never to pair
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "get_link" && (!strings.Contains(tool.Description, "each time") || !strings.Contains(tool.Description, "pairing link")) {
			t.Errorf("get_link's description: %q", tool.Description)
		}
	}
}

// The answers that carry a link carry the remote one too while remote access
// is up, and are as they were while it is not.
func TestMCPAnswersCarryTheRemoteLink(t *testing.T) {
	r := gittest.New(t)
	r.Git("checkout", "-q", "-b", "feat")
	r.Commit("a.txt", "one\ntwo\n", "two")
	for _, up := range []bool{true, false} {
		e := newEnv(t)
		*e.up = up
		cs := e.connect("", nil)
		with := func(path string) string {
			if !up {
				return e.url + path
			}
			return e.url + path + " · remote: https://" + tunnelHost + path
		}
		if got, want := e.publish(cs, "char-06", nil), "Published char-06 v1: "+with("/p/work/a/char-06/v/1"); got != want {
			t.Errorf("publish_version = %q, want %q", got, want)
		}
		if got, want := e.publish(cs, "char-06", map[string]any{"draft": true}), "Published char-06 v2 as a draft: "+with("/p/work/a/char-06/v/2"); got != want {
			t.Errorf("publish_version of a draft = %q, want %q", got, want)
		}
		if got, want := ok(t, cs, "promote_version", map[string]any{"project": e.dir, "asset": "char-06", "version": 2}), "char-06 v2 is the newest version: "+with("/p/work/a/char-06/v/2"); got != want {
			t.Errorf("promote_version = %q, want %q", got, want)
		}
		got := ok(t, cs, "new_thread", map[string]any{"project": e.dir, "asset": "char-06", "text": "Is this seam meant?"})
		id, _, _ := strings.Cut(strings.TrimPrefix(got, "Thread "), " ")
		if want := "Thread " + id + " started on char-06 v2: " + with("/p/work/a/char-06/v/2#t-"+id[:min(8, len(id))]); got != want {
			t.Errorf("new_thread = %q, want %q", got, want)
		}
		got = ok(t, cs, "open_code_review", map[string]any{"project": r.Dir, "repo": r.Dir, "branches": []string{"feat"}})
		if want := "Opened repo/feat: " + with("/p/repo/a/repo/feat") + " · 0 open threads"; got != want {
			t.Errorf("open_code_review = %q, want %q", got, want)
		}
	}

	// their descriptions say so
	tools, err := newEnv(t).connect("", nil).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	carry := map[string]bool{"publish_version": true, "promote_version": true, "open_code_review": true, "new_thread": true}
	const link = "The links to a page of Spiffa, the Assets page, an asset, a version or a thread: the local one, and the remote one, which only paired devices open, or why there is none. " +
		"Ask Spiffa each time you give the owner a remote link, and never keep one: its address may change (a quick tunnel's does whenever it restarts). Never make or pass on a pairing link: only the owner pairs devices."
	for _, tool := range tools.Tools {
		if strings.Contains(tool.Description, "while the tunnel runs") {
			t.Errorf("%s's description takes remote access for a tunnel: %q", tool.Name, tool.Description)
		}
		if tool.Name == "get_link" && tool.Description != link {
			t.Errorf("get_link's description is %q, want %q", tool.Description, link)
		}
		if carry[tool.Name] {
			delete(carry, tool.Name)
			if !strings.Contains(tool.Description, "remote link while remote access is up") {
				t.Errorf("%s's description does not name the remote link: %q", tool.Name, tool.Description)
			}
		}
	}
	if len(carry) != 0 {
		t.Errorf("tools not listed: %v", carry)
	}
}

// Codex speaks protocol 2025-06-18, which the stateless server takes.
func TestMCPLegacyProtocolClient(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("2025-06-18", nil)
	if got := cs.InitializeResult().ProtocolVersion; got != "2025-06-18" {
		t.Errorf("negotiated %s, want 2025-06-18", got)
	}
	e.publish(cs, "char-06", nil)
	if got := ok(t, cs, "list_assets", map[string]any{"project": e.dir}); !strings.Contains(got, "char-06 · image") {
		t.Errorf("list_assets = %q", got)
	}
}

func TestMCPOpenCodeReview(t *testing.T) {
	e := newEnv(t)
	r := gittest.New(t)
	r.Git("checkout", "-q", "-b", "feat")
	r.Commit("a.txt", "one\ntwo\n", "two")
	cs := e.connect("", nil)
	got := ok(t, cs, "open_code_review", map[string]any{"project": r.Dir, "repo": r.Dir, "branches": []string{"feat"}, "title": "Feat"})
	slug := "repo/feat"
	if want := "Opened " + slug + ": " + e.url + "/p/repo/a/" + slug; !strings.HasPrefix(got, want) {
		t.Errorf("open_code_review = %q, want %q…", got, want)
	}
	var th api.Thread
	anchor := map[string]any{"kind": "code", "item": 0, "path": "a.txt", "side": "new", "line": 2, "code": "two", "sha": "abc1234"}
	e.owner(http.MethodPost, "/api/assets/"+slug+"/-/threads", map[string]any{"anchor": anchor, "body": "why two?"}, http.StatusCreated, &th)
	thread := ok(t, cs, "get_thread", map[string]any{"id": th.ID})
	if !strings.Contains(thread, "a.txt:2 (new)") || !strings.Contains(thread, "> two") {
		t.Errorf("get_thread does not describe the line:\n%s", thread)
	}
	if got := failure(t, cs, "open_code_review", map[string]any{"project": r.Dir, "repo": r.Dir, "branches": []string{"feat"}, "range": "main..feat"}); !strings.Contains(got, "not both") {
		t.Errorf("branches and a range: %q", got)
	}
	if got := failure(t, cs, "open_code_review", map[string]any{"project": e.dir, "repo": r.Dir, "branches": []string{"feat"}}); !strings.Contains(got, "is in another project than work") {
		t.Errorf("a repo of another project: %q", got)
	}
	// a code review's versions come with a note from open_code_review, not
	// from publish_version
	r.Commit("a.txt", "one\ntwo\nthree\n", "three")
	ok(t, cs, "open_code_review", map[string]any{"project": r.Dir, "repo": r.Dir, "branches": []string{"feat"}, "note": "the third line is the fix"})
	var review api.AssetDetail
	e.owner(http.MethodGet, "/api/assets/"+slug, nil, http.StatusOK, &review)
	if len(review.Versions) != 2 || review.Versions[0].Note != "the third line is the fix" {
		t.Errorf("the review's versions after open_code_review with a note: %+v", review.Versions)
	}
	if got := failure(t, cs, "publish_version", map[string]any{"project": r.Dir, "asset": slug, "files": []map[string]any{{"path": e.file("shot.png", []byte("png")), "role": "image"}}}); got != "a code review gets its versions from open_code_review (spiffa open)" {
		t.Errorf("publish_version on a code review: %q", got)
	}
}

// Agents on MCP and the HTTP API write at once, and every reply is kept.
func TestMCPConcurrentRepliesAreAllKept(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", nil)
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "root"}, http.StatusCreated, &th)
	// the goroutines report what went wrong, and leave stopping the test to it
	var wg sync.WaitGroup
	for i := range 30 {
		wg.Go(func() {
			if _, err := tryTool(t.Context(), cs, "reply", map[string]any{"thread": th.ID, "text": fmt.Sprint("mcp ", i)}); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if err := e.tryOwner(http.MethodPost, "/api/threads/"+th.ID+"/comments", map[string]any{"body": fmt.Sprint("http ", i)}, http.StatusCreated, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	var threads []api.Thread
	e.owner(http.MethodGet, "/api/assets/char-06/-/threads", nil, http.StatusOK, &threads)
	if got := len(threads[0].Comments); got != 61 {
		t.Errorf("%d comments stored, want 61", got)
	}
}

// list_threads with since_cursor lists what changed since the session last
// looked, and looking moves the cursor on.
func TestMCPListThreadsSinceCursor(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", nil)
	var first, second api.Thread
	e.owner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "one"}, http.StatusCreated, &first)
	if got := ok(t, cs, "list_threads", map[string]any{"project": e.dir, "since_cursor": true, "session": "s2"}); !strings.Contains(got, first.ID) {
		t.Errorf("a session's first look misses the thread:\n%s", got)
	}
	e.owner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "two"}, http.StatusCreated, &second)
	got := ok(t, cs, "list_threads", map[string]any{"project": e.dir, "since_cursor": true, "session": "s2"})
	if strings.Contains(got, first.ID) || !strings.Contains(got, second.ID) {
		t.Errorf("the second look:\n%s", got)
	}
	if got := ok(t, cs, "list_threads", map[string]any{"project": e.dir, "since_cursor": true, "session": "s2"}); got != "No threads." {
		t.Errorf("a third look = %q", got)
	}
	// a look on char-06 passes the thread on char-07 without hiding it from the wait
	e.publish(cs, "char-07", nil)
	var other api.Thread
	e.owner(http.MethodPost, "/api/assets/char-07/-/threads", map[string]any{"body": "three"}, http.StatusCreated, &other)
	if got := ok(t, cs, "list_threads", map[string]any{"project": e.dir, "asset": "char-06", "since_cursor": true, "session": "s2"}); got != "No threads." {
		t.Errorf("a look on char-06 = %q", got)
	}
	if got := ok(t, cs, "wait_for_feedback", map[string]any{"project": e.dir, "session": "s2", "timeout_s": 5}); !strings.Contains(got, other.ID) {
		t.Errorf("the wait after the look = %q, want the thread on char-07", got)
	}
}

// A wait whose client went away ends: it does not take the next feedback
// from the session's next wait.
func TestMCPAbandonedWaitTakesNothing(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("2025-06-18", nil)
	e.publish(cs, "char-06", map[string]any{"session": "s"})
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "wait_for_feedback", Arguments: map[string]any{"project": e.dir, "session": "s", "timeout_s": 30}}); err == nil {
		t.Fatal("the client gave up, yet the wait answered")
	}
	time.Sleep(200 * time.Millisecond)
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the hat"}, http.StatusCreated, &th)
	if got := ok(t, cs, "wait_for_feedback", map[string]any{"project": e.dir, "session": "s", "timeout_s": 5}); !strings.Contains(got, th.ID) {
		t.Errorf("the next wait = %q, want the owner's thread", got)
	}
}

// A wait ends when the server stops, and says so.
func TestMCPWaitEndsWhenTheServerStops(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	go func() {
		time.Sleep(300 * time.Millisecond)
		e.hub.Close() // as Serve does when it stops
	}()
	if got := failure(t, cs, "wait_for_feedback", map[string]any{"project": e.dir, "timeout_s": 30}); got != "the Spiffa server is stopping: try again in a moment" {
		t.Errorf("a wait as the server stops: %q", got)
	}
}

// wait_for_feedback cuts a wait to the agent's client's limit from the
// client table (agents.WaitLimit), so the client is answered before it
// gives up on the call: 100 s for Codex, an hour for Claude Code, 540 s for
// Gemini CLI, and 55 s for any other client or an agent no client names;
// the schema and the instructions say so and name no client.
func TestWaitTimeoutPerClient(t *testing.T) {
	for _, c := range []struct {
		agent   string
		seconds int
		want    time.Duration
	}{
		{"codex", 900, 100 * time.Second},
		{"codex-2", 101, 55 * time.Second},
		{"claude-code", 4000, 3600 * time.Second},
		{"gemini-cli", 900, 540 * time.Second},
		{"cursor", 900, 55 * time.Second},
		{"bot-1", 0, 0}, // the default, 55
		{"claude-code", 1 << 62, time.Hour},
	} {
		got, err := spiffamcp.WaitTimeout(c.agent, c.seconds)
		if err != nil || got != c.want {
			t.Errorf("%s asking for %d s waits %v, %v; want %v", c.agent, c.seconds, got, err, c.want)
		}
	}
	if _, err := spiffamcp.WaitTimeout("gemini-cli", -1); err == nil || !strings.Contains(err.Error(), "at most 540") {
		t.Errorf("a negative timeout for Gemini CLI: %v, want a refusal naming at most 540", err)
	}
	e := newEnv(t)
	tools, err := e.connect("", nil).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "wait_for_feedback" {
			schema, _ := json.Marshal(tool.InputSchema)
			if !strings.Contains(string(schema), "at most your client's limit") || strings.Contains(string(schema), "Codex") {
				t.Errorf("the timeout_s schema does not say the client's limit, or names a client: %s", schema)
			}
		}
	}
	if !strings.Contains(spiffamcp.Instructions, "never longer than your client lets a tool call run") || strings.Contains(spiffamcp.Instructions, "Codex") {
		t.Errorf("the instructions do not say the client's limit, or name a client")
	}
}

// A wait tells a client that asked for progress that it still waits every
// 20 seconds, twice within the shortest wait limit.
func TestProgressEvery(t *testing.T) {
	if got := spiffamcp.ProgressEvery(); got != 20*time.Second {
		t.Errorf("progress every %v, want 20s", got)
	}
}

// decisionAsk is char-06, published from a branch's worktree, which it
// gives, in the project of a repository whose assets.json lists nothing
// yet, and a thread on it the owner asks to make a decision of.
func (e *env) decisionAsk(cs *mcp.ClientSession) (*gittest.Repo, api.Thread) {
	e.t.Helper()
	main := gittest.New(e.t)
	main.Commit("assets.json", string(assetsfile.New("", nil)), "assets")
	wt := filepath.Join(filepath.Dir(main.Dir), "wt")
	main.Git("worktree", "add", "-q", "-b", "feat/hero", wt)
	r := main.Checkout(wt)
	e.publish(cs, "char-06", map[string]any{"project": r.Dir})
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the brim"}, http.StatusCreated, &th)
	e.owner(http.MethodPost, "/api/threads/"+th.ID+"/decide", map[string]any{}, http.StatusCreated, nil)
	return r, th
}

// decisionLog is the asset's decisions, as the page reads them.
func (e *env) decisionLog(slug string) api.DecisionLog {
	e.t.Helper()
	var log api.DecisionLog
	e.owner(http.MethodGet, "/api/assets/"+slug+"/-/decisions", nil, http.StatusOK, &log)
	return log
}

// write_decision answers the owner's ask once, and says what to commit.
func TestWriteDecisionTool(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	r, th := e.decisionAsk(cs)
	args := map[string]any{"project": r.Dir, "asset": "char-06", "text": "Keep the brim at 4 cm", "from": []string{th.ID[:8]}}

	got := ok(t, cs, "write_decision", args)
	log := e.decisionLog("char-06")
	if len(log.Decisions) != 1 || log.Folder != r.Dir {
		t.Fatalf("the decision log = %+v, want one decision in %s", log, r.Dir)
	}
	want := "Decision " + log.Decisions[0].ID[:8] + " written on char-06.\nassets.json updated in " + r.Dir + ": commit it with your work"
	if got != want {
		t.Errorf("write_decision = %q, want %q", got, want)
	}
	if got := failure(t, cs, "write_decision", args); !strings.Contains(got, "a decision answers the owner's Make a decision: name its thread in from") {
		t.Errorf("a second write on the answered thread: %q", got)
	}
}

// list_decisions gives a line per decision, with its full id to update or
// retire it by.
func TestListDecisionsTool(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	r, th := e.decisionAsk(cs)
	if got := ok(t, cs, "list_decisions", map[string]any{"project": r.Dir, "asset": "char-06"}); got != "No decisions on char-06 yet." {
		t.Errorf("list_decisions with none = %q", got)
	}
	ok(t, cs, "write_decision", map[string]any{"project": r.Dir, "asset": "char-06", "text": "Keep the brim at 4 cm", "from": []string{th.ID}})

	id := e.decisionLog("char-06").Decisions[0].ID
	want := id + "  Keep the brim at 4 cm  (from " + th.ID[:8] + "…; refs 0)"
	if got := ok(t, cs, "list_decisions", map[string]any{"project": r.Dir, "asset": "char-06"}); got != want {
		t.Errorf("list_decisions = %q, want %q", got, want)
	}
}

// publish_version registers a text in git with git in place of files: v1
// is the newest commit that changed the file, and a file not committed
// says so.
func TestMCPPublishGit(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	r := gittest.New(t)
	r.Commit("docs/plan.md", "# Plan\n", "plan one")
	plan := filepath.Join(r.Dir, "docs", "plan.md")
	got := ok(t, cs, "publish_version", map[string]any{"asset": "plan", "project": r.Dir, "git": map[string]any{"path": plan}})
	if !strings.HasPrefix(got, "Published plan v1: "+e.url+"/p/repo/a/plan/v/1") || strings.Contains(got, "Uncommitted") {
		t.Errorf("publish_version with git = %q", got)
	}
	var v api.VersionDetail
	e.owner(http.MethodGet, "/api/assets/plan/-/versions/1", nil, http.StatusOK, &v)
	if v.Note != "plan one" || len(v.Files) != 1 || v.Files[0].Role != "text" || v.Files[0].Name != "plan.md" {
		t.Errorf("v1 = %q with %+v", v.Note, v.Files)
	}
	if err := os.WriteFile(plan, []byte("# Plan\n\nmore\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = ok(t, cs, "publish_version", map[string]any{"project": r.Dir, "asset": "plan", "git": map[string]any{"path": plan, "branch": "main"}})
	if !strings.HasPrefix(got, "Published plan v1: ") || !strings.HasSuffix(got, "\nUncommitted changes are not in Spiffa until committed") {
		t.Errorf("publish_version of a changed file = %q", got)
	}
	if _, err := tryTool(t.Context(), cs, "publish_version", map[string]any{"project": r.Dir, "asset": "plan", "git": map[string]any{"path": plan},
		"files": []map[string]any{{"path": plan, "role": "text"}}}); err == nil || !strings.Contains(err.Error(), "give git alone") {
		t.Errorf("publish_version with git and files: %v", err)
	}
}

// bodiesArgs are publish_version's arguments for the next version of the
// model asset bodies, fixtures.mjs's bodies.glb (body, body_far and
// wheel_a … wheel_d), with extra.
func (e *env) bodiesArgs(extra map[string]any) map[string]any {
	e.t.Helper()
	raw, err := os.ReadFile(filepath.Join(derivetest.Fixtures(e.t), "bodies.glb"))
	if err != nil {
		e.t.Fatal(err)
	}
	args := map[string]any{"project": e.dir, "asset": "bodies", "kind": "model", "files": []map[string]any{{"path": e.file("bodies.glb", raw), "role": "model"}}}
	maps.Copy(args, extra)
	return args
}

// bodyLevels are Model (body and the wheels) and Far (body_far and the
// wheels, from 14 m), as publish_version's lod takes them.
var bodyLevels = []map[string]any{
	{"key": "model", "file": "model", "nodes": []string{"body", "wheel_*"}},
	{"key": "lod:far", "file": "model", "nodes": []string{"body_far", "wheel_*"}, "from": 14},
}

// levelsOf are version n of bodies' levels, as the API answers them.
func (e *env) levelsOf(n int) *api.Levels {
	e.t.Helper()
	var v api.VersionDetail
	e.owner(http.MethodGet, fmt.Sprintf("/api/assets/bodies/-/versions/%d", n), nil, http.StatusOK, &v)
	return v.LOD
}

// publish_version's lod registers the version's levels; levels Spiffa's
// checks refuse make no version.
func TestPublishVersionLevels(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	ok(t, cs, "publish_version", e.bodiesArgs(map[string]any{"lod": bodyLevels}))
	set := e.levelsOf(1)
	if set == nil || set.Source != "registered" || len(set.Levels) != 2 || set.Levels[1].Key != "lod:far" ||
		set.Levels[1].From == nil || *set.Levels[1].From != 14 || !slices.Equal(set.Levels[1].Nodes, []string{"body_far", "wheel_*"}) {
		t.Fatalf("v1's levels = %+v, want Model and Far from 14 m, registered", set)
	}
	bad := []map[string]any{{"key": "model", "file": "model", "nodes": []string{"roof"}}}
	if got := failure(t, cs, "publish_version", e.bodiesArgs(map[string]any{"lod": bad})); !strings.Contains(got, "level model: pattern roof matches no node of model") {
		t.Errorf("levels that match no node: %s", got)
	}
	var a api.AssetDetail
	e.owner(http.MethodGet, "/api/assets/bodies", nil, http.StatusOK, &a)
	if len(a.Versions) != 1 {
		t.Errorf("a refused publish made a version: %d versions", len(a.Versions))
	}
}

// publish_version with version and lod, and no files, changes that
// version's levels: no new version, one version.lod event. Files and
// version together are refused.
func TestPublishVersionChangesLevels(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	ok(t, cs, "publish_version", e.bodiesArgs(nil))
	if set := e.levelsOf(1); set == nil || set.Source != "detected" {
		t.Fatalf("v1's levels = %+v, want detected", set)
	}
	got := ok(t, cs, "publish_version", map[string]any{"project": e.dir, "asset": "bodies", "version": 1, "lod": bodyLevels})
	if !strings.Contains(got, "lod:far  Far  model: body_far, wheel_*  from 14 m  (registered)") {
		t.Errorf("the answer does not list the levels:\n%s", got)
	}
	var a api.AssetDetail
	e.owner(http.MethodGet, "/api/assets/bodies", nil, http.StatusOK, &a)
	if len(a.Versions) != 1 {
		t.Errorf("changing levels made a version: %d versions", len(a.Versions))
	}
	if set := e.levelsOf(1); set == nil || set.Source != "registered" || len(set.Levels) != 2 || set.Levels[1].From == nil {
		t.Errorf("v1's levels = %+v, want registered, Far from 14 m", set)
	}
	events, err := e.st.EventsAfter(t.Context(), 0, store.Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(slices.DeleteFunc(events, func(ev store.Event) bool { return ev.Type != "version.lod" })); n != 1 {
		t.Errorf("%d version.lod events, want 1", n)
	}
	if got := failure(t, cs, "publish_version", e.bodiesArgs(map[string]any{"version": 1, "lod": bodyLevels})); got != "give files or version, not both" {
		t.Errorf("files and version: %q", got)
	}
}

// get_asset lists each model version's levels, with where they come from.
func TestGetAssetListsLevels(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	ok(t, cs, "publish_version", e.bodiesArgs(nil))
	ok(t, cs, "publish_version", e.bodiesArgs(map[string]any{"lod": bodyLevels}))
	got := ok(t, cs, "get_asset", map[string]any{"project": e.dir, "asset": "bodies"})
	for _, want := range []string{
		"\n  Level model  Model  model: body, wheel_*  (registered)\n  Level lod:far  Far  model: body_far, wheel_*  from 14 m  (registered)",
		"\n  Level model  Model  model: body  (detected)\n  Level lod:far  Far  model: body_far  (detected)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("get_asset does not say %q:\n%s", want, got)
		}
	}
	if v2, v1 := strings.Index(got, "(registered)"), strings.Index(got, "- v1 "); v2 < 0 || v1 < 0 || v2 > v1 {
		t.Errorf("v2's levels are not under v2:\n%s", got)
	}
}

// list_assets' category keeps the assets in it and those under it, each
// line saying its category after the kind.
func TestListAssetsByCategory(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", map[string]any{"category": "characters/heroes"})
	e.publish(cs, "char-06/head", nil)
	e.publish(cs, "lamp", map[string]any{"category": "environment/props"})
	got := ok(t, cs, "list_assets", map[string]any{"project": e.dir, "category": "characters"})
	lines := strings.Split(got, "\n")
	if len(lines) != 2 || !slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, "char-06 · image · characters/heroes · v1 ") }) ||
		!slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, "char-06/head · image · characters/heroes · v1 ") }) {
		t.Errorf("list_assets in characters:\n%s", got)
	}
	if got := ok(t, cs, "list_assets", map[string]any{"project": e.dir, "category": "environment/props"}); !strings.HasPrefix(got, "lamp · image · environment/props · v1 ") || strings.Contains(got, "\n") {
		t.Errorf("list_assets in environment/props:\n%s", got)
	}
}

// get_asset says the asset's category; a part's is its root's, named.
func TestGetAssetShowsCategory(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", map[string]any{"category": "characters/heroes"})
	e.publish(cs, "char-06/head", nil)
	e.publish(cs, "lamp", nil)
	if got := ok(t, cs, "get_asset", map[string]any{"project": e.dir, "asset": "char-06"}); !strings.Contains(got, "\nCategory: characters/heroes\n") {
		t.Errorf("get_asset char-06:\n%s", got)
	}
	if got := ok(t, cs, "get_asset", map[string]any{"project": e.dir, "asset": "char-06/head"}); !strings.Contains(got, "\nCategory: characters/heroes (char-06's)\n") {
		t.Errorf("get_asset char-06/head:\n%s", got)
	}
	if got := ok(t, cs, "get_asset", map[string]any{"project": e.dir, "asset": "lamp"}); strings.Contains(got, "\nCategory") {
		t.Errorf("get_asset of an asset with no category:\n%s", got)
	}
}

// publish_version with a category and no files, git or version sets only
// the category: no version, one asset.category event. A part's is refused
// in the part words.
func TestPublishVersionCategoryOnly(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", nil)
	e.publish(cs, "char-06/head", nil)
	if got := ok(t, cs, "publish_version", map[string]any{"project": e.dir, "asset": "char-06", "category": "characters/heroes"}); got != "Category of char-06: characters/heroes" {
		t.Errorf("publish_version with only a category = %q", got)
	}
	var a api.AssetDetail
	e.owner(http.MethodGet, "/api/assets/char-06", nil, http.StatusOK, &a)
	if a.Category != "characters/heroes" || len(a.Versions) != 1 {
		t.Errorf("char-06 is in %q with %d versions, want characters/heroes with 1", a.Category, len(a.Versions))
	}
	events, err := e.st.EventsAfter(t.Context(), 0, store.Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(slices.DeleteFunc(events, func(ev store.Event) bool { return ev.Type != "asset.category" })); n != 1 {
		t.Errorf("%d asset.category events, want 1", n)
	}
	const part = "char-06/head is a part: it shows char-06's category; set it on char-06"
	if got := failure(t, cs, "publish_version", map[string]any{"project": e.dir, "asset": "char-06/head", "category": "characters/heads"}); got != part {
		t.Errorf("a part's category = %q, want %q", got, part)
	}
}

// A category with version and lod, and no files, is refused: it goes with
// files, or alone.
func TestPublishVersionCategoryWithLevelsRefused(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	ok(t, cs, "publish_version", e.bodiesArgs(nil))
	args := map[string]any{"project": e.dir, "asset": "bodies", "version": 1, "lod": bodyLevels, "category": "environment/props"}
	if got := failure(t, cs, "publish_version", args); got != "give category with files, or alone" {
		t.Errorf("category with version and lod = %q", got)
	}
	var a api.AssetDetail
	e.owner(http.MethodGet, "/api/assets/bodies", nil, http.StatusOK, &a)
	if a.Category != "" {
		t.Errorf("bodies is in %q after the refusal", a.Category)
	}
}

// request_cleanup with rename_to asks the owner to rename an asset, with
// entry_of to take another's assets.json entry too; allowed, its parts
// follow.
func TestRequestCleanupRename(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	for _, slug := range []string{"char-06", "char-06/head", "old-lamp"} {
		e.publish(cs, slug, nil)
	}
	asked := regexp.MustCompile(`^Asked the owner: request [0-9a-f]{8} · ` + regexp.QuoteMeta(e.url) + `/p/work/requests#r-[0-9a-f]{8}$`)
	if got := ok(t, cs, "request_cleanup", map[string]any{"project": e.dir, "asset": "char-06", "rename_to": "char-07", "reason": "a wrong name", "session": "s1"}); !asked.MatchString(got) {
		t.Errorf("request_cleanup with rename_to = %q", got)
	}
	if got := failure(t, cs, "request_cleanup", map[string]any{"project": e.dir, "asset": "char-06", "rename_to": "lamp", "entry_of": "old-lamp"}); got != "old-lamp carries no assets.json entry" {
		t.Errorf("request_cleanup with entry_of of an asset with none = %q", got)
	}
	if got := failure(t, cs, "request_cleanup", map[string]any{"project": e.dir, "asset": "char-06", "rename_to": "old-lamp"}); got != "old-lamp is taken by an asset" {
		t.Errorf("request_cleanup onto a taken slug = %q", got)
	}
	r := e.allow("rename char-06 to char-07")
	if got := ok(t, cs, "wait_for_feedback", map[string]any{"project": e.dir, "session": "s1", "timeout_s": 5}); got != "The owner allowed request "+r.ID[:8]+": rename char-06 to char-07." {
		t.Errorf("wait_for_feedback = %q", got)
	}
	if list := ok(t, cs, "list_assets", map[string]any{"project": e.dir}); !strings.Contains(list, "char-07/head · image") {
		t.Errorf("list_assets after the rename:\n%s", list)
	}
}

// request_cleanup takes a version or rename_to, never both nor neither.
func TestRequestCleanupNeedsOne(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", nil)
	for _, args := range []map[string]any{
		{"project": e.dir, "asset": "char-06"},
		{"project": e.dir, "asset": "char-06", "version": 1, "rename_to": "char-07"},
	} {
		if got := failure(t, cs, "request_cleanup", args); got != "give version or rename_to" {
			t.Errorf("request_cleanup %v = %q", args, got)
		}
	}
}

// get_asset by a slug the asset had before a rename shows the asset, and
// says so on its first line.
func TestGetAssetByOldSlug(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	e.publish(cs, "char-06", nil)
	e.owner(http.MethodPost, "/api/assets/char-06/-/rename", map[string]any{"to": "char-07"}, http.StatusOK, nil)
	got := ok(t, cs, "get_asset", map[string]any{"project": e.dir, "asset": "char-06"})
	if first, _, _ := strings.Cut(got, "\n"); first != "char-07 · image · char-06 (renamed from char-06)" {
		t.Errorf("get_asset by the old slug begins %q:\n%s", first, got)
	}
	if got := ok(t, cs, "get_asset", map[string]any{"project": e.dir, "asset": "char-07"}); strings.Contains(got, "renamed from") {
		t.Errorf("get_asset by the slug now says it was renamed:\n%s", got)
	}
}

// list_assets lists the project's assets.json changes held for a branch
// (pending) and picks them into a worktree (pick), never into the main
// checkout; get_asset shows the asset's.
func TestPendingAndPickOnListAssets(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	r := gittest.New(t)
	r.Commit("assets.json", string(assetsfile.New("", nil)), "assets")
	e.publish(cs, "char-06", map[string]any{"project": r.Dir})
	e.owner(http.MethodPost, "/api/assets/char-06/-/versions/1/verdict", map[string]any{"value": "approved"}, http.StatusCreated, nil)

	if got := ok(t, cs, "list_assets", map[string]any{"pending": true, "project": r.Dir}); !strings.HasPrefix(got, "char-06: new entry: image, use game, accepted v1 · approval · ") {
		t.Errorf("list_assets pending = %q", got)
	}
	if got := ok(t, cs, "get_asset", map[string]any{"project": r.Dir, "asset": "char-06"}); !strings.Contains(got, "assets.json: a change waiting for a branch") {
		t.Errorf("get_asset shows no pending change:\n%s", got)
	}
	if got := failure(t, cs, "list_assets", map[string]any{"pick": []string{"char-06"}, "project": r.Dir}); !strings.Contains(got, "is the project's main checkout") {
		t.Errorf("a pick into main: %q", got)
	}
	wt := filepath.Join(filepath.Dir(r.Dir), "wt")
	r.Git("worktree", "add", "-q", "-b", "feat/next", wt)
	if got := ok(t, cs, "list_assets", map[string]any{"pick": []string{"all"}, "project": wt}); !strings.HasPrefix(got, "assets.json updated in "+wt+": commit it with your work") {
		t.Errorf("list_assets pick = %q", got)
	}
	if got := ok(t, cs, "list_assets", map[string]any{"pending": true, "project": r.Dir}); !strings.Contains(got, "picked into "+wt) {
		t.Errorf("list_assets pending after the pick = %q", got)
	}
}

// Every tool on a project's data needs project, a folder of the caller's
// checkout; a tool that names a thread by its id needs none, as the id
// knows its project.
func TestProjectIsRequired(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	for _, args := range []map[string]any{{}, {"project": ""}, {"project": "  "}} {
		if got := failure(t, cs, "list_assets", args); !strings.Contains(got, "project") {
			t.Errorf("list_assets %v = %q, want a refusal naming project", args, got)
		}
	}
	e.publish(cs, "char-06", nil)
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "the hat"}, http.StatusCreated, &th)
	if got := ok(t, cs, "get_thread", map[string]any{"id": th.ID}); !strings.Contains(got, "the hat") {
		t.Errorf("get_thread without project = %q", got)
	}
}

// get_project gives the project's allowed guide, in full and last, its
// decisions and the folders it publishes from.
func TestGetProjectGivesGuideAndDecisions(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	r := gittest.New(t)
	r.Commit("G.md", "# Guide\n\nKeep every brim at 4 cm.\n", "guide")
	r.Commit("spiffa.json", `{"guide":"G.md"}`, "settings")
	r.Commit("assets.json", string(assetsfile.New("", []assetsfile.Entry{{ID: "0b5c5a9e-8c1e-4d0b-9a55-6a8f8f0c2a11", Name: "char-06", Kind: "model",
		Use: "game", Status: "wip", Files: []string{}, Decisions: []assetsfile.Decision{{ID: "6f1c2b3a-4d5e-4f60-8a7b-9c0d1e2f3a4b",
			Text: "Keep the brim", From: []string{}, Refs: []string{}, By: assetsfile.DecisionBy{Asked: "owner", Agent: "claude-code"},
			At: "2026-12-16T10:00:00Z"}}}})), "assets")
	if got := ok(t, cs, "get_project", map[string]any{"project": r.Dir}); !strings.Contains(got, "Guide: none") ||
		!strings.Contains(got, "waits for the owner") {
		t.Errorf("get_project before the owner allowed the settings:\n%s", got)
	}
	var pending []api.Request
	e.owner(http.MethodGet, "/api/requests", nil, http.StatusOK, &pending)
	if len(pending) != 1 || pending[0].Kind != "settings" {
		t.Fatalf("the requests = %+v, want one settings request", pending)
	}
	e.owner(http.MethodPost, "/api/requests/"+pending[0].ID+"/allow", nil, http.StatusOK, nil)

	got := ok(t, cs, "get_project", map[string]any{"project": r.Dir})
	handle := store.HandleFor("", r.Dir)
	for _, want := range []string{"Project " + handle, "Folders you publish from:\n- " + r.Dir + "\n",
		"Decisions:\n- char-06  6f1c2b3a-4d5e-4f60-8a7b-9c0d1e2f3a4b  Keep the brim\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("get_project does not say %q:\n%s", want, got)
		}
	}
	if !strings.HasSuffix(got, "\nGuide:\n# Guide\n\nKeep every brim at 4 cm.\n") {
		t.Errorf("get_project does not end with the guide in full:\n%s", got)
	}
	// the hook's one request gives the guide too
	var brief api.Brief
	e.owner(http.MethodGet, "/api/inbox?"+url.Values{"project": {r.Dir}, "brief": {"1"}}.Encode(), nil, http.StatusOK, &brief)
	if brief.Handle != handle || brief.Guide != "# Guide\n\nKeep every brim at 4 cm.\n" {
		t.Errorf("the brief inbox = %+v", brief)
	}
}

// An asset of another project is not there for a caller in this one.
func TestAnotherProjectsAssetIsNotFound(t *testing.T) {
	e := newEnv(t)
	cs := e.connect("", nil)
	p1, p2 := gittest.New(t), gittest.New(t)
	e.publish(cs, "a", map[string]any{"project": p1.Dir})
	ok(t, cs, "get_asset", map[string]any{"asset": "a", "project": p1.Dir})
	if got := failure(t, cs, "get_asset", map[string]any{"asset": "a", "project": p2.Dir}); got != "no asset a" {
		t.Errorf("get_asset of P1's asset from P2 = %q, want no asset a", got)
	}
}
