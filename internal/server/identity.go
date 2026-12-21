package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/service"
)

// whoKey is the request context's key for the caller (service.Who).
type whoKey struct{}

// whoOf is the caller of a request that identify or paired let through.
func whoOf(r *http.Request) service.Who {
	return whoIn(r.Context())
}

// whoIn is the caller of the request whose context, or a context that keeps
// its values (as tusd's hooks get), is ctx.
func whoIn(ctx context.Context) service.Who {
	who, _ := ctx.Value(whoKey{}).(service.Who)
	return who
}

// crossOrigin refuses a write a browser sends from another site.
var crossOrigin = http.NewCrossOriginProtection()

// errBadHost refuses a request whose Host is not the listener's.
var errBadHost = &statusError{status: http.StatusForbidden, msg: "bad host"}

// errAnotherSite refuses a request of another site's page.
var errAnotherSite = &statusError{status: http.StatusForbidden, msg: "cross-origin request refused"}

// door is a listener's checks in front of next: guard's, and then
//   - a write needs the X-Spiffa header (spiffaHeader) and must not come from
//     another site (http.CrossOriginProtection): its Origin, when it has
//     one, must name the Host the request was sent to.
//
// A write that has started finishes even when its client goes away. The
// API's JSON goes gzip-compressed to a client that accepts it (compress).
// Who calls is for identify, or on the remote listener paired, to tell.
func door(admit func(r *http.Request) error, next http.Handler) http.Handler {
	return guard(admit, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if write := r.Method != http.MethodGet && r.Method != http.MethodHead; write {
			if err := spiffaHeader(r); err != nil {
				fail(w, r, err)
				return
			}
			if err := sameSite(r); err != nil {
				fail(w, r, err)
				return
			}
			ctx = context.WithoutCancel(ctx)
		}
		ctx, cancel := context.WithTimeout(ctx, requestTimeout)
		defer cancel()
		compress(next).ServeHTTP(w, r.WithContext(ctx))
	}))
}

// guard is the checks every request on a listener passes first: every
// answer carries the security headers, admit refuses what the listener does
// not take, such as another Host, and the API answers no page of another
// site (fromAnotherSite), reads included: what a read names, such as a
// project's folder, is opened for it.
func guard(admit func(r *http.Request) error, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		// no other page may frame this one and trick a click on Resolve
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		if err := admit(r); err != nil {
			fail(w, r, err)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && fromAnotherSite(r) {
			fail(w, r, errAnotherSite)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// fromAnotherSite tells whether a browser sent r for a page of another site,
// another port of this machine or another name of the same domain among
// them: its Sec-Fetch-Site says so, or, where a browser sends none, as
// Chromium with a WebSocket, its Origin. A request whose Origin is Spiffa's
// own page is that page's, whatever the other header calls it. One with
// neither header is from no page: a program, or a browser that tells nothing,
// which sends no Origin with a read.
func fromAnotherSite(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return false
	case "":
		return len(r.Header.Values("Origin")) > 0 && !fromItsOwnPage(r)
	}
	return !fromItsOwnPage(r)
}

// agentDoor is the checks in front of MCP after guard's: a request must not
// come from another site. The agent's Bearer token, which MCP needs and a
// page on another site cannot send without a preflight, which fails, stands
// in for X-Spiffa; and a wait for feedback may last an hour, so the tools
// bound their own work. MCP's event streams keep Cache-Control: no-store.
func agentDoor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := sameSite(r); err != nil {
			fail(w, r, err)
			return
		}
		next.ServeHTTP(&noStore{ResponseWriter: w}, r)
	})
}

// noStore keeps an answer's Cache-Control at no-store when its handler sets
// its own, as the MCP SDK sets no-cache on its event streams. It flushes,
// and http.NewResponseController reaches the writer it wraps.
type noStore struct {
	http.ResponseWriter
	sent bool // the header is sent
}

// send sets Cache-Control as the header is sent.
func (w *noStore) send() {
	if !w.sent {
		w.sent = true
		w.Header().Set("Cache-Control", "no-store")
	}
}

func (w *noStore) WriteHeader(status int) {
	w.send()
	w.ResponseWriter.WriteHeader(status)
}

func (w *noStore) Write(b []byte) (int, error) {
	w.send()
	return w.ResponseWriter.Write(b)
}

func (w *noStore) FlushError() error {
	w.send()
	return http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *noStore) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// sameSite refuses a write a browser sends from another site.
func sameSite(r *http.Request) error {
	if crossOrigin.Check(r) != nil {
		return errAnotherSite
	}
	return nil
}

// spiffaHeader refuses a request without the X-Spiffa header, which a page on
// another site cannot send without a preflight, which fails.
func spiffaHeader(r *http.Request) error {
	if r.Header.Get("X-Spiffa") != "1" {
		return &statusError{status: http.StatusForbidden, msg: "missing X-Spiffa header"}
	}
	return nil
}

// frontDoorHeaders are what a front door adds to the requests it forwards.
var frontDoorHeaders = []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Real-Ip", "Cf-Connecting-Ip"}

// admitLocal takes a request on the local listener whose Host names this
// server, so a page on another site that reaches 127.0.0.1 through a DNS
// name of its own is refused. So is one that a front door forwarded, which
// its headers tell: whoever asks locally without a token is the owner, and
// nginx and Apache send the address they forward to as the Host. No client
// of Spiffa's own sends those headers.
func (s *Server) admitLocal(r *http.Request) error {
	for _, name := range frontDoorHeaders {
		if _, ok := r.Header[name]; ok {
			return &statusError{status: http.StatusForbidden, msg: "this is Spiffa's local address, which is for this machine alone: " + s.insteadOfLocal()}
		}
	}
	if r.Host != s.cfg.HostPort() && r.Host != "localhost:"+strconv.Itoa(s.cfg.Port) {
		return errBadHost
	}
	return nil
}

// insteadOfLocal says where devices, or the front door they come through,
// reach Spiffa, in place of the local listener.
func (s *Server) insteadOfLocal() string {
	switch r := s.access().cfg.Remote; r.Mode {
	case config.RemoteOff:
		return service.RemoteOffWhy
	case config.RemoteDirect:
		return "in direct mode devices open " + r.URL() + " themselves"
	default:
		return "point the front door to the remote listener, " + r.Listen + " (SPIFFA_REMOTE_LISTEN)"
	}
}

// identify tells next who calls (whoOf): a Bearer token makes the request
// that agent's; a request without one is the owner's, which needs no read
// of the database; an unknown token is refused with 401.
func (s *Server) identify(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, err := bearer(r)
		if err != nil {
			fail(w, r, err)
			return
		}
		who, err := s.svc.LocalCaller(r.Context(), token)
		if err != nil {
			fail(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), whoKey{}, who)))
	})
}

// bearer is the token of a request's "Authorization: Bearer <token>"
// header, "" when it has none.
func bearer(r *http.Request) (string, error) {
	values := r.Header.Values("Authorization")
	if len(values) == 0 {
		return "", nil
	}
	token, isBearer := strings.CutPrefix(values[0], "Bearer ")
	if len(values) > 1 || !isBearer || strings.TrimSpace(token) == "" {
		return "", &statusError{status: http.StatusUnauthorized, msg: "Authorization must be Bearer and an agent's token"}
	}
	return strings.TrimSpace(token), nil
}
