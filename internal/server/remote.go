package server

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"

	"github.com/coder/websocket"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/remote"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/tunnel"
)

// The remote listener serves the page and the API to the owner's paired
// devices, at the one address the mode of remote access gives
// (config.Remote).

// cookieName is a paired device's cookie. The __Host- prefix keeps it to the
// remote address's host, over https, for the whole site.
const cookieName = "__Host-spiffa"

// addressSource tells the address devices reach Spiffa at: a host, with its
// port unless it is 443, as config.NormalHost writes it, and "" for none.
type addressSource interface {
	// Run follows the address until ctx ends.
	Run(ctx context.Context)
	// Host is the address as the last read found it, "" while it is down.
	Host() string
	// Known is the host the remote listener admits, the last one learnt.
	Known() string
	// Current is Host for links and pairing, read again first where the
	// address can move.
	Current(ctx context.Context) string
	// Refresh reads the address again where it can move.
	Refresh(ctx context.Context)
}

// admitRemote takes a request on the remote listener whose Host is the
// remote address, and gives it that address as its Host in the one form
// Spiffa keeps hosts in: the checks after it compare a browser's Origin with
// the Host, which a front door may pass on with its port or in capitals. A
// request for another Host is refused, and logged at most once a minute. One
// with an Authorization header is refused too: agents use the local address.
func (s *Server) admitRemote(r *http.Request) error {
	if !s.atRemote(r) {
		s.refused.Do(func() { s.logRefused(r) })
		return errBadHost
	}
	r.Host = requestHost(r)
	if _, ok := r.Header["Authorization"]; ok {
		return &statusError{status: http.StatusForbidden, msg: "agents use the local address"}
	}
	return nil
}

// atRemote tells whether a request names the remote address: the quick
// tunnel's is the last one a read learnt (a failed read keeps it), which is
// read again, at most once in 5 seconds, when the request names another.
func (s *Server) atRemote(r *http.Request) bool {
	host := requestHost(r)
	if host == "" {
		return false
	}
	addr := s.access().addr
	if host == addr.Known() {
		return true
	}
	addr.Refresh(r.Context())
	return host == addr.Known()
}

// requestHost is the Host a request names, in the form remote addresses are
// compared and kept in (config.NormalHost), "" for one that is not a host.
func requestHost(r *http.Request) string {
	host, err := config.NormalHost(r.Host)
	if err != nil {
		return ""
	}
	return host
}

// logRefused logs a request refused for its Host, with the address the
// listener answers to: a front door that rewrites the Host gets every
// request refused, and the two names tell why. It comes from the
// connection's address, not one a header names, and the log takes at most
// 300 characters of the Host, more than a host's name and port have.
func (s *Server) logRefused(r *http.Request) {
	const unlogged = "(refusals in the next minute go unlogged)"
	if known := s.access().addr.Known(); known != "" {
		log.Printf("remote listener: refused a request for %.300q from %s: it answers to %q only %s", r.Host, peerOf(r), known, unlogged)
		return
	}
	log.Printf("remote listener: refused a request for %.300q from %s: the quick tunnel's address is not known yet %s", r.Host, peerOf(r), unlogged)
}

// errTurnHere refuses a paired device that would turn remote access on or off.
var errTurnHere = &statusError{status: http.StatusForbidden, msg: "remote access is turned on and off on the local machine only"}

// remoteRoutes are what a browser reaches on the remote listener: anyone
// the pairing screen, POST /api/pair and the page's files; a paired device
// the routes that act for a caller, with a health that tells only the
// version. MCP, shutdown and the owner's routes for pairing links, devices
// and tokens are local only.
func (s *Server) remoteRoutes() http.Handler {
	routes := s.callerRoutes()
	routes.Handle("GET /api/health", handle(s.remoteHealth))
	routes.Handle("/api/remote", handle(func(http.ResponseWriter, *http.Request) error { return errTurnHere }))
	mux := http.NewServeMux()
	mux.Handle("GET /pair", handle(s.index))
	mux.Handle("POST /api/pair", handle(s.pair))
	notHere := handle(func(http.ResponseWriter, *http.Request) error { return notFound("not found") })
	mux.Handle("/mcp", notHere)
	mux.Handle("/mcp/", notHere)
	mux.Handle("/", s.paired(routes))
	return mux
}

// paired lets a request from a paired device through, as the device's
// principal (whoOf). Without a paired device's cookie it gets the page's
// files, which the pairing screen loads, a 401 from the API and a 303 to
// the pairing screen for a page.
func (s *Server) paired(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.sendPageFile(w, r) {
			return
		}
		var cookie string
		if c, err := r.Cookie(cookieName); err == nil {
			cookie = c.Value
		}
		who, err := s.svc.RemoteCaller(r.Context(), cookie, requestHost(r), s.clientIP(r))
		switch {
		case err == nil:
			unhurried(w)
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), whoKey{}, who)))
		case errors.Is(err, service.ErrUnauthorized) && !strings.HasPrefix(r.URL.Path, "/api/"):
			http.Redirect(w, r, "/pair", http.StatusSeeOther)
		default:
			fail(w, r, err)
		}
	})
}

// clientIP is the address of the visitor a request comes from, which
// pairing attempts are counted by and Devices lists: the connection's, or
// behind a front door the one it names, in the one header it sets itself.
// cloudflared passes on Cf-Connecting-Ip, which Cloudflare's edge sets and
// never takes from the visitor; a reverse proxy adds the address it saw at
// the end of X-Forwarded-For. Either is believed only from a loopback
// connection, as a front door on this machine makes, and only when it is
// one IP address. Direct mode has no front door, so it believes no header.
func (s *Server) clientIP(r *http.Request) string {
	peer := peerOf(r)
	if addr, err := netip.ParseAddr(peer); err != nil || !addr.IsLoopback() {
		return peer
	}
	var named string
	switch s.access().cfg.Remote.Mode {
	case config.RemoteQuickTunnel:
		if lines := r.Header.Values("Cf-Connecting-Ip"); len(lines) == 1 {
			named = lines[0]
		}
	case config.RemoteURL:
		if lines := r.Header.Values("X-Forwarded-For"); len(lines) > 0 {
			last := lines[len(lines)-1]
			named = last[strings.LastIndex(last, ",")+1:]
		}
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(named))
	if err != nil || addr.Zone() != "" {
		return peer
	}
	return addr.Unmap().String()
}

// peerOf is the address a request's connection comes from, without its
// port.
func peerOf(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// fromItsOwnPage tells whether a request's Origin is a page of the host it
// was sent to; a request without an Origin is not. Direct mode, which
// serves HTTPS alone, requires an https page. Behind a front door the scheme
// is not checked: the paired cookie is Secure and __Host-, and a socket
// carries only event metadata.
func fromItsOwnPage(r *http.Request) bool {
	origin, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && origin.Host != "" && origin.Host == r.Host && (r.TLS == nil || origin.Scheme == "https")
}

// remoteHealth tells a paired device what api.RemoteHealth holds, and no
// more.
func (s *Server) remoteHealth(w http.ResponseWriter, _ *http.Request) error {
	h := api.RemoteHealth{OK: true, Version: s.cfg.Version, UploadMax: s.cfg.UploadMax}
	now := s.access().cfg.Remote
	h.Remote.Mode, h.Remote.Stable = string(now.Mode), now.Stable()
	sendJSON(w, http.StatusOK, h)
	return nil
}

// remoteHost is the address devices reach Spiffa at now (service.RemoteHost),
// for links and pairing: none, with the reason, while remote access is off,
// while its listener is down, though the address may be known, and while no
// quick tunnel has one.
func (s *Server) remoteHost(ctx context.Context) (string, error) {
	a := s.access()
	if down := a.remoteDown(); down != nil {
		return "", down
	}
	if host := a.addr.Current(ctx); host != "" {
		return host, nil
	}
	return "", &service.RemoteDown{State: "down", Why: a.noAddress()}
}

// noAddress is why a quick tunnel has no address.
func (a *access) noAddress() string {
	if w, ok := a.addr.(*tunnel.Watcher); ok {
		if elsewhere := w.Elsewhere(); elsewhere != "" {
			return service.AnothersTunnel(a.cfg.Remote.Metrics, tunnel.Plain(elsewhere))
		}
	}
	return service.QuickTunnelDown
}

// errNoAnswerYet is why there is no pairing link for a quick tunnel that came
// up just now.
var errNoAnswerYet = &service.RemoteDown{State: "down", Why: "the quick tunnel's new address does not answer yet: try again in a moment"}

// pairingHost is remoteHost for a pairing link, which a device opens at once:
// a quick tunnel's new address is waited for until it answers.
func (s *Server) pairingHost(ctx context.Context) (string, error) {
	host, err := s.remoteHost(ctx)
	w, moves := s.access().addr.(*tunnel.Watcher)
	if err != nil || !moves {
		return host, err
	}
	waiting, cancel := context.WithTimeout(ctx, pairingWait)
	defer cancel()
	if w.Answers(waiting) != nil {
		return "", errNoAnswerYet
	}
	return s.remoteHost(ctx)
}

// remoteDown is why nothing answers remote access, whatever its address is,
// nil when something does.
func (a *access) remoteDown() *service.RemoteDown {
	if a.cfg.Remote.Mode == config.RemoteOff {
		return &service.RemoteDown{State: "off", Why: service.RemoteOffWhy}
	}
	if why := a.down.Load(); why != nil {
		return &service.RemoteDown{State: "down", Why: *why}
	}
	return nil
}

// remoteStatus is how remote access is, for local health: its address as the
// last read found it, so health never waits on cloudflared.
func (s *Server) remoteStatus() api.RemoteStatus {
	a := s.access()
	r := a.cfg.Remote
	status := api.RemoteStatus{Mode: string(r.Mode), Stable: r.Stable(), Host: a.addr.Host(), Listen: r.Listen,
		Listening: a.listening.Load(), Public: remote.Public(r.Listen)}
	if down := a.remoteDown(); down != nil {
		status.Why = down.Why
	} else if status.Host == "" {
		status.Why = a.noAddress()
	}
	if certs := a.certs.Load(); certs != nil {
		cert := certs.Status()
		status.Certificate = &cert
	}
	return status
}

// revoked and turnedOff are what a device's socket closes with once the device
// is revoked, which has its page ask to be paired again, and as remote access is
// turned off, which has it try again.
var (
	revoked   = websocket.CloseError{Code: websocket.StatusPolicyViolation, Reason: "this device was revoked"}
	turnedOff = websocket.CloseError{Code: websocket.StatusGoingAway, Reason: "remote access was turned off"}
)

// deviceSockets are the open sockets of paired devices, so that revoking a
// device closes its sockets at once.
type deviceSockets struct {
	mu   sync.Mutex
	open map[string]map[*websocket.Conn]bool
	// revoked are the devices revoked while the server runs, so a socket
	// that opens as its device is revoked closes too.
	revoked map[string]bool
	// off refuses every socket, while remote access is turned off (cut).
	off bool
}

func newDeviceSockets() *deviceSockets {
	return &deviceSockets{open: map[string]map[*websocket.Conn]bool{}, revoked: map[string]bool{}}
}

// add counts in an open socket of a device; when the device was revoked, or
// remote access turned off, it tells what the socket is to close with.
func (d *deviceSockets) add(device string, c *websocket.Conn) (refused *websocket.CloseError) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.revoked[device] {
		return &revoked
	}
	if d.off {
		return &turnedOff
	}
	if d.open[device] == nil {
		d.open[device] = map[*websocket.Conn]bool{}
	}
	d.open[device][c] = true
	return nil
}

// remove counts out a socket that closed.
func (d *deviceSockets) remove(device string, c *websocket.Conn) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.open[device], c)
	if len(d.open[device]) == 0 {
		delete(d.open, device)
	}
}

// cut closes every device's sockets, and any that opens until admit, as
// remote access is turned off.
func (d *deviceSockets) cut() {
	d.mu.Lock()
	d.off = true
	open := d.open
	d.open = map[string]map[*websocket.Conn]bool{}
	d.mu.Unlock()
	for _, sockets := range open {
		for c := range sockets {
			go func() { _ = c.Close(turnedOff.Code, turnedOff.Reason) }()
		}
	}
}

// admit lets devices open sockets again after cut.
func (d *deviceSockets) admit() {
	d.mu.Lock()
	d.off = false
	d.mu.Unlock()
}

// revoke closes a revoked device's sockets with 1008 (policy violation),
// without waiting for their clients to answer, and any it opens later.
func (d *deviceSockets) revoke(device string) {
	d.mu.Lock()
	d.revoked[device] = true
	open := d.open[device]
	delete(d.open, device)
	d.mu.Unlock()
	for c := range open {
		go func() { _ = c.Close(revoked.Code, revoked.Reason) }()
	}
}
