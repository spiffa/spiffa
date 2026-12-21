package server_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/server"
)

// While a server starts, its port tells a command of this machine who starts
// there, in health alone, and everyone else no more than the running server
// would: a page of another site and a front door are refused. Then the port
// goes to the server without a moment in which nobody has it.
func TestWhileStarting(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	at := ln.Addr().(*net.TCPAddr)
	cfg := config.Config{Version: "1.2.3", Host: "127.0.0.1", Port: at.Port, Home: t.TempDir(), Remote: config.Remote{Mode: config.RemoteQuickTunnel, Listen: "127.0.0.1:7"}}
	var stops atomic.Int32
	start := server.WhileStarting(cfg, "its log", ln.(*net.TCPListener), func() { stops.Add(1) })
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 30 * time.Second}
	defer client.CloseIdleConnections()
	ask := func(method, path string, headers ...string) (int, string, http.Header) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, "http://"+at.String()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, strings.TrimSpace(string(body)), res.Header
	}
	status, body, _ := ask(http.MethodGet, "/api/health")
	var h api.Health
	if err := json.Unmarshal([]byte(body), &h); err != nil || status != http.StatusServiceUnavailable || h.OK || !h.Starting || h.Version != "1.2.3" || h.PID == 0 ||
		h.Home != cfg.Home || h.Log != "its log" || strings.Contains(body, "programs") || h.Remote.Mode != "" {
		t.Errorf("health answers %d %s (%v)", status, body, err)
	}
	for _, c := range [][]string{{http.MethodGet, "/"}, {http.MethodGet, "/api/assets"}, {http.MethodGet, "/api/shutdown"}, {http.MethodHead, "/api/health"}} {
		status, body, header := ask(c[0], c[1], c[2:]...)
		want := `{"error":"` + server.StartingWhy + `"}`
		if c[0] == http.MethodHead {
			want = ""
		}
		if status != http.StatusServiceUnavailable || body != want || header.Get("Retry-After") == "" {
			t.Errorf("%s %s answers %d %q %v", c[0], c[1], status, body, header)
		}
	}
	for what, headers := range map[string][]string{"another site": {"Sec-Fetch-Site", "cross-site"}, "another port": {"Sec-Fetch-Site", "same-site"},
		"another origin": {"Origin", "https://example.com"}, "a front door": {"X-Forwarded-For", "192.0.2.1"}} {
		if status, body, _ := ask(http.MethodGet, "/api/health", headers...); status != http.StatusForbidden || strings.Contains(body, cfg.Home) {
			t.Errorf("a server that starts answers %s with %d %s", what, status, body)
		}
	}

	if status, body, _ := ask(http.MethodPost, "/api/shutdown"); status != http.StatusForbidden || stops.Load() > 0 {
		t.Errorf("a stop without Spiffa's header: %d %s, %d stops", status, body, stops.Load())
	}
	if status, body, _ := ask(http.MethodPost, "/api/shutdown", "X-Spiffa", "1"); status != http.StatusOK || stops.Load() != 1 {
		t.Errorf("a stop: %d %s, %d stops", status, body, stops.Load())
	}
	for _, on := range []bool{true, false} {
		start.Migrating(on)
		if _, body, _ := ask(http.MethodGet, "/api/health"); strings.Contains(body, `"migrating":true`) != on {
			t.Errorf("health while it migrates: %t: %s", on, body)
		}
	}

	// asked all the while, it is answered: that it starts, then by the server
	var served, broken atomic.Int32
	asking, stop := context.WithCancel(t.Context())
	var askers sync.WaitGroup
	for range 4 {
		askers.Go(func() {
			for asking.Err() == nil {
				res, err := client.Get("http://" + at.String() + "/api/health")
				if err != nil {
					t.Log(err)
					broken.Add(1)
					continue
				}
				if res.StatusCode == http.StatusTeapot {
					served.Add(1)
				} else if res.StatusCode != http.StatusServiceUnavailable {
					broken.Add(1)
				}
				res.Body.Close()
			}
		})
	}
	// a browser's spare connection, which asks nothing, holds nothing up
	spare, err := net.Dial("tcp", at.String())
	if err != nil {
		t.Fatal(err)
	}
	defer spare.Close()
	time.Sleep(50 * time.Millisecond)
	began := time.Now()
	start.Ready()
	start.Ready() // does nothing
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the start was held up for %s", took)
	}
	time.Sleep(50 * time.Millisecond) // nobody serves yet, and whoever comes waits
	real := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })}
	go func() { _ = real.Serve(ln) }()
	for until := time.Now().Add(10 * time.Second); served.Load() < 20 && time.Now().Before(until); {
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	askers.Wait()
	_ = real.Close()
	if served.Load() < 20 || broken.Load() > 0 {
		t.Errorf("around the start's end %d requests were served and %d broken", served.Load(), broken.Load())
	}
}
