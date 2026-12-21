package server

import (
	"context"
	"log"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/service"
)

const (
	// cookieMaxAge is how long a browser keeps a paired device's cookie, in
	// seconds: 400 days, the most browsers allow.
	cookieMaxAge = 400 * 24 * 60 * 60
	// maxPairBody is the most bytes a pairing's body may have.
	maxPairBody = 4 << 10
	// maxPairAttempts is the most wrong pairing codes a visitor may try in
	// pairWindow.
	maxPairAttempts = 10
	pairWindow      = time.Minute
	// maxPairAttemptsAll is how many wrong ones all visitors together may try
	// at once; they get one back each second.
	maxPairAttemptsAll = 60
	// maxVisitors is the most visitors whose attempts are tracked.
	maxVisitors = 10000
)

// attempts limits how often a wrong pairing code may be tried, so that
// guesses cost a guesser time and the server little. The right code, 128
// random bits that work for 10 minutes, is never counted: nobody's guesses
// keep the owner's device from pairing. Each visitor may
// never more than 10 times in any minute: it has a bucket of 10 attempts,
// which may be used at once, and gets one back each minute, so in a minute it
// uses at most the 10 it had at the start, since less than one more comes
// back. All visitors together have a bucket of 60, filled by one a second,
// whatever number of addresses a guesser has. And at most maxVisitors are
// tracked: past it a new visitor is refused.
type attempts struct {
	mu          sync.Mutex
	by          map[string]*rate.Limiter // by visitorKey
	all         *rate.Limiter
	maxVisitors int
	swept       time.Time
	refused     rate.Sometimes // lets a refused visitor be logged once a minute
}

func newAttempts() *attempts {
	return &attempts{by: map[string]*rate.Limiter{}, all: rate.NewLimiter(rate.Every(time.Second), maxPairAttemptsAll),
		maxVisitors: maxVisitors, refused: rate.Sometimes{Interval: time.Minute}}
}

// visitorKey is what the attempts of the visitor at address ip are counted
// by: an IPv6 address's /64, which is one network's to choose addresses
// from, else the address.
func visitorKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if addr = addr.Unmap(); addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr, 64).Masked().String()
}

// allow counts an attempt at time now of the visitor with that key, and
// tells whether it may be made. An attempt refused counts for nobody, so a
// visitor that goes on past its own limit uses up no other's attempts. Once a
// minute it forgets the visitors whose attempts are all back, which loses
// nothing.
func (a *attempts) allow(visitor string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if now.Sub(a.swept) >= pairWindow {
		for key, l := range a.by {
			if l.TokensAt(now) >= maxPairAttempts {
				delete(a.by, key)
			}
		}
		a.swept = now
	}
	l := a.by[visitor]
	if l == nil {
		if len(a.by) >= a.maxVisitors {
			return false
		}
		l = rate.NewLimiter(rate.Every(pairWindow), maxPairAttempts)
	}
	if l.TokensAt(now) < 1 || a.all.TokensAt(now) < 1 {
		return false
	}
	a.by[visitor] = l
	return l.AllowN(now, 1) && a.all.AllowN(now, 1)
}

// pair claims a pairing code for the device that sends it to the remote
// listener, at the address its Host names, which admitRemote checked, and
// gives the device its cookie. Only a code that does not work counts as an
// attempt (attempts).
func (s *Server) pair(w http.ResponseWriter, r *http.Request) error {
	var in service.PairInput
	if err := decodeUpTo(w, r, &in, maxPairBody); err != nil {
		return err
	}
	works, err := s.svc.PairingCodeWorks(r.Context(), in.Code)
	if err != nil {
		return err
	}
	if visitor := visitorKey(s.clientIP(r)); !works && !s.pairLimit.allow(visitor, time.Now()) {
		s.pairLimit.refused.Do(func() { log.Printf("remote listener: too many pairing attempts from %s", visitor) })
		return &statusError{status: http.StatusTooManyRequests, msg: "too many pairing attempts: wait a minute"}
	}
	cookie, err := s.svc.Pair(r.Context(), in, requestHost(r), r.UserAgent())
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: cookie, Path: "/", MaxAge: cookieMaxAge,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	return done(w)
}

// newPairing makes a pairing link for the current remote address, which,
// for the owner only, is read again for it where it can move, and waited for
// where it is new (pairingHost).
func (s *Server) newPairing(w http.ResponseWriter, r *http.Request) error {
	at := s.access()
	p, err := s.svc.NewPairing(r.Context(), whoOf(r), s.pairingHost)
	if err != nil {
		return err
	}
	if now := s.access(); now != at && now.cfg.Remote.Mode == config.RemoteOff {
		// turned off as the link was made, which then works at no address, also
		// once remote access is on again
		s.endPairingCodes()
		return &statusError{status: http.StatusConflict, msg: service.RemoteOffWhy}
	}
	sendJSON(w, http.StatusCreated, p)
	return nil
}

// endPairingCodes ends every pairing link that is open, as remote access goes
// off: one on a screen somewhere lets nobody in when it is on again.
func (s *Server) endPairingCodes() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.svc.EndPairingCodes(ctx); err != nil {
		log.Printf("remote access is off, but the pairing links made before cannot be ended: %v", err)
	}
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) error {
	list, err := s.svc.Devices(r.Context(), whoOf(r))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, list)
	return nil
}

// revokeDevice revokes a device, whose open sockets close at once.
func (s *Server) revokeDevice(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if err := s.svc.RevokeDevice(r.Context(), whoOf(r), id); err != nil {
		return err
	}
	s.deviceSockets.revoke(id)
	return done(w)
}

// revokeDevicesElsewhere revokes every device paired at another address than
// host, the remote address now, and closes their sockets: their cookies work
// nowhere now, and the Devices list shows them revoked. The log tells how
// many, when any.
func (s *Server) revokeDevicesElsewhere(host string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ids, err := s.svc.RevokeDevicesElsewhere(ctx, host)
	if err != nil {
		log.Printf("remote access is at %s, but the devices paired at another address cannot be revoked: %v", host, err)
		return err
	}
	for _, id := range ids {
		s.deviceSockets.revoke(id)
	}
	if len(ids) > 0 {
		devices, pair := "devices", "pair"
		if len(ids) == 1 {
			devices, pair = "device", "pairs"
		}
		log.Printf("remote access is at %s: revoked %d %s paired at another address, which %s again", host, len(ids), devices, pair)
	}
	return nil
}

// revokeLater tries again, every revokeEvery until it works or ctx ends, to
// revoke the devices paired at another address than host, the settings'.
func (s *Server) revokeLater(ctx context.Context, host string) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.revokeEvery):
		}
		if s.revokeDevicesElsewhere(host) == nil {
			return
		}
	}
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) error {
	list, err := s.svc.Tokens(r.Context(), whoOf(r))
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, list)
	return nil
}

func (s *Server) newToken(w http.ResponseWriter, r *http.Request) error {
	var in service.TokenInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	t, err := s.svc.NewToken(r.Context(), whoOf(r), in)
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusCreated, t)
	return nil
}

func (s *Server) revokeToken(w http.ResponseWriter, r *http.Request) error {
	if err := s.svc.RevokeToken(r.Context(), whoOf(r), r.PathValue("id")); err != nil {
		return err
	}
	return done(w)
}
