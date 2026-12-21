package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/hub"
	"github.com/spiffa/spiffa/internal/livetest"
	"github.com/spiffa/spiffa/internal/logtest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/tunnel"
)

func TestMain(m *testing.M) {
	gittest.Isolate()
	os.Exit(m.Run())
}

// hang is how long a test waits for what is to come. It only ends a test that
// hangs: on a busy machine what takes a moment may take many seconds.
const hang = 2 * time.Minute

// testPage is a page build without the app links, as the HeroUI build is,
// laid out as web.Page has it: the app, a lazily loaded chunk and the KTX2
// transcoder's folder, and files that are not served.
var testPage = fstest.MapFS{
	"placeholder.html":                        {Data: []byte("<!doctype html>\n<html><head><title>Spiffa</title>\n</head><body>run make page</body></html>\n")},
	"dist/.gitkeep":                           {Data: []byte{}},
	"dist/index.html":                         {Data: []byte("<!doctype html>\n<html><head><title>Spiffa</title>\n</head><body></body></html>\n")},
	"dist/app.js":                             {Data: []byte("console.log(1)")},
	"dist/app.css":                            {Data: []byte("body{}")},
	"dist/tailwind.css":                       {Data: []byte("@layer base{}")},
	"dist/Model-4QX7KD2M.js":                  {Data: []byte("export const renderer = 'WebGPURenderer'")},
	"dist/Inter-Regular-6HYMGWZS.woff2":       {Data: []byte("font")},
	"dist/basis-r187/basis_transcoder.js":     {Data: []byte("var BASIS = {}")},
	"dist/basis-r187/basis_transcoder.wasm":   {Data: []byte("\x00asm\x01\x00\x00\x00")},
	"dist/basis-r187/old/basis_transcoder.js": {Data: []byte("not served")},
	"dist/fonts/Inter.woff2":                  {Data: []byte("not served")},
	"dist/notes.txt":                          {Data: []byte("not served")},
}

// testServer is a server on an httptest listener, with a store and a file
// store in a home of its own, and a build lane that runBuilds runs; it
// keeps what it logs (logtest.Capture). Requests
// carry the Host header of port 7720, which the server checks, and token,
// when set, as a Bearer token. Its remote listener is on an httptest
// listener of its own (device), in quick-tunnel mode unless a test's config
// has another, and a fake cloudflared tells the quick tunnel's address.
type testServer struct {
	t           *testing.T
	srv         *Server
	st          *store.Store
	builds      *derive.Builds
	ts          *httptest.Server
	remote      *httptest.Server
	cloudflared *fakeCloudflared
	cfg         config.Config
	token       string
	log         *logtest.Log // what the server logged
	stopOnce    *sync.Once   // stop's, shared by the agent's copies
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	return newTestServerAt(t, t.TempDir())
}

// newTestServerAt is newTestServer on home, which may hold another test
// server's reviews and uploads (stop it first); opts change its config.
func newTestServerAt(t *testing.T, home string, opts ...func(*config.Config)) *testServer {
	t.Helper()
	logged := logtest.Capture(t)
	cloudflared := newFakeCloudflared(t)
	// agents may publish files from the test's temporary folders
	cfg := config.Config{Version: "1.2.3", Home: home, Host: "127.0.0.1", Port: 7720,
		Remote:    config.Remote{Mode: config.RemoteQuickTunnel, Listen: "127.0.0.1:7730", Metrics: cloudflared.ts.URL},
		Roots:     []string{filepath.Dir(home)},
		UploadMax: config.DefaultUploadMax}
	for _, opt := range opts {
		opt(&cfg)
	}
	if err := livetest.Refuse(cfg.Home, cfg.Port, cfg.Remote.ListenPort()); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := files.Open(home)
	if err != nil {
		st.Close()
		t.Fatal(err)
	}
	h := hub.New(st)
	svc := service.New(cfg, st, fs)
	svc.UseHub(h)
	// a queue that is not run, of Spiffa's thumbnails and media stats:
	// requests and retries of them queue derived files
	thumbs := slices.DeleteFunc(derive.Recipes(cfg), func(r derive.Recipe) bool {
		return r.Name != derive.ThumbRecipe && r.Name != derive.MediaStatsRecipe
	})
	svc.UseDerive(derive.New(st, fs, derive.Tools{TmpDir: files.TmpDir(home)}, thumbs...))
	builds := derive.NewBuilds(st, fs, derive.Tools{TmpDir: files.TmpDir(home), BuildPath: derivetest.BuildPath(t)})
	svc.UseBuilds(builds)
	srv, err := New(cfg, svc, h, testPage)
	if err != nil {
		h.Close()
		st.Close()
		t.Fatal(err)
	}
	srv.UseReach(func(context.Context, string) error { return nil }) // no test asks the internet
	s := &testServer{t: t, srv: srv, st: st, builds: builds, ts: httptest.NewServer(srv), remote: httptest.NewServer(srv.door),
		cloudflared: cloudflared, cfg: cfg, log: logged, stopOnce: &sync.Once{}}
	t.Cleanup(s.stop)
	return s
}

// watcher is what follows the quick tunnel's address, in quick-tunnel mode.
func (s *testServer) watcher() *tunnel.Watcher {
	s.t.Helper()
	w, ok := s.srv.access().addr.(*tunnel.Watcher)
	if !ok {
		s.t.Fatalf("the remote address comes from a %T, want the quick tunnel's watcher", s.srv.access().addr)
	}
	return w
}

// stop closes the server's listeners, its sockets and hub, and then its
// store, at once instead of when the test ends. The sockets end, and with
// them their handlers, before the store closes.
func (s *testServer) stop() {
	s.stopOnce.Do(func() {
		s.ts.Close()
		s.remote.Close()
		s.srv.closeSockets(context.Background())
		s.st.Close()
	})
}

// agent is the server as an agent calls it: with a token of its own.
func (s *testServer) agent(principal string) *testServer {
	s.t.Helper()
	var token string
	err := s.st.Write(s.t.Context(), func(tx *store.Tx) error {
		var err error
		token, err = tx.NewToken(principal)
		return err
	})
	if err != nil {
		s.t.Fatal(err)
	}
	as := *s
	as.token = token
	return &as
}

// do sends a request as the CLI and the page do: with the right Host and
// X-Spiffa.
func (s *testServer) do(method string, path string, body any) (*http.Response, []byte) {
	s.t.Helper()
	res, data, err := s.tryDo(method, path, body)
	if err != nil {
		s.t.Fatal(err)
	}
	return res, data
}

// tryDo is do that returns what went wrong instead of ending the test, for
// a goroutine other than the test's (FailNow may end only the test's).
func (s *testServer) tryDo(method string, path string, body any) (*http.Response, []byte, error) {
	req, err := tryRequest(method, s.ts.URL+path, body)
	if err != nil {
		return nil, nil, err
	}
	s.prepare(req)
	return trySend(s.ts.Client(), req)
}

// request is a request to the server as do sends it, for the test to send
// (send).
func (s *testServer) request(method string, path string, body any) *http.Request {
	s.t.Helper()
	req := newRequest(s.t, method, s.ts.URL+path, body)
	s.prepare(req)
	return req
}

// prepare gives req the Host and X-Spiffa headers, and the token when set.
func (s *testServer) prepare(req *http.Request) {
	req.Host = s.cfg.HostPort()
	req.Header.Set("X-Spiffa", "1")
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
}

// newRequest is a request with body: nil, a string, an io.Reader or a value
// sent as JSON.
func newRequest(t *testing.T, method string, url string, body any) *http.Request {
	t.Helper()
	req, err := tryRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// tryRequest is newRequest that returns what went wrong.
func tryRequest(method string, url string, body any) (*http.Request, error) {
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = bytes.NewReader([]byte(b))
	case io.Reader:
		reader = b
	default:
		data, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	return http.NewRequest(method, url, reader)
}

// send sends req, following redirects.
func (s *testServer) send(req *http.Request) (*http.Response, []byte) {
	s.t.Helper()
	return sendWith(s.t, s.ts.Client(), req)
}

// sendWith sends req with c and reads the answer.
func sendWith(t *testing.T, c *http.Client, req *http.Request) (*http.Response, []byte) {
	t.Helper()
	res, data, err := trySend(c, req)
	if err != nil {
		t.Fatal(err)
	}
	return res, data
}

// trySend is sendWith that returns what went wrong.
func trySend(c *http.Client, req *http.Request) (*http.Response, []byte, error) {
	res, err := c.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, nil, err
	}
	return res, data, nil
}

// json sends a request that must answer with status, and decodes the answer into out.
func (s *testServer) json(method string, path string, body any, status int, out any) {
	s.t.Helper()
	if err := s.tryJSON(method, path, body, status, out); err != nil {
		s.t.Fatal(err)
	}
}

// tryJSON is json that returns what went wrong instead of ending the test,
// for a goroutine other than the test's.
func (s *testServer) tryJSON(method string, path string, body any, status int, out any) error {
	res, data, err := s.tryDo(method, path, body)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	return tryAnswer(method+" "+path, res, data, status, out)
}

// answer checks that the answer to a request is status, and decodes it into
// out.
func answer(t *testing.T, request string, res *http.Response, data []byte, status int, out any) {
	t.Helper()
	if err := tryAnswer(request, res, data, status, out); err != nil {
		t.Fatal(err)
	}
}

// tryAnswer is answer that returns what went wrong.
func tryAnswer(request string, res *http.Response, data []byte, status int, out any) error {
	if res.StatusCode != status {
		return fmt.Errorf("%s = %d %s, want %d", request, res.StatusCode, data, status)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("%s: %v in %s", request, err, data)
		}
	}
	return nil
}

// errorOf sends a request that must fail with status, and returns its error.
func (s *testServer) errorOf(method string, path string, body any, status int) string {
	s.t.Helper()
	var e api.Error
	s.json(method, path, body, status, &e)
	return e.Error
}

// openCode opens a code review of the items in repo.
func (s *testServer) openCode(repo string, items ...map[string]string) api.AssetSummary {
	s.t.Helper()
	var sum api.AssetSummary
	s.json(http.MethodPost, "/api/code", map[string]any{"repo": repo, "items": items}, http.StatusOK, &sum)
	return sum
}

// publishImage publishes a version of an image asset from a file in a new
// folder.
func (s *testServer) publishImage(slug string) api.VersionDetail {
	s.t.Helper()
	path := filepath.Join(s.t.TempDir(), "image.png")
	if err := os.WriteFile(path, []byte("png of "+slug), 0o644); err != nil {
		s.t.Fatal(err)
	}
	var v api.VersionDetail
	body := map[string]any{"kind": "image", "files": []map[string]string{{"path": path, "role": "image"}}}
	s.json(http.MethodPost, "/api/assets/"+slug+"/-/versions", body, http.StatusCreated, &v)
	return v
}

// newThread starts a thread on an asset's latest version.
func (s *testServer) newThread(slug string, body any) api.Thread {
	s.t.Helper()
	var th api.Thread
	s.json(http.MethodPost, "/api/assets/"+slug+"/-/threads", body, http.StatusCreated, &th)
	return th
}

func (s *testServer) threads(slug string) []api.Thread {
	s.t.Helper()
	var threads []api.Thread
	s.json(http.MethodGet, "/api/assets/"+slug+"/-/threads", nil, http.StatusOK, &threads)
	return threads
}

// featRepo is a repository with branch feat one commit ahead of main.
func featRepo(t *testing.T) *gittest.Repo {
	r := gittest.New(t)
	r.Git("checkout", "-q", "-b", "feat")
	r.Commit("a.txt", "one\ntwo\n", "two")
	return r
}

func item(base string, head string) map[string]string {
	return map[string]string{"base": base, "head": head}
}

// newReply answers a thread.
func (s *testServer) newReply(threadID string, body any) api.Comment {
	s.t.Helper()
	var c api.Comment
	s.json(http.MethodPost, "/api/threads/"+threadID+"/comments", body, http.StatusCreated, &c)
	return c
}

// jsonEqual tells whether two JSON texts hold the same value.
func jsonEqual(t *testing.T, a, b string) bool {
	t.Helper()
	var va, vb any
	if err := json.Unmarshal([]byte(a), &va); err != nil {
		t.Fatalf("%s: %v", a, err)
	}
	if err := json.Unmarshal([]byte(b), &vb); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	return reflect.DeepEqual(va, vb)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
