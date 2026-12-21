package server

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/remote"
)

// maxRemoteHeader is the most bytes of a request's headers the remote
// listener reads.
const maxRemoteHeader = 64 << 10

// How long a stranger's request may hold its connection (hurry).
const (
	bodyLimit   = 10 * time.Second
	answerLimit = time.Minute
)

// hurry is the remote listener's checks and routes, next, with limits on how
// long a request may hold its connection, as anyone may send one and each
// connection takes a file, which local access needs too: bodyLimit to send
// its body, and answerLimit for its answer to be taken. paired lifts them
// once the device is known (unhurried). A request without a body has no
// limit to read: net/http reads on for the connection's next request while
// it answers one, and a limit there would end the connection's context, so
// that the requests after a slow answer fail.
func (s *Server) hurry(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, now := http.NewResponseController(w), time.Now()
		// a writer that is no connection's has no limits, nor needs any
		if r.Body != http.NoBody {
			_ = c.SetReadDeadline(now.Add(s.bodyLimit))
		}
		_ = c.SetWriteDeadline(now.Add(s.answerLimit))
		next.ServeHTTP(w, r)
	})
}

// unhurried lifts hurry's limits from the request w answers: a paired
// device's uploads, downloads and sockets take as long as they take.
func unhurried(w http.ResponseWriter) {
	c := http.NewResponseController(w)
	_ = c.SetReadDeadline(time.Time{})
	_ = c.SetWriteDeadline(time.Time{})
}

// RemoteListener is what Serve answers remote access on: the listener
// spiffa serve took (remote.Take), or Err, why it could not be taken. With
// neither, as in off mode, Serve serves local access alone and takes no
// address.
type RemoteListener struct {
	Listener net.Listener
	Err      error
}

// RemoteDown says why Serve with rl starts without remote access, "" when it
// starts with it or has none to serve: spiffa serve's first line tells it.
func (s *Server) RemoteDown(rl RemoteListener) string {
	return s.access().cannotServe(rl)
}

// cannotServe is why nothing can answer on rl, "" when something can.
func (a *access) cannotServe(rl RemoteListener) string {
	switch {
	case rl.Listener == nil && rl.Err == nil:
		return ""
	case a.certErr != nil:
		return noCertificate(a.certErr)
	case rl.Err != nil:
		return a.notTaken(rl.Err)
	}
	return ""
}

func noCertificate(err error) string {
	return fmt.Sprintf("the remote listener has no certificate: %v", err)
}

func (a *access) notTaken(err error) string {
	return fmt.Sprintf("the remote listener could not take %s: %v", a.cfg.Remote.Listen, err)
}

// newRemoteServer is the HTTP server of the remote listener, the same one
// whenever its address is taken again.
func (s *Server) newRemoteServer() *http.Server {
	return &http.Server{Handler: s.door, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: maxRemoteHeader,
		ErrorLog: log.New(&remoteErrors{handshakes: rate.Sometimes{Interval: time.Minute}}, "", 0)}
}

// openRemote is the listener remote access starts on, nil when it is down,
// which it notes with the reason. The listener it was given without a
// certificate to serve is let go: nothing answers on it.
func (a *access) openRemote(rl RemoteListener) net.Listener {
	if down := a.cannotServe(rl); down != "" {
		if rl.Listener != nil {
			_ = rl.Listener.Close()
		}
		a.down.Store(&down)
		return nil
	}
	return a.up(rl.Listener)
}

// serveRemote answers remote access on l until ctx ends, when the address is
// free by the time it returns. While it has no listener, as when l is nil,
// and once its listener stops, it tries to take the address every
// retakeEvery.
func (a *access) serveRemote(ctx context.Context, srv *http.Server, l net.Listener) {
	for {
		if l != nil {
			closed := make(chan struct{})
			closing := context.AfterFunc(ctx, func() {
				defer close(closed)
				_ = l.Close()
			})
			err := srv.Serve(l)
			if !closing() {
				a.listening.Store(false)
				<-closed
				return
			}
			// the reason first, so nobody is told that it is neither up nor down
			a.wentDown(fmt.Sprintf("the remote listener stopped: %v", err))
			a.listening.Store(false)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(a.s.retakeEvery):
		}
		l = a.retake()
	}
}

// retake takes the remote address again, nil while that fails. In direct
// mode it first reads the certificate, while the server has none.
func (a *access) retake() net.Listener {
	if a.cfg.Remote.Mode == config.RemoteDirect && a.certs.Load() == nil {
		certs, err := remote.NewCerts(a.cfg, nil)
		if err != nil {
			a.wentDown(noCertificate(err))
			return nil
		}
		a.certs.Store(certs)
	}
	l, err := remote.Take(a.cfg)
	if err != nil {
		a.wentDown(a.notTaken(err))
		return nil
	}
	log.Printf("the remote listener took %s", a.cfg.Remote.Listen)
	return a.up(l)
}

// up notes that remote access is served on l, and returns l, capped, and in
// direct mode with the TLS over it.
func (a *access) up(l net.Listener) net.Listener {
	l = newCapped(l, a.s.remoteConns)
	if a.cfg.Remote.Mode == config.RemoteDirect {
		l = tls.NewListener(l, a.certs.Load().TLSConfig())
	}
	a.down.Store(nil)
	a.listening.Store(true)
	return l
}

// wentDown notes why remote access is down, and logs it when it is not what
// it was down for already.
func (a *access) wentDown(why string) {
	if was := a.down.Swap(&why); was == nil || *was != why {
		log.Print(why)
	}
}

// remoteErrors is where the remote listener's HTTP server logs what goes
// wrong with its connections: to the log, with a failed TLS handshake told
// at most once a minute. Anyone who reaches direct mode's port can fail one,
// and a browser does each time it does not trust the certificate.
type remoteErrors struct{ handshakes rate.Sometimes }

func (e *remoteErrors) Write(p []byte) (int, error) {
	if from, ok := strings.CutPrefix(strings.TrimSuffix(string(p), "\n"), "http: TLS handshake error "); ok {
		e.handshakes.Do(func() {
			log.Printf("remote listener: a TLS handshake failed: %s (failures in the next minute go unlogged)", from)
		})
		return len(p), nil
	}
	return logLines{}.Write(p)
}
