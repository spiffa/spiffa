package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/spiffa/spiffa/internal/hub"
	"github.com/spiffa/spiffa/internal/service"
)

const (
	// pingEvery is how often the server pings a socket. A quick tunnel cuts
	// a WebSocket that is idle for 125 seconds.
	pingEvery = 25 * time.Second
	// missedPongs is how many pings in a row may go without a pong before
	// the server closes the socket.
	missedPongs = 2
)

// ws is GET /api/ws: a WebSocket of api.Event frames in a scope, ?asset=
// (a slug) and ?project=. It sends every event after the event ID ?after=
// first, or with no after only new ones, then each new event as it commits.
// A wrong after, an unknown asset and a page on another site are refused
// before the upgrade; on the remote listener, so is a socket without an Origin.
// A paired device's sockets close with 1008 when it is revoked.
func (s *Server) ws(w http.ResponseWriter, r *http.Request) error {
	who := whoOf(r)
	if !who.Local && !fromItsOwnPage(r) {
		return errAnotherSite
	}
	q := r.URL.Query()
	var after int64
	var err error
	if v := q.Get("after"); v != "" {
		after, err = number("after", v, 0)
	} else {
		after, err = s.svc.LastEventID(r.Context())
	}
	if err != nil {
		return err
	}
	scope, err := s.svc.EventScope(r.Context(), q.Get("project"), q.Get("asset"))
	if err != nil {
		return err
	}
	if !s.socketOpened() {
		return hub.ErrClosed // a 503 that says the server is stopping
	}
	defer s.sockets.Done()
	feed := s.hub.Follow(scope, after)
	defer feed.Close()
	// Accept refuses an Origin of another host, and answers its refusals
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return nil
	}
	if who.DeviceID != "" {
		if refused := s.deviceSockets.add(who.DeviceID, c); refused != nil {
			_ = c.Close(refused.Code, refused.Reason)
			return nil
		}
		defer s.deviceSockets.remove(who.DeviceID, c)
	}
	// the request's time limit is not the socket's: pings, the client and
	// the hub end it
	s.stream(context.WithoutCancel(r.Context()), c, feed)
	return nil
}

// stream sends the feed's events on c until one of them ends, then closes
// c: with 1013 when the client fell behind, which then connects again after
// the last event it got, and with 1001 when the server stops.
func (s *Server) stream(ctx context.Context, c *websocket.Conn, feed *hub.Feed) {
	ctx, cancel := context.WithCancel(ctx)
	// reads the client's pongs and close, and ends ctx when it goes away
	ctx = c.CloseRead(ctx)
	pinging := make(chan struct{})
	go func() {
		defer close(pinging)
		s.keepAlive(ctx, c, cancel)
	}()
	defer func() {
		cancel()
		<-pinging
	}()
	for {
		e, err := feed.Next(ctx)
		switch {
		case errors.Is(err, hub.ErrSlow):
			_ = c.Close(websocket.StatusTryAgainLater, "too slow: connect again after the last event")
			return
		case errors.Is(err, hub.ErrClosed):
			_, msg := service.Failure(err)
			_ = c.Close(websocket.StatusGoingAway, msg)
			return
		case err != nil && ctx.Err() != nil:
			// the client went away or stopped answering pings
			_ = c.CloseNow()
			return
		case err != nil:
			log.Printf("GET /api/ws: %v", err)
			_ = c.Close(websocket.StatusInternalError, service.FailedMessage())
			return
		}
		if err := wsjson.Write(ctx, c, service.EventOf(e)); err != nil {
			_ = c.CloseNow()
			return
		}
	}
}

// keepAlive pings c every s.pingEvery, which also keeps a quick tunnel from
// cutting it, and calls dead when missedPongs pings in a row get no pong
// within s.pongWait.
func (s *Server) keepAlive(ctx context.Context, c *websocket.Conn, dead context.CancelFunc) {
	ticker := time.NewTicker(s.pingEvery)
	defer ticker.Stop()
	for missed := 0; missed < missedPongs; {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		pingCtx, cancel := context.WithTimeout(ctx, s.pongWait)
		if c.Ping(pingCtx) != nil {
			missed++
		} else {
			missed = 0
		}
		cancel()
	}
	dead()
}

// socketOpened counts in the handler of a socket about to open, unless the
// server is stopping.
func (s *Server) socketOpened() bool {
	s.socketsMu.Lock()
	defer s.socketsMu.Unlock()
	if s.stopping {
		return false
	}
	s.sockets.Add(1)
	return true
}

// closeSockets closes the hub, so that every open socket closes with 1001,
// and waits until their handlers end or ctx does. No socket opens after it.
func (s *Server) closeSockets(ctx context.Context) {
	s.socketsMu.Lock()
	s.stopping = true
	s.socketsMu.Unlock()
	s.hub.Close()
	ended := make(chan struct{})
	go func() {
		s.sockets.Wait()
		close(ended)
	}()
	select {
	case <-ended:
	case <-ctx.Done():
	}
}
