package server

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/oserr"
	"github.com/spiffa/spiffa/internal/remote"
	"github.com/spiffa/spiffa/internal/tunnel"
)

// access is remote access in one mode: its settings, the address devices
// open, and how its listener is. Turning remote access on or off puts another
// in its place (Server.turnTo).
type access struct {
	s *Server
	// cfg is the server's, with this mode's Remote.
	cfg  config.Config
	addr addressSource // the remote address
	// listening tells that its listener is up, and down why remote access is
	// down, nil while it is up, or is off.
	listening atomic.Bool
	down      atomic.Pointer[string]
	// certs is direct mode's certificate, nil in the other modes and until
	// the settings' files load; certErr is why there was none at first.
	certs   atomic.Pointer[remote.Certs]
	certErr error
}

// newAccess is remote access as r gives it. Its address, by the mode:
// cloudflared names the quick tunnel's, which moves, and the devices paired at
// another address are revoked as it does; in url and direct mode the settings
// give it. Off mode has none, so the remote listener's checks admit nothing.
func (s *Server) newAccess(r config.Remote) *access {
	a := &access{s: s, cfg: s.cfg}
	a.cfg.Remote = r
	switch r.Mode {
	case config.RemoteQuickTunnel:
		w := tunnel.NewWatcher(r.Metrics, watchEvery)
		w.SetTo("http://" + r.Listen)
		w.OnNewHost(s.revokeDevicesElsewhere)
		w.SetReach(func(ctx context.Context, host string) error { return s.turn.reach(ctx, host) })
		a.addr = w
	case config.RemoteURL, config.RemoteDirect:
		a.addr = remote.Fixed(r.Host)
	default:
		a.addr = remote.Fixed("")
	}
	if r.Mode == config.RemoteDirect {
		certs, err := remote.NewCerts(a.cfg, nil)
		if err != nil {
			a.certErr = err // local access needs none; Serve tries again
		} else {
			a.certs.Store(certs)
		}
	}
	return a
}

// access is remote access now.
func (s *Server) access() *access { return s.now.Load() }

// Remote is how remote access is set up now: as the settings said when the
// server started, or as it was turned on or off since.
func (s *Server) Remote() config.Remote { return s.access().cfg.Remote }

// served is remote access being served: what ends it.
type served struct {
	free   func()                    // frees the listener's address
	finish func(ctx context.Context) // after free: requests in flight get until ctx ends
}

// serve follows a's address and answers on rl (RemoteListener), until served
// ends it. Where the settings give the address, it first revokes the devices
// paired at any other.
func (a *access) serve(rl RemoteListener) *served {
	s := a.s
	if a.cfg.Remote.Mode == config.RemoteOff {
		s.endPairingCodes()
	}
	following, stopFollowing := context.WithCancel(context.Background())
	var background sync.WaitGroup
	background.Go(func() { a.addr.Run(following) })
	if r := a.cfg.Remote; r.Stable() && s.revokeDevicesElsewhere(r.Host) != nil {
		// meanwhile it lets nobody in: a device's cookie works only at the
		// address it paired on
		background.Go(func() { s.revokeLater(following, r.Host) })
	}
	srv := s.newRemoteServer()
	serving, stop := context.WithCancel(following)
	var answered sync.WaitGroup
	if rl.Listener != nil || rl.Err != nil {
		// before local access is, so health tells of the remote listener
		// from its first answer
		l := a.openRemote(rl)
		answered.Go(func() { a.serveRemote(serving, srv, l) })
	}
	return &served{
		free: func() {
			stop()
			answered.Wait()
		},
		finish: func(ctx context.Context) {
			// anyone may hold a request open on the remote listener, so one
			// that does not finish is cut, and is no failure of the server's
			if srv.Shutdown(ctx) != nil {
				_ = srv.Close()
			}
			stopFollowing()
			background.Wait()
		},
	}
}

// errNotServing is turnTo's before Serve answers, and once it stops.
var errNotServing = errors.New("the server is stopping")

// turnTo has remote access go on as r gives it, at once: what serves it now
// ends, with the requests and sockets of devices in flight, and then r's
// listener answers, if it has one. An address that cannot be taken is an
// error, and leaves remote access off.
func (s *Server) turnTo(r config.Remote) error {
	s.serving.Lock()
	defer s.serving.Unlock()
	if s.running == nil {
		return errNotServing
	}
	off := r
	off.Mode, off.Listen, off.Host = config.RemoteOff, "", ""
	s.now.Store(s.newAccess(off)) // from now on its checks admit nobody
	s.running.free()
	s.deviceSockets.cut()
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	s.running.finish(ended)
	if r.Mode == config.RemoteOff {
		s.running = s.access().serve(RemoteListener{})
		return nil
	}
	a := s.newAccess(r)
	l, err := remote.Take(a.cfg)
	if err != nil {
		s.running = s.access().serve(RemoteListener{})
		f := &tunnel.Failure{Why: "Spiffa could not open the address that remote access needs on this machine.", Detail: a.notTaken(err), Help: tunnel.HelpInTheWay}
		if oserr.AddrInUse(err) {
			f.Why = "Another program on this machine uses the address that remote access needs. Close it and try again."
		}
		return f
	}
	s.deviceSockets.admit()
	s.now.Store(a)
	s.running = a.serve(RemoteListener{Listener: l})
	return nil
}
