package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/remote"
)

// loopback is a listener on a free port of 127.0.0.1.
func loopback(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

// freeAddr is a loopback address nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln := loopback(t)
	defer ln.Close()
	return ln.Addr().String()
}

// direct is remote access in direct mode at addr, with the certificate
// files cert and key, or a self-signed certificate when they are "".
func direct(addr, cert, key string) config.Remote {
	return config.Remote{Mode: config.RemoteDirect, Listen: addr, Host: addr, Cert: cert, Key: key}
}

// serveOn runs Serve with rl, beside a local listener, until stop or the
// test's end.
func (s *testServer) serveOn(rl RemoteListener) (stop func()) {
	s.t.Helper()
	return s.serveAt(loopback(s.t), rl)
}

func (s *testServer) serveAt(local net.Listener, rl RemoteListener) (stop func()) {
	s.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- s.srv.Serve(ctx, local, rl) }()
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		if err := <-served; err != nil {
			s.t.Errorf("Serve = %v", err)
		}
	}
	s.t.Cleanup(stop)
	return stop
}

// trusting is a browser that trusts the server's certificate, by no more
// than that certificate, and offers HTTP/2 too.
func (s *testServer) trusting() *http.Client {
	s.t.Helper()
	certs := s.srv.access().certs.Load()
	if certs == nil {
		s.t.Fatal("the server has no certificate")
	}
	cert, err := certs.TLSConfig().GetCertificate(nil)
	if err != nil {
		s.t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert.Leaf)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: true}
	s.t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, CheckRedirect: noRedirects.CheckRedirect}
}

// newDirectServer is a server in direct mode, serving on a loopback
// address, with a self-signed certificate; its page is at origin.
func newDirectServer(t *testing.T) (s *testServer, client *http.Client, origin string) {
	t.Helper()
	ln := loopback(t)
	s = newRemoteServer(t, direct(ln.Addr().String(), "", ""))
	s.serveOn(RemoteListener{Listener: ln})
	return s, s.trusting(), "https://" + ln.Addr().String()
}

// pairOver pairs a browser at origin, and returns its answer's cookie.
func (s *testServer) pairOver(client *http.Client, origin string) *http.Cookie {
	s.t.Helper()
	req := newRequest(s.t, http.MethodPost, origin+"/api/pair", map[string]string{"code": s.pairingCode(), "label": "Paired"})
	req.Header.Set("Origin", origin)
	req.Header.Set("X-Spiffa", "1")
	res, body := sendWith(s.t, client, req)
	if res.StatusCode != http.StatusOK || len(res.Cookies()) != 1 {
		s.t.Fatalf("pairing at %s: %d %s", origin, res.StatusCode, body)
	}
	return res.Cookies()[0]
}

// Direct mode serves HTTPS, TLS 1.2 or later and HTTP/1.1, and answers
// plain HTTP with a refusal alone, never a page.
func TestDirectServesTLSOnly(t *testing.T) {
	s, client, origin := newDirectServer(t)
	res, body := sendWith(t, client, newRequest(t, http.MethodGet, origin+"/pair", nil))
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "<title>Spiffa</title>") {
		t.Errorf("the pairing screen: %d %s", res.StatusCode, body)
	}
	if res.TLS == nil || res.TLS.Version < tls.VersionTLS12 || res.TLS.NegotiatedProtocol != "http/1.1" || res.ProtoMajor != 1 {
		t.Errorf("the connection %+v over %s, want TLS 1.2 or later and HTTP/1.1", res.TLS, res.Proto)
	}
	plain := strings.Replace(origin, "https://", "http://", 1)
	for _, path := range []string{"/pair", "/api/health", "/dist/app.js"} {
		res, body = sendWith(t, http.DefaultClient, newRequest(t, http.MethodGet, plain+path, nil))
		if res.StatusCode != http.StatusBadRequest || string(body) != "Client sent an HTTP request to an HTTPS server.\n" {
			t.Errorf("plain HTTP to %s: %d %q, want Go's own 400", path, res.StatusCode, body)
		}
	}
	if _, err := tls.Dial("tcp", s.cfg.Remote.Listen, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}); err == nil {
		t.Error("a TLS 1.1 client got a connection")
	}
}

// A device pairs over direct mode's TLS, with the cookie it has through a
// front door, and comes in with it alone.
func TestDirectPairsOverTLS(t *testing.T) {
	s, client, origin := newDirectServer(t)
	cookie := s.pairOver(client, origin)
	if cookie.Name != "__Host-spiffa" || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Domain != "" {
		t.Errorf("the cookie %+v, want __Host-spiffa, Secure, HttpOnly, SameSite=Lax and Path=/", cookie)
	}
	health := newRequest(t, http.MethodGet, origin+"/api/health", nil)
	if res, body := sendWith(t, client, health); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("health without the cookie: %d %s, want 401", res.StatusCode, body)
	}
	health.AddCookie(cookie)
	if res, body := sendWith(t, client, health); res.StatusCode != http.StatusOK {
		t.Errorf("health with the cookie: %d %s", res.StatusCode, body)
	}
	if devices, err := s.st.Devices(t.Context()); err != nil || len(devices) != 1 || devices[0].Host != s.cfg.Remote.Host {
		t.Errorf("devices %+v (%v), want one paired at %s", devices, err, s.cfg.Remote.Host)
	}
}

// Live updates and uploads work over direct mode's TLS, and a socket is
// the HTTPS page's alone: a page on the same address over plain HTTP, which
// Spiffa never serves, is somebody else's.
func TestDirectSocketAndUploadsOverTLS(t *testing.T) {
	s, client, origin := newDirectServer(t)
	s.publishImage("char-06")
	cookie := s.pairOver(client, origin)
	dial := func(from string) (*websocket.Conn, error) {
		return dialWS(t, origin, "", &websocket.DialOptions{HTTPClient: client,
			HTTPHeader: http.Header{"Origin": {from}, "Cookie": {cookie.Name + "=" + cookie.Value}}})
	}
	for _, from := range []string{"", "null", "https://evil.example", strings.Replace(origin, "https://", "http://", 1)} {
		if _, err := dial(from); !isStatus(err, http.StatusForbidden) {
			t.Errorf("a socket from %q: %v, want 403", from, err)
		}
	}
	socket, err := dial(origin)
	if err != nil {
		t.Fatal(err)
	}
	th := s.newThread("char-06", map[string]any{"body": "too yellow"})
	if e := readEvent(t, socket); e.Thread != th.ID {
		t.Errorf("the socket got %+v, want the new thread", e)
	}

	req := tusCreate(func(method, path string, body any) *http.Request {
		req := newRequest(t, method, origin+path, body)
		req.Header.Set("Origin", origin)
		req.Header.Set("X-Spiffa", "1")
		req.AddCookie(cookie)
		return req
	}, 4, "a.txt", nil)
	res, body := sendWith(t, client, req)
	if at := res.Header.Get("Location"); res.StatusCode != http.StatusCreated || !strings.HasPrefix(at, origin+"/api/uploads/") {
		t.Errorf("an upload: %d %s, Location %q, want it under %s/api/uploads/", res.StatusCode, body, at, origin)
	}
}

// A remote address another program holds leaves local access alone, and is
// taken once it is free: the reason it was down goes, and the log tells
// once. A listener that stops is taken again too.
func TestRemoteListenerRetakesItsAddress(t *testing.T) {
	held := loopback(t)
	addr := held.Addr().String()
	r := remoteModes["url"]
	r.Listen = addr
	s := newRemoteServer(t, r)
	s.srv.retakeEvery = 20 * time.Millisecond
	_, errHeld := remote.Take(s.cfg)
	if errHeld == nil {
		t.Fatal("the held address was taken")
	}
	want := "the remote listener could not take " + addr + ": " + errHeld.Error()
	if got := s.srv.RemoteDown(RemoteListener{Err: errHeld}); got != want {
		t.Errorf("RemoteDown = %q, want %q", got, want)
	}
	stop := s.serveOn(RemoteListener{Err: errHeld})
	eventually(t, "the reason it is down", func() bool { return s.srv.access().down.Load() != nil })
	if got := *s.srv.access().down.Load(); got != want || s.srv.access().listening.Load() {
		t.Errorf("down %q, listening %t; want %q and not listening", got, s.srv.access().listening.Load(), want)
	}
	time.Sleep(100 * time.Millisecond) // some tries
	if logged := s.log.String(); strings.Contains(logged, "could not take") {
		t.Errorf("the reason the server started with, which its first line tells, is logged again:\n%s", logged)
	}

	held.Close()
	answers := func() bool {
		req := newRequest(t, http.MethodGet, "http://"+addr+"/", nil)
		req.Host = r.Host
		res, err := noRedirects.Do(req)
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == http.StatusSeeOther
	}
	eventually(t, "the remote listener to answer", answers)
	if !s.srv.access().listening.Load() || s.srv.access().down.Load() != nil {
		t.Errorf("listening %t, down %v after it took the address", s.srv.access().listening.Load(), s.srv.access().down.Load())
	}
	took := "the remote listener took " + addr + "\n"
	if n := strings.Count(s.log.String(), took); n != 1 {
		t.Errorf("the log has %d lines %q, want 1:\n%s", n, took, s.log)
	}
	stop()
	if ln, err := net.Listen("tcp", addr); err != nil {
		t.Errorf("%s is still taken after Serve: %v", addr, err)
	} else {
		ln.Close()
	}
}

// A remote listener that stops by itself is logged, and its address taken
// again.
func TestAStoppedRemoteListenerIsTakenAgain(t *testing.T) {
	ln := loopback(t)
	s := newRemoteServer(t, direct(ln.Addr().String(), "", ""))
	s.srv.retakeEvery = 300 * time.Millisecond
	s.serveOn(RemoteListener{Listener: ln})
	eventually(t, "the remote listener", s.srv.access().listening.Load)
	ln.Close()
	const stopped = "the remote listener stopped: "
	eventually(t, "the reason it is down", func() bool { d := s.srv.access().down.Load(); return d != nil && strings.HasPrefix(*d, stopped) })
	// the log tells it a moment after, and then that the address was taken,
	// from when on the listener is up
	took := "the remote listener took " + s.cfg.Remote.Listen + "\n"
	eventually(t, "the log to tell that it is up again", func() bool { return strings.Contains(s.log.String(), took) })
	eventually(t, "the remote listener again", func() bool { return s.srv.access().listening.Load() && s.srv.access().down.Load() == nil })
	if n := strings.Count(s.log.String(), stopped); n != 1 {
		t.Errorf("the log has %d lines %q, want 1:\n%s", n, stopped, s.log)
	}
	// over TLS, as before
	res, body := sendWith(t, s.trusting(), newRequest(t, http.MethodGet, "https://"+s.cfg.Remote.Listen+"/pair", nil))
	if res.StatusCode != http.StatusOK {
		t.Errorf("the pairing screen after: %d %s", res.StatusCode, body)
	}
	res, body = sendWith(t, http.DefaultClient, newRequest(t, http.MethodGet, "http://"+s.cfg.Remote.Listen+"/pair", nil))
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("plain HTTP after: %d %s, want 400", res.StatusCode, body)
	}
}

// Certificate files that do not load leave local access alone and nothing
// on the remote address, not plain HTTP nor a self-signed certificate; once
// they load, direct mode serves with them.
func TestCertificateErrorKeepsLocalServing(t *testing.T) {
	ln := loopback(t)
	addr, dir := ln.Addr().String(), t.TempDir()
	cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	s := newRemoteServer(t, direct(addr, cert, key))
	s.srv.retakeEvery = 20 * time.Millisecond
	s.serveOn(RemoteListener{Listener: ln})
	eventually(t, "the reason it is down", func() bool { return s.srv.access().down.Load() != nil })
	const want = "the remote listener has no certificate: reading SPIFFA_REMOTE_CERT "
	if got := *s.srv.access().down.Load(); !strings.HasPrefix(got, want) || s.srv.access().listening.Load() {
		t.Errorf("down %q, listening %t; want %q… and not listening", got, s.srv.access().listening.Load(), want)
	}
	s.json(http.MethodGet, "/api/health", nil, http.StatusOK, nil)
	if c, err := net.Dial("tcp", addr); err == nil {
		c.Close()
		t.Errorf("%s takes connections without a certificate", addr)
	}
	if _, err := os.Stat(filepath.Join(s.cfg.Home, remote.Dir)); err == nil {
		t.Errorf("files that do not load made a self-signed certificate")
	}

	// a certificate of the test's, as the user's files
	own := newRemoteServer(t, direct(addr, "", ""))
	for name, path := range map[string]string{"self-signed.crt": cert, "self-signed.key": key} {
		data, err := os.ReadFile(filepath.Join(own.cfg.Home, remote.Dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the remote listener", s.srv.access().listening.Load)
	if s.srv.access().down.Load() != nil || s.srv.access().certs.Load().Status().SelfSigned {
		t.Errorf("down %v, certificate %+v; want it up with the files'", s.srv.access().down.Load(), s.srv.access().certs.Load().Status())
	}
	if res, body := sendWith(t, s.trusting(), newRequest(t, http.MethodGet, "https://"+addr+"/pair", nil)); res.StatusCode != http.StatusOK {
		t.Errorf("the pairing screen: %d %s", res.StatusCode, body)
	}
}

// The remote listener reads at most 64 KiB of a request's headers, in every
// mode.
func TestRemoteHeadersAreBounded(t *testing.T) {
	s, client, origin := newDirectServer(t)
	behind := newRemoteServer(t, remoteModes["url"])
	ln := loopback(t)
	behind.serveOn(RemoteListener{Listener: ln})
	for name, c := range map[string]struct {
		client     *http.Client
		base, host string
	}{
		"direct": {client, origin, s.cfg.Remote.Host},
		"url":    {http.DefaultClient, "http://" + ln.Addr().String(), "spiffa.example.test"},
	} {
		for size, want := range map[int]int{32 << 10: http.StatusOK, 100 << 10: http.StatusRequestHeaderFieldsTooLarge} {
			req := newRequest(t, http.MethodGet, c.base+"/pair", nil)
			req.Host = c.host
			req.Header.Set("X-Long", strings.Repeat("x", size))
			if res, body := sendWith(t, c.client, req); res.StatusCode != want {
				t.Errorf("%s: a header of %d bytes: %d %.60s, want %d", name, size, res.StatusCode, body, want)
			}
		}
	}
}

// Anyone who reaches direct mode's port can fail a TLS handshake, as a
// browser does that does not trust the certificate: the log tells of one a
// minute.
func TestFailedHandshakesAreLoggedOnceAMinute(t *testing.T) {
	s, _, origin := newDirectServer(t)
	stranger := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	for range 5 {
		if res, err := stranger.Get(origin + "/pair"); err == nil {
			res.Body.Close()
			t.Fatal("a browser that does not trust the certificate got an answer")
		}
	}
	const line = "remote listener: a TLS handshake failed: "
	eventually(t, "the log to tell", func() bool { return strings.Contains(s.log.String(), line) })
	time.Sleep(50 * time.Millisecond) // for the others'
	logged := s.log.String()
	if n := strings.Count(logged, "TLS handshake"); n != 1 || !strings.Contains(logged, "(failures in the next minute go unlogged)\n") {
		t.Errorf("5 failed handshakes logged %d lines, want 1 that says so:\n%s", n, logged)
	}
}

// With no listener and no reason, Serve takes no remote address: a server
// that was given none, as in off mode, serves local access alone.
func TestServeTakesNoAddressItWasNotToldOf(t *testing.T) {
	r := remoteModes["url"]
	r.Listen = freeAddr(t)
	s := newRemoteServer(t, r)
	s.srv.retakeEvery = time.Millisecond
	s.serveOn(RemoteListener{})
	time.Sleep(50 * time.Millisecond)
	if c, err := net.Dial("tcp", r.Listen); err == nil {
		c.Close()
		t.Errorf("%s was taken", r.Listen)
	}
	if s.srv.access().listening.Load() || s.srv.access().down.Load() != nil || s.srv.RemoteDown(RemoteListener{}) != "" {
		t.Errorf("listening %t, down %v", s.srv.access().listening.Load(), s.srv.access().down.Load())
	}
}

// hurried is a server in url mode whose limits on a stranger's request are
// limit, serving on a real listener, with a page whose /dist/big.js is too
// big for the connection's buffers.
func hurried(t *testing.T, limit time.Duration) (s *testServer, addr string) {
	t.Helper()
	s = newRemoteServer(t, remoteModes["url"])
	page := maps.Clone(testPage)
	page["dist/big.js"] = &fstest.MapFile{Data: noise(32 << 20)}
	srv, err := New(s.cfg, s.srv.svc, s.srv.hub, page)
	if err != nil {
		t.Fatal(err)
	}
	s.srv = srv
	s.srv.bodyLimit, s.srv.answerLimit = limit, limit
	ln := loopback(t)
	s.serveOn(RemoteListener{Listener: ln})
	return s, ln.Addr().String()
}

// noise is n bytes that do not shrink.
func noise(n int) []byte {
	data := make([]byte, n)
	_, _ = rand.Read(data)
	return data
}

// raw sends a request as text on a connection of its own.
func raw(t *testing.T, addr, request string) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err := c.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(c, strings.ReplaceAll(request, "\n", "\r\n")); err != nil {
		t.Fatal(err)
	}
	return c
}

// A stranger cannot hold a connection: a body that does not come and an
// answer it does not take end after their limits, whatever its Host and path
// are, as each connection costs the server a file that local access needs
// too.
func TestAStrangerCannotHoldAConnection(t *testing.T) {
	_, addr := hurried(t, 200*time.Millisecond)
	for name, request := range map[string]string{
		"a body that does not come":                "POST /x HTTP/1.1\nHost: spiffa.example.test\nX-Spiffa: 1\nContent-Length: 9\n\n",
		"with another Host":                        "POST /x HTTP/1.1\nHost: evil.example\nContent-Length: 9\n\n",
		"a pairing that does not come":             "POST /api/pair HTTP/1.1\nHost: spiffa.example.test\nX-Spiffa: 1\nContent-Length: 9\n\n{",
		"a chunked body that stops":                "POST /api/pair HTTP/1.1\nHost: spiffa.example.test\nX-Spiffa: 1\nTransfer-Encoding: chunked\n\n1\n{\n",
		"an upload that does not come, no cookie":  "POST /api/uploads HTTP/1.1\nHost: spiffa.example.test\nX-Spiffa: 1\nContent-Length: 9\n\n",
		"an unread body under a method of its own": "BREW /x HTTP/1.1\nHost: spiffa.example.test\nContent-Length: 9\n\n",
	} {
		c := raw(t, addr, request)
		start := time.Now()
		if _, err := io.Copy(io.Discard, c); errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("%s: the connection is open after %s", name, time.Since(start))
		}
	}

	// an answer it does not take
	c := raw(t, addr, "GET /dist/big.js HTTP/1.1\nHost: spiffa.example.test\n\n")
	time.Sleep(time.Second)
	if n, err := io.Copy(io.Discard, c); errors.Is(err, os.ErrDeadlineExceeded) || n >= 32<<20 {
		t.Errorf("an answer nobody took for a second came whole (%d bytes, %v)", n, err)
	}
}

// The limits are a request's, not its connection's: after an answer a
// stranger took longer over than a body may take, the next request on the
// connection, a paired device's here, has its own.
func TestTheLimitsAreEachRequestsOwn(t *testing.T) {
	s, addr := hurried(t, 300*time.Millisecond)
	s.srv.answerLimit = 10 * time.Second
	paired := s.pairedAt("spiffa.example.test", "Paired")
	c := raw(t, addr, "GET /dist/big.js HTTP/1.1\nHost: spiffa.example.test\n\n")
	time.Sleep(600 * time.Millisecond)
	br := bufio.NewReader(c)
	for i, request := range []string{"", "GET /api/assets HTTP/1.1", "GET /api/assets HTTP/1.1"} {
		if request != "" {
			if _, err := fmt.Fprintf(c, "%s\r\nHost: spiffa.example.test\r\nCookie: __Host-spiffa=%s\r\n\r\n", request, paired.cookie); err != nil {
				t.Fatal(err)
			}
		}
		res, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatalf("answer %d on the connection: %v", i+1, err)
		}
		n, err := io.Copy(io.Discard, res.Body)
		if err != nil || res.StatusCode != http.StatusOK || i == 0 && n != 32<<20 {
			t.Errorf("answer %d on the connection: %d, %d bytes, %v", i+1, res.StatusCode, n, err)
		}
	}
}

// A paired device's downloads, ranges of them, uploads and sockets take as
// long as they take.
func TestAPairedDeviceIsNotHurried(t *testing.T) {
	const limit = 200 * time.Millisecond
	s, addr := hurried(t, limit)
	paired := s.pairedAt("spiffa.example.test", "Paired")
	const header = "\nHost: spiffa.example.test\nX-Spiffa: 1\nCookie: __Host-spiffa="
	data := noise(32 << 20)

	// an upload that comes in pieces
	c := raw(t, addr, "POST /api/blobs?name=big.bin HTTP/1.1"+header+paired.cookie+"\nOrigin: https://spiffa.example.test\nContent-Length: "+strconv.Itoa(len(data))+"\n\n")
	for i := range 4 {
		time.Sleep(limit)
		if _, err := c.Write(data[i*len(data)/4 : (i+1)*len(data)/4]); err != nil {
			t.Fatalf("piece %d of an upload: %v", i+1, err)
		}
	}
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil || res.StatusCode != http.StatusCreated {
		t.Fatalf("a slow upload: %+v, %v", res, err)
	}
	var b api.Blob
	if err := json.NewDecoder(res.Body).Decode(&b); err != nil || b.Size != int64(len(data)) {
		t.Fatalf("a slow upload: %+v, %v", b, err)
	}

	// downloads it takes slowly, whole and from the middle
	for name, c := range map[string]struct {
		rangeHeader string
		status      int
		want        []byte
	}{
		"whole":           {"", http.StatusOK, data},
		"from the middle": {"\nRange: bytes=1000000-", http.StatusPartialContent, data[1000000:]},
	} {
		conn := raw(t, addr, "GET /api/blobs/"+b.Hash+" HTTP/1.1"+header+paired.cookie+c.rangeHeader+"\n\n")
		time.Sleep(3 * limit)
		res, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatalf("a slow download, %s: %v", name, err)
		}
		got, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != c.status || !bytes.Equal(got, c.want) {
			t.Errorf("a slow download, %s: %d, %d of %d bytes, %v", name, res.StatusCode, len(got), len(c.want), err)
		}
	}

	// a socket with nothing to say for a while
	socket, err := dialWS(t, "http://"+addr, "", &websocket.DialOptions{Host: "spiffa.example.test",
		HTTPHeader: http.Header{"Origin": {"https://spiffa.example.test"}, "Cookie": {"__Host-spiffa=" + paired.cookie}}})
	if err != nil {
		t.Fatal(err)
	}
	s.publishImage("char-06")
	_ = readEvent(t, socket)
	time.Sleep(3 * limit)
	th := s.newThread("char-06", map[string]any{"body": "still there?"})
	for e := readEvent(t, socket); e.Thread != th.ID; e = readEvent(t, socket) {
	}
}

// A request a stranger still holds does not keep the server from stopping,
// nor make its stop a failure.
func TestAStrangersRequestDoesNotFailTheStop(t *testing.T) {
	s := newRemoteServer(t, remoteModes["url"])
	ctx, cancel := context.WithCancel(t.Context())
	again, err := New(s.cfg, s.srv.svc, s.srv.hub, testPage)
	if err != nil {
		t.Fatal(err)
	}
	again.stopWait = 300 * time.Millisecond
	local, ln := loopback(t), loopback(t)
	served := make(chan error, 1)
	go func() { served <- again.Serve(ctx, local, RemoteListener{Listener: ln}) }()
	raw(t, ln.Addr().String(), "POST /x HTTP/1.1\nHost: spiffa.example.test\nX-Spiffa: 1\nContent-Length: 9\n\n")
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("Serve waits for a stranger's request")
	}
}

// A server that is asked to stop has stopped well whatever it had to cut: one
// that fails its service's manager starts again, on a Mac beside the one that
// took its place. Its log says in a line what was cut.
func TestAStopThatCutsIsNoFailure(t *testing.T) {
	const wait = 300 * time.Millisecond
	for what, c := range map[string]struct {
		sends, says string
	}{
		"a request under way": {"POST /api/assets HTTP/1.1\nHost: 127.0.0.1:7720\nX-Spiffa: 1\nContent-Type: application/json\nContent-Length: 9\n\n",
			`asked to stop, and stopped: after 300ms this was under way still, and was cut: POST "/api/assets"`},
		"a connection that asks nothing": {"", "asked to stop, and stopped: after 300ms a connection with no request under way was open still, and was closed"},
	} {
		t.Run(what, func(t *testing.T) {
			s := newTestServer(t)
			s.srv.stopWait = wait
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			local := loopback(t)
			served := make(chan error, 1)
			go func() { served <- s.srv.Serve(ctx, local, RemoteListener{}) }()
			raw(t, local.Addr().String(), c.sends)
			time.Sleep(200 * time.Millisecond)
			cancel()
			select {
			case err := <-served:
				if err != nil {
					t.Errorf("Serve = %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Serve has not ended")
			}
			if said := s.log.String(); !strings.Contains(said, c.says) {
				t.Errorf("the log says\n%s\nwant %s", said, c.says)
			}
		})
	}
}

// failingListener is a listener whose end fails, as its system says it.
type failingListener struct{ net.Listener }

var errNotClosed = errors.New("the system would not")

func (l failingListener) Close() error {
	_ = l.Listener.Close()
	return errNotClosed
}

// What fails by itself as the server stops is a failure still.
func TestAStopThatFails(t *testing.T) {
	s := newTestServer(t)
	s.srv.stopWait = 300 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	local := loopback(t)
	go func() { served <- s.srv.Serve(ctx, failingListener{local}, RemoteListener{}) }()
	raw(t, local.Addr().String(), "")
	time.Sleep(100 * time.Millisecond)
	cancel()
	if err := <-served; !errors.Is(err, errNotClosed) {
		t.Errorf("Serve = %v, want why it failed", err)
	}
}

// The remote listener takes so many connections at once and no more, so that
// strangers' never take every file the process may open, which local access
// needs; the next comes in once one of them ends. A listener that is full
// stops as any other.
func TestRemoteConnectionsAreCapped(t *testing.T) {
	if n := remoteConns(); n < 1 || n > maxConns {
		t.Errorf("%d remote connections at most", n)
	}
	s := newRemoteServer(t, remoteModes["url"])
	s.srv.remoteConns = 3
	s.srv.stopWait = 300 * time.Millisecond
	ln := loopback(t)
	stop := s.serveOn(RemoteListener{Listener: ln})
	addr := ln.Addr().String()
	const held = "POST /x HTTP/1.1\nHost: spiffa.example.test\nX-Spiffa: 1\nContent-Length: 9\n\n"
	var holds []net.Conn
	for range 3 {
		holds = append(holds, raw(t, addr, held))
	}
	answered := make(chan error, 1)
	next := raw(t, addr, "GET /pair HTTP/1.1\nHost: spiffa.example.test\n\n")
	go func() {
		res, err := http.ReadResponse(bufio.NewReader(next), nil)
		if err == nil && res.StatusCode != http.StatusOK {
			err = fmt.Errorf("the pairing screen: %d", res.StatusCode)
		}
		answered <- err
	}()
	select {
	case err := <-answered:
		t.Fatalf("a 4th connection was taken (%v)", err)
	case <-time.After(300 * time.Millisecond):
	}
	holds[0].Close()
	select {
	case err := <-answered:
		if err != nil {
			t.Errorf("the 4th once one ended: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the 4th waits though one ended")
	}
	raw(t, addr, held) // full again, with one waiting
	raw(t, addr, held)
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	stop()
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("a full listener took %s to stop", took)
	}
}
