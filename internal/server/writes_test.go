package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
)

func TestConcurrentWritesAreAllStored(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	root := s.newThread("char-06", map[string]any{"body": "root"})
	// the goroutines report what went wrong, and leave stopping the test to it
	var wg sync.WaitGroup
	for i := range 30 {
		wg.Go(func() {
			if err := s.tryJSON(http.MethodPost, "/api/threads/"+root.ID+"/comments", map[string]any{"body": fmt.Sprint("reply ", i)}, http.StatusCreated, nil); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if err := s.tryJSON(http.MethodPatch, "/api/threads/"+root.ID, map[string]any{"resolved": i%2 == 0}, http.StatusOK, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}
	if got := len(s.threads("char-06")[0].Comments); got != 31 {
		t.Errorf("%d comments stored, want 31", got)
	}
}

// rawRequest opens a connection and sends a write's headers and part of its body.
func rawRequest(t *testing.T, s *testServer, sent string, length int) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(s.ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(conn, "POST /api/assets HTTP/1.1\r\nHost: %s\r\nX-Spiffa: 1\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", s.cfg.HostPort(), length, sent)
	return conn
}

func TestASlowOrCutOffWriteHoldsUpNoOtherWrite(t *testing.T) {
	s := newTestServer(t)
	r := featRepo(t)
	slow := rawRequest(t, s, `{"slug":`, 1000)
	defer slow.Close()
	cut := rawRequest(t, s, `{"slug":`, 1000)
	time.Sleep(50 * time.Millisecond)
	cut.Close()

	image := filepath.Join(t.TempDir(), "image.png")
	if err := os.WriteFile(image, []byte("png of char-06"), 0o644); err != nil {
		t.Fatal(err)
	}
	// the goroutine sends back what went wrong, as only the test's may end it
	done := make(chan error, 1)
	go func() {
		err := s.tryJSON(http.MethodPost, "/api/code", map[string]any{"repo": r.Dir, "items": []map[string]string{item("main", "feat")}}, http.StatusOK, nil)
		if err == nil {
			body := map[string]any{"kind": "image", "files": []map[string]string{{"path": image, "role": "image"}}}
			err = s.tryJSON(http.MethodPost, "/api/assets/char-06/-/versions", body, http.StatusCreated, nil)
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a write waited for a client that sends its body slowly")
	}
}

func TestUTF8TextIsStoredAsSent(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	text := strings.Repeat("äåë Låålë 🙂 ", 30000)
	s.newThread("char-06", map[string]any{"body": text})
	if got := s.threads("char-06")[0].Comments[0].Body; got != text {
		t.Errorf("stored text differs from the %d bytes sent", len(text))
	}
}

func TestShutdownFreesThePortAtOnce(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	s := newTestServer(t)
	cfg := config.Config{Version: "1", Home: s.cfg.Home, Host: "127.0.0.1", Port: port}
	srv, err := New(cfg, s.srv.svc, s.srv.hub, testPage)
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(context.Background(), ln, RemoteListener{}) }()

	req, _ := http.NewRequest(http.MethodPost, cfg.URL()+"/api/shutdown", nil)
	req.Header.Set("X-Spiffa", "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("shutdown = %d", res.StatusCode)
	}
	next, err := net.Listen("tcp", cfg.HostPort())
	if err != nil {
		t.Fatalf("the port is still held after the shutdown answer: %v", err)
	}
	next.Close()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve = %v", err)
		}
	case <-time.After(6 * time.Second):
		t.Error("Serve did not return")
	}
}

// A server whose database fails still says which server it is, and stops
// when asked, so a command can replace it; the page needs no database
// either.
func TestHealthAndShutdownAnswerWithoutTheDatabase(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	s := newTestServer(t)
	token := s.agent("claude-code").token
	cfg := config.Config{Version: "1", Home: s.cfg.Home, Host: "127.0.0.1", Port: port}
	srv, err := New(cfg, s.srv.svc, s.srv.hub, testPage)
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(context.Background(), ln, RemoteListener{}) }()
	s.st.Close()

	call := func(method, path, auth string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, cfg.URL()+path, nil)
		req.Header.Set("X-Spiffa", "1")
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	for _, auth := range []string{"", token, "nope"} {
		status, body := call(http.MethodGet, "/api/health", auth)
		var h api.Health
		if status != http.StatusOK || json.Unmarshal([]byte(body), &h) != nil || h.Version != "1" || h.Home != s.cfg.Home {
			t.Errorf("health with token %q and a closed database: %d %s", auth, status, body)
		}
	}
	if status, body := call(http.MethodGet, "/", ""); status != http.StatusOK || !strings.Contains(body, "<title>Spiffa</title>") {
		t.Errorf("the page with a closed database: %d %s", status, body)
	}
	if status, _ := call(http.MethodGet, "/api/assets", ""); status != http.StatusInternalServerError {
		t.Errorf("the assets with a closed database: %d, want 500", status)
	}
	if status, body := call(http.MethodPost, "/api/shutdown", token); status != http.StatusOK || body != `{"ok":true}` {
		t.Fatalf("shutdown with a closed database: %d %s", status, body)
	}
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve = %v", err)
		}
	case <-time.After(6 * time.Second):
		t.Error("Serve did not return")
	}
}

// Health tells which server answers, and the tunnel's address as the last
// read found it: it reads none itself, so it never waits on cloudflared's
// metrics server, not even one that hangs (the SessionStart hook has 2
// seconds for it).
func TestHealthSaysWhichServerAnswers(t *testing.T) {
	s := newTestServer(t)
	s.cloudflared.setHang(true)
	var h api.Health
	start := time.Now()
	s.json(http.MethodGet, "/api/health", nil, http.StatusOK, &h)
	if took := time.Since(start); took > time.Second {
		t.Errorf("health took %s with cloudflared's metrics server hanging", took)
	}
	if !h.OK || h.Version != "1.2.3" || h.Home != s.cfg.Home || h.PID == 0 || h.Remote.Host != "" || !h.Local {
		t.Errorf("health %+v", h)
	}
	if n := s.cloudflared.reads.Load(); n != 0 {
		t.Errorf("health read the tunnel's address %d times, want none", n)
	}
	s.cloudflared.setHang(false)
	s.watcher().Refresh(t.Context())
	s.cloudflared.setHang(true)
	s.json(http.MethodGet, "/api/health", nil, http.StatusOK, &h)
	if h.Remote.Host != tunnelHost || s.cloudflared.reads.Load() != 1 {
		t.Errorf("health after a read found the tunnel: %q, after %d reads", h.Remote.Host, s.cloudflared.reads.Load())
	}
}
