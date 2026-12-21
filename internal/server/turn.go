package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/tunnel"
)

// The owner turns remote access by quick tunnel on and off in Devices, or
// with spiffa remote, while the server runs. The server takes its remote
// listener first and has the tunnel started then, so the tunnel never leads
// to another program that holds that address; and it has the settings say
// so last, so that whatever cuts a turn short leaves remote access off.

// QuickTunnel sets up what the quick tunnel needs beside the server: the
// settings, cloudflared, and what runs it (install.QuickTunnel).
type QuickTunnel interface {
	// Fixed is why remote access is not the page's to turn on or off, ""
	// when it is.
	Fixed() string
	// Left tells whether a quick tunnel of this home's is set up or runs,
	// which Off and Stop end, whatever the settings say.
	Left() bool
	// Unread is what in the settings file does not read, and where, "" for
	// nothing: remote access is turned off all the same, and not on.
	Unread() string
	// Download is how many bytes turning it on downloads.
	Download() int64
	// Settings are remote access's in mode.
	Settings(mode config.RemoteMode) (config.Remote, error)
	// Prepare finds cloudflared or downloads it, Start runs it, and Keep has
	// the settings say that remote access is on.
	Prepare(ctx context.Context, progress func(done, total int64)) error
	Start(ctx context.Context) error
	Keep(ctx context.Context) error
	// Off has the settings say off, and Stop then ends cloudflared.
	Off(ctx context.Context) error
	Stop(ctx context.Context) error
	// Finish is Off and Stop for a turn that was cut short, and the mode it
	// turned to, "" for none.
	Finish(ctx context.Context) (cut config.RemoteMode, err error)
	// Ended tells whether the cloudflared that Start ran has ended, and
	// Trouble the failure it wrote of last, nil for none.
	Ended(ctx context.Context) bool
	Trouble(ctx context.Context) *tunnel.Failure
}

// How long the steps of a turn get: the address is there within seconds
// where the network lets cloudflared out.
const (
	addressWait = 90 * time.Second
	// endedEvery is how often a wait for the address looks whether
	// cloudflared has ended.
	endedEvery = time.Second
	stopTurn   = time.Minute
	// pairingWait is how long a pairing link is waited for at an address that
	// does not answer yet.
	pairingWait = 20 * time.Second
)

// turning is the turn of remote access under way, or how the last one ended.
type turning struct {
	quick QuickTunnel // nil where nothing sets it up
	wait  time.Duration
	// reach waits until an address answers from the internet (tunnel.Reach).
	reach func(ctx context.Context, host string) error

	mu sync.Mutex
	// step is what turning it on is at, "" when nothing turns: "download",
	// "start", "address" or "answer"; or "off" as it is turned off.
	step        string
	done, total int64
	// failure is why the last turn did not work, nil when it did, and
	// unfinished that it left something to take away, which an Off does.
	failure    *tunnel.Failure
	unfinished bool
	// cancel ends the turn on under way, which ended tells.
	cancel context.CancelFunc
	ended  chan struct{}
	// closed refuses another, as the server stops.
	closed bool
}

// UseReach has reach wait until a quick tunnel's new address answers from the
// internet, where New has tunnel.Reach do it. Call it before Serve.
func (s *Server) UseReach(reach func(ctx context.Context, host string) error) {
	s.turn.reach = reach
}

// UseQuickTunnel has the owner turn remote access on and off through q. Call
// it before Serve.
func (s *Server) UseQuickTunnel(q QuickTunnel) {
	s.turn.quick = q
}

// Steps of a turn.
const (
	stepDownload = "download"
	stepStart    = "start"
	stepAddress  = "address"
	stepAnswer   = "answer"
	stepOff      = "off"
)

// remoteAccess is how remote access is and whether it can be turned.
func (s *Server) remoteAccess() api.RemoteAccess {
	t := &s.turn
	t.mu.Lock()
	a := api.RemoteAccess{Step: t.step, Done: t.done, Total: t.total, Unfinished: t.unfinished}
	if t.failure != nil {
		a.Why, a.Detail, a.Help = t.failure.Why, tunnel.Plain(t.failure.Detail), t.failure.Help
	}
	t.mu.Unlock()
	a.Mode = string(s.Remote().Mode)
	if t.quick == nil {
		a.Fixed = "this server was started without it"
		return a
	}
	a.Settings = t.quick.Unread()
	a.Fixed = t.quick.Fixed()
	off := a.Mode == string(config.RemoteOff)
	if off && a.Step == "" && a.Fixed == "" && a.Why == "" && t.quick.Left() {
		// as where the settings were written by hand, or came from a backup
		a.Unfinished, a.Why = true, stillRuns
	}
	a.CanTurnOff = a.Mode == string(config.RemoteQuickTunnel) || a.Step != "" || a.Unfinished || t.quick.Left()
	if a.Fixed == "" && off && a.Step == "" {
		a.Download = t.quick.Download()
	}
	return a
}

// errTurning refuses a turn while another goes on.
var errTurning = &statusError{status: http.StatusConflict, msg: "remote access is being turned off: wait a moment"}

// getRemote answers how remote access is (api.RemoteAccess), for the owner.
func (s *Server) getRemote(w http.ResponseWriter, r *http.Request) error {
	if err := service.MayTurnRemote(whoOf(r)); err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, s.remoteAccess())
	return nil
}

// setRemote turns remote access on by quick tunnel, or off, for the owner.
// Turning it on goes on after the answer, 202, which the page follows with
// getRemote; turning it off has ended by the answer, and ends a turn on
// under way.
func (s *Server) setRemote(w http.ResponseWriter, r *http.Request) error {
	if err := service.MayTurnRemote(whoOf(r)); err != nil {
		return err
	}
	var in struct {
		Mode string `json:"mode"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	if a := s.remoteAccess(); a.Fixed != "" && !(a.CanTurnOff && in.Mode == string(config.RemoteOff)) {
		return &statusError{status: http.StatusConflict, msg: "remote access is not turned on or off here: " + a.Fixed}
	}
	switch config.RemoteMode(in.Mode) {
	case config.RemoteQuickTunnel:
		if err := s.turnOn(); err != nil {
			return err
		}
		sendJSON(w, http.StatusAccepted, s.remoteAccess())
	case config.RemoteOff:
		if err := s.turnOff(r.Context()); err != nil {
			return err
		}
		sendJSON(w, http.StatusOK, s.remoteAccess())
	default:
		return badRequest("mode is quick-tunnel or off")
	}
	return nil
}

// turnOn starts to turn remote access on, unless it is on or on its way: two
// at once are one.
func (s *Server) turnOn() error {
	t := &s.turn
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.closed:
		return &statusError{status: http.StatusServiceUnavailable, msg: errNotServing.Error()}
	case t.step == stepOff:
		return errTurning
	case t.step != "" || s.Remote().Mode != config.RemoteOff:
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.step, t.done, t.total, t.failure, t.unfinished = stepDownload, 0, 0, nil, false
	t.cancel, t.ended = cancel, make(chan struct{})
	go s.turnedOn(ctx)
	return nil
}

// at notes the step a turn is at.
func (t *turning) at(step string) {
	t.mu.Lock()
	t.step = step
	t.mu.Unlock()
}

// turnedOn turns remote access on, and takes back what it did when a step
// fails or ctx ends.
func (s *Server) turnedOn(ctx context.Context) {
	t := &s.turn
	defer close(t.ended)
	err := s.takeSteps(ctx)
	var failure, left *tunnel.Failure
	if err != nil {
		if ctx.Err() == nil {
			failure = failureOf(err)
			log.Printf("remote access was not turned on: %v", err)
		}
		if left = s.takeBack(); left != nil && failure != nil {
			failure.Why += " " + left.Why
			failure.Detail = strings.TrimPrefix(failure.Detail+"; "+left.Detail, "; ")
		} else if left != nil {
			failure = left
		}
	}
	t.mu.Lock()
	t.step, t.failure, t.unfinished = "", failure, left != nil
	t.cancel()
	t.mu.Unlock()
}

// failureOf is err in plain words, its own where it has them.
func failureOf(err error) *tunnel.Failure {
	if f, ok := errors.AsType[*tunnel.Failure](err); ok {
		return &tunnel.Failure{Why: f.Why, Detail: f.Detail, Help: f.Help}
	}
	return &tunnel.Failure{Why: "Something went wrong on this machine. Try again.", Detail: err.Error()}
}

func (s *Server) takeSteps(ctx context.Context) error {
	t := &s.turn
	err := t.quick.Prepare(ctx, func(done, total int64) {
		t.mu.Lock()
		t.done, t.total = done, total
		t.mu.Unlock()
	})
	if err != nil {
		return err
	}
	t.at(stepStart)
	r, err := t.quick.Settings(config.RemoteQuickTunnel)
	if err != nil {
		return err
	}
	if err := s.turnTo(r); err != nil {
		return err
	}
	if err := t.quick.Start(ctx); err != nil {
		return err
	}
	t.at(stepAddress)
	if err := s.awaitAddress(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return t.quick.Keep(ctx)
}

// awaitAddress waits until the quick tunnel has an address, and until that
// answers from the internet: a device that is told of it sooner does not find
// it, and may remember that.
func (s *Server) awaitAddress(ctx context.Context) error {
	w, ok := s.access().addr.(*tunnel.Watcher)
	if !ok {
		return errors.New("remote access was set up otherwise meanwhile")
	}
	waiting, cancel := context.WithTimeout(ctx, s.turn.wait)
	defer cancel()
	var watching sync.WaitGroup
	var ended atomic.Bool
	watching.Go(func() {
		for {
			select {
			case <-waiting.Done():
				return
			case <-time.After(endedEvery):
			}
			if s.turn.quick.Ended(waiting) {
				ended.Store(true)
				cancel()
			}
		}
	})
	connected := false
	err := w.Await(waiting)
	if err == nil {
		connected = true
		s.turn.at(stepAnswer)
		err = w.Answers(waiting)
	}
	cancel()
	watching.Wait()
	if err == nil || ctx.Err() != nil {
		return ctx.Err()
	}
	if elsewhere, ok := errors.AsType[tunnel.Elsewhere](err); ok {
		return &tunnel.Failure{Why: "The tunnel that started leads to something else on this machine, so Spiffa stopped it.", Detail: elsewhere.Error()}
	}
	said := s.turn.quick.Trouble(ctx)
	if said == nil {
		said = &tunnel.Failure{}
	}
	switch {
	case connected && !ended.Load():
		return &tunnel.Failure{Why: "Cloudflare gave this machine an address, but it does not answer. Try again in a few minutes.", Detail: said.Detail}
	case w.Host() != "" && !ended.Load():
		return &tunnel.Failure{Why: "This network does not let Spiffa's tunnel through to Cloudflare.", Detail: said.Detail, Help: tunnel.HelpNetwork}
	case said.Why != "":
		return said
	case ended.Load():
		return &tunnel.Failure{Why: "The connection to Cloudflare failed. Try again in a few minutes."}
	}
	return &tunnel.Failure{Why: "Cloudflare gave no address in time. Try again in a few minutes."}
}

// takeBack has remote access off, whatever had been set up, and is why not
// all of it is gone, nil when it is. The settings say off first, so that the
// next start is off whatever fails after that; nobody is let in from the next
// step on, whether or not the rest works.
func (s *Server) takeBack() *tunnel.Failure {
	ctx, cancel := context.WithTimeout(context.Background(), stopTurn)
	defer cancel()
	unsaved := s.turn.quick.Off(ctx)
	off, err := s.turn.quick.Settings(config.RemoteOff)
	if err != nil {
		off = config.Remote{Mode: config.RemoteOff, Metrics: s.Remote().Metrics}
	}
	err = s.turnTo(off)
	if errors.Is(err, errNotServing) {
		err = nil // nothing answers any more
	}
	return leftOf(unsaved, errors.Join(err, s.turn.quick.Stop(ctx)))
}

// stillRuns is what an Off tells that could not end the tunnel.
const stillRuns = "Remote access is off, and no device gets in, but its tunnel may still run."

// leftOf tells what an Off could not do, and logs it: save that remote access
// is off, or end the tunnel; nil when it did both.
func leftOf(unsaved, running error) *tunnel.Failure {
	err := errors.Join(unsaved, running)
	if err == nil {
		return nil
	}
	f := &tunnel.Failure{Why: stillRuns, Detail: strings.ReplaceAll(err.Error(), "\n", "; ")}
	if unsaved != nil {
		f.Why = "Remote access is off for now, but Spiffa could not save that, so it may be on again after a restart."
	}
	log.Printf("remote access was not turned off completely: %s", f.Detail)
	return f
}

// turnOff turns remote access off, and ends a turn on under way, also one
// that was done just as it was cancelled. What it could not take away it
// notes (turning.unfinished), and tries again when it is called again.
func (s *Server) turnOff(ctx context.Context) error {
	t := &s.turn
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return &statusError{status: http.StatusServiceUnavailable, msg: errNotServing.Error()}
	}
	if t.step == stepOff {
		t.mu.Unlock()
		return errTurning
	}
	if t.step != "" {
		cancel, ended := t.cancel, t.ended
		t.mu.Unlock()
		cancel()
		select {
		case <-ended:
			return s.turnOff(ctx)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if s.Remote().Mode == config.RemoteOff && !t.unfinished && !t.quick.Left() {
		t.failure = nil
		t.mu.Unlock()
		return nil
	}
	t.step, t.failure = stepOff, nil
	t.mu.Unlock()
	left := s.takeBack()
	t.mu.Lock()
	t.step, t.failure, t.unfinished = "", left, left != nil
	t.mu.Unlock()
	return nil
}

// finishTurn ends what a turn cut short with the server before this one
// left, and has Devices tell of one on its way on. Until it has, at names no
// other turn.
func (s *Server) finishTurn(ctx context.Context) {
	t := &s.turn
	cut, err := t.quick.Finish(ctx)
	failure := leftOf(nil, err)
	left := failure != nil
	if cut == config.RemoteQuickTunnel && !left {
		failure = &tunnel.Failure{Why: "Spiffa stopped before it was done."}
	}
	if cut != "" && s.Remote().Mode != config.RemoteOff {
		if off, err := t.quick.Settings(config.RemoteOff); err == nil {
			_ = s.turnTo(off)
		}
	}
	t.mu.Lock()
	t.step, t.failure, t.unfinished = "", failure, left
	t.mu.Unlock()
}

// stopTurning ends a turn on under way, as the server stops, and refuses
// another.
func (t *turning) stopTurning() {
	t.mu.Lock()
	t.closed = true
	cancel, ended, going := t.cancel, t.ended, t.step != "" && t.step != stepOff
	t.mu.Unlock()
	if going {
		cancel()
		<-ended
	}
}
