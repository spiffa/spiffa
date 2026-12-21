// Package server is Spiffa's HTTP server: it serves the page and the API on
// the local listener, and to paired devices on the remote listener, on top
// of the service layer.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/hub"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/tunnel"
)

const (
	// requestTimeout bounds a request's work, its git commands included; a
	// publish reads its files within a bound of its own
	// (service.IngestTimeout).
	requestTimeout = 2 * time.Minute
	// watchEvery is how often the server reads the quick tunnel's address.
	watchEvery = 30 * time.Second
	// retakeEvery is how often the server tries to take the remote
	// listener's address again while it is down.
	retakeEvery = 30 * time.Second
	// stopWait is how long open sockets and requests in flight get as the
	// server stops.
	stopWait = 5 * time.Second
)

// Server answers local access on the local listener, and paired devices on
// the remote listener, when the settings turn remote access on
// (config.Remote).
type Server struct {
	cfg   config.Config
	svc   *service.Service
	hub   *hub.Hub
	page  page
	local http.Handler // the local listener's checks and routes, MCP's too
	door  http.Handler // the remote listener's
	tus   http.Handler // the resumable uploads of both listeners (newTus)

	now atomic.Pointer[access] // remote access now
	// serving guards running, what serves remote access while Serve runs, and
	// nil otherwise.
	serving sync.Mutex
	running *served
	turn    turning // remote access turned on and off by the owner

	refused       rate.Sometimes // lets a refused Host be logged once a minute
	pairLimit     *attempts
	deviceSockets *deviceSockets

	quit     chan struct{} // closed when a client asks the server to stop
	quitOnce sync.Once
	closed   chan struct{} // closed once the ports are free

	pingEvery   time.Duration // how often a socket is pinged; tests shorten it
	pongWait    time.Duration // how long a ping's answer may take; tests shorten it
	revokeEvery time.Duration // how often a failed revocation is tried again; tests shorten it
	retakeEvery time.Duration // how often a remote address that is down is tried again; tests shorten it
	bodyLimit   time.Duration // how long a stranger's request may take to send its body (hurry); tests shorten it
	answerLimit time.Duration // how long it may take to take its answer; tests shorten it
	stopWait    time.Duration // how long requests in flight get as the server stops; tests shorten it
	inFlight    inFlight
	remoteConns int // the most connections the remote listener takes at once (capped); tests lower it
	socketsMu   sync.Mutex
	sockets     sync.WaitGroup // the handlers of open sockets
	stopping    bool           // closeSockets has run: no socket opens
}

// New prepares a server for svc, the hub on svc's store and the page in
// pageFS (dist/ and placeholder.html, as in web.Page), and makes the folder
// of partial uploads. Serve closes the hub when it stops.
func New(cfg config.Config, svc *service.Service, h *hub.Hub, pageFS fs.FS) (*Server, error) {
	p, err := newPage(pageFS, cfg.Version)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, svc: svc, hub: h, page: p, refused: rate.Sometimes{Interval: time.Minute},
		pairLimit: newAttempts(), deviceSockets: newDeviceSockets(),
		quit: make(chan struct{}), closed: make(chan struct{}), pingEvery: pingEvery, pongWait: pingEvery,
		revokeEvery: watchEvery, retakeEvery: retakeEvery,
		bodyLimit: bodyLimit, answerLimit: answerLimit, stopWait: stopWait, remoteConns: remoteConns()}
	s.turn.wait, s.turn.reach = addressWait, tunnel.NewReach().Await
	s.now.Store(s.newAccess(cfg.Remote))
	svc.OnDevicesRevoked(func(ids []string) {
		for _, id := range ids {
			s.deviceSockets.revoke(id)
		}
	})
	if s.tus, err = s.newTus(); err != nil {
		return nil, err
	}
	s.local = s.inFlight.keep(s.localRoutes())
	s.door = s.inFlight.keep(s.hurry(door(s.admitRemote, s.remoteRoutes())))
	return s, nil
}

// ServeHTTP answers a request on the local listener.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.local.ServeHTTP(w, r)
}

// Serve answers on local, and to remote access on rl, until ctx ends or a
// client asks the server to stop; meanwhile it follows the remote address
// where it moves. In direct mode the remote listener speaks HTTPS alone;
// without a certificate it is down. A remote listener that is down is tried
// again every 30 seconds, and local access goes on without it. Where the
// settings give the address, Serve revokes the devices paired at any other
// before it answers (access.serve). The ports are freed at once, the remote one first;
// open sockets close with 1001 and, with requests in flight, get 5 seconds
// to finish. What has not by then is cut, which the log tells and is no
// failure: the server was asked to stop, and has.
func (s *Server) Serve(ctx context.Context, local net.Listener, rl RemoteListener) error {
	s.serving.Lock()
	s.running = s.access().serve(rl)
	s.serving.Unlock()
	var finished sync.WaitGroup
	finishing, stopFinishing := context.WithCancel(context.Background())
	if s.turn.quick != nil {
		s.turn.at(stepOff)
		finished.Go(func() { s.finishTurn(finishing) })
	}
	local = &onceCloseListener{Listener: local}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(local) }()
	var serveErr error
	select {
	case serveErr = <-served:
	case <-ctx.Done():
	case <-s.quit:
	}
	stopFinishing()
	finished.Wait()
	s.turn.stopTurning()
	s.serving.Lock()
	running := s.running
	s.running = nil // nothing turns it on or off any more
	s.serving.Unlock()
	running.free()
	closeErr := local.Close()
	close(s.closed)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), s.stopWait)
	defer cancel()
	// http.Server.Shutdown does not wait for the sockets, which it no longer
	// serves once they are open
	s.closeSockets(shutdownCtx)
	err := srv.Shutdown(shutdownCtx)
	running.finish(shutdownCtx)
	if errors.Is(err, context.DeadlineExceeded) {
		log.Printf("asked to stop, and stopped: after %s %s", s.stopWait, s.inFlight.cut())
		_ = srv.Close()
		err = closeErr
	}
	if serveErr != nil {
		err = errors.Join(fmt.Errorf("serving: %w", serveErr), err)
	}
	if err != nil {
		return fmt.Errorf("stopping the server: %w", err)
	}
	return nil
}

// inFlight are the requests that are being answered, for the log to name those
// that the server's stop cut.
type inFlight struct {
	mu  sync.Mutex
	all map[*http.Request]string
}

// keep has next answer requests, each of them in flight meanwhile.
func (f *inFlight) keep(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		if f.all == nil {
			f.all = map[*http.Request]string{}
		}
		// the path is the visitor's text
		f.all[r] = fmt.Sprintf("%.20s %.300q", r.Method, r.URL.Path)
		f.mu.Unlock()
		defer func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			delete(f.all, r)
		}()
		next.ServeHTTP(w, r)
	})
}

// cut says what the stop cuts: the requests in flight, the first few by name,
// else a connection without one, as a browser keeps ready for its next.
func (f *inFlight) cut() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.all) == 0 {
		return "a connection with no request under way was open still, and was closed"
	}
	names := slices.Sorted(maps.Values(f.all))
	more := ""
	if most := 5; len(names) > most {
		more = fmt.Sprintf(" and %d more", len(names)-most)
		names = names[:most]
	}
	return "this was under way still, and was cut: " + strings.Join(names, ", ") + more
}

// onceCloseListener lets Serve free the port before http.Server.Shutdown
// closes the listener again.
type onceCloseListener struct {
	net.Listener
	once sync.Once
	err  error
}

func (l *onceCloseListener) Close() error {
	l.once.Do(func() { l.err = l.Listener.Close() })
	return l.err
}

// statusError is a refusal answered with its own status.
type statusError struct {
	status int
	msg    string
}

func (e *statusError) Error() string { return e.msg }

func notFound(msg string) error { return &statusError{status: http.StatusNotFound, msg: msg} }

func badRequest(msg string) error { return &statusError{status: http.StatusBadRequest, msg: msg} }

// statuses are the statuses that answer the kinds of failure
// (service.Failure); a failure of the server itself is a 500.
var statuses = map[service.Kind]int{
	service.Invalid:      http.StatusBadRequest,
	service.Unauthorized: http.StatusUnauthorized,
	service.Forbidden:    http.StatusForbidden,
	service.NotFound:     http.StatusNotFound,
	service.Conflict:     http.StatusConflict,
	service.TooLarge:     http.StatusRequestEntityTooLarge,
	service.Stopping:     http.StatusServiceUnavailable,
	service.TimedOut:     http.StatusGatewayTimeout,
}

// statusOf is the status that answers err, and its message: a route's own
// refusal (statusError) as it says, else by err's kind, with the message
// MCP answers the same error with.
func statusOf(err error) (int, string) {
	if se, ok := errors.AsType[*statusError](err); ok {
		return se.status, se.msg
	}
	kind, msg := service.Failure(err)
	if status, ok := statuses[kind]; ok {
		return status, msg
	}
	return http.StatusInternalServerError, msg
}

// fail answers a request with err; a failure of the server is logged, and
// answered without its details. A request whose client went away fails by
// that alone, so it is not logged: anyone could fill the log with them. The
// path, which is the visitor's text, is quoted and cut.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	status, msg := statusOf(err)
	if status == http.StatusInternalServerError && !errors.Is(r.Context().Err(), context.Canceled) {
		log.Printf("%.20s %.300q: %v", r.Method, r.URL.Path, err)
	}
	sendJSON(w, status, api.Error{Error: msg})
}

// handle makes a handler of a function that returns its failure.
func handle(fn func(w http.ResponseWriter, r *http.Request) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			fail(w, r, err)
		}
	})
}

// send writes a response; door set the headers every answer carries. The
// body goes in pieces: Windows takes a single write of any size into its own
// buffers, where a client that takes none of it would never meet the limit
// on its answer (hurry).
func send(w http.ResponseWriter, status int, body []byte, contentType string) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	for piece := range slices.Chunk(body, 64<<10) {
		if _, err := w.Write(piece); err != nil {
			return
		}
	}
}

func sendJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		log.Printf("encoding an answer: %v", err)
		status = http.StatusInternalServerError
		buf.Reset()
		_ = json.NewEncoder(&buf).Encode(api.Error{Error: service.FailedMessage()})
	}
	send(w, status, bytes.TrimSuffix(buf.Bytes(), []byte("\n")), "application/json; charset=utf-8")
}

// done is the answer to a write that has nothing else to say.
func done(w http.ResponseWriter) error {
	sendJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

// shutdown answers once the port is free, so the client can start the next
// server at once.
func (s *Server) shutdown(w http.ResponseWriter, _ *http.Request) error {
	s.quitOnce.Do(func() { close(s.quit) })
	select {
	case <-s.closed:
	case <-time.After(time.Second):
	}
	return done(w)
}
