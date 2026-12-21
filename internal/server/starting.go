package server

import (
	"cmp"
	"errors"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
)

// StartingWhy is what every request but health's is answered with while the
// server starts.
const StartingWhy = "Spiffa is starting"

// Starting answers on the local listener while the server starts
// (WhileStarting).
type Starting struct {
	// Ready returns once those answers are done, and leaves the listener open
	// and ready for Serve: whoever connects meanwhile is served by it. Called
	// again, it does nothing.
	Ready     func()
	migrating atomic.Bool
}

// Migrating says whether the server migrates its database now, which health
// tells, so that whoever stops it waits for that.
func (s *Starting) Migrating(on bool) { s.migrating.Store(on) }

// Migrates tells whether it does.
func (s *Starting) Migrates() bool { return s.migrating.Load() }

// WhileStarting answers on the local listener ln until Ready is called, while
// spiffa serve waits for the server before it, unpacks its tools and opens
// its database, which takes as long as the disk needs, and a migration of a
// big one minutes. GET /api/health says who starts there, and where its log
// is (logs): a command then knows that the port is this Spiffa's, and waits.
// POST /api/shutdown ends the start (stop). Every other request is told that
// Spiffa is starting, and nothing else is given. The checks are the local
// listener's (guard, admitLocal).
func WhileStarting(cfg config.Config, logs string, ln *net.TCPListener, stop func()) *Starting {
	start := &Starting{}
	health := api.Health{Starting: true, Version: cfg.Version, PID: os.Getpid(), Home: cfg.Home, Log: logs, Local: true}
	s := &Server{cfg: cfg}
	s.now.Store(&access{s: s, cfg: cfg}) // admitLocal tells a front door its address
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: guard(s.admitLocal, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/health":
			now := health
			now.Migrating = start.migrating.Load()
			w.Header().Set("Retry-After", "1")
			sendJSON(w, http.StatusServiceUnavailable, now)
		case r.Method == http.MethodPost && r.URL.Path == "/api/shutdown":
			// a write, as to the running server (door)
			if err := cmp.Or(spiffaHeader(r), sameSite(r)); err != nil {
				fail(w, r, err)
				return
			}
			stop()
			_ = done(w)
		default:
			w.Header().Set("Retry-After", "1")
			// a page in a browser asks again by itself
			w.Header().Set("Refresh", "2")
			sendJSON(w, http.StatusServiceUnavailable, api.Error{Error: StartingWhy})
		}
	}))}
	srv.SetKeepAlivesEnabled(false) // each connection is done with its answer
	var open sync.WaitGroup
	srv.ConnState = func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			open.Add(1)
		case http.StateClosed:
			open.Done()
		}
	}
	lent := &lentListener{TCPListener: ln}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = srv.Serve(lent)
	}()
	start.Ready = sync.OnceFunc(func() {
		lent.back.Store(true)
		_ = ln.SetDeadline(time.Now()) // wakes Accept, and closes nothing
		<-ended
		// not http.Server.Shutdown, which drops a request that is just read;
		// a connection that asks nothing, as a browser keeps ready, holds up
		// no start
		answered := make(chan struct{})
		go func() {
			defer close(answered)
			open.Wait()
		}()
		select {
		case <-answered:
		case <-time.After(time.Second):
		}
		_ = srv.Close()
		<-answered
		_ = ln.SetDeadline(time.Time{})
	})
	return start
}

// lentListener is a listener lent to an http.Server, which never closes it,
// until back is set.
type lentListener struct {
	*net.TCPListener
	back atomic.Bool
}

func (l *lentListener) Accept() (net.Conn, error) {
	c, err := l.TCPListener.Accept()
	if err != nil && l.back.Load() && errors.Is(err, os.ErrDeadlineExceeded) {
		return nil, http.ErrServerClosed
	}
	return c, err
}

func (l *lentListener) Close() error { return nil }
