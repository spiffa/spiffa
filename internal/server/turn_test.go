package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/tunnel"
)

// fakeQuick is a QuickTunnel that notes what it is asked, in order, and fails
// or waits where a test says.
type fakeQuick struct {
	cfg   config.Config
	mu    sync.Mutex
	calls []string
	// fails are the errors of the steps, by name.
	fails map[string]error
	// hold makes Prepare wait until it is closed, or its context ends.
	hold chan struct{}
	// keep is called in Keep, which hears of no cancelled context.
	keep     func()
	fixed    string
	unread   string // what in the settings does not read
	download int64
	cut      config.RemoteMode
	ended    bool // cloudflared has ended
	left     bool // a tunnel of an earlier turn is there
	trouble  *tunnel.Failure
	// listening is whether the remote address answered as Start was called.
	listening bool
}

func (q *fakeQuick) step(name string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.calls = append(q.calls, name)
	return q.fails[name]
}

func (q *fakeQuick) asked() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Clone(q.calls)
}

func (q *fakeQuick) Fixed() string   { return q.fixed }
func (q *fakeQuick) Left() bool      { return q.left }
func (q *fakeQuick) Unread() string  { return q.unread }
func (q *fakeQuick) Download() int64 { return q.download }
func (q *fakeQuick) Settings(mode config.RemoteMode) (config.Remote, error) {
	r := config.Remote{Mode: mode, Metrics: q.cfg.Remote.Metrics}
	if mode == config.RemoteQuickTunnel {
		r.Listen = q.cfg.Remote.Listen
	}
	return r, nil
}
func (q *fakeQuick) Prepare(ctx context.Context, progress func(done, total int64)) error {
	progress(1, 2)
	if q.hold != nil {
		select {
		case <-q.hold:
		case <-ctx.Done():
			_ = q.step("prepare")
			return ctx.Err()
		}
	}
	return q.step("prepare")
}
func (q *fakeQuick) Start(context.Context) error {
	if c, err := net.Dial("tcp", q.cfg.Remote.Listen); err == nil {
		c.Close()
		q.listening = true
	}
	return q.step("start")
}
func (q *fakeQuick) Keep(context.Context) error {
	if q.keep != nil {
		q.keep()
	}
	return q.step("keep")
}
func (q *fakeQuick) Off(context.Context) error  { return q.step("off") }
func (q *fakeQuick) Stop(context.Context) error { return q.step("stop") }
func (q *fakeQuick) Finish(context.Context) (config.RemoteMode, error) {
	return q.cut, nil
}
func (q *fakeQuick) Ended(context.Context) bool              { return q.ended }
func (q *fakeQuick) Trouble(context.Context) *tunnel.Failure { return q.trouble }

// turnServer is a server that answers on its ports with remote access off,
// and what sets its quick tunnel up.
func turnServer(t *testing.T) (*testServer, *fakeQuick) {
	t.Helper()
	listen := freeAddr(t)
	s := newTestServerAt(t, t.TempDir(), func(cfg *config.Config) {
		cfg.Remote = config.Remote{Mode: config.RemoteOff, Metrics: cfg.Remote.Metrics}
	})
	q := &fakeQuick{cfg: s.cfg, fails: map[string]error{}}
	q.cfg.Remote.Listen = listen
	s.srv.UseQuickTunnel(q)
	s.srv.turn.wait = 2 * time.Second
	// the device helpers reach the listener itself
	s.cfg.Remote.Mode = config.RemoteQuickTunnel
	s.remote.Close()
	s.remote = &httptest.Server{URL: "http://" + listen, Listener: closedListener{}, Config: &http.Server{}}
	return s, q
}

// closedListener is a listener to close once more.
type closedListener struct{ net.Listener }

func (closedListener) Close() error { return nil }

// turned waits until no turn is under way, and is how remote access is then.
func (s *testServer) turned() (a api.RemoteAccess) {
	s.t.Helper()
	for until := time.Now().Add(hang); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		if s.json(http.MethodGet, "/api/remote", nil, http.StatusOK, &a); a.Step == "" {
			return a
		}
	}
	s.t.Fatalf("the turn does not end: %+v", a)
	return a
}

// serveTurns serves until stop, and is ready to turn remote access.
func (s *testServer) serveTurns() (stop func()) {
	s.t.Helper()
	// what Serve does before it answers, and what it finishes of a turn cut
	// short, is done once its own listener answers so: the requests of the
	// tests go to another
	local := loopback(s.t)
	stop = s.serveAt(local, RemoteListener{})
	for until := time.Now().Add(hang); ; time.Sleep(5 * time.Millisecond) {
		if res, err := http.Get("http://" + local.Addr().String() + "/api/health"); err == nil {
			res.Body.Close()
			break
		}
		if time.Now().After(until) {
			s.t.Fatal("the server does not answer")
		}
	}
	s.turned()
	return stop
}

func (s *testServer) turn(mode string, status int) {
	s.t.Helper()
	s.json(http.MethodPost, "/api/remote", map[string]string{"mode": mode}, status, nil)
}

// The owner turns remote access on while the server runs: the listener
// answers before the tunnel starts, and the settings say so once it has an
// address. Off again nobody is let in: the listener is gone, and the sockets
// of devices are closed. It can be turned on once more.
func TestTurnRemoteAccessOnAndOff(t *testing.T) {
	s, q := turnServer(t)
	s.serveTurns()
	q.download = 40e6
	if a := s.turned(); a.Mode != "off" || a.Download != 40e6 || a.Why != "" || a.Fixed != "" {
		t.Errorf("at first %+v, want off, with a download", a)
	}
	for round := range 2 {
		s.turn("quick-tunnel", http.StatusAccepted)
		if a := s.turned(); a.Mode != "quick-tunnel" || a.Why != "" || a.Download != 0 {
			t.Fatalf("turned on: %+v", a)
		}
		if !q.listening {
			t.Error("the tunnel started before the remote listener answered")
		}
		var h api.Health
		s.json(http.MethodGet, "/api/health", nil, http.StatusOK, &h)
		if !h.Remote.Listening || h.Remote.Host != tunnelHost || h.Remote.Why != "" {
			t.Errorf("health %+v, want remote access up", h.Remote)
		}
		d := s.device("203.0.113.9")
		d.pair("Tablet")
		ws, err := d.tryWS("", d.origin())
		if err != nil {
			t.Fatal(err)
		}
		d.json(http.MethodGet, "/api/health", nil, http.StatusOK, nil)
		// its client hears that the socket is open before the server has it
		// among the devices'
		derivetest.Eventually(t, "the server to have the device's socket", func() bool { return s.srv.deviceSockets.count() == 1 })

		s.turn("off", http.StatusOK)
		if a := s.turned(); a.Mode != "off" || a.Why != "" {
			t.Errorf("turned off: %+v", a)
		}
		for {
			_, _, err = ws.Read(t.Context())
			if err != nil {
				break
			}
		}
		if code := websocket.CloseStatus(err); code != websocket.StatusGoingAway {
			t.Errorf("the device's socket ended with %v, want 1001", err)
		}
		if c, err := net.Dial("tcp", q.cfg.Remote.Listen); err == nil {
			c.Close()
			t.Error("the remote listener still answers")
		}
		if why := s.errorOf(http.MethodPost, "/api/pairing", nil, http.StatusConflict); !strings.HasPrefix(why, "remote access is off") {
			t.Errorf("pairing with remote access off: %q", why)
		}
		want := slices.Repeat([]string{"prepare", "start", "keep", "off", "stop"}, round+1)
		if got := q.asked(); !slices.Equal(got, want) {
			t.Errorf("the steps were %q, want %q", got, want)
		}
	}
}

// count is how many devices have a socket open.
func (d *deviceSockets) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.open)
}

// A socket that opens as remote access is turned off closes as the open ones
// do, and the page tries again; only one of a device that was revoked says so,
// which leads the page to pair once more.
func TestASocketThatOpensTooLate(t *testing.T) {
	d := newDeviceSockets()
	opens := func(device string) *websocket.CloseError {
		c := &websocket.Conn{}
		defer d.remove(device, c)
		return d.add(device, c)
	}
	d.revoke("lost")
	for _, c := range []struct {
		what         string
		do           func()
		tablet, lost *websocket.CloseError
	}{
		{"on", func() {}, nil, &revoked},
		{"off", d.cut, &turnedOff, &revoked},
		{"on again", d.admit, nil, &revoked},
	} {
		c.do()
		if tablet, lost := opens("tablet"), opens("lost"); tablet != c.tablet || lost != c.lost {
			t.Errorf("with remote access %s a device's new socket closes with %v, want %v, and a revoked one's with %v, want %v",
				c.what, tablet, c.tablet, lost, c.lost)
		}
	}
}

// Many who turn it on at once make one turn, also once it is on.
func TestTurnOnOnce(t *testing.T) {
	s, q := turnServer(t)
	s.serveTurns()
	q.hold = make(chan struct{})
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			if err := s.tryJSON(http.MethodPost, "/api/remote", map[string]string{"mode": "quick-tunnel"}, http.StatusAccepted, nil); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	var a api.RemoteAccess
	s.json(http.MethodGet, "/api/remote", nil, http.StatusOK, &a)
	if a.Step != "download" || a.Done != 1 || a.Total != 2 {
		t.Errorf("while it downloads: %+v", a)
	}
	close(q.hold)
	s.turned()
	s.turn("quick-tunnel", http.StatusAccepted)
	s.turned()
	if got := q.asked(); !slices.Equal(got, []string{"prepare", "start", "keep"}) {
		t.Errorf("the steps were %q, want each once", got)
	}
}

// A step that fails leaves remote access off, with nothing running, and says
// why; the next try works. An address another program holds is never given a
// tunnel.
func TestTurnOnThatFails(t *testing.T) {
	boom := errors.New("boom")
	const wrong = "Something went wrong on this machine. Try again."
	limited := &tunnel.Failure{Why: "Cloudflare is giving out no new addresses right now.", Detail: "cloudflared: status 429"}
	for name, c := range map[string]struct {
		set func(s *testServer, q *fakeQuick) (undo func())
		// want is the failure told; its Detail is how it starts.
		want  tunnel.Failure
		steps []string
	}{
		"the download": {func(_ *testServer, q *fakeQuick) func() {
			q.fails["prepare"] = boom
			return func() { delete(q.fails, "prepare") }
		}, tunnel.Failure{Why: wrong, Detail: "boom"}, []string{"prepare", "off", "stop"}},
		"the address is taken": {func(s *testServer, q *fakeQuick) func() {
			ln, err := net.Listen("tcp", q.cfg.Remote.Listen)
			if err != nil {
				s.t.Fatal(err)
			}
			return func() { ln.Close() }
		}, tunnel.Failure{Why: "Another program on this machine uses the address that remote access needs. Close it and try again.",
			Detail: "the remote listener could not take ", Help: tunnel.HelpInTheWay}, []string{"prepare", "off", "stop"}},
		"the start": {func(_ *testServer, q *fakeQuick) func() {
			q.fails["start"] = &tunnel.Failure{Why: "In the way.", Detail: "127.0.0.1", Help: tunnel.HelpInTheWay}
			return func() { delete(q.fails, "start") }
		}, tunnel.Failure{Why: "In the way.", Detail: "127.0.0.1", Help: tunnel.HelpInTheWay}, []string{"prepare", "start", "off", "stop"}},
		"no address": {func(s *testServer, _ *fakeQuick) func() {
			s.cloudflared.setHost("")
			return func() { s.cloudflared.setHost(tunnelHost) }
		}, tunnel.Failure{Why: "Cloudflare gave no address in time. Try again in a few minutes."}, []string{"prepare", "start", "off", "stop"}},
		"cloudflared ends": {func(s *testServer, q *fakeQuick) func() {
			s.srv.turn.wait = time.Hour
			q.ended, q.trouble = true, limited
			s.cloudflared.setHost("")
			return func() { q.ended, q.trouble = false, nil; s.cloudflared.setHost(tunnelHost) }
		}, *limited, []string{"prepare", "start", "off", "stop"}},
		"cloudflared ends without a word": {func(s *testServer, q *fakeQuick) func() {
			q.ended = true
			s.cloudflared.setHost("")
			return func() { q.ended = false; s.cloudflared.setHost(tunnelHost) }
		}, tunnel.Failure{Why: "The connection to Cloudflare failed. Try again in a few minutes."}, []string{"prepare", "start", "off", "stop"}},
		"the tunnel is kept back": {func(s *testServer, q *fakeQuick) func() {
			q.trouble = &tunnel.Failure{Why: "Any.", Detail: "cloudflared: timeout"}
			s.cloudflared.setReady(false)
			return func() { s.cloudflared.setReady(true) }
		}, tunnel.Failure{Why: "This network does not let Spiffa's tunnel through to Cloudflare.", Detail: "cloudflared: timeout", Help: tunnel.HelpNetwork}, []string{"prepare", "start", "off", "stop"}},
		"the settings": {func(_ *testServer, q *fakeQuick) func() {
			q.fails["keep"] = boom
			return func() { delete(q.fails, "keep") }
		}, tunnel.Failure{Why: wrong, Detail: "boom"}, []string{"prepare", "start", "keep", "off", "stop"}},
	} {
		t.Run(name, func(t *testing.T) {
			s, q := turnServer(t)
			s.serveTurns()
			undo := c.set(s, q)
			s.turn("quick-tunnel", http.StatusAccepted)
			if a := s.turned(); a.Mode != "off" || a.Why != c.want.Why || !strings.HasPrefix(a.Detail, c.want.Detail) || a.Help != c.want.Help {
				t.Errorf("after the failure %+v, want off and %+v", a, c.want)
			}
			if got := q.asked(); !slices.Equal(got, c.steps) {
				t.Errorf("the steps were %q, want %q", got, c.steps)
			}
			undo()
			if ln, err := net.Listen("tcp", q.cfg.Remote.Listen); err != nil {
				t.Errorf("the remote address is still taken: %v", err)
			} else {
				ln.Close()
			}
			s.turn("quick-tunnel", http.StatusAccepted)
			if a := s.turned(); a.Mode != "quick-tunnel" || a.Why != "" || a.Detail != "" || a.Help != "" {
				t.Errorf("the next try: %+v", a)
			}
		})
	}
}

// The pairing code's address is told of only once it answers: until then the
// turn goes on, at the step "answer", and no link is made; an address that
// never answers is taken back.
func TestTurnOnWaitsUntilTheAddressAnswers(t *testing.T) {
	s, _ := turnServer(t)
	answers := make(chan struct{})
	var mu sync.Mutex
	var hosts []string
	s.srv.UseReach(func(ctx context.Context, host string) error {
		mu.Lock()
		hosts = append(hosts, host)
		answered := answers
		mu.Unlock()
		select {
		case <-answered:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	s.serveTurns()
	s.srv.turn.wait = time.Hour
	s.turn("quick-tunnel", http.StatusAccepted)
	var a api.RemoteAccess
	eventually(t, "the wait for an answer", func() bool {
		s.json(http.MethodGet, "/api/remote", nil, http.StatusOK, &a)
		return a.Step == "answer"
	})
	paired := make(chan error, 1)
	go func() { paired <- s.tryJSON(http.MethodPost, "/api/pairing", nil, http.StatusCreated, nil) }()
	select {
	case err := <-paired:
		t.Fatalf("a pairing link, or a refusal, came before the address answered: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(answers)
	if a := s.turned(); a.Mode != "quick-tunnel" || a.Why != "" {
		t.Errorf("once the address answers: %+v", a)
	}
	if err := <-paired; err != nil {
		t.Error(err)
	}
	if want := []string{tunnelHost, tunnelHost}; !slices.Equal(hosts, want) {
		t.Errorf("it waited for %q, want %q", hosts, want)
	}
	s.json(http.MethodPost, "/api/pairing", nil, http.StatusCreated, nil)
	if len(hosts) != 2 {
		t.Errorf("an address that answered is waited for again: %q", hosts)
	}

	s.turn("off", http.StatusOK)
	s.srv.turn.wait = 300 * time.Millisecond
	mu.Lock()
	answers = make(chan struct{})
	mu.Unlock()
	s.turn("quick-tunnel", http.StatusAccepted)
	if a := s.turned(); a.Mode != "off" || a.Why != "Cloudflare gave this machine an address, but it does not answer. Try again in a few minutes." {
		t.Errorf("an address that never answers: %+v", a)
	}
}

// Turned off, every pairing link made before is dead, also once remote access
// is on again.
func TestOffEndsThePairingCodes(t *testing.T) {
	s, _ := turnServer(t)
	s.serveTurns()
	s.turn("quick-tunnel", http.StatusAccepted)
	s.turned()
	var before, after api.Pairing
	s.json(http.MethodPost, "/api/pairing", nil, http.StatusCreated, &before)
	s.turn("off", http.StatusOK)
	s.turn("quick-tunnel", http.StatusAccepted)
	s.turned()
	s.json(http.MethodPost, "/api/pairing", nil, http.StatusCreated, &after)
	d := s.device("203.0.113.9")
	code := func(p api.Pairing) map[string]string {
		_, code, _ := strings.Cut(p.URL, "#")
		return map[string]string{"code": code, "label": "Tablet"}
	}
	if res, body := d.do(http.MethodPost, "/api/pair", code(before)); res.StatusCode != http.StatusForbidden {
		t.Errorf("a code from before remote access was turned off: %d %s, want 403", res.StatusCode, body)
	}
	if res, body := d.do(http.MethodPost, "/api/pair", code(after)); res.StatusCode != http.StatusOK {
		t.Errorf("a code made since: %d %s", res.StatusCode, body)
	}
}

// A cloudflared whose tunnel leads to another address than the remote
// listener's, as an inherited variable may have it do, is stopped before it
// has a pairing code.
func TestATunnelThatLeadsElsewhere(t *testing.T) {
	s, q := turnServer(t)
	s.serveTurns()
	s.cloudflared.setService("bastion")
	s.turn("quick-tunnel", http.StatusAccepted)
	want := "The tunnel that started leads to something else on this machine, so Spiffa stopped it."
	if a := s.turned(); a.Mode != "off" || a.Why != want || a.Detail != "cloudflared's tunnel leads to bastion" {
		t.Errorf("%+v, want off and %q", a, want)
	}
	if got, want := q.asked(), []string{"prepare", "start", "off", "stop"}; !slices.Equal(got, want) {
		t.Errorf("the steps were %q, want %q", got, want)
	}
	s.cloudflared.setService("http://" + q.cfg.Remote.Listen)
	s.turn("quick-tunnel", http.StatusAccepted)
	if a := s.turned(); a.Mode != "quick-tunnel" {
		t.Errorf("one that leads to the remote listener: %+v", a)
	}
}

// A tunnel that comes back at a new address while the server runs gives no
// pairing link until that answers.
func TestPairingLinkOfATunnelThatMoved(t *testing.T) {
	s := newTestServer(t)
	s.srv.UseReach(func(context.Context, string) error { return context.DeadlineExceeded })
	s.watcher().SetRefreshGap(0)
	s.json(http.MethodPost, "/api/pairing", nil, http.StatusCreated, nil)
	s.cloudflared.setHost("moved.example.com")
	if why := s.errorOf(http.MethodPost, "/api/pairing", nil, http.StatusConflict); why != errNoAnswerYet.Why {
		t.Errorf("a pairing link at an address that does not answer: %q", why)
	}
	s.srv.UseReach(func(context.Context, string) error { return nil })
	var p api.Pairing
	s.json(http.MethodPost, "/api/pairing", nil, http.StatusCreated, &p)
	if !strings.HasPrefix(p.URL, "https://moved.example.com/pair#") {
		t.Errorf("the link is %s", p.URL)
	}
}

// Off while it is being turned on ends the turn, and leaves it off with no
// word of a failure; so does the server's end, which waits for it.
func TestTurnOnCancelled(t *testing.T) {
	s, q := turnServer(t)
	stop := s.serveTurns()
	q.hold = make(chan struct{})
	s.turn("quick-tunnel", http.StatusAccepted)
	s.turn("off", http.StatusOK)
	if a := s.turned(); a.Mode != "off" || a.Why != "" {
		t.Errorf("after it was cancelled: %+v", a)
	}
	if got := q.asked(); !slices.Equal(got, []string{"prepare", "off", "stop"}) {
		t.Errorf("the steps were %q", got)
	}
	s.turn("quick-tunnel", http.StatusAccepted)
	stop()
	if got := q.asked(); !slices.Equal(got, []string{"prepare", "off", "stop", "prepare", "off", "stop"}) {
		t.Errorf("with the server's end the steps were %q, want the turn taken back", got)
	}
}

// Only the owner, on the local machine, turns remote access on or off: not
// an agent, a paired device, another site's page or a request without
// X-Spiffa; nor where the settings are the owner's own.
func TestWhoTurnsRemoteAccess(t *testing.T) {
	s, q := turnServer(t)
	s.serveTurns()
	on := map[string]string{"mode": "quick-tunnel"}
	agent := s.agent("claude-code")
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if got := agent.errorOf(method, "/api/remote", on, http.StatusForbidden); got != "only the owner can turn remote access on or off" {
			t.Errorf("%s by an agent: %q", method, got)
		}
	}
	for name, change := range map[string]func(*http.Request){
		"another site's page": func(r *http.Request) { r.Header.Set("Origin", "https://evil.example.com") },
		"without X-Spiffa":    func(r *http.Request) { r.Header.Del("X-Spiffa") },
		"through a front door": func(r *http.Request) {
			r.Header.Set("Cf-Connecting-Ip", "203.0.113.9")
		},
	} {
		req := s.request(http.MethodPost, "/api/remote", on)
		change(req)
		if res, body := s.send(req); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %d %s, want 403", name, res.StatusCode, body)
		}
	}
	for _, mode := range []string{"", "url", "direct", "lan"} {
		s.turn(mode, http.StatusBadRequest)
	}
	if got := q.asked(); len(got) != 0 {
		t.Fatalf("refused requests took the steps %q", got)
	}

	s.turn("quick-tunnel", http.StatusAccepted)
	s.turned()
	d := s.device("203.0.113.9")
	if res, body := d.do(http.MethodPost, "/api/remote", map[string]string{"mode": "off"}); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("a device that is not paired: %d %s, want 401", res.StatusCode, body)
	}
	d.pair("Tablet")
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if got := d.errorOf(method, "/api/remote", map[string]string{"mode": "off"}, http.StatusForbidden); got != "remote access is turned on and off on the local machine only" {
			t.Errorf("%s by a paired device: %q", method, got)
		}
	}
	if a := s.turned(); a.Mode != "quick-tunnel" {
		t.Errorf("a paired device turned it off: %+v", a)
	}

	q.fixed = "you set it up as url"
	if got := s.errorOf(http.MethodPost, "/api/remote", on, http.StatusConflict); got != "remote access is not turned on or off here: you set it up as url" {
		t.Errorf("turning it on with settings of the owner's: %q", got)
	}
}

// A turn that the server before this one did not end is ended as this one
// starts: on its way on, Devices tells of it; on its way off, it is off.
func TestATurnCutShort(t *testing.T) {
	s, q := turnServer(t)
	q.cut = config.RemoteQuickTunnel
	s.serveTurns()
	if a := s.turned(); a.Mode != "off" || a.Why != "Spiffa stopped before it was done." {
		t.Errorf("after a turn on cut short: %+v", a)
	}

	s, q = turnServer(t)
	q.cut = config.RemoteOff
	on := q.cfg.Remote
	on.Mode = config.RemoteQuickTunnel
	s.srv.now.Store(s.srv.newAccess(on))
	ln, err := net.Listen("tcp", on.Listen)
	if err != nil {
		t.Fatal(err)
	}
	s.serveOn(RemoteListener{Listener: ln})
	if a := s.turned(); a.Mode != "off" || a.Why != "" {
		t.Errorf("after a turn off cut short: %+v", a)
	}
}

// Off that comes as the last step is being taken, too late to stop it, turns
// remote access off all the same, and answers so.
func TestOffAsTheLastStepIsTaken(t *testing.T) {
	s, q := turnServer(t)
	s.serveTurns()
	keeping, kept := make(chan struct{}), make(chan struct{})
	q.keep = func() { close(keeping); <-kept }
	s.turn("quick-tunnel", http.StatusAccepted)
	<-keeping
	answered := make(chan map[string]any, 1)
	go func() {
		var a map[string]any
		if err := s.tryJSON(http.MethodPost, "/api/remote", map[string]string{"mode": "off"}, http.StatusOK, &a); err != nil {
			t.Error(err)
		}
		answered <- a
	}()
	time.Sleep(100 * time.Millisecond) // the turn is cancelled, and Keep does not see it
	close(kept)
	if a := <-answered; a["mode"] != "off" || a["step"] != "" {
		t.Errorf("Off answered %v", a)
	}
	if a := s.turned(); a.Mode != "off" {
		t.Errorf("after Off remote access is %+v", a)
	}
	if c, err := net.Dial("tcp", q.cfg.Remote.Listen); err == nil {
		c.Close()
		t.Error("the remote listener still answers")
	}
}

// An Off that cannot end the tunnel lets nobody in, has the settings say off
// before it tries, and is remembered with its reason until another Off ends
// it.
func TestOffThatFails(t *testing.T) {
	s, q := turnServer(t)
	s.serveTurns()
	s.turn("quick-tunnel", http.StatusAccepted)
	s.turned()
	q.fails["stop"] = errors.New("boom")
	state := func() (a map[string]any) {
		s.json(http.MethodGet, "/api/remote", nil, http.StatusOK, &a)
		return a
	}
	var a map[string]any
	s.json(http.MethodPost, "/api/remote", map[string]string{"mode": "off"}, http.StatusOK, &a)
	for what, a := range map[string]map[string]any{"the answer": a, "Devices": state()} {
		if a["mode"] != "off" || a["unfinished"] != true || a["detail"] != "boom" || a["why"] == "" {
			t.Errorf("%s: %v, want off, unfinished, and why", what, a)
		}
	}
	if c, err := net.Dial("tcp", q.cfg.Remote.Listen); err == nil {
		c.Close()
		t.Error("the remote listener still answers")
	}
	if got, want := q.asked(), []string{"prepare", "start", "keep", "off", "stop"}; !slices.Equal(got, want) {
		t.Errorf("the steps were %q, want %q", got, want)
	}
	delete(q.fails, "stop")
	s.json(http.MethodPost, "/api/remote", map[string]string{"mode": "off"}, http.StatusOK, &a)
	if a["mode"] != "off" || a["unfinished"] == true || a["why"] != "" {
		t.Errorf("Off again: %v, want it done", a)
	}
}

// What does not read in the settings is told, and keeps nobody from turning
// remote access off.
func TestOffWithSettingsThatDoNotRead(t *testing.T) {
	s, q := turnServer(t)
	s.serveTurns()
	s.turn("quick-tunnel", http.StatusAccepted)
	s.turned()
	q.unread = "spiffa.env line 3: give NAME=VALUE"
	q.fails["off"] = nil
	var a api.RemoteAccess
	s.json(http.MethodGet, "/api/remote", nil, http.StatusOK, &a)
	if a.Settings != q.unread || a.Fixed != "" {
		t.Errorf("while it is on: %+v, want the settings' line", a)
	}
	s.json(http.MethodPost, "/api/remote", map[string]string{"mode": "off"}, http.StatusOK, &a)
	if a.Mode != "off" || a.Unfinished || a.Why != "" || a.Settings != q.unread {
		t.Errorf("turned off: %+v", a)
	}
}

// A tunnel that is there while the settings say off, as where they came from a
// backup or were written by hand, is told of as what turning it off left, and
// Off ends it: it is not off already.
func TestOffWithATunnelLeft(t *testing.T) {
	s, q := turnServer(t)
	s.serveTurns()
	q.left = true
	var a api.RemoteAccess
	if s.json(http.MethodGet, "/api/remote", nil, http.StatusOK, &a); a.Mode != "off" || !a.Unfinished || !a.CanTurnOff || a.Why != stillRuns {
		t.Errorf("off, with a tunnel left: %+v", a)
	}
	s.turn("off", http.StatusOK)
	if asked := q.asked(); !slices.Equal(asked, []string{"off", "stop"}) {
		t.Errorf("the steps were %q, want off and stop", asked)
	}
	q.left = false
	if a := s.turned(); a.Unfinished || a.CanTurnOff || a.Why != "" {
		t.Errorf("after Off: %+v", a)
	}
}

// Off ends what runs, whatever the settings say by now: a quick tunnel whose
// mode was written over by hand is turned off all the same, and so is one that
// is left beside a mode of the owner's own. That mode alone is not turned off
// here, nor another turned on.
func TestOffWhateverTheSettingsSayNow(t *testing.T) {
	s, q := turnServer(t)
	s.serveTurns()
	s.turn("quick-tunnel", http.StatusAccepted)
	if a := s.turned(); a.Mode != "quick-tunnel" || !a.CanTurnOff {
		t.Fatalf("%+v, want it on, and to turn off", a)
	}
	q.fixed = "you set it up as url in spiffa.env"
	var a api.RemoteAccess
	if s.json(http.MethodGet, "/api/remote", nil, http.StatusOK, &a); a.Fixed != q.fixed || !a.CanTurnOff {
		t.Errorf("with another mode in the settings: %+v, want it to turn off", a)
	}
	s.turn("off", http.StatusOK)
	if a := s.turned(); a.Mode != "off" || a.Why != "" || a.CanTurnOff {
		t.Errorf("after Off: %+v", a)
	}
	if asked := q.asked(); !slices.Equal(asked[len(asked)-2:], []string{"off", "stop"}) {
		t.Errorf("the steps were %q, want off and stop last", asked)
	}
	for _, mode := range []string{"quick-tunnel", "off"} {
		if got := s.errorOf(http.MethodPost, "/api/remote", map[string]string{"mode": mode}, http.StatusConflict); got != "remote access is not turned on or off here: "+q.fixed {
			t.Errorf("%s in a mode of the owner's own: %q", mode, got)
		}
	}
	q.left = true
	s.turn("off", http.StatusOK)
	if asked := q.asked(); !slices.Equal(asked[len(asked)-4:], []string{"off", "stop", "off", "stop"}) {
		t.Errorf("with a tunnel left the steps were %q, want off and stop again", asked)
	}
}
