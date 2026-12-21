package server

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base32"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/time/rate"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/store"
)

// tunnelHost is the quick tunnel's address the fake cloudflared tells.
const tunnelHost = "spiffa-test.trycloudflare.com"

// notPaired is the remote listener's answer to an API request without a paired
// device's cookie.
const notPaired = "this device is not paired: open a pairing link made on the local machine"

// fakeCloudflared is cloudflared's metrics server as the tunnel watcher
// reads it: GET /quicktunnel tells the quick tunnel's hostname, or answers
// 503 while cloudflared is down. While it hangs it answers no read until
// its client goes away. reads counts those of the hostname.
type fakeCloudflared struct {
	ts   *httptest.Server
	mu   sync.Mutex
	host string
	hang bool
	// waiting: it has an address, and is not connected to Cloudflare.
	waiting bool
	// service is where its tunnel leads, as GET /config tells, "" when it does
	// not know the question.
	service string
	reads   atomic.Int32
}

func newFakeCloudflared(t *testing.T) *fakeCloudflared {
	t.Helper()
	c := &fakeCloudflared{host: tunnelHost}
	c.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/quicktunnel" {
			c.reads.Add(1)
		}
		c.mu.Lock()
		host, hang, waiting, service := c.host, c.hang, c.waiting, c.service
		c.mu.Unlock()
		if hang {
			<-r.Context().Done()
			return
		}
		if r.URL.Path == "/ready" && host != "" && !waiting {
			return // connected to Cloudflare
		}
		if r.URL.Path == "/config" && service != "" {
			_, _ = w.Write([]byte(`{"version":-1,"config":{"ingress":[{"hostname":"","path":null,"service":"` + service + `"}]}}`))
			return
		}
		if r.URL.Path != "/quicktunnel" || host == "" {
			http.Error(w, "cloudflared is down", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"hostname":"` + host + `"}`))
	}))
	t.Cleanup(c.ts.Close)
	return c
}

// setHost moves the quick tunnel to host; "" stops cloudflared.
func (c *fakeCloudflared) setHost(host string) {
	c.mu.Lock()
	c.host = host
	c.mu.Unlock()
}

// setService has cloudflared's tunnel lead to service.
func (c *fakeCloudflared) setService(service string) {
	c.mu.Lock()
	c.service = service
	c.mu.Unlock()
}

// setReady has cloudflared connected to Cloudflare, or not.
func (c *fakeCloudflared) setReady(ready bool) {
	c.mu.Lock()
	c.waiting = !ready
	c.mu.Unlock()
}

// setHang has cloudflared's metrics server hang, or answer again.
func (c *fakeCloudflared) setHang(hang bool) {
	c.mu.Lock()
	c.hang = hang
	c.mu.Unlock()
}

// device is a browser that reaches the server at its remote address, the
// quick tunnel's unless the server's mode has another: as the mode's front
// door passes its requests on, with that Host and the visitor's address
// (passOn). Like the page, it sends X-Spiffa, and the page's Origin on
// writes; once paired, its cookie.
type device struct {
	s      *testServer
	host   string
	ip     string
	cookie string
}

func (s *testServer) device(ip string) *device {
	return &device{s: s, host: cmp.Or(s.cfg.Remote.Host, tunnelHost), ip: ip}
}

// passOn adds the visitor's address as the mode's front door gives it:
// cloudflared in Cf-Connecting-Ip, a reverse proxy at the end of
// X-Forwarded-For. Direct mode has no front door.
func (d *device) passOn(h http.Header) {
	switch {
	case d.ip == "":
	case d.s.cfg.Remote.Mode == config.RemoteQuickTunnel:
		h.Set("Cf-Connecting-Ip", d.ip)
	case d.s.cfg.Remote.Mode == config.RemoteURL:
		h.Add("X-Forwarded-For", d.ip)
	}
}

// origin is the page's origin at the device's address.
func (d *device) origin() string { return "https://" + d.host }

func (d *device) request(method string, path string, body any) *http.Request {
	d.s.t.Helper()
	req := newRequest(d.s.t, method, d.s.remote.URL+path, body)
	req.Host = d.host
	d.passOn(req.Header)
	req.Header.Set("X-Spiffa", "1")
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Origin", d.origin())
	}
	if d.cookie != "" {
		req.AddCookie(&http.Cookie{Name: "__Host-spiffa", Value: d.cookie})
	}
	return req
}

func (d *device) do(method string, path string, body any) (*http.Response, []byte) {
	d.s.t.Helper()
	return d.send(d.request(method, path, body))
}

// noRedirects answers a redirect with the redirect.
var noRedirects = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// send sends req, answering a redirect with the redirect.
func (d *device) send(req *http.Request) (*http.Response, []byte) {
	d.s.t.Helper()
	return sendWith(d.s.t, noRedirects, req)
}

func (d *device) json(method string, path string, body any, status int, out any) {
	d.s.t.Helper()
	res, data := d.do(method, path, body)
	answer(d.s.t, "remotely: "+method+" "+path, res, data, status, out)
}

func (d *device) errorOf(method string, path string, body any, status int) string {
	d.s.t.Helper()
	var e api.Error
	d.json(method, path, body, status, &e)
	return e.Error
}

// claim sends a pairing code, as the pairing screen does.
func (d *device) claim(code string, label string) (*http.Response, []byte) {
	d.s.t.Helper()
	return d.do(http.MethodPost, "/api/pair", map[string]string{"code": code, "label": label})
}

// pair pairs d with a pairing link the owner made, and keeps its cookie.
func (d *device) pair(label string) {
	d.s.t.Helper()
	res, body := d.claim(d.s.pairingCode(), label)
	if res.StatusCode != http.StatusOK {
		d.s.t.Fatalf("pairing: %d %s", res.StatusCode, body)
	}
	for _, c := range res.Cookies() {
		if c.Name == "__Host-spiffa" {
			d.cookie = c.Value
		}
	}
	if d.cookie == "" {
		d.s.t.Fatalf("pairing set no __Host-spiffa cookie: %v", res.Header.Values("Set-Cookie"))
	}
}

// pairingCode makes a pairing link as the owner does, and returns its code.
func (s *testServer) pairingCode() string {
	s.t.Helper()
	var p api.Pairing
	s.json(http.MethodPost, "/api/pairing", nil, http.StatusCreated, &p)
	u, err := url.Parse(p.URL)
	if err != nil {
		s.t.Fatal(err)
	}
	return u.Fragment
}

// tryWS dials /api/ws on the remote listener, from the page at origin ("" for
// none).
func (d *device) tryWS(query string, origin string) (*websocket.Conn, error) {
	d.s.t.Helper()
	h := http.Header{}
	d.passOn(h)
	if origin != "" {
		h.Set("Origin", origin)
	}
	if d.cookie != "" {
		h.Set("Cookie", "__Host-spiffa="+d.cookie)
	}
	return dialWS(d.s.t, d.s.remote.URL, query, &websocket.DialOptions{Host: d.host, HTTPHeader: h})
}

// deviceID is the id of the device with that label.
func (s *testServer) deviceID(label string) string {
	s.t.Helper()
	var devices []api.Device
	s.json(http.MethodGet, "/api/devices", nil, http.StatusOK, &devices)
	for _, d := range devices {
		if d.Label == label {
			return d.ID
		}
	}
	s.t.Fatalf("no device %s in %+v", label, devices)
	return ""
}

// remoteModes is remote access in each mode that has a remote listener, as
// the settings give it; the quick tunnel's address is cloudflared's to tell.
var remoteModes = map[string]config.Remote{
	"quick-tunnel": {Mode: config.RemoteQuickTunnel, Listen: "127.0.0.1:7730"},
	"url":          {Mode: config.RemoteURL, Listen: "127.0.0.1:7730", Host: "spiffa.example.test"},
	"direct":       {Mode: config.RemoteDirect, Listen: "192.0.2.20:7533", Host: "192.0.2.20:7533"},
}

// newRemoteServer is newTestServer with remote access as r gives it. The
// fake cloudflared runs in every mode, and names tunnelHost.
func newRemoteServer(t *testing.T, r config.Remote) *testServer {
	t.Helper()
	return newTestServerAt(t, t.TempDir(), func(cfg *config.Config) {
		r.Metrics = cfg.Remote.Metrics
		cfg.Remote = r
	})
}

// pairedAt pairs a device at the address host in the store, as an earlier
// run of the server did, and returns it, at the server's address now.
func (s *testServer) pairedAt(host, label string) *device {
	s.t.Helper()
	d := s.device("203.0.113.7")
	err := s.st.Write(s.t.Context(), func(tx *store.Tx) error {
		code, err := tx.NewPairingCode(store.OwnerID, time.Minute)
		if err == nil {
			_, d.cookie, err = tx.ClaimPairingCode(code, host, label, "a browser")
		}
		return err
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return d
}

// revokedDevices tells of each paired device, by its label, whether it is
// revoked.
func (s *testServer) revokedDevices() map[string]bool {
	s.t.Helper()
	devices, err := s.st.Devices(s.t.Context())
	if err != nil {
		s.t.Fatal(err)
	}
	revoked := map[string]bool{}
	for _, d := range devices {
		revoked[d.Label] = d.Revoked != ""
	}
	return revoked
}

// serve is serveOn with a remote listener of its own, which it waits for,
// when remoteToo.
func (s *testServer) serve(remoteToo bool) (stop func()) {
	s.t.Helper()
	if !remoteToo {
		return s.serveOn(RemoteListener{})
	}
	stop = s.serveOn(RemoteListener{Listener: loopback(s.t)})
	eventually(s.t, "the remote listener", s.srv.access().listening.Load)
	return stop
}

// eventually waits until cond holds, failing the test after 5 seconds.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for start := time.Now(); !cond(); time.Sleep(time.Millisecond) {
		if time.Since(start) > 5*time.Second {
			t.Fatalf("waited 5 seconds for %s", what)
		}
	}
}

// The remote listener answers only requests for its own address, which each
// mode has from its own source, whichever way a front door or a browser
// writes it; it refuses every other Host, and off mode has none to answer.
func TestRemoteAdmitsItsHostPerMode(t *testing.T) {
	for mode, c := range map[string]struct{ admitted, refused []string }{
		"quick-tunnel": {
			admitted: []string{tunnelHost, "SPIFFA-test.trycloudflare.com:443"},
			refused:  []string{"other.trycloudflare.com", tunnelHost + ":7730", "spiffa.example.test", "127.0.0.1:7730", ""},
		},
		"url": {
			admitted: []string{"spiffa.example.test", "SPIFFA.example.test", "spiffa.example.test:443", "spiffa.example.test."},
			refused: []string{"other.example.test", "evil.spiffa.example.test", "spiffa.example.test.evil.example",
				"spiffa.example.test@evil.example", "spiffa.example.test:80", "spiffa.example.test:7730", "spiffa.example.test:port",
				"127.0.0.1:7730", "127.0.0.1:7720", "localhost", tunnelHost, ""},
		},
		"direct": {
			admitted: []string{"192.0.2.20:7533"},
			refused:  []string{"192.0.2.20", "192.0.2.20:443", "192.0.2.21:7533", "127.0.0.1:7533", "spiffa.example.test", tunnelHost, ""},
		},
		"off": {
			refused: []string{tunnelHost, "spiffa.example.test", "127.0.0.1:7730", "127.0.0.1:7720", ""},
		},
	} {
		t.Run(mode, func(t *testing.T) {
			r, ok := remoteModes[mode]
			if !ok {
				r = config.Remote{Mode: config.RemoteOff}
			}
			s := newRemoteServer(t, r)
			get := func(host string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.Host = host // as it is: a client would refuse to send some
				res := httptest.NewRecorder()
				s.srv.door.ServeHTTP(res, req)
				return res
			}
			for _, host := range c.admitted {
				if res := get(host); res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/pair" {
					t.Errorf("Host %q: %d %s, want a 303 to /pair", host, res.Code, res.Body)
				}
			}
			for _, host := range c.refused {
				if res := get(host); res.Code != http.StatusForbidden || !jsonEqual(t, res.Body.String(), `{"error":"bad host"}`) {
					t.Errorf("Host %q: %d %s, want a 403 bad host", host, res.Code, res.Body)
				}
			}
		})
	}
}

// A front door may name the address with its port, or in capitals, where
// the page's Origin has neither: the checks after the Host's compare the
// Origin with the address itself, so the page's writes and sockets come in
// and another site's do not. A device is kept at the address in that one
// form, and its cookie works however the Host is written.
func TestRemoteHostIsNormalisedForTheChecksAfterIt(t *testing.T) {
	const page = "https://spiffa.example.test"
	s := newRemoteServer(t, remoteModes["url"])
	s.publishImage("char-06")
	code := s.pairingCode()
	paired := s.device("203.0.113.7")
	paired.host = "Spiffa.Example.Test:443"
	send := func(origin, path string, body any) (*http.Response, []byte) {
		t.Helper()
		// without Sec-Fetch-Site, as a browser that does not send it
		req := paired.request(http.MethodPost, path, body)
		req.Header.Set("Origin", origin)
		return paired.send(req)
	}
	res, body := send(page, "/api/pair", map[string]string{"code": code, "label": "Paired"})
	if res.StatusCode != http.StatusOK || len(res.Cookies()) != 1 {
		t.Fatalf("pairing: %d %s", res.StatusCode, body)
	}
	paired.cookie = res.Cookies()[0].Value
	if devices, err := s.st.Devices(t.Context()); err != nil || len(devices) != 1 || devices[0].Host != "spiffa.example.test" {
		t.Errorf("devices %+v (%v), want one kept at spiffa.example.test", devices, err)
	}
	if res, body := send(page, "/api/assets/char-06/-/threads", map[string]any{"body": "too yellow"}); res.StatusCode != http.StatusCreated {
		t.Errorf("the page's write: %d %s", res.StatusCode, body)
	}
	if _, err := paired.tryWS("", page); err != nil {
		t.Errorf("the page's socket: %v", err)
	}
	for _, origin := range []string{"https://evil.example", "https://spiffa.example.test:8443", "https://spiffa.example.test.evil.example", "null"} {
		if res, body := send(origin, "/api/assets/char-06/-/threads", map[string]any{"body": "x"}); res.StatusCode != http.StatusForbidden {
			t.Errorf("a write from %s: %d %s, want 403", origin, res.StatusCode, body)
		}
		if _, err := paired.tryWS("", origin); !isStatus(err, http.StatusForbidden) {
			t.Errorf("a socket from %s: %v, want 403", origin, err)
		}
	}
	if threads := s.threads("char-06"); len(threads) != 1 {
		t.Errorf("%d threads, want the page's alone", len(threads))
	}
	paired.host = "spiffa.example.test"
	paired.json(http.MethodGet, "/api/assets", nil, http.StatusOK, nil)
}

// The pairing link opens from wherever a device gets it, a camera that
// scanned it, an address typed in or a page of another site, in each mode;
// and the page that opens pairs the device. Another site's page cannot pair
// one: it would put the device in the hands of whoever made the link.
func TestAPairingLinkOpensFromAnywhere(t *testing.T) {
	for mode, r := range remoteModes {
		s := newRemoteServer(t, r)
		d := s.device("203.0.113.7")
		from := func(method, path, site, origin string, body any) (*http.Response, []byte) {
			t.Helper()
			req := d.request(method, path, body)
			req.Header.Del("Origin")
			for name, value := range map[string]string{"Sec-Fetch-Site": site, "Origin": origin} {
				if value != "" {
					req.Header.Set(name, value)
				}
			}
			return d.send(req)
		}
		for _, site := range []string{"", "none", "cross-site", "same-site", "same-origin"} {
			if res, body := from(http.MethodGet, "/pair", site, "", nil); res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
				t.Errorf("%s mode, the link opened from %q: %d %.80s", mode, site, res.StatusCode, body)
			}
		}
		claim := map[string]string{"code": s.pairingCode(), "label": "Paired"}
		for site, origin := range map[string]string{"cross-site": "https://evil.example", "same-site": "https://evil." + d.host, "": "null"} {
			if res, body := from(http.MethodPost, "/api/pair", site, origin, claim); res.StatusCode != http.StatusForbidden || len(res.Cookies()) > 0 {
				t.Errorf("%s mode, pairing from %s: %d %s, want 403 and no cookie", mode, origin, res.StatusCode, body)
			}
		}
		if res, body := from(http.MethodPost, "/api/pair", "same-origin", d.origin(), claim); res.StatusCode != http.StatusOK || len(res.Cookies()) != 1 {
			t.Errorf("%s mode, the pairing page: %d %s, want it to pair with the same code", mode, res.StatusCode, body)
		}
	}
}

// A refused Host is logged with the address the listener answers to, which
// tells how a front door that rewrites the Host is set up wrong: once a
// minute, with no more of the Host than a name may have, and from the
// connection's address, whatever the request's headers say.
func TestRefusedHostIsLoggedWithBothNames(t *testing.T) {
	const unlogged = " (refusals in the next minute go unlogged)"
	down := func(s *testServer) { s.cloudflared.setHost("") }
	for name, c := range map[string]struct {
		mode  string
		setUp func(*testServer)
		host  string
		want  string
	}{
		"a front door that rewrites the Host": {"url", nil, "127.0.0.1:7532",
			`remote listener: refused a request for "127.0.0.1:7532" from 127.0.0.1: it answers to "spiffa.example.test" only` + unlogged},
		"an address of the quick tunnel's before": {"quick-tunnel", nil, "old.trycloudflare.com",
			`remote listener: refused a request for "old.trycloudflare.com" from 127.0.0.1: it answers to "` + tunnelHost + `" only` + unlogged},
		"before cloudflared names the tunnel": {"quick-tunnel", down, tunnelHost,
			`remote listener: refused a request for "` + tunnelHost + `" from 127.0.0.1: the quick tunnel's address is not known yet` + unlogged},
		"a very long Host": {"url", nil, strings.Repeat("x", 5000),
			`remote listener: refused a request for "` + strings.Repeat("x", 300) + `" from 127.0.0.1: it answers to "spiffa.example.test" only` + unlogged},
	} {
		t.Run(name, func(t *testing.T) {
			s := newRemoteServer(t, remoteModes[c.mode])
			if c.setUp != nil {
				c.setUp(s)
			}
			d := s.device("203.0.113.7")
			d.host = c.host
			for range 2 {
				req := d.request(http.MethodGet, "/", nil)
				forge(req.Header, allForged, "203.0.113.7")
				if res, body := d.send(req); res.StatusCode != http.StatusForbidden || !jsonEqual(t, string(body), `{"error":"bad host"}`) {
					t.Errorf("Host %q: %d %s, want a 403 bad host", c.host, res.StatusCode, body)
				}
			}
			var lines []string
			for line := range strings.Lines(s.log.String()) {
				if _, said, ok := strings.Cut(line, "remote listener: "); ok {
					lines = append(lines, "remote listener: "+strings.TrimSuffix(said, "\n"))
				}
			}
			if !slices.Equal(lines, []string{c.want}) {
				t.Errorf("two refusals logged %q, want %q once", lines, c.want)
			}
		})
	}
}

// What a visitor sends cannot forge or flood the log: a failure's line
// quotes the request's path and cuts it, and a request whose client went
// away, which fails at any visitor's will, is no failure of the server's.
func TestAVisitorCannotForgeOrFloodTheLog(t *testing.T) {
	s := newRemoteServer(t, remoteModes["url"])
	visit := func(ctx context.Context, path string) int {
		req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
		req.URL.Path = path
		req.Host = "spiffa.example.test"
		req.AddCookie(&http.Cookie{Name: "__Host-spiffa", Value: "made-up"})
		res := httptest.NewRecorder()
		s.srv.door.ServeHTTP(res, req)
		return res.Code
	}
	gone, leave := context.WithCancel(t.Context())
	leave()
	for range 20 {
		visit(gone, "/api/y\nFORGED")
	}
	if logged := s.log.String(); logged != "" {
		t.Errorf("a client that went away logged %q", logged)
	}

	s.st.Close() // every read fails
	for _, path := range []string{"/api/y\nFORGED", "/api/" + strings.Repeat("x", 900_000)} {
		before := len(s.log.String())
		if status := visit(t.Context(), path); status != http.StatusInternalServerError {
			t.Fatalf("with a closed database: %d, want 500", status)
		}
		logged := s.log.String()[before:]
		if strings.Count(logged, "\n") != 1 || len(logged) > 600 || !strings.Contains(logged, `GET "/api/`) || !strings.Contains(logged, "closed") {
			t.Errorf("a failure on a path of %d bytes logged %d bytes: %.700q", len(path), len(logged), logged)
		}
	}
}

// In url and direct mode the address is the settings': nothing asks
// cloudflared for one, not even a request for another Host.
func TestFixedModesNeverReadCloudflared(t *testing.T) {
	for _, mode := range []string{"url", "direct"} {
		t.Run(mode, func(t *testing.T) {
			s := newRemoteServer(t, remoteModes[mode])
			s.serve(true)
			paired := s.device("203.0.113.7")
			paired.pair("Paired") // a link made locally, and the pairing
			paired.json(http.MethodGet, "/api/assets", nil, http.StatusOK, nil)
			stale := *paired
			stale.host = tunnelHost
			if msg := stale.errorOf(http.MethodGet, "/api/assets", nil, http.StatusForbidden); msg != "bad host" {
				t.Errorf("the quick tunnel's Host in %s mode: %q, want bad host", mode, msg)
			}
			var l api.LinkAnswer
			s.json(http.MethodGet, "/api/link", nil, http.StatusOK, &l)
			if want := "https://" + s.cfg.Remote.Host + "/projects"; l.Remote != want {
				t.Errorf("the remote link %q, want %q", l.Remote, want)
			}
			if n := s.cloudflared.reads.Load(); n != 0 {
				t.Errorf("%s mode read cloudflared %d times, want none", mode, n)
			}
		})
	}
}

// Where the settings give the address, the devices paired at any other are
// revoked once as the server starts, before the remote listener serves; the
// ones paired at it stay.
func TestFixedModeRevokesOtherAddressesAtStart(t *testing.T) {
	s := newRemoteServer(t, remoteModes["url"])
	old, kept := s.pairedAt("old.trycloudflare.com", "Old"), s.pairedAt("spiffa.example.test", "Kept")
	s.serve(true)
	if got, want := s.revokedDevices(), map[string]bool{"Old": true, "Kept": false}; !maps.Equal(got, want) {
		t.Errorf("devices revoked as the listener serves: %v, want %v", got, want)
	}
	if msg := old.errorOf(http.MethodGet, "/api/assets", nil, http.StatusUnauthorized); msg != notPaired {
		t.Errorf("the device of the old address: %q, want %q", msg, notPaired)
	}
	kept.json(http.MethodGet, "/api/assets", nil, http.StatusOK, nil)
	const line = "remote access is at spiffa.example.test: revoked 1 device paired at another address, which pairs again\n"
	if n := strings.Count(s.log.String(), line); n != 1 {
		t.Errorf("the log has %d lines %q, want 1:\n%s", n, line, s.log)
	}
}

// A revocation that fails as the server starts is tried again until it
// works, as Devices would list a device that no longer comes in, and whose
// address may come back; the tries end with the server.
func TestAFailedRevocationIsTriedAgain(t *testing.T) {
	s := newRemoteServer(t, remoteModes["url"])
	s.pairedAt("old.trycloudflare.com", "Old")
	s.srv.revokeEvery = 10 * time.Millisecond
	breakRevoking := func() (mend func()) {
		return derivetest.BreakWrites(t, s.cfg.Home, "devices", "UPDATE", "NEW.revoked IS NOT NULL")
	}
	mend := breakRevoking()
	const failed = "the devices paired at another address cannot be revoked"
	tries := func() int { return strings.Count(s.log.String(), failed) }
	stop := s.serve(true)
	eventually(t, "a second try", func() bool { return tries() >= 2 })
	if got := s.revokedDevices(); got["Old"] {
		t.Fatalf("the device is revoked while the database refuses it")
	}
	mend()
	eventually(t, "the device to be revoked", func() bool { return s.revokedDevices()["Old"] })
	const line = "remote access is at spiffa.example.test: revoked 1 device paired at another address"
	eventually(t, "the log to tell", func() bool { return strings.Contains(s.log.String(), line) })

	// it worked, so no more tries: a device paired elsewhere now stays
	s.pairedAt("old.trycloudflare.com", "Later")
	time.Sleep(50 * time.Millisecond)
	if s.revokedDevices()["Later"] {
		t.Errorf("the revocation ran again after it worked")
	}
	stop()

	// a server that stops meanwhile ends its tries
	breakRevoking()
	again, err := New(s.cfg, s.srv.svc, s.srv.hub, testPage)
	if err != nil {
		t.Fatal(err)
	}
	again.revokeEvery = 10 * time.Millisecond
	before := tries()
	s.srv = again
	stop = s.serve(false)
	eventually(t, "the next server's second try", func() bool { return tries() >= before+2 })
	stop()
	ended := tries()
	time.Sleep(50 * time.Millisecond)
	if n := tries(); n != ended {
		t.Errorf("%d tries after the server stopped", n-ended)
	}
}

// Off mode revokes nobody and asks cloudflared nothing, so turning remote
// access off, or an update that starts with it off, costs no pairing; the
// remote handler lets nobody in meanwhile, a paired device neither.
func TestOffModeRevokesNothing(t *testing.T) {
	s := newRemoteServer(t, config.Remote{Mode: config.RemoteOff})
	paired := s.pairedAt("abc-def.trycloudflare.com", "Paired")
	s.serve(false)
	time.Sleep(200 * time.Millisecond)
	if got, want := s.revokedDevices(), map[string]bool{"Paired": false}; !maps.Equal(got, want) {
		t.Errorf("devices revoked in off mode: %v, want %v", got, want)
	}
	for _, host := range []string{"abc-def.trycloudflare.com", tunnelHost} {
		paired.host = host
		if msg := paired.errorOf(http.MethodGet, "/api/assets", nil, http.StatusForbidden); msg != "bad host" {
			t.Errorf("a paired device at %s in off mode: %q, want bad host", host, msg)
		}
	}
	if n := s.cloudflared.reads.Load(); n != 0 {
		t.Errorf("off mode read cloudflared %d times, want none", n)
	}
}

// A request through the tunnel must name the tunnel's current address; a
// flood of other hosts makes at most one read of it in 5 seconds.
func TestQuickTunnelRefusesStaleHost(t *testing.T) {
	s := newTestServer(t)
	paired := s.device("203.0.113.7")
	// the first request reads the tunnel's address
	if res, body := paired.do(http.MethodGet, "/", nil); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("the current address: %d %s, want the pairing page", res.StatusCode, body)
	}
	paired.pair("Paired")
	for _, host := range []string{"old-address.trycloudflare.com", "127.0.0.1:7730", "evil.example"} {
		stale := *paired
		stale.host = host
		for range 10 {
			if msg := stale.errorOf(http.MethodGet, "/api/assets", nil, http.StatusForbidden); msg != "bad host" {
				t.Fatalf("Host %s with a paired cookie: %q, want bad host", host, msg)
			}
		}
	}
	if n := s.cloudflared.reads.Load(); n != 1 {
		t.Errorf("the tunnel's address was read %d times, want 1: at most once in 5 seconds", n)
	}
	paired.json(http.MethodGet, "/api/assets", nil, http.StatusOK, nil)

	// while cloudflared is down, no address is the tunnel's
	down := newTestServer(t)
	down.cloudflared.setHost("")
	if msg := down.device("203.0.113.7").errorOf(http.MethodGet, "/pair", nil, http.StatusForbidden); msg != "bad host" {
		t.Errorf("with cloudflared down: %q, want bad host", msg)
	}
}

// Once the tunnel's address is known, a request that names another, after
// the 5 seconds, reads it again: a tunnel that moved is followed with one
// read, and its old address is refused.
func TestQuickTunnelFollowsAMovedTunnel(t *testing.T) {
	s := newTestServer(t)
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	if got := s.watcher().Host(); got != tunnelHost {
		t.Fatalf("the tunnel's address after pairing: %q", got)
	}
	s.watcher().SetRefreshGap(0) // the 5 seconds have passed
	const moved = "moved-spiffa.trycloudflare.com"
	s.cloudflared.setHost(moved)
	reads := s.cloudflared.reads.Load()
	there := s.device("203.0.113.7")
	there.host = moved
	if res, body := there.do(http.MethodGet, "/pair", nil); res.StatusCode != http.StatusOK {
		t.Fatalf("the moved tunnel's address: %d %s, want the pairing screen", res.StatusCode, body)
	}
	if n := s.cloudflared.reads.Load() - reads; n != 1 {
		t.Errorf("following the moved tunnel read its address %d times, want 1", n)
	}
	if res, body := there.do(http.MethodGet, "/pair", nil); res.StatusCode != http.StatusOK || s.cloudflared.reads.Load()-reads != 1 {
		t.Errorf("the moved tunnel's address again: %d %s after %d reads, want no read", res.StatusCode, body, s.cloudflared.reads.Load()-reads)
	}
	if msg := paired.errorOf(http.MethodGet, "/api/assets", nil, http.StatusForbidden); msg != "bad host" {
		t.Errorf("the old address with a paired cookie: %q, want bad host", msg)
	}
}

// A read of cloudflared's metrics that fails keeps the address last learnt
// for the Host check, so a paired device goes on while cloudflared is busy:
// its request came through cloudflared, so the tunnel is up. Health reports
// the tunnel down meanwhile, and a read that names another address moves it.
func TestQuickTunnelKeepsItsAddressThroughAFailedRead(t *testing.T) {
	s := newTestServer(t)
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	s.watcher().SetRefreshGap(0)
	s.cloudflared.setHost("")
	s.watcher().Refresh(t.Context())
	paired.json(http.MethodGet, "/api/assets", nil, http.StatusOK, nil)
	paired.json(http.MethodPut, "/api/drafts/general", map[string]any{"body": "still here"}, http.StatusOK, nil)
	var h api.Health
	s.json(http.MethodGet, "/api/health", nil, http.StatusOK, &h)
	if h.Remote.Host != "" || h.Remote.Why != "the quick tunnel is not running or restarting" {
		t.Errorf("health while cloudflared fails its reads: %+v, want no host and why", h.Remote)
	}
	s.cloudflared.setHost("moved-spiffa.trycloudflare.com")
	s.watcher().Refresh(t.Context())
	if msg := paired.errorOf(http.MethodGet, "/api/assets", nil, http.StatusForbidden); msg != "bad host" {
		t.Errorf("the old address once a read names another: %q, want bad host", msg)
	}
}

// An agent's token never works on the remote listener, in any mode, not even
// with a paired cookie.
func TestRemoteRefusesBearerInEveryMode(t *testing.T) {
	for name, r := range remoteModes {
		t.Run(name, func(t *testing.T) {
			s := newRemoteServer(t, r)
			paired := s.device("203.0.113.7")
			paired.pair("Paired")
			agent := s.agent("claude-code")
			for _, auth := range []string{"Bearer " + agent.token, "Bearer nope", "Basic b3duZXI6"} {
				for _, c := range []struct {
					method, path string
					body         any
				}{
					{http.MethodGet, "/api/assets", nil},
					{http.MethodPost, "/api/assets", map[string]any{"slug": "char-06", "kind": "image", "name": "Hero 06"}},
					{http.MethodGet, "/pair", nil},
					{http.MethodPost, "/api/pair", map[string]any{"code": "x"}},
				} {
					req := paired.request(c.method, c.path, c.body)
					req.Header.Set("Authorization", auth)
					res, body := paired.send(req)
					if res.StatusCode != http.StatusForbidden || !jsonEqual(t, string(body), `{"error":"agents use the local address"}`) {
						t.Errorf("%s %s with %q: %d %s", c.method, c.path, auth, res.StatusCode, body)
					}
				}
			}
			var list []api.AssetSummary
			s.json(http.MethodGet, "/api/assets", nil, http.StatusOK, &list)
			if len(list) != 0 {
				t.Errorf("a refused request made %+v", list)
			}
			// the same device without the header goes on
			paired.json(http.MethodGet, "/api/assets", nil, http.StatusOK, nil)
		})
	}
}

// Without a paired device's cookie, pages lead to the pairing screen and
// the API answers 401; the pairing screen and the files it loads need none.
func TestQuickTunnelNoCookieRedirectsToPair(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	stranger := s.device("203.0.113.9")
	unknown := s.device("203.0.113.10")
	unknown.cookie = "not-a-paired-device"
	for name, d := range map[string]*device{"no cookie": stranger, "an unknown cookie": unknown} {
		for _, path := range []string{"/", "/a/char-06", "/nope"} {
			res, body := d.do(http.MethodGet, path, nil)
			if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/pair" {
				t.Errorf("%s: GET %s = %d %s, want a 303 to /pair", name, path, res.StatusCode, body)
			}
		}
		for _, path := range []string{"/api/assets", "/api/assets/char-06", "/api/assets/char-06/-/threads", "/api/health", "/api/events", "/api/ws"} {
			if msg := d.errorOf(http.MethodGet, path, nil, http.StatusUnauthorized); msg != notPaired {
				t.Errorf("%s: GET %s: %q", name, path, msg)
			}
		}
		if msg := d.errorOf(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "x"}, http.StatusUnauthorized); msg != notPaired {
			t.Errorf("%s: a new thread: %q", name, msg)
		}
		if _, err := d.tryWS("", "https://"+tunnelHost); !isStatus(err, http.StatusUnauthorized) {
			t.Errorf("%s: a socket: %v, want 401", name, err)
		}

		res, body := d.do(http.MethodGet, "/pair", nil)
		if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "<title>Spiffa</title>") {
			t.Errorf("%s: the pairing screen: %d %s", name, res.StatusCode, body)
		}
		for _, path := range []string{"/dist/app.js", "/manifest.webmanifest", "/sw.js", "/icons/icon-192.png"} {
			if res, body := d.do(http.MethodGet, path, nil); res.StatusCode != http.StatusOK {
				t.Errorf("%s: GET %s = %d %s, want the page's file", name, path, res.StatusCode, body)
			}
		}
	}
	if threads := s.threads("char-06"); len(threads) != 0 {
		t.Errorf("a refused request made %+v", threads)
	}
}

// A pairing link is the tunnel's address and a 128-bit code in its
// fragment, which works once and for 10 minutes and sets the device's
// cookie.
func TestPairingCodeSingleUseAndExpires(t *testing.T) {
	s := newTestServer(t)
	var p api.Pairing
	s.json(http.MethodPost, "/api/pairing", nil, http.StatusCreated, &p)
	u, err := url.Parse(p.URL)
	if err != nil || u.Scheme != "https" || u.Host != tunnelHost || u.Path != "/pair" || u.RawQuery != "" {
		t.Fatalf("the pairing link %s: want https://%s/pair#<code>", p.URL, tunnelHost)
	}
	code := u.Fragment
	if raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(code); err != nil || len(raw) != 16 {
		t.Fatalf("the code %q: want 128 bits in base32 without padding", code)
	}
	if at, err := time.Parse(store.TimeFormat, p.Expires); err != nil || time.Until(at) < 9*time.Minute || time.Until(at) > 10*time.Minute {
		t.Errorf("the link expires at %q, want in 10 minutes", p.Expires)
	}

	paired := s.device("203.0.113.7")
	res, body := paired.claim(code, "Alex's tablet")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("pairing: %d %s", res.StatusCode, body)
	}
	set := res.Header.Values("Set-Cookie")
	if len(set) != 1 {
		t.Fatalf("Set-Cookie %v, want one cookie", set)
	}
	attrs := strings.Split(set[0], "; ")
	name, value, _ := strings.Cut(attrs[0], "=")
	if name != "__Host-spiffa" || len(value) < 40 {
		t.Fatalf("the cookie %s, want __Host-spiffa and a long random value", set[0])
	}
	for _, want := range []string{"Path=/", "Secure", "HttpOnly", "SameSite=Lax", "Max-Age=34560000"} {
		if !strings.Contains("; "+strings.Join(attrs[1:], "; ")+"; ", "; "+want+"; ") {
			t.Errorf("the cookie %s lacks %s", set[0], want)
		}
	}
	if strings.Contains(set[0], "Domain=") {
		t.Errorf("the cookie %s names a domain, which a __Host- cookie may not", set[0])
	}
	paired.cookie = value
	paired.json(http.MethodGet, "/api/assets", nil, http.StatusOK, nil)
	if res, _ := paired.do(http.MethodGet, "/", nil); res.StatusCode != http.StatusOK {
		t.Errorf("the page for a paired device: %d", res.StatusCode)
	}

	const refused = "the pairing link is used, out of date or wrong: make a new one on the local machine"
	tablet := s.device("203.0.113.8")
	if res, body := tablet.claim(code, "Tablet"); res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), refused) || len(res.Cookies()) != 0 {
		t.Errorf("the code again: %d %s %v", res.StatusCode, body, res.Cookies())
	}
	var expired string
	err = s.st.Write(t.Context(), func(tx *store.Tx) error {
		var err error
		expired, err = tx.NewPairingCode(store.OwnerID, -time.Second)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if msg := tablet.errorOf(http.MethodPost, "/api/pair", map[string]string{"code": expired, "label": "Tablet"}, http.StatusForbidden); msg != refused {
		t.Errorf("an expired code: %q", msg)
	}
	if msg := tablet.errorOf(http.MethodPost, "/api/pair", map[string]string{"code": code, "label": strings.Repeat("x", 101)}, http.StatusBadRequest); msg != "label: at most 100 characters" {
		t.Errorf("a long label: %q", msg)
	}

	var devices []api.Device
	s.json(http.MethodGet, "/api/devices", nil, http.StatusOK, &devices)
	if len(devices) != 1 {
		t.Fatalf("devices %+v, want the paired device", devices)
	}
	if d := devices[0]; d.ID == "" || d.Label != "Alex's tablet" || d.UserAgent == "" || d.Created == "" || d.LastSeen == "" || d.LastIP != "203.0.113.7" || d.Revoked != "" {
		t.Errorf("the paired device %+v", d)
	}
}

// A device works only at the quick tunnel's address it paired on. Once a
// read finds the tunnel at a new address, every device paired at another is
// revoked, which the log tells once with their count, and its sockets close:
// the Devices list never shows a dead device as working. Its cookie, copied
// to the new address, is a 401; a device pairs again there.
func TestMovedTunnelRevokesTheDevicesOfOtherAddresses(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	paired, tablet := s.device("203.0.113.7"), s.device("203.0.113.8")
	paired.pair("Paired")
	tablet.pair("Tablet")
	socket, err := paired.tryWS("?asset=char-06", "https://"+tunnelHost)
	if err != nil {
		t.Fatal(err)
	}

	s.watcher().SetRefreshGap(0) // the 5 seconds have passed
	const moved = "moved-spiffa.trycloudflare.com"
	s.cloudflared.setHost(moved)
	leaked := *paired
	leaked.host = moved
	if msg := leaked.errorOf(http.MethodGet, "/api/assets", nil, http.StatusUnauthorized); msg != notPaired {
		t.Errorf("the paired device's cookie at the new address: %q, want %q", msg, notPaired)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hang)
	defer cancel()
	if _, _, err := socket.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Errorf("the old address's socket: %v, want 1008", err)
	}
	again := s.device("203.0.113.7")
	again.host = moved
	again.pair("Paired again")
	again.json(http.MethodGet, "/api/assets", nil, http.StatusOK, nil)

	var devices []api.Device
	s.json(http.MethodGet, "/api/devices", nil, http.StatusOK, &devices)
	revoked := map[string]bool{}
	for _, d := range devices {
		revoked[d.Label] = d.Revoked != ""
	}
	if want := map[string]bool{"Paired": true, "Tablet": true, "Paired again": false}; !maps.Equal(revoked, want) {
		t.Errorf("devices revoked after the move: %v, want %v", revoked, want)
	}
	const line = "revoked 2 devices paired at another address"
	if n := strings.Count(s.log.String(), line); n != 1 {
		t.Errorf("the log has %d lines with %q, want 1:\n%s", n, line, s.log)
	}
}

// A revoked device's sockets close with 1008 at once, and its next request
// is a 401; the other devices go on.
func TestRevokedDeviceRefused(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	paired, tablet := s.device("203.0.113.7"), s.device("203.0.113.8")
	paired.pair("Paired")
	tablet.pair("Tablet")
	pairedSocket, err := paired.tryWS("?asset=char-06", "https://"+tunnelHost)
	if err != nil {
		t.Fatal(err)
	}
	tabletSocket, err := tablet.tryWS("?asset=char-06", "https://"+tunnelHost)
	if err != nil {
		t.Fatal(err)
	}

	id := s.deviceID("Paired")
	s.json(http.MethodDelete, "/api/devices/"+id, nil, http.StatusOK, nil)
	ctx, cancel := context.WithTimeout(t.Context(), hang)
	defer cancel()
	if _, _, err := pairedSocket.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Errorf("the revoked device's socket: %v, want 1008", err)
	}
	if msg := paired.errorOf(http.MethodGet, "/api/assets", nil, http.StatusUnauthorized); msg != notPaired {
		t.Errorf("the revoked device's next request: %q", msg)
	}
	if res, _ := paired.do(http.MethodGet, "/a/char-06", nil); res.StatusCode != http.StatusSeeOther {
		t.Errorf("the revoked device's page: %d, want a 303 to /pair", res.StatusCode)
	}
	if _, err := paired.tryWS("", "https://"+tunnelHost); !isStatus(err, http.StatusUnauthorized) {
		t.Errorf("the revoked device's new socket: %v, want 401", err)
	}

	tablet.json(http.MethodGet, "/api/assets", nil, http.StatusOK, nil)
	th := s.newThread("char-06", map[string]any{"body": "still there?"})
	if e := readEvent(t, tabletSocket); e.Thread != th.ID {
		t.Errorf("the other device's socket got %+v, want the new thread", e)
	}

	var devices []api.Device
	s.json(http.MethodGet, "/api/devices", nil, http.StatusOK, &devices)
	for _, d := range devices {
		if (d.Revoked != "") != (d.ID == id) {
			t.Errorf("device %+v after revoking %s", d, id)
		}
	}
	// revoking again changes nothing; an unknown device is not there
	s.json(http.MethodDelete, "/api/devices/"+id, nil, http.StatusOK, nil)
	if msg := s.errorOf(http.MethodDelete, "/api/devices/nope", nil, http.StatusNotFound); msg != "no device nope" {
		t.Errorf("revoking an unknown device: %q", msg)
	}
}

// The headers a visitor may forge to name an address of its choice, by
// their bit in forge.
const (
	forgedCf = 1 << iota
	forgedXFF
	forgedForwarded
	allForged = forgedCf | forgedXFF | forgedForwarded
)

// forge sets the headers in which to ip, each as its kind writes one, and
// always others that programs take an address from.
func forge(h http.Header, which int, ip string) {
	h.Set("X-Real-Ip", ip)
	h.Set("True-Client-Ip", ip)
	h.Set("X-Client-Ip", ip)
	if which&forgedCf != 0 {
		h.Set("Cf-Connecting-Ip", ip)
	}
	if which&forgedXFF != 0 {
		h.Set("X-Forwarded-For", ip)
	}
	if which&forgedForwarded != 0 {
		h.Set("Forwarded", "for="+ip+";host=evil.example;proto=https")
	}
}

// A visitor's address is taken from a header only in a mode whose front
// door sets that header, and only from a loopback connection, which a front
// door on this machine makes; else it is the connection's. Every mode is
// tried with every mix of the forged headers, from loopback and from beyond.
func TestClientAddressPerMode(t *testing.T) {
	const forged = "203.0.113.7"
	believes := map[config.RemoteMode]int{config.RemoteQuickTunnel: forgedCf, config.RemoteURL: forgedXFF, config.RemoteDirect: 0, config.RemoteOff: 0, "": 0}
	for mode, header := range believes {
		s := &Server{}
		s.now.Store(&access{s: s, cfg: config.Config{Remote: config.Remote{Mode: mode}}})
		for peer, loopback := range map[string]bool{"127.0.0.1": true, "127.0.0.9": true, "::1": true, "192.0.2.30": false, "2001:db8::30": false} {
			for which := range allForged + 1 {
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.RemoteAddr = net.JoinHostPort(peer, "50000")
				forge(req.Header, which, forged)
				want := peer
				if loopback && which&header != 0 {
					want = forged
				}
				if got := s.clientIP(req); got != want {
					t.Errorf("%q mode, a connection from %s with the headers %03b: %s, want %s", mode, peer, which, got, want)
				}
			}
		}
	}
}

// The header a mode believes is read as its front door writes it: a reverse
// proxy adds the address it saw at the end of X-Forwarded-For, after
// whatever the visitor sent, and Cloudflare sends one Cf-Connecting-Ip. A
// value that is no one IP address leaves the connection's.
func TestClientAddressFromAFrontDoor(t *testing.T) {
	for _, c := range []struct {
		mode  config.RemoteMode
		name  string
		lines []string
		want  string
	}{
		{config.RemoteQuickTunnel, "Cf-Connecting-Ip", []string{"203.0.113.7"}, "203.0.113.7"},
		{config.RemoteQuickTunnel, "Cf-Connecting-Ip", []string{"2001:DB8:0::7"}, "2001:db8::7"},
		{config.RemoteQuickTunnel, "Cf-Connecting-Ip", []string{"::ffff:203.0.113.7"}, "203.0.113.7"},
		{config.RemoteQuickTunnel, "Cf-Connecting-Ip", []string{"203.0.113.7", "203.0.113.8"}, "127.0.0.1"},
		{config.RemoteQuickTunnel, "Cf-Connecting-Ip", []string{"203.0.113.7, 203.0.113.8"}, "127.0.0.1"},
		{config.RemoteQuickTunnel, "Cf-Connecting-Ip", []string{"nonsense"}, "127.0.0.1"},
		{config.RemoteQuickTunnel, "Cf-Connecting-Ip", []string{""}, "127.0.0.1"},
		{config.RemoteURL, "X-Forwarded-For", []string{"198.51.100.1, 203.0.113.7"}, "203.0.113.7"},
		{config.RemoteURL, "X-Forwarded-For", []string{"198.51.100.1", "198.51.100.2,203.0.113.7 "}, "203.0.113.7"},
		{config.RemoteURL, "X-Forwarded-For", []string{"203.0.113.7", "nonsense"}, "127.0.0.1"},
		{config.RemoteURL, "X-Forwarded-For", []string{"203.0.113.7,"}, "127.0.0.1"},
		{config.RemoteURL, "X-Forwarded-For", []string{"203.0.113.7", ""}, "127.0.0.1"},
		{config.RemoteURL, "X-Forwarded-For", []string{"fe80::1%eth0"}, "127.0.0.1"},
		{config.RemoteURL, "X-Forwarded-For", []string{"[2001:db8::7]:443"}, "127.0.0.1"},
	} {
		s := &Server{}
		s.now.Store(&access{s: s, cfg: config.Config{Remote: config.Remote{Mode: c.mode}}})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "127.0.0.1:50000"
		req.Header[c.name] = c.lines
		if got := s.clientIP(req); got != c.want {
			t.Errorf("%s mode, %s %q: %s, want %s", c.mode, c.name, c.lines, got, c.want)
		}
	}
}

// Whatever a visitor forges, in no mode does it get more pairing attempts
// than its 10 a minute: not with another address in every header a mode
// does not believe, nor ahead of the address its reverse proxy adds.
func TestForgedAddressesGetNoMoreAttempts(t *testing.T) {
	const code = "AAAAAAAAAAAAAAAAAAAAAAAAAA"
	directServer, trusting, origin := newDirectServer(t)
	for mode, c := range map[string]struct {
		s      *testServer
		forged int // what the front door lets through: cloudflared sets its header itself
		send   func(d *device, req *http.Request) (*http.Response, []byte)
	}{
		"quick-tunnel": {newTestServer(t), forgedXFF | forgedForwarded, (*device).send},
		"url":          {newRemoteServer(t, remoteModes["url"]), allForged, (*device).send},
		"direct": {directServer, allForged, func(_ *device, req *http.Request) (*http.Response, []byte) {
			u, err := url.Parse(origin + req.URL.Path)
			if err != nil {
				t.Fatal(err)
			}
			req.URL = u
			return sendWith(t, trusting, req)
		}},
	} {
		t.Run(mode, func(t *testing.T) {
			guesser := c.s.device("203.0.113.66")
			for i := range 12 {
				req := newRequest(t, http.MethodPost, c.s.remote.URL+"/api/pair", map[string]string{"code": code, "label": "x"})
				req.Host = guesser.host
				req.Header.Set("Origin", guesser.origin())
				req.Header.Set("X-Spiffa", "1")
				forge(req.Header, c.forged, "198.51.100."+strconv.Itoa(i+1))
				guesser.passOn(req.Header)
				want := http.StatusForbidden
				if i >= 10 {
					want = http.StatusTooManyRequests
				}
				if res, body := c.send(guesser, req); res.StatusCode != want {
					t.Fatalf("attempt %d: %d %s, want %d", i+1, res.StatusCode, body, want)
				}
			}
		})
	}
}

// Devices lists the address a device really came from, in direct mode the
// connection's, whatever its headers say.
func TestDirectDevicesListTheirRealAddress(t *testing.T) {
	s, client, origin := newDirectServer(t)
	req := newRequest(t, http.MethodGet, origin+"/api/assets", nil)
	req.AddCookie(s.pairOver(client, origin))
	forge(req.Header, allForged, "203.0.113.8")
	if res, body := sendWith(t, client, req); res.StatusCode != http.StatusOK {
		t.Fatalf("a paired device: %d %s", res.StatusCode, body)
	}
	var devices []api.Device
	s.json(http.MethodGet, "/api/devices", nil, http.StatusOK, &devices)
	if len(devices) != 1 || devices[0].LastIP != "127.0.0.1" {
		t.Errorf("devices %+v, want one last seen from 127.0.0.1", devices)
	}
}

// A device unseen for 60 days is refused as one that never paired, and the
// collection that revokes it closes a socket it still has open, as a revoke
// does; the others go on.
func TestUnseenDeviceIsRefusedAndItsSocketCloses(t *testing.T) {
	s := newTestServer(t)
	unseen, seen := s.device("203.0.113.7"), s.device("203.0.113.8")
	unseen.pair("Unseen")
	seen.pair("Seen")
	socket, err := unseen.tryWS("", unseen.origin())
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(s.cfg.Home, "spiffa.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), "UPDATE devices SET last_seen = ? WHERE label = 'Unseen'",
		time.Now().Add(-61*24*time.Hour).UTC().Format(store.TimeFormat)); err != nil {
		t.Fatal(err)
	}
	if msg := unseen.errorOf(http.MethodGet, "/api/assets", nil, http.StatusUnauthorized); msg != notPaired {
		t.Errorf("the unseen device: %q, want %q", msg, notPaired)
	}
	var r api.GCReport
	s.json(http.MethodPost, "/api/gc", map[string]bool{"dryRun": false}, http.StatusOK, &r)
	if r.Devices != 1 {
		t.Errorf("the collection revoked %d devices, want 1", r.Devices)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hang)
	defer cancel()
	if _, _, err := socket.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Errorf("the unseen device's socket: %v, want 1008", err)
	}
	if got, want := s.revokedDevices(), map[string]bool{"Unseen": true, "Seen": false}; !maps.Equal(got, want) {
		t.Errorf("revoked %v, want %v", got, want)
	}
	seen.json(http.MethodGet, "/api/assets", nil, http.StatusOK, nil)
}

// A visitor may try 10 wrong codes a minute, and more come back with one a
// minute; the right code always works, its 11th attempt too.
func TestPairingRateLimited(t *testing.T) {
	s := newTestServer(t)
	code := s.pairingCode()
	guesser := s.device("203.0.113.66")
	for i := range 10 {
		if res, body := guesser.claim("AAAAAAAAAAAAAAAAAAAAAAAAAA", "x"); res.StatusCode != http.StatusForbidden {
			t.Fatalf("attempt %d: %d %s, want 403", i+1, res.StatusCode, body)
		}
	}
	if msg := guesser.errorOf(http.MethodPost, "/api/pair", map[string]string{"code": "AAAAAAAAAAAAAAAAAAAAAAAAAA"}, http.StatusTooManyRequests); msg != "too many pairing attempts: wait a minute" {
		t.Errorf("the 11th wrong code: %q", msg)
	}
	if res, body := guesser.claim(code, "The owner's"); res.StatusCode != http.StatusOK {
		t.Errorf("the right code after it: %d %s", res.StatusCode, body)
	}
	// used, it is a wrong code like any other
	if msg := guesser.errorOf(http.MethodPost, "/api/pair", map[string]string{"code": code}, http.StatusTooManyRequests); msg != "too many pairing attempts: wait a minute" {
		t.Errorf("the code again: %q", msg)
	}
}

// Nobody keeps the owner's device from pairing: not with wrong codes from
// so many addresses that nobody has an attempt left, nor with so many
// visitors that no new one is tracked.
func TestTheRightCodePairsWhateverOthersTry(t *testing.T) {
	for name, exhaust := range map[string]func(a *attempts){
		"no attempt left for anyone": func(a *attempts) {
			a.all = rate.NewLimiter(rate.Every(time.Hour), 1)
			a.all.Allow()
		},
		"no visitor more is tracked": func(a *attempts) { a.maxVisitors = 0 },
	} {
		s := newTestServer(t)
		exhaust(s.srv.pairLimit)
		if res, body := s.device("203.0.113.66").claim("AAAAAAAAAAAAAAAAAAAAAAAAAA", "x"); res.StatusCode != http.StatusTooManyRequests {
			t.Errorf("%s: a wrong code: %d %s, want 429", name, res.StatusCode, body)
		}
		s.device("203.0.113.7").pair("The owner's")
		if n := len(s.revokedDevices()); n != 1 {
			t.Errorf("%s: %d devices, want the owner's", name, n)
		}
	}
}

// A code is short, so what comes to the pairing screen's route is, too: a
// longer body is refused before anything is looked up, and an expired code
// is a wrong one, which the limits are for.
func TestPairingTakesAShortBody(t *testing.T) {
	s := newTestServer(t)
	stranger := s.device("203.0.113.66")
	long := map[string]string{"code": s.pairingCode(), "label": strings.Repeat("x", 5000)}
	if msg := stranger.errorOf(http.MethodPost, "/api/pair", long, http.StatusRequestEntityTooLarge); msg != "body too large" {
		t.Errorf("a long body: %q", msg)
	}
	var expired string
	err := s.st.Write(t.Context(), func(tx *store.Tx) error {
		var err error
		expired, err = tx.NewPairingCode(store.OwnerID, -time.Second)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 11 {
		want := http.StatusForbidden
		if i == 10 {
			want = http.StatusTooManyRequests
		}
		if res, body := stranger.claim(expired, "x"); res.StatusCode != want {
			t.Fatalf("attempt %d with an expired code: %d %s, want %d", i+1, res.StatusCode, body, want)
		}
	}
}

// Without Cf-Connecting-Ip, a visitor is its connection's address, whatever
// port it comes from.
func TestPairingRateLimitedByConnection(t *testing.T) {
	s := newTestServer(t)
	stranger := s.device("")
	for i := range 11 {
		req := stranger.request(http.MethodPost, "/api/pair", map[string]string{"code": "AAAAAAAAAAAAAAAAAAAAAAAAAA"})
		req.Close = true // a connection of its own, from another port
		want := http.StatusForbidden
		if i == 10 {
			want = http.StatusTooManyRequests
		}
		if res, body := stranger.send(req); res.StatusCode != want {
			t.Fatalf("attempt %d without Cf-Connecting-Ip: %d %s, want %d", i+1, res.StatusCode, body, want)
		}
	}
	s.device("203.0.113.67").pair("Paired")
}

// An IPv6 visitor has a whole /64 of addresses, so it is counted by that.
func TestPairingLimitKeysIPv6By64(t *testing.T) {
	for ip, want := range map[string]string{
		"2001:db8::1": "2001:db8::/64", "2001:db8::ffff:1": "2001:db8::/64", "2001:db8:0:1::1": "2001:db8:0:1::/64", "fe80::1%eth0": "fe80::/64",
		"203.0.113.7": "203.0.113.7", "::ffff:203.0.113.7": "203.0.113.7", "@": "@",
	} {
		if got := visitorKey(ip); got != want {
			t.Errorf("visitorKey(%q) = %q, want %q", ip, got, want)
		}
	}
	s := newTestServer(t)
	for range 10 {
		if res, body := s.device("2001:db8::1").claim("AAAAAAAAAAAAAAAAAAAAAAAAAA", "x"); res.StatusCode != http.StatusForbidden {
			t.Fatalf("an attempt: %d %s, want 403", res.StatusCode, body)
		}
	}
	if res, _ := s.device("2001:db8::2").claim("AAAAAAAAAAAAAAAAAAAAAAAAAA", "x"); res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("another address of the same /64: %d, want 429", res.StatusCode)
	}
	s.device("2001:db8:0:1::1").pair("Another /64")
}

// All visitors together have 60 attempts at once and one back a second, so
// many addresses get no more; a visitor past its own limit takes none of
// them.
func TestPairingLimitHasACeilingForAll(t *testing.T) {
	a := newAttempts()
	now := time.Now()
	for i := range 100 {
		if got := a.allow("203.0.113.66", now); got != (i < 10) {
			t.Fatalf("attempt %d of one visitor: %t", i+1, got)
		}
	}
	for i := range 50 {
		if !a.allow("198.51.100."+strconv.Itoa(i), now) {
			t.Fatalf("attempt %d of all was refused", 10+i+1)
		}
	}
	if a.allow("203.0.113.67", now) {
		t.Errorf("a 61st attempt, of a new visitor, was let in")
	}
	if _, ok := a.by["203.0.113.67"]; ok {
		t.Errorf("a visitor whose attempt was refused is tracked")
	}
	if !a.allow("203.0.113.67", now.Add(time.Second)) || a.allow("203.0.113.68", now.Add(time.Second)) {
		t.Errorf("a second on: want one attempt back for all")
	}

	// as the pairing screen hears it
	s := newTestServer(t)
	for i := range 60 {
		if res, body := s.device("198.51.100."+strconv.Itoa(i)).claim("AAAAAAAAAAAAAAAAAAAAAAAAAA", "x"); res.StatusCode != http.StatusForbidden {
			t.Fatalf("attempt %d: %d %s, want 403", i+1, res.StatusCode, body)
		}
	}
	// one is back for each second they took
	var refused string
	for i := range 200 {
		if res, body := s.device("203.0.113."+strconv.Itoa(i)).claim("AAAAAAAAAAAAAAAAAAAAAAAAAA", "x"); res.StatusCode == http.StatusTooManyRequests {
			refused = string(body)
			break
		}
	}
	if !jsonEqual(t, refused, `{"error":"too many pairing attempts: wait a minute"}`) {
		t.Errorf("new visitors past 60 attempts heard %q", refused)
	}
}

// At most so many visitors are tracked, so that addresses cannot fill the
// memory: past it a new one is refused, and the known go on.
func TestPairingLimitCapsItsVisitors(t *testing.T) {
	a := newAttempts()
	if a.maxVisitors != 10000 {
		t.Errorf("%d visitors at most, want 10,000", a.maxVisitors)
	}
	a.maxVisitors = 3
	now := time.Now()
	for _, ip := range []string{"203.0.113.1", "203.0.113.2", "203.0.113.3"} {
		if !a.allow(ip, now) {
			t.Fatalf("%s was refused", ip)
		}
	}
	if a.allow("203.0.113.4", now) || len(a.by) != 3 {
		t.Errorf("a 4th visitor was let in; %d are tracked", len(a.by))
	}
	if !a.allow("203.0.113.1", now) {
		t.Errorf("a known visitor was refused")
	}
	// once the others' attempts are back, there is room
	if !a.allow("203.0.113.4", now.Add(2*time.Minute+time.Second)) {
		t.Errorf("a new visitor was refused with room again")
	}
}

// Refused pairing attempts are logged once a minute, with the visitor they
// are counted by.
func TestPairingLimitIsLogged(t *testing.T) {
	s := newTestServer(t)
	for range 15 {
		s.device("2001:db8::66").claim("AAAAAAAAAAAAAAAAAAAAAAAAAA", "x")
	}
	const line = "remote listener: too many pairing attempts from 2001:db8::/64\n"
	if logged := s.log.String(); strings.Count(logged, "too many pairing attempts") != 1 || !strings.Contains(logged, line) {
		t.Errorf("the log says %q, want %q once", logged, line)
	}
}

// A visitor never has more than 10 attempts in a minute: 10 at once, then
// one more each minute, so another 10 only after 10 minutes.
func TestPairLimitHoldsTenAMinute(t *testing.T) {
	a := newAttempts()
	start := time.Now()
	at := func(d time.Duration) time.Time { return start.Add(d) }
	for i := range 10 {
		if !a.allow("203.0.113.66", at(time.Duration(i)*time.Second)) {
			t.Fatalf("attempt %d refused", i+1)
		}
	}
	for _, d := range []time.Duration{10 * time.Second, 30 * time.Second, 59 * time.Second} {
		if a.allow("203.0.113.66", at(d)) {
			t.Fatalf("an 11th attempt %s after the first was let in", d)
		}
	}
	if !a.allow("203.0.113.67", at(59*time.Second)) {
		t.Errorf("another visitor was refused")
	}
	if !a.allow("203.0.113.66", at(61*time.Second)) || a.allow("203.0.113.66", at(62*time.Second)) {
		t.Errorf("a minute on: want one attempt back")
	}
	for i := range 9 {
		if !a.allow("203.0.113.66", at(time.Duration(i+2)*time.Minute+time.Second)) {
			t.Fatalf("the attempt back in minute %d was refused", i+2)
		}
	}
}

// A visitor whose 10 attempts are all back is forgotten; one that waits for
// some is kept.
func TestPairLimitForgetsIdleVisitors(t *testing.T) {
	a := newAttempts()
	start := time.Now()
	for range 10 {
		a.allow("203.0.113.66", start)
	}
	a.allow("203.0.113.67", start)
	a.allow("203.0.113.68", start.Add(9*time.Minute))
	if _, ok := a.by["203.0.113.67"]; ok {
		t.Errorf("a visitor with all its attempts back was kept")
	}
	if _, ok := a.by["203.0.113.66"]; !ok {
		t.Fatalf("a visitor still waiting for an attempt was forgotten")
	}
	a.allow("203.0.113.68", start.Add(10*time.Minute+time.Second))
	if _, ok := a.by["203.0.113.66"]; ok || len(a.by) != 1 {
		t.Errorf("after 10 minutes the visitors are %v, want only the one that just came", slices.Collect(maps.Keys(a.by)))
	}
}

// MCP, shutdown and the owner's device and token routes are not on the
// remote listener, for a paired device either.
func TestMCPNotRemotely(t *testing.T) {
	s := newTestServer(t)
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	stranger := s.device("203.0.113.8")
	for _, d := range []*device{paired, stranger} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			for _, path := range []string{"/mcp", "/mcp/", "/mcp/x"} {
				if res, body := d.do(method, path, "{}"); res.StatusCode != http.StatusNotFound {
					t.Errorf("%s %s (cookie %t): %d %s, want 404", method, path, d.cookie != "", res.StatusCode, body)
				}
			}
		}
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/api/shutdown"},
		{http.MethodPost, "/api/pairing"},
		{http.MethodGet, "/api/devices"},
		{http.MethodDelete, "/api/devices/" + s.deviceID("Paired")},
		{http.MethodGet, "/api/tokens"},
		{http.MethodPost, "/api/tokens"},
		{http.MethodDelete, "/api/tokens/x"},
		{http.MethodGet, "/devices"},
		{http.MethodGet, "/docs/remote-access"},
	} {
		if res, body := paired.do(c.method, c.path, map[string]string{"agent": "codex"}); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s: %d %s, want 404", c.method, c.path, res.StatusCode, body)
		}
	}
	// still running, and the device still paired
	s.json(http.MethodGet, "/api/health", nil, http.StatusOK, nil)
	paired.json(http.MethodGet, "/api/assets", nil, http.StatusOK, nil)
}

// A paired device publishes uploaded files; a path names a local file,
// which only a local request may.
func TestPublishPathRefusedRemotely(t *testing.T) {
	s := newTestServer(t)
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	path := filepath.Join(t.TempDir(), "image.png")
	if err := os.WriteFile(path, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := []map[string]string{{"path": path, "role": "image"}}
	if msg := paired.errorOf(http.MethodPost, "/api/assets/char-06/-/versions", map[string]any{"kind": "image", "files": files}, http.StatusForbidden); msg != "files are published by path only locally; upload them" {
		t.Errorf("a path remotely: %q", msg)
	}
	if msg := s.errorOf(http.MethodGet, "/api/assets/char-06", nil, http.StatusNotFound); msg != "no asset char-06" {
		t.Errorf("the refused publish left an asset: %q", msg)
	}
	var b api.Blob
	paired.json(http.MethodPost, "/api/blobs?name=image.png", "png", http.StatusCreated, &b)
	files = []map[string]string{{"hash": b.Hash, "role": "image", "name": "image.png"}}
	paired.json(http.MethodPost, "/api/assets/char-06/-/versions", map[string]any{"kind": "image", "files": files}, http.StatusCreated, nil)
}

// Where the tunnel at cloudflared's metrics is another Spiffa's, as of two
// homes with one SPIFFA_TUNNEL_METRICS, its address is not this one's: no link
// nor pairing link names it, every answer says why, and the devices paired at
// this one's address stay so.
func TestAnotherHomesTunnelIsNotThisOnes(t *testing.T) {
	s := newTestServer(t)
	s.cloudflared.setHost("others.trycloudflare.com")
	s.cloudflared.setService("http://127.0.0.1:7599")
	s.pairedAt(tunnelHost, "Paired")
	want := "another tunnel answers at " + s.cfg.Remote.Metrics + ", where Spiffa's is to tell its address, and leads to http://127.0.0.1:7599: " +
		"stop it, or give this Spiffa another SPIFFA_TUNNEL_METRICS in spiffa.env"
	if msg := s.errorOf(http.MethodPost, "/api/pairing", nil, http.StatusConflict); msg != want {
		t.Errorf("a pairing link: %q, want %q", msg, want)
	}
	var l api.LinkAnswer
	if s.json(http.MethodGet, "/api/link", nil, http.StatusOK, &l); l.Remote != "" || l.State != "down" || l.Why != want {
		t.Errorf("a link: %+v, want none, as %q", l, want)
	}
	s.srv.access().down.Store(nil) // the listener is up as far as health goes
	var h api.Health
	if s.json(http.MethodGet, "/api/health", nil, http.StatusOK, &h); h.Remote.Host != "" || h.Remote.Why != want {
		t.Errorf("health: %+v, want no address, as %q", h.Remote, want)
	}
	if revoked := s.revokedDevices(); revoked["Paired"] {
		t.Error("another's address revoked the device paired at this one's")
	}
}

// Without a remote address there is no pairing link to make.
func TestPairingNeedsARemoteAddress(t *testing.T) {
	s := newTestServer(t)
	s.cloudflared.setHost("")
	if msg := s.errorOf(http.MethodPost, "/api/pairing", nil, http.StatusConflict); msg != "the quick tunnel is not running or restarting" {
		t.Errorf("pairing without a remote address: %q", msg)
	}
	var count int
	if err := s.st.Read().QueryRowContext(t.Context(), "SELECT count(*) FROM pairing_codes").Scan(&count); err != nil || count != 0 {
		t.Errorf("%d pairing codes made (%v), want none", count, err)
	}
}

// Only the owner, locally, makes pairing links and manages devices and
// tokens: an agent gets a 403, a paired device a 404.
func TestOnlyLocalOwnerMakesPairingCodes(t *testing.T) {
	s := newTestServer(t)
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	agent := s.agent("claude-code")
	// a refused agent reads no tunnel address, however long since the last
	s.watcher().SetRefreshGap(0)
	reads := s.cloudflared.reads.Load()
	for _, c := range []struct {
		method, path string
		body         any
		want         string
	}{
		{http.MethodPost, "/api/pairing", nil, "only the owner can pair a device"},
		{http.MethodGet, "/api/devices", nil, "only the owner can manage devices"},
		{http.MethodDelete, "/api/devices/" + s.deviceID("Paired"), nil, "only the owner can manage devices"},
		{http.MethodGet, "/api/tokens", nil, "only the owner can manage tokens"},
		{http.MethodPost, "/api/tokens", map[string]string{"agent": "codex"}, "only the owner can manage tokens"},
		{http.MethodDelete, "/api/tokens/x", nil, "only the owner can manage tokens"},
	} {
		if msg := agent.errorOf(c.method, c.path, c.body, http.StatusForbidden); msg != c.want {
			t.Errorf("an agent's %s %s: %q, want %q", c.method, c.path, msg, c.want)
		}
		if res, body := paired.do(c.method, c.path, c.body); res.StatusCode != http.StatusNotFound {
			t.Errorf("a paired device's %s %s: %d %s, want 404", c.method, c.path, res.StatusCode, body)
		}
	}
	if n := s.cloudflared.reads.Load() - reads; n != 0 {
		t.Errorf("the refused calls read the tunnel's address %d times, want none", n)
	}
	paired.json(http.MethodGet, "/api/assets", nil, http.StatusOK, nil)
	var devices []api.Device
	s.json(http.MethodGet, "/api/devices", nil, http.StatusOK, &devices)
	if len(devices) != 1 || devices[0].Revoked != "" {
		t.Errorf("the refused calls changed the devices: %+v", devices)
	}
}

// Writes through a quick tunnel need X-Spiffa and must come from the tunnel's own
// page, as on the local listener.
func TestQuickTunnelWritesNeedTheSpiffaHeaderAndTheTunnelsOrigin(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	thread := map[string]any{"body": "too yellow"}
	for name, change := range map[string]func(*http.Request){
		"without X-Spiffa":          func(r *http.Request) { r.Header.Del("X-Spiffa") },
		"from another site":         func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"from another quick tunnel": func(r *http.Request) { r.Header.Set("Origin", "https://evil.trycloudflare.com") },
		"from the local listener":   func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:7720") },
	} {
		req := paired.request(http.MethodPost, "/api/assets/char-06/-/threads", thread)
		change(req)
		if res, body := paired.send(req); res.StatusCode != http.StatusForbidden {
			t.Errorf("a write %s: %d %s, want 403", name, res.StatusCode, body)
		}
	}
	// pairing too
	req := paired.request(http.MethodPost, "/api/pair", map[string]string{"code": "x"})
	req.Header.Del("X-Spiffa")
	if res, body := paired.send(req); res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "missing X-Spiffa header") {
		t.Errorf("pairing without X-Spiffa: %d %s", res.StatusCode, body)
	}
	if threads := s.threads("char-06"); len(threads) != 0 {
		t.Fatalf("a refused write made %+v", threads)
	}
	req = paired.request(http.MethodPost, "/api/assets/char-06/-/threads", thread)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if res, body := paired.send(req); res.StatusCode != http.StatusCreated {
		t.Errorf("a write from the tunnel's page: %d %s", res.StatusCode, body)
	}
}

// A socket through a quick tunnel needs a paired cookie and the tunnel's own
// page as its Origin.
func TestQuickTunnelSocketNeedsTheTunnelsOrigin(t *testing.T) {
	s := newTestServer(t)
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	for _, origin := range []string{"", "https://evil.trycloudflare.com", "http://127.0.0.1:7720", "null"} {
		if _, err := paired.tryWS("", origin); !isStatus(err, http.StatusForbidden) {
			t.Errorf("Origin %q: %v, want 403", origin, err)
		}
	}
	if _, err := paired.tryWS("", "https://"+tunnelHost); err != nil {
		t.Errorf("the tunnel's page: %v", err)
	}
}

// Threads and replies written through a quick tunnel record the device; those
// written locally none.
func TestQuickTunnelCommentsRecordTheDevice(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	var th api.Thread
	paired.json(http.MethodPost, "/api/assets/char-06/-/threads", map[string]any{"body": "too yellow"}, http.StatusCreated, &th)
	var fromPaired api.Comment
	paired.json(http.MethodPost, "/api/threads/"+th.ID+"/comments", map[string]any{"body": "and too big"}, http.StatusCreated, &fromPaired)
	here := s.newReply(th.ID, map[string]any{"body": "from the local machine"})
	id := s.deviceID("Paired")
	for comment, want := range map[string]string{th.Comments[0].ID: id, fromPaired.ID: id, here.ID: ""} {
		var device string
		if err := s.st.Read().QueryRowContext(t.Context(), "SELECT coalesce(device_id, '') FROM comments WHERE id = ?", comment).Scan(&device); err != nil || device != want {
			t.Errorf("comment %s records device %q (%v), want %q", comment, device, err, want)
		}
	}
	if got := s.threads("char-06")[0].Comments; got[0].Author != "You" || got[1].Author != "You" {
		t.Errorf("the device's comments are by %s and %s, want the owner", got[0].Author, got[1].Author)
	}
}

// Health remotely says only that the server answers, its version, the most an
// upload may be and the mode of remote access; locally it tells the quick
// tunnel's address, as the last read (the pairing's) found it.
func TestHealthSaysLittleRemotely(t *testing.T) {
	s := newTestServer(t)
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	res, body := paired.do(http.MethodGet, "/api/health", nil)
	if res.StatusCode != http.StatusOK || !jsonEqual(t, string(body), `{"ok":true,"version":"1.2.3","uploadMax":4000000000,"remote":{"mode":"quick-tunnel","stable":false}}`) {
		t.Errorf("health remotely: %d %s", res.StatusCode, body)
	}
	var h api.Health
	s.json(http.MethodGet, "/api/health", nil, http.StatusOK, &h)
	if h.Remote.Host != tunnelHost || h.Remote.Listening {
		t.Errorf("health locally %+v, want the tunnel's address, and the remote listener down: this test serves no listener", h)
	}
}

// GET /api/inbox moves the caller's session cursor, so it needs X-Spiffa on
// both listeners.
func TestInboxNeedsTheSpiffaHeader(t *testing.T) {
	s := newTestServer(t)
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	local := newRequest(t, http.MethodGet, s.ts.URL+"/api/inbox", nil)
	local.Host = s.cfg.HostPort()
	remotely := paired.request(http.MethodGet, "/api/inbox", nil)
	remotely.Header.Del("X-Spiffa")
	for name, req := range map[string]*http.Request{"locally": local, "remotely": remotely} {
		if res, body := s.send(req); res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "missing X-Spiffa header") {
			t.Errorf("the inbox %s without X-Spiffa: %d %s", name, res.StatusCode, body)
		}
	}
	s.json(http.MethodGet, "/api/inbox", nil, http.StatusOK, nil)
	paired.json(http.MethodGet, "/api/inbox", nil, http.StatusOK, nil)
}

// The owner makes agents' tokens, which are shown once and listed without
// their secret, and revokes them; a new agent's first token makes it.
func TestAgentTokens(t *testing.T) {
	s := newTestServer(t)
	var made api.NewToken
	s.json(http.MethodPost, "/api/tokens", map[string]string{"agent": "gemini"}, http.StatusCreated, &made)
	if made.Agent != "gemini" || len(made.Token) < 40 {
		t.Fatalf("POST /api/tokens = %+v", made)
	}
	gemini := *s
	gemini.token = made.Token
	gemini.publishImage("char-06")
	var a api.AssetDetail
	s.json(http.MethodGet, "/api/assets/char-06", nil, http.StatusOK, &a)
	if a.Latest == nil || a.Latest.Author != "gemini" || a.Latest.AuthorKind != "agent" {
		t.Errorf("the new agent's version: %+v", a.Latest)
	}

	res, body := s.do(http.MethodGet, "/api/tokens", nil)
	if strings.Contains(string(body), made.Token) {
		t.Fatalf("the token list shows a token: %s", body)
	}
	var tokens []api.Token
	answer(t, "GET /api/tokens", res, body, http.StatusOK, &tokens)
	if len(tokens) != 1 || tokens[0].ID == "" || tokens[0].Agent != "gemini" || tokens[0].Created == "" || tokens[0].LastUsed == "" || tokens[0].Revoked != "" {
		t.Fatalf("tokens %+v", tokens)
	}
	var fields []map[string]any
	answer(t, "GET /api/tokens", res, body, http.StatusOK, &fields)
	keys := slices.Sorted(maps.Keys(fields[0]))
	if want := []string{"agent", "created", "id", "lastUsed", "revoked"}; !slices.Equal(keys, want) {
		t.Errorf("a listed token has the fields %v, want %v", keys, want)
	}

	for _, agent := range []string{"owner", "Gemini", "../x", ""} {
		if msg := s.errorOf(http.MethodPost, "/api/tokens", map[string]string{"agent": agent}, http.StatusBadRequest); msg == "" {
			t.Errorf("a token for %q: no error", agent)
		}
	}
	s.json(http.MethodDelete, "/api/tokens/"+tokens[0].ID, nil, http.StatusOK, nil)
	if msg := gemini.errorOf(http.MethodGet, "/api/assets", nil, http.StatusUnauthorized); msg != "unknown token" {
		t.Errorf("a revoked token: %q", msg)
	}
	if msg := s.errorOf(http.MethodDelete, "/api/tokens/nope", nil, http.StatusNotFound); msg != "no token nope" {
		t.Errorf("revoking an unknown token: %q", msg)
	}
}

// Health and shutdown answer another method with 405.
func TestHealthAndShutdownRefuseOtherMethods(t *testing.T) {
	s := newTestServer(t)
	for _, c := range []struct{ method, path, allow string }{
		{http.MethodPost, "/api/health", "GET, HEAD"},
		{http.MethodDelete, "/api/health", "GET, HEAD"},
		{http.MethodGet, "/api/shutdown", "POST"},
	} {
		if res, body := s.do(c.method, c.path, nil); res.StatusCode != http.StatusMethodNotAllowed || res.Header.Get("Allow") != c.allow {
			t.Errorf("%s %s: %d %s (Allow %q), want 405", c.method, c.path, res.StatusCode, body, res.Header.Get("Allow"))
		}
	}
	s.json(http.MethodGet, "/api/health", nil, http.StatusOK, nil)
}

// Serve answers on the remote listener too, and health says whether it
// listens.
func TestServeAnswersOnTheRemoteListener(t *testing.T) {
	listen := func() (net.Listener, int) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return ln, ln.Addr().(*net.TCPAddr).Port
	}
	s := newTestServer(t)
	local, port := listen()
	remoteLn, _ := listen()
	cfg := s.cfg
	cfg.Port, cfg.Remote.Listen = port, remoteLn.Addr().String()
	srv, err := New(cfg, s.srv.svc, s.srv.hub, testPage)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ctx, local, RemoteListener{Listener: remoteLn}) }()

	req := newRequest(t, http.MethodGet, "http://"+cfg.Remote.Listen+"/", nil)
	req.Host = tunnelHost
	if res, body := sendWith(t, noRedirects, req); res.StatusCode != http.StatusSeeOther {
		t.Errorf("the remote listener: %d %s, want the pairing page", res.StatusCode, body)
	}
	var h api.Health
	res, body := s.send(newRequest(t, http.MethodGet, cfg.URL()+"/api/health", nil))
	answer(t, "GET /api/health", res, body, http.StatusOK, &h)
	if !h.Remote.Listening || h.Remote.Host != tunnelHost {
		t.Errorf("health %+v, want the tunnel listening at %s", h, tunnelHost)
	}
	stop()
	if err := <-served; err != nil {
		t.Errorf("Serve = %v", err)
	}
	for _, addr := range []string{cfg.HostPort(), cfg.Remote.Listen} {
		if ln, err := net.Listen("tcp", addr); err != nil {
			t.Errorf("%s is still taken after Serve: %v", addr, err)
		} else {
			ln.Close()
		}
	}

	// without a remote listener the server serves local access alone
	local, port = listen()
	cfg.Port = port
	srv, err = New(cfg, s.srv.svc, s.srv.hub, testPage)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop = context.WithCancel(t.Context())
	go func() { served <- srv.Serve(ctx, local, RemoteListener{}) }()
	res, body = s.send(newRequest(t, http.MethodGet, cfg.URL()+"/api/health", nil))
	answer(t, "GET /api/health", res, body, http.StatusOK, &h)
	if h.Remote.Listening {
		t.Errorf("health %+v without a remote listener", h)
	}
	stop()
	if err := <-served; err != nil {
		t.Errorf("Serve = %v", err)
	}
}

// GET /api/wait waits for the owner's feedback as MCP's wait_for_feedback
// does, locally only: it moves the session's cursor, so it needs X-Spiffa,
// and answers null when none comes in time.
func TestWaitForFeedbackOverHTTP(t *testing.T) {
	s := newTestServer(t)
	agent := s.agent("claude-code")
	s.publishImage("char-06")
	var waited api.Wait
	agent.json(http.MethodGet, "/api/wait?session=s1&timeout=1", nil, http.StatusOK, &waited)
	if waited.Feedback != nil {
		t.Errorf("a wait with no feedback: %+v", waited.Feedback)
	}
	th := s.newThread("char-06", map[string]any{"body": "too yellow"})
	agent.json(http.MethodGet, "/api/wait?asset=char-06&session=s1&timeout=5", nil, http.StatusOK, &waited)
	if f := waited.Feedback; f == nil || f.Event.Type != "thread.created" || f.Thread == nil || f.Thread.ID != th.ID {
		t.Fatalf("the wait gave %+v", f)
	}
	agent.json(http.MethodGet, "/api/wait?session=s1&timeout=1", nil, http.StatusOK, &waited)
	if waited.Feedback != nil {
		t.Errorf("the wait gave the thread twice: %+v", waited.Feedback)
	}

	for q, want := range map[string]struct {
		status int
		msg    string
	}{
		"asset=nope":        {http.StatusNotFound, "no asset nope"},
		"project=game":      {http.StatusNotFound, "no project game"},
		"project=game/.git": {http.StatusBadRequest, `project "game/.git": give a project's handle, or an absolute folder of its checkout: your working directory`},
		"timeout=-1":        {http.StatusBadRequest, "timeout must be a whole number of at least 0"},
		"timeout=1s":        {http.StatusBadRequest, "timeout must be a whole number of at least 0"},
	} {
		if got := agent.errorOf(http.MethodGet, "/api/wait?"+q, nil, want.status); got != want.msg {
			t.Errorf("GET /api/wait?%s: %q, want %q", q, got, want.msg)
		}
	}
	req := newRequest(t, http.MethodGet, s.ts.URL+"/api/wait?timeout=1", nil)
	req.Host = s.cfg.HostPort()
	if res, body := s.send(req); res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "missing X-Spiffa header") {
		t.Errorf("a wait without X-Spiffa: %d %s", res.StatusCode, body)
	}
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	if got := paired.errorOf(http.MethodGet, "/api/wait?timeout=1", nil, http.StatusNotFound); got != "not found" {
		t.Errorf("a wait remotely: %q", got)
	}

	// a caller that stops waiting is no failure of the server's
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	req = newRequest(t, http.MethodGet, s.ts.URL+"/api/wait?session=s1&timeout=5", nil).WithContext(ctx)
	req.Host = s.cfg.HostPort()
	req.Header.Set("X-Spiffa", "1")
	req.Header.Set("Authorization", "Bearer "+agent.token)
	if _, err := s.ts.Client().Do(req); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a wait given up: %v", err)
	}
	s.ts.Close() // once the wait's handler is done
	if logged := s.log.String(); strings.Contains(logged, "/api/wait") {
		t.Errorf("the server logged a wait given up:\n%s", logged)
	}
}
