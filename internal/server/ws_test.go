package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// dialWS opens /api/ws with the query on the test server, as the page does:
// with the server's Host. The socket closes when the test ends.
func (s *testServer) dialWS(query string, opts *websocket.DialOptions) *websocket.Conn {
	s.t.Helper()
	c, err := s.tryWS(query, opts)
	if err != nil {
		s.t.Fatalf("dialing /api/ws%s: %v", query, err)
	}
	return c
}

// tryWS dials /api/ws with the query and answers the handshake's failure.
func (s *testServer) tryWS(query string, opts *websocket.DialOptions) (*websocket.Conn, error) {
	s.t.Helper()
	if opts == nil {
		opts = &websocket.DialOptions{}
	}
	if opts.Host == "" {
		opts.Host = s.cfg.HostPort()
	}
	return dialWS(s.t, s.ts.URL, query, opts)
}

// dialWS dials /api/ws with the query on the server at serverURL, and
// answers the handshake's failure as a statusError. The socket closes when
// the test ends.
func dialWS(t *testing.T, serverURL string, query string, opts *websocket.DialOptions) (*websocket.Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hang)
	defer cancel()
	c, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(serverURL, "http")+"/api/ws"+query, opts)
	if err != nil {
		if res != nil {
			return nil, &statusError{status: res.StatusCode, msg: err.Error()}
		}
		return nil, err
	}
	t.Cleanup(func() { c.CloseNow() })
	return c, nil
}

// readEvent is the next frame on c, failing the test when none comes.
func readEvent(t *testing.T, c *websocket.Conn) api.Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hang)
	defer cancel()
	var e api.Event
	if err := wsjson.Read(ctx, c, &e); err != nil {
		t.Fatalf("reading an event: %v", err)
	}
	return e
}

// emitOn appends n events on an asset in one write.
func (s *testServer) emitOn(slug string, n int) {
	s.t.Helper()
	a, err := s.st.AssetBySlug(s.t.Context(), "", slug)
	if err != nil {
		s.t.Fatal(err)
	}
	err = s.st.Write(s.t.Context(), func(tx *store.Tx) error {
		for range n {
			if _, err := tx.Emit(store.Event{Type: "test.event", ActorID: store.OwnerID, AssetID: a.ID}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.t.Fatal(err)
	}
}

// A client that connects with the last event id it saw gets every event
// after it, as GET /api/events lists them, then each new one.
func TestWSResumesAfterID(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	th := s.newThread("char-06", map[string]any{"body": "too yellow"})
	s.newReply(th.ID, map[string]any{"body": "and too big"})
	var events []api.Event
	s.json(http.MethodGet, "/api/events?after=0", nil, http.StatusOK, &events)
	if len(events) != 3 {
		t.Fatalf("the log has %d events, want 3: %+v", len(events), events)
	}

	c := s.dialWS("?after="+itoa(events[0].ID), nil)
	for _, want := range events[1:] {
		if got := readEvent(t, c); got != want {
			t.Errorf("event %+v, want %+v as /api/events has it", got, want)
		}
	}
	live := s.newReply(th.ID, map[string]any{"body": "much too big"})
	got := readEvent(t, c)
	if got.ID <= events[2].ID || got.Type != "comment.created" || got.Asset != "char-06" || got.Version != 1 ||
		got.Thread != th.ID || got.Comment != live.ID || got.Actor != store.OwnerID {
		t.Errorf("the live event %+v, want the owner's comment %s on char-06 v1", got, live.ID)
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", got.At); err != nil {
		t.Errorf("the live event's time %q: %v", got.At, err)
	}
}

// asset=, project= and a connection without after= each get only their
// events.
func TestWSScopeFilters(t *testing.T) {
	s := newTestServer(t)
	for _, a := range []struct{ slug, project string }{{"char-06", testenv.Abs("/game/.git")}, {"char-07", testenv.Abs("/game/.git")}, {"plan", testenv.Abs("/tools/.git")}} {
		s.json(http.MethodPost, "/api/assets", map[string]any{"slug": a.slug, "kind": "image", "name": a.slug, "project": a.project}, http.StatusOK, nil)
		s.publishImage(a.slug)
	}

	char06 := s.dialWS("?after=0&asset=char-06", nil)
	game := s.dialWS("?after=0&project="+url.QueryEscape(testenv.Abs("/game/.git")), nil)
	if e := readEvent(t, char06); e.Asset != "char-06" || e.Type != "version.published" {
		t.Errorf("char-06's first event %+v", e)
	}
	for _, want := range []string{"char-06", "char-07"} {
		if e := readEvent(t, game); e.Asset != want || e.Type != "version.published" {
			t.Errorf("an event of game %+v, want %s's version", e, want)
		}
	}
	plan := s.dialWS("?asset=plan", nil)

	s.newThread("plan", map[string]any{"body": "a plan thread"})
	s.newThread("char-07", map[string]any{"body": "a char-07 thread"})
	s.newThread("char-06", map[string]any{"body": "a char-06 thread"})
	if e := readEvent(t, char06); e.Asset != "char-06" || e.Type != "thread.created" {
		t.Errorf("char-06's next event %+v, want its thread", e)
	}
	for _, want := range []string{"char-07", "char-06"} {
		if e := readEvent(t, game); e.Asset != want || e.Type != "thread.created" {
			t.Errorf("game's next event %+v, want %s's thread", e, want)
		}
	}
	if e := readEvent(t, plan); e.Asset != "plan" || e.Type != "thread.created" {
		t.Errorf("plan's first event without after %+v, want its new thread, not its version", e)
	}
}

// A wrong after= or an unknown asset is refused before the upgrade, with the
// API's errors.
func TestWSRefusesBadQueries(t *testing.T) {
	s := newTestServer(t)
	for _, q := range []string{"?after=-1", "?after=x", "?after=1.5"} {
		if got := s.errorOf(http.MethodGet, "/api/ws"+q, nil, http.StatusBadRequest); got != "after must be a whole number of at least 0" {
			t.Errorf("%s: %q", q, got)
		}
	}
	if got := s.errorOf(http.MethodGet, "/api/ws?asset=nope", nil, http.StatusNotFound); got != "no asset nope" {
		t.Errorf("an unknown asset: %q", got)
	}
	if _, err := s.tryWS("?asset=nope", nil); !isStatus(err, http.StatusNotFound) {
		t.Errorf("dialing an unknown asset: %v, want 404", err)
	}
}

// A page on another site may not open the socket, though it reaches
// 127.0.0.1; one from this server may, and so may a client that sends no
// Origin, such as the CLI.
func TestWSRefusesOtherSite(t *testing.T) {
	s := newTestServer(t)
	origin := func(o string) *websocket.DialOptions {
		return &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {o}}}
	}
	for _, o := range []string{"http://evil.example", "http://127.0.0.1:7721", "null"} {
		if _, err := s.tryWS("", origin(o)); !isStatus(err, http.StatusForbidden) {
			t.Errorf("Origin %s: %v, want 403", o, err)
		}
	}
	if _, err := s.tryWS("", &websocket.DialOptions{Host: "evil.example:7720"}); !isStatus(err, http.StatusForbidden) {
		t.Errorf("Host evil.example: %v, want 403", err)
	}
	s.dialWS("", origin("http://"+s.cfg.HostPort()))
	s.dialWS("", nil)
}

// A client whose 256 events wait unsent is closed with 1013, after what was
// sent; a client that keeps up goes on.
func TestSlowClientClosed1013(t *testing.T) {
	s := newTestServer(t)
	for _, slug := range []string{"char-06", "plan"} {
		s.publishImage(slug)
	}
	// Small socket buffers stop the server's writes to a client that reads
	// nothing after a few frames, so the events wait in its send buffer.
	small := httptest.NewUnstartedServer(s.srv)
	small.Listener = smallBuffers{small.Listener}
	small.Start()
	t.Cleanup(small.Close)
	slowServer := *s
	slowServer.ts = small
	dialer := &net.Dialer{Control: func(_, _ string, c syscall.RawConn) error {
		var err error
		if cerr := c.Control(func(fd uintptr) {
			err = shrinkRecvBuf(fd)
		}); cerr != nil {
			return cerr
		}
		return err
	}}
	slow := slowServer.dialWS("?asset=char-06", &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{DialContext: dialer.DialContext}},
	})
	probe := s.dialWS("?asset=plan", nil)
	// once the probe has its first event, its log is read and every next
	// event comes from the hub, after the hub passed on those before it
	s.emitOn("plan", 1)
	readEvent(t, probe)

	const burst = 1000
	start := s.lastEventID()
	s.emitOn("char-06", burst)
	end := s.lastEventID()
	s.emitOn("plan", 1)
	readEvent(t, probe)

	ctx, cancel := context.WithTimeout(t.Context(), hang)
	defer cancel()
	// the slow client gets the burst from its start, in order, until 1013
	got := start
	var err error
	for {
		var e api.Event
		if err = wsjson.Read(ctx, slow, &e); err != nil {
			break
		}
		if e.ID != got+1 || e.Asset != "char-06" {
			t.Fatalf("the slow client got %+v after event %d", e, got)
		}
		got = e.ID
	}
	if websocket.CloseStatus(err) != websocket.StatusTryAgainLater {
		t.Fatalf("the slow client ends with %v after %d frames, want 1013", err, got-start)
	}
	if got-start >= burst {
		t.Errorf("the slow client got %d frames before 1013, want fewer than the %d sent", got-start, burst)
	}
	s.emitOn("plan", 1)
	if e := readEvent(t, probe); e.Asset != "plan" {
		t.Errorf("the probe's next event %+v", e)
	}

	// connecting again after the last event it got, it gets exactly the
	// rest of the burst, then the next new event
	again := s.dialWS("?asset=char-06&after="+itoa(got), nil)
	for id := got + 1; id <= end; id++ {
		if e := readEvent(t, again); e.ID != id || e.Asset != "char-06" {
			t.Fatalf("after reconnecting: event %+v, want event %d of char-06", e, id)
		}
	}
	s.emitOn("char-06", 1)
	if e := readEvent(t, again); e.ID != s.lastEventID() {
		t.Errorf("after the rest of the burst: event %+v, want the new event %d", e, s.lastEventID())
	}
}

// lastEventID is the ID of the newest event in the log.
func (s *testServer) lastEventID() int64 {
	s.t.Helper()
	id, err := s.st.LastEventID(s.t.Context())
	if err != nil {
		s.t.Fatal(err)
	}
	return id
}

// smallBuffers makes each accepted connection's send buffer small.
type smallBuffers struct{ net.Listener }

func (l smallBuffers) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if err := c.(*net.TCPConn).SetWriteBuffer(4096); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// The server pings; a client that answers stays connected, one that does
// not is closed after two pings without a pong. The one that answers has all
// the time to: only its pings come often.
func TestWSPings(t *testing.T) {
	pinged := func(answer bool) (*websocket.Conn, *testServer, <-chan struct{}) {
		s := newTestServer(t)
		s.srv.pingEvery, s.srv.pongWait = 20*time.Millisecond, hang
		if !answer {
			s.srv.pongWait = 20 * time.Millisecond
		}
		s.publishImage("char-06")
		pings := make(chan struct{}, 100)
		return s.dialWS("?asset=char-06", &websocket.DialOptions{OnPingReceived: func(context.Context, []byte) bool {
			select {
			case pings <- struct{}{}:
			default:
			}
			return answer
		}}), s, pings
	}
	ctx, cancel := context.WithTimeout(t.Context(), hang)
	defer cancel()

	dead, _, silent := pinged(false)
	if _, _, err := dead.Read(ctx); websocket.CloseStatus(err) != -1 || ctx.Err() != nil {
		t.Errorf("the silent client ends with %v, want its connection closed", err)
	}
	if len(silent) < missedPongs {
		t.Errorf("the silent client was closed after %d pings, want %d", len(silent), missedPongs)
	}

	alive, s, answering := pinged(true)
	read := make(chan error, 1)
	go func() {
		_, _, err := alive.Read(ctx)
		read <- err
	}()
	for n := range missedPongs + 2 {
		select {
		case <-answering:
		case err := <-read:
			t.Fatalf("the answering client ended after %d pings: %v", n, err)
		}
	}
	s.newThread("char-06", map[string]any{"body": "still there?"})
	if err := <-read; err != nil {
		t.Errorf("the answering client after %d pings: %v", missedPongs+2, err)
	}
}

// When the server stops, open sockets close with 1001.
func TestWSServerStopIsGoingAway(t *testing.T) {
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
	ctx, stop := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ctx, ln, RemoteListener{}) }()

	c, _, err := websocket.Dial(t.Context(), "ws://"+cfg.HostPort()+"/api/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	stop()
	readCtx, cancel := context.WithTimeout(t.Context(), hang)
	defer cancel()
	if _, _, err := c.Read(readCtx); websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Errorf("a socket when the server stops: %v, want 1001", err)
	}
	if err := <-served; err != nil {
		t.Errorf("Serve = %v", err)
	}
}

// isStatus tells whether err is a refusal with that status.
func isStatus(err error, status int) bool {
	se, ok := errors.AsType[*statusError](err)
	return ok && se.status == status
}
