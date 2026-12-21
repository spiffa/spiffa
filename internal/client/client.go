// Package client talks to the Spiffa server on the local port, and starts it
// when it is not running.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/svc"
)

const (
	// answerTimeout is how long the server on the port has to answer its
	// health. A Spiffa answers from the moment it has the port, while it
	// starts too (api.Health.Starting).
	answerTimeout = 10 * time.Second
	// requestTimeout bounds a request unless its caller gives another bound.
	requestTimeout = 2 * time.Minute
	// noticeAfter is how long a server may start before the user is told
	// that the command waits for it.
	noticeAfter = time.Second
	// endedAfter is how long a server that was starting gives no answer
	// before it counts as ended: one connection may break at any time.
	endedAfter = 1500 * time.Millisecond
	// failsEvery is how often the service of a server that does not answer is
	// asked whether it fails.
	failsEvery = 300 * time.Millisecond
)

var (
	// startWait is the longest a server may take to start: it unpacks its
	// tools, and migrates its database, which takes a slow disk minutes.
	startWait = 10 * time.Minute
	// silentWait is the longest until a server that was told to start has
	// the port, or one that was told to stop has left it.
	silentWait = 30 * time.Second
	// endWait is how long a server that starts has to end, once it was asked
	// to and does not migrate its database (EndStart).
	endWait = 10 * time.Second
)

// Client calls the server of one Config, as the owner, or as an agent once
// it has the agent's token (UseToken).
type Client struct {
	cfg   config.Config
	http  *http.Client
	token string
	// service runs the server of this home; nil without one (UseService).
	service *svc.Service
	// project is the checkout every request names as its project, "" for
	// none (UseProject).
	project string
	// notice tells the user what the client waits for; nil tells nobody.
	notice func(string)
	// toldEnding tells that the user was told that it waits for a server to
	// end, which is said once.
	toldEnding atomic.Bool
	// newer is the server of a newer Spiffa that Ensure left (NewerRuns).
	newer *api.Health
}

// New returns a client for the server cfg names.
func New(cfg config.Config) *Client {
	// no proxy: the server is on this machine
	return &Client{cfg: cfg, http: &http.Client{Transport: &http.Transport{Proxy: nil}}}
}

// UseToken makes the client's requests from now on the agent's whose token
// it is: they carry it as Authorization: Bearer.
func (c *Client) UseToken(token string) {
	c.token = token
}

// UseProject has every request from now on name folder, a checkout, as
// its project (the query project), unless the request names one itself.
func (c *Client) UseProject(folder string) {
	c.project = folder
}

// UseService has the service that spiffa install set up to run this home's
// server start and stop that server: Ensure starts the service, rather than
// a server of its own, when this is the program the service runs, and
// StopService stops it.
func (c *Client) UseService(s svc.Service) {
	c.service = &s
}

// Notify has tell say to the user what the client waits for, when that takes
// longer than a moment: a server that is starting.
func (c *Client) Notify(tell func(string)) {
	c.notice = tell
}

// HTTPError is the server's refusal of a request: its status, and the
// message it gave.
type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string { return e.Message }

// Do sends a request with the header writes need, within requestTimeout,
// and decodes the JSON answer into out. A refusal is an *HTTPError.
func (c *Client) Do(ctx context.Context, method string, path string, body any, out any) error {
	return c.DoWithin(ctx, requestTimeout, method, path, body, out)
}

// DoWithin is Do within limit, for a request that may take longer, such as
// a wait for feedback.
func (c *Client) DoWithin(ctx context.Context, limit time.Duration, method string, path string, body any, out any) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return c.do(ctx, method, path, body, out)
}

func (c *Client) do(ctx context.Context, method string, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding the request: %w", err)
		}
		reader = bytes.NewReader(data)
	}
	res, err := c.send(ctx, method, path, reader)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return fmt.Errorf("reading the answer to %s %s: %w", method, path, err)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("reading the answer to %s %s: %w", method, path, err)
	}
	return nil
}

// Download writes what a GET of path answers, such as a stored file
// (/api/blobs/<hash>), to w, within requestTimeout. A refusal is an
// *HTTPError.
func (c *Client) Download(ctx context.Context, path string, w io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	res, err := c.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if _, err := io.Copy(w, res.Body); err != nil {
		return fmt.Errorf("reading the answer to GET %s: %w", path, err)
	}
	return nil
}

// send sends a request with body, as the client's requests go, and returns
// a successful answer, whose body the caller closes; a refusal is an
// *HTTPError.
func (c *Client) send(ctx context.Context, method string, path string, body io.Reader) (*http.Response, error) {
	target, err := url.Parse(c.cfg.URL() + path)
	if err != nil {
		return nil, fmt.Errorf("building the request: %w", err)
	}
	// the server's router would clean such a path and redirect the request,
	// a write too, to another address, such as another asset's
	for segment := range strings.SplitSeq(target.Path, "/") {
		if segment == "." || segment == ".." {
			return nil, fmt.Errorf("%s names no address: a name in it has a . or .. segment", path)
		}
	}
	if q := target.Query(); c.project != "" && !q.Has("project") {
		q.Set("project", c.project)
		target.RawQuery = q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, fmt.Errorf("building the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Spiffa", "1")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 200 && res.StatusCode <= 299 {
		return res, nil
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, fmt.Errorf("reading the answer to %s %s: %w", method, path, err)
	}
	msg := string(data)
	var e api.Error
	if json.Unmarshal(data, &e) == nil && e.Error != "" {
		msg = e.Error
	}
	return nil, &HTTPError{Status: res.StatusCode, Message: msg}
}

// Health is the server on the port, or nil when nothing answers there; one
// that is Starting gives no other answer yet (Started waits for it).
// An answer that is not a Spiffa server's health is a Health with no Version.
// A program that takes the port and does not answer within answerTimeout is
// an error.
func (c *Client) Health(ctx context.Context) (*api.Health, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.URL()+"/api/health", nil)
	if err != nil {
		return nil, fmt.Errorf("building the request: %w", err)
	}
	res, err := c.http.Do(req)
	var data []byte
	if err == nil {
		// whatever answers on the port may send without end
		data, err = io.ReadAll(io.LimitReader(res.Body, 1<<16))
		res.Body.Close()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, PortHeld{say: c.cfg.URL() + " is held by a program that does not answer; set SPIFFA_PORT to a free port"}
	}
	if err != nil {
		return nil, nil
	}
	var h api.Health
	if json.Unmarshal(data, &h) != nil || res.StatusCode != http.StatusOK && !(res.StatusCode == http.StatusServiceUnavailable && h.Starting) {
		return &api.Health{}, nil
	}
	return &h, nil
}

// Started waits while the server h is starting, and returns it as it is
// then, or the one that came in its place; nil when it ended before it was
// ready, and none came. One that is not ready after
// startWait is an error, which says where its log is and how to stop it, and
// so is the end of ctx. It is never stopped from here: it may be migrating its
// database (EndStart).
func (c *Client) Started(ctx context.Context, h *api.Health) (*api.Health, error) {
	if h == nil || !h.Starting {
		return h, nil
	}
	since, told := time.Now(), false
	for answered := since; ; {
		waited := time.Since(since)
		if waited >= startWait {
			return nil, fmt.Errorf("Spiffa%s has been starting for %s and is not ready; see %s; spiffa stop ends it",
				inBrackets(h), waited.Round(time.Second), h.Log)
		}
		if !told && waited >= noticeAfter && c.notice != nil {
			c.notice("Spiffa is starting; waiting until it is ready (its log: " + h.Log + "; spiffa stop ends it)")
			told = true
		}
		if err := pause(ctx); err != nil {
			return nil, gaveUp{err, fmt.Sprintf("stopped waiting: Spiffa goes on starting%s; spiffa status tells how it is, %s what it does, and spiffa stop ends it", inBrackets(h), h.Log)}
		}
		now, err := c.Health(ctx)
		switch {
		case err != nil:
			return nil, err
		case now == nil:
			if time.Since(answered) >= endedAfter {
				return nil, nil
			}
		case c.CheckOurs(now) != nil:
			return nil, c.CheckOurs(now) // another program has its place
		case !now.Starting:
			return now, nil
		default:
			h, answered = now, time.Now() // or another that starts in its place
		}
	}
}

// gaveUp is a wait that its ctx ended, in words that say what goes on.
type gaveUp struct {
	err error
	say string
}

func (e gaveUp) Error() string { return e.say }
func (e gaveUp) Unwrap() error { return e.err }

// migrates is what the user is told who stops a server that migrates.
const migrates = "Spiffa is migrating its database, which is not cut short: waiting until that is done"

// EndStart ends the server h, this home's, which is starting: it is asked to
// stop, and waited for. While it migrates its database it is left to finish
// that, which the user is told; otherwise one that has not ended after endWait
// is killed for good (killed), as it does not listen, when it is proven to be
// this home's server. One that got ready meanwhile is asked once more.
func (c *Client) EndStart(ctx context.Context, h *api.Health) (killed bool, err error) {
	told := false
	asked := h
	_ = c.Shutdown(ctx)
	for until, gone := time.Now().Add(endWait), 0; ; {
		now, err := c.Health(ctx)
		switch {
		case err != nil:
			return killed, err
		case now == nil:
			// one connection may break at any time
			if gone++; gone > 2 {
				return killed, nil
			}
		case now.PID != h.PID || c.CheckOurs(now) != nil:
			return killed, nil // it ended, and another starts in its place
		case now.Migrating:
			if !told && c.notice != nil {
				c.notice(migrates)
			}
			told, until = true, time.Now().Add(endWait)
		case !now.Starting && asked.Starting:
			_ = c.Shutdown(ctx)
			asked, until = now, time.Now().Add(endWait)
		case time.Now().After(until) && (killed || !c.proven(h.PID)):
			return killed, c.DidNotStop(h)
		case time.Now().After(until):
			process, err := os.FindProcess(h.PID)
			if err == nil {
				err = process.Kill()
			}
			if err != nil {
				return false, fmt.Errorf("%w (%w)", c.DidNotStop(h), err)
			}
			killed, until = true, time.Now().Add(endWait)
		}
		if err := pause(ctx); err != nil {
			return killed, err
		}
	}
}

// CheckOurs refuses a server that is not Spiffa, or that keeps its reviews in
// another home: it is not this command's to use, and nothing is asked of it. A
// Spiffa of any version names its home, so a program that names none is none.
func (c *Client) CheckOurs(h *api.Health) error {
	if h.Version == "" || h.Home == "" {
		return PortHeld{say: c.cfg.URL() + " is another program; set SPIFFA_PORT to a free port"}
	}
	if !links.Same(h.Home, c.cfg.Home) {
		return PortHeld{Home: h.Home, say: fmt.Sprintf("port %d has the Spiffa server of %s; set SPIFFA_PORT to use %s", c.cfg.Port, h.Home, c.cfg.Home)}
	}
	return nil
}

// PortHeld is the error for a port that something else has.
type PortHeld struct {
	// Home is that of the Spiffa whose server it is, "" for another program.
	Home string
	say  string
}

func (e PortHeld) Error() string { return e.say }

// DidNotStop is the error for a server that is still running after it was
// asked to stop; an older server can refuse this version's request. It
// names the command that stops the process its health reported, on this OS.
func (c *Client) DidNotStop(h *api.Health) error {
	if !ownProcess(h.PID) {
		return fmt.Errorf("the server %s on %s did not stop: end it yourself", h.Version, c.cfg.URL())
	}
	return fmt.Errorf("the server %s on %s did not stop; stop it with: %s", h.Version, c.cfg.URL(), stopCommand(h.PID))
}

// Shutdown asks the server to stop.
func (c *Client) Shutdown(ctx context.Context) error {
	return c.Do(ctx, http.MethodPost, "/api/shutdown", nil, nil)
}

// Ensure makes sure that a server of this version or a newer one (Newer) runs
// for this home, and is ready: it starts one in the background when none runs,
// and replaces one of an older version, once that has started. One that ends before it is ready, as when
// spiffa stop ends it, is an error: who waited for it starts no other. When
// the service (UseService) runs this program, it starts the service, or
// restarts it in place of an older version, so that the server on the port is
// the service's. Where the service's manager cannot be reached, or runs
// another's (svc.Service.Ours), it starts a server of its own, which the
// service's takes over from once the manager starts that.
func (c *Client) Ensure(ctx context.Context) error { return c.ensure(ctx, false) }

// EnsureAny makes sure that a server runs for this home, of whatever version,
// for who only talks to the one that is there: the desktop app, and an agent's
// bridge, which runs on as Spiffa is updated. One that runs is left as it is,
// and the service is started whatever program it runs.
func (c *Client) EnsureAny(ctx context.Context) error { return c.ensure(ctx, true) }

func (c *Client) ensure(ctx context.Context, anyVersion bool) error {
	running, err := c.Running(ctx)
	if err != nil {
		return err
	}
	first := running
	if running, err = c.Started(ctx, running); err != nil {
		return err
	}
	if first != nil && running == nil {
		return fmt.Errorf("Spiffa%s ended before it was ready: it was stopped, or its log, %s, says why; spiffa start starts it", inBrackets(first), first.Log)
	}
	if running != nil {
		if err := c.CheckOurs(running); err != nil {
			return err
		}
		if Newer(running.Version, c.cfg.Version) {
			c.newer = running
		}
		if anyVersion || !Newer(c.cfg.Version, running.Version) {
			return nil
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("finding this program: %w", err)
	}
	is := func(h *api.Health) bool { return anyVersion || !Newer(c.cfg.Version, h.Version) }
	if (c.serviceRuns(exe) || anyVersion && c.service != nil) && c.service.Ours(ctx) == nil {
		start := c.service.Start
		if running != nil {
			start = c.service.Restart
		}
		err := c.saying(ctx, start)
		if err == nil {
			return c.await(ctx, c.service.Logs(c.cfg.Home), nil, c.serviceFails, is)
		}
		if ctx.Err() != nil || c.service.Kind.Session(ctx) == nil {
			return err
		}
	}
	if running != nil {
		_ = c.Shutdown(ctx) // an older server may refuse; the wait below tells
	}
	ended, err := Start(c.cfg, exe)
	if err != nil {
		return err
	}
	return c.await(ctx, svc.Kind("").Logs(c.cfg.Home), ended, nil, is)
}

// await waits until the server that was told to start answers: the one is
// tells by its health, once that is ready. ended, where it is not nil, closes
// when the process that was started ends; the server on the port may then be
// another command's, which started one at the same moment. fails, where it is
// not nil, is why the service that runs the server does not (serviceFails).
// logs is where the log of a server is that does not start.
func (c *Client) await(ctx context.Context, logs string, ended <-chan struct{}, fails func(context.Context) error, is func(*api.Health) bool) error {
	looked := time.Now()
	for until := time.Now().Add(silentWait); ; {
		over := time.Now().After(until)
		select {
		case <-ended:
			over = true
		default:
		}
		h, err := c.Running(ctx)
		if err != nil {
			return err
		}
		if h != nil && h.Starting {
			if h, err = c.Started(ctx, h); err != nil {
				return err
			}
			over = over || h == nil
		}
		switch {
		case h != nil && is(h):
			return nil
		case h != nil && over:
			return c.DidNotStop(h) // the one before still answers
		case over:
			return NotStarted{Logs: logs}
		case h == nil && fails != nil && time.Since(looked) >= failsEvery:
			if err := fails(ctx); err != nil {
				return NotStarted{Logs: logs, Why: err}
			}
			looked = time.Now()
		}
		if err := pause(ctx); err != nil {
			return gaveUp{err, "stopped waiting for the server to start; spiffa status tells how it is, and " + logs + " what it does"}
		}
	}
}

// NotStarted is the error for a server that was started and ended, or never
// answered.
type NotStarted struct {
	// Logs is where its log is, and Why what is known besides, nil for nothing.
	Logs string
	Why  error
}

func (e NotStarted) Error() string {
	if e.Why != nil {
		return fmt.Sprintf("the server did not start: %v; see %s", e.Why, e.Logs)
	}
	return "the server did not start; see " + e.Logs
}

func (e NotStarted) Unwrap() error { return e.Why }

// serviceFails is why the service runs no server, where its manager says that
// it fails (svc.ErrFailing): the manager starts it again and again, so a wait
// for it would only run out.
func (c *Client) serviceFails(ctx context.Context) error {
	if _, err := c.service.State(ctx); errors.Is(err, svc.ErrFailing) {
		return fmt.Errorf("%s: %w", c.service.Name, err)
	}
	return nil
}

// Restart stops this home's server, if one runs, and starts one again;
// restarted tells whether one ran and the next is ready. The service
// (UseService) that runs this home's server is restarted, whichever copy of
// Spiffa this is: stopped in favour of a server of this copy, it would be off
// until the next log in. Without one, or where its manager cannot be reached
// or runs another's (svc.Service.Ours), the next server is this version's, as
// Ensure starts it. A newer Spiffa's is that one's to restart. When no server
// runs after a failure, the error says so.
func (c *Client) Restart(ctx context.Context) (restarted bool, err error) {
	h, err := c.Running(ctx)
	if err != nil {
		return false, err
	}
	if h, err = c.Started(ctx, h); err != nil || h == nil {
		return false, err
	}
	if Newer(h.Version, c.cfg.Version) {
		return false, errors.New("Spiffa is not started again: " + OfNewer(h, c.cfg.Version))
	}
	if c.service != nil && c.service.Kind.Session(ctx) == nil && c.service.Ours(ctx) == nil {
		if err = c.saying(ctx, c.service.Restart); err == nil {
			err = c.await(ctx, c.service.Logs(c.cfg.Home), nil, c.serviceFails, func(now *api.Health) bool { return now.PID != h.PID })
		}
	} else if _, err = c.StopService(ctx); err == nil { // it tells of a server that systemd runs and that cannot be stopped from here
		if _, err = c.StopAndWait(ctx); err == nil {
			err = c.Ensure(ctx)
		}
	}
	if err == nil {
		return true, nil
	}
	if now, herr := c.Health(context.WithoutCancel(ctx)); herr == nil && now == nil {
		err = fmt.Errorf("%w (%w)", ErrStopped, err)
	}
	return false, err
}

// ErrStopped is the server that Restart stopped and could not start again.
var ErrStopped = errors.New("Spiffa is stopped: run spiffa start")

// serviceRuns tells whether the service runs the program exe.
func (c *Client) serviceRuns(exe string) bool {
	if c.service == nil {
		return false
	}
	program, err := os.Stat(c.service.Program)
	if err != nil {
		return false
	}
	this, err := os.Stat(exe)
	return err == nil && os.SameFile(program, this)
}

// StopService stops the service that runs this home's server, and returns
// its name; "" when there is none, when its manager runs another's under that
// name (svc.Service.Ours), or when the manager cannot be reached and the
// server that runs is not the manager's but one a command started, which
// Shutdown stops. A server systemd runs it would start again: that it cannot
// be stopped from here is an error.
func (c *Client) StopService(ctx context.Context) (name string, err error) {
	if c.service == nil || c.service.Ours(ctx) != nil {
		return "", nil
	}
	err = c.saying(ctx, c.service.Stop)
	if err == nil {
		return c.service.Name, nil
	}
	if ctx.Err() != nil || c.service.Kind.Session(ctx) == nil {
		return "", err
	}
	// the server's log tells who runs it: systemd's is the journal
	if h, herr := c.Running(ctx); herr == nil && h != nil && c.service.Kind == svc.Systemd && h.Log == c.service.Logs(c.cfg.Home) {
		return "", fmt.Errorf("systemd runs the server, and cannot be reached from here to stop it: %w", err)
	}
	return "", nil
}

// saying is act, which has the service's manager stop the server or start it,
// and tells the user what it waits for once that takes longer than a moment:
// the manager gives a server that stops the time a migration takes
// (svc.StopWait).
func (c *Client) saying(ctx context.Context, act func(context.Context) error) error {
	if c.notice == nil {
		return act(ctx)
	}
	looking, acted := context.WithCancel(ctx)
	told := make(chan struct{})
	go func() {
		defer close(told)
		said := ""
		for since := time.Now(); pause(looking) == nil; {
			if time.Since(since) < noticeAfter {
				continue
			}
			say := "Spiffa is stopping; waiting until it has (its log: " + c.service.Logs(c.cfg.Home) + ")"
			if h, err := c.Health(looking); err == nil && h != nil && h.Migrating {
				say = migrates
			}
			if looking.Err() == nil && say != said {
				c.notice(say)
				said = say
			}
		}
	}()
	err := act(ctx)
	acted()
	<-told
	return err
}

// Start runs exe serve in the background, detached from this terminal
// (startDetached, per OS), with its output appended to server.log. ended
// closes when that process ends while this one runs.
func Start(cfg config.Config, exe string) (ended <-chan struct{}, err error) {
	if err := os.MkdirAll(cfg.Home, 0o700); err != nil {
		return nil, fmt.Errorf("creating %s: %w", cfg.Home, err)
	}
	logPath := svc.Kind("").Logs(cfg.Home)
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", logPath, err)
	}
	defer log.Close()
	cmd := exec.Command(exe, "serve")
	cmd.Stdout = log
	cmd.Stderr = log
	// the server holds no directory a user may want to remove, and is told
	// where it is, as a relative SPIFFA_HOME would name another directory from there
	cmd.Dir = cfg.Home
	cmd.Env = append(os.Environ(), "SPIFFA_HOME="+cfg.Home, "SPIFFA_PORT="+strconv.Itoa(cfg.Port))
	if cmd, err = startDetached(cmd); err != nil {
		return nil, fmt.Errorf("starting the server: %w", err)
	}
	over := make(chan struct{})
	go func() {
		defer close(over)
		_ = cmd.Wait() // its log tells why it ended
	}()
	return over, nil
}

// StartDetached starts cmd so that it runs on when this program, its
// terminal or the task it runs in ends (startDetached, per OS), and is its
// process, for the caller to release or wait for.
func StartDetached(cmd *exec.Cmd) (*os.Process, error) {
	started, err := startDetached(cmd)
	if err != nil {
		return nil, err
	}
	return started.Process, nil
}

// Running reports this home's server, or nil when none answers.
func (c *Client) Running(ctx context.Context) (*api.Health, error) {
	h, err := c.Health(ctx)
	if err != nil || h == nil {
		return nil, err
	}
	return h, c.CheckOurs(h)
}

// Stopped is what Stop ended.
type Stopped struct {
	// Found tells whether a server of this home's ran. Service is the name of
	// the service that ran it, "" where none did.
	Found   bool
	Service string
	// Killed tells that one that was starting did not end by itself (EndStart).
	Killed bool
	// pid is its process, where that is proven to be this home's server, 0
	// otherwise.
	pid int
}

// Stop stops this home's server, whoever started it: the service's
// (StopService), and one that no service runs, also as it starts (EndStart).
// Ended waits until it is gone. That the user stopped it is kept (WasStopped).
func (c *Client) Stop(ctx context.Context) (s Stopped, err error) {
	undo := c.noteStop(ctx)
	defer func() {
		if err != nil {
			undo()
		}
	}()
	if s.Service, err = c.StopService(ctx); err != nil {
		return s, err
	}
	s.Found = s.Service != ""
	if c.cfg.Port == 0 {
		return s, nil // nothing tells where one would be
	}
	h, err := c.Running(ctx)
	if err != nil || h == nil {
		return s, err
	}
	s.Found, s.Service = true, ""
	if c.proven(h.PID) {
		s.pid = h.PID
	}
	if h.Starting {
		s.Killed, err = c.EndStart(ctx, h)
		return s, err
	}
	if err = c.Shutdown(ctx); err != nil && h.Version != c.cfg.Version {
		err = c.DidNotStop(h)
	}
	return s, err
}

// serverEnds is how long Ended waits for a server that was asked to stop: its
// requests have 5 seconds, and its jobs end at once. One that was not found
// does not end for it.
const (
	serverEnds = 30 * time.Second
	othersLock = 2 * time.Second
)

// Ended waits until no server holds the home, as one does until it has ended,
// after its port is free; found tells whether Stop found one to stop.
func (c *Client) Ended(ctx context.Context, found bool) error {
	wait := serverEnds
	if !found {
		wait = othersLock
	}
	ended, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	if found && c.notice != nil {
		later := time.AfterFunc(noticeAfter, c.tellEnding)
		defer later.Stop()
	}
	unlock, err := filelock.Lock(ended, filepath.Join(c.cfg.Home, "lock"))
	switch {
	case err == nil:
		unlock()
		return nil
	case found:
		return fmt.Errorf("the server does not end: %w", err)
	}
	return fmt.Errorf("a server of %s runs on another port than its settings name now, and did not say which: it and its quick tunnel run on; have SPIFFA_PORT name its port, and stop it again", c.cfg.Home)
}

// tellEnding tells the user, once, that the client waits for the server to end.
func (c *Client) tellEnding() {
	if !c.toldEnding.Swap(true) {
		c.notice("Spiffa is stopping; waiting until it has ended")
	}
}

// Gone waits until the process of the server that Stop found is gone: until
// then Windows lets nothing replace its program, as an installer does that runs
// spiffa stop. One that let go of the home may stay in the system's list, as in
// a container where nobody waits for it: it has ended. Once it is gone another
// server may hold the home already, which is not waited for.
func (c *Client) Gone(ctx context.Context, stopped Stopped) error {
	once, cancel := context.WithCancel(ctx)
	cancel() // an ended context tries once
	letGo := time.Time{}
	for began := time.Now(); stopped.pid != 0 && proc.Alive(stopped.pid); {
		if letGo.IsZero() {
			if unlock, err := filelock.Lock(once, filepath.Join(c.cfg.Home, "lock")); err == nil {
				unlock()
				letGo = time.Now()
			}
		}
		waited := time.Since(began)
		switch {
		case !letGo.IsZero() && time.Since(letGo) >= time.Second:
			return nil
		case waited >= serverEnds:
			return fmt.Errorf("the server does not end; stop it with: %s", stopCommand(stopped.pid))
		case waited >= noticeAfter && c.notice != nil:
			c.tellEnding()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	return nil
}

// StopAndWait stops this home's server, if one runs, once it has started, and
// waits until the port is free.
func (c *Client) StopAndWait(ctx context.Context) (bool, error) {
	h, err := c.Running(ctx)
	if err != nil {
		return false, err
	}
	if h, err = c.Started(ctx, h); err != nil || h == nil {
		return false, err
	}
	_ = c.Shutdown(ctx)
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); {
		if now, err := c.Health(ctx); err == nil && now == nil {
			return true, nil
		}
		if err := pause(ctx); err != nil {
			return false, err
		}
	}
	return false, c.DidNotStop(h)
}

// pause waits a moment between two looks at the port, or less when ctx ends.
func pause(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(100 * time.Millisecond):
		return nil
	}
}
