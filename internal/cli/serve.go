package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/hub"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/logline"
	"github.com/spiffa/spiffa/internal/opener"
	"github.com/spiffa/spiffa/internal/oserr"
	"github.com/spiffa/spiffa/internal/remote"
	"github.com/spiffa/spiffa/internal/server"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/svc"
	"github.com/spiffa/spiffa/internal/tunnel"
	"github.com/spiffa/spiffa/skills"
)

// errAlreadyRunning ends spiffa serve without an error: this version already
// serves this home, as when login starts it after a command did.
var errAlreadyRunning = errors.New("already running")

// portHeldError is the port held by a program spiffa serve may not take over:
// a program that is not a Spiffa server, or the Spiffa server of other reviews.
// spiffa serve ends with install.ExitPortHeld for it, which spiffa install's
// unit is not restarted on. launchd has no such status: it leaves an agent
// that ended without an error, so under it spiffa serve says why and does.
type portHeldError struct{ err error }

func (e portHeldError) Error() string { return e.err.Error() }
func (e portHeldError) Unwrap() error { return e.err }

// serve takes the port first, so that a server of another version stops, and
// from then on answers there that it starts, and nothing else, until it is
// ready, or is asked to stop, which ends the start (server.WhileStarting). It waits for the home's lock, which that
// server holds until it has finished its requests and stopped its queue
// (lockHome). Only then does it open the database, which it may migrate, and
// clear the scratch that server's jobs and ingests left in tmp/; the build
// lane keeps the snapshots of queued builds there, and removes the rest when
// it starts.
// It brings the agents' skill in SPIFFA_HOME/skills/spiffa up to date, when
// one is unpacked there (skills.Refresh), and the tools of derived files in
// SPIFFA_HOME/tools, unless it runs a checkout's (layout.Layout.Unpack), and
// logs a failure and goes on.
// Then, unless remote access is off, it takes the remote listener's address
// (SPIFFA_REMOTE_LISTEN), which that server freed first; without it, it
// serves local access alone until the address is free (Serve). The queue of
// derived files and the build lane run beside the server until it stops; the
// queue first asks for what the latest versions lack (Backfill). So does the
// garbage collection, with its scrub, on its schedule (collect).
//
// --service names the system that runs it as spiffa install's service (svc.Kind):
// it then takes the port from any other server of this home (listen), its
// log is that service's, and a port it may not take over ends it so that the
// system does not start it again (portHeldError). So it does without the flag
// when systemd started it, as an older unit has it do (svc.Runs): were it to
// end as already running, systemd would start it again every 2 seconds.
func (c *command) serve(ctx context.Context) (failed error) {
	began := time.Now()
	runner := svc.Runs(os.Getpid(), os.Getenv)
	if name, given := c.value("service"); given {
		var err error
		if runner, err = svc.ParseKind(name); err != nil {
			return err
		}
	}
	// the log repeats what reviews and requests hold
	log.SetOutput(logline.Writer(os.Stderr))
	if err := c.leaveOutOwners(); err != nil {
		return err
	}
	ln, err := c.listen(ctx, runner)
	if errors.Is(err, errAlreadyRunning) {
		c.println(fmt.Sprintf("%s is already running on %s", config.Name, c.cfg.URL()))
		return nil
	}
	if _, held := errors.AsType[portHeldError](err); held && runner == svc.Launchd {
		c.println(fmt.Sprintf("the server does not run: %v", err))
		return nil
	}
	if err != nil {
		return err
	}
	// whoever asks it to stop ends the start
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	// before its first answer, as who stops it then goes by the note
	started, err := client.NoteStart(c.cfg)
	if err != nil {
		log.Print(err)
	}
	defer started()
	start := server.WhileStarting(c.cfg, runner.Logs(c.cfg.Home), ln, stop)
	returned := make(chan struct{})
	defer close(returned)
	go endAtLast(ctx, returned, start.Migrates)
	// after srv.Serve, which closes it, this does nothing
	defer ln.Close()
	defer start.Ready()
	unlock, err := c.lockHome(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer unlock()
	// before it changes anything in the home, and once it answers that it
	// starts: whoever still has the database open keeps it waiting
	err = store.Check(ctx, c.cfg.Home, c.cfg.Version)
	if newer, ok := errors.AsType[store.Newer](err); ok {
		if runner == svc.Launchd {
			c.println(fmt.Sprintf("the server does not run: %v", newer))
			return nil
		}
		return newer
	}
	// it was stopped, and whoever starts it now wants it again; one that
	// cannot use the reviews leaves that as it is
	if err := client.Starts(c.cfg.Home, began); err != nil {
		log.Print(err)
	}
	gone, err := client.NoteWhere(c.cfg)
	if err != nil {
		log.Print(err)
	}
	defer gone()
	started()
	// one server owns the home, so none of it is in use
	if err := derive.ClearScratch(files.TmpDir(c.cfg.Home), "derive-*", "ingest-*"); err != nil {
		c.println(fmt.Sprintf("clearing the scratch in %s: %v", files.TmpDir(c.cfg.Home), err))
	}
	// the tools of derived files, where this is no checkout's binary
	_, unpackErr := c.cfg.Layout.Unpack(ctx, c.Tools)
	if unpackErr != nil {
		log.Print(unpackErr)
	}
	// the agents' skill, where connecting one unpacked it, as this binary has it
	if err := skills.Refresh(c.cfg.Home); err != nil {
		log.Printf("refreshing the agents' skill in %s: %v", skills.Dir(c.cfg.Home), err)
	}
	if ctx.Err() != nil {
		return nil
	}
	// remote access is as the settings have it now: the server before this one
	// may have turned it off since this one read them
	now, err := config.Load(c.cfg.Version)
	if err != nil {
		return err
	}
	c.cfg.Remote = now.Remote
	// one on its way off as the server before this stopped lets nobody in
	// again, until what is left of it is gone (Server.UseQuickTunnel)
	if install.NewQuickTunnel(c.cfg).CutShort() == config.RemoteOff {
		c.cfg.Remote = config.Remote{Mode: config.RemoteOff, Metrics: c.cfg.Remote.Metrics}
	}
	var rl server.RemoteListener
	rl.Listener, rl.Err = remote.Take(c.cfg)
	service.SetLogPlace(runner.Logs(c.cfg.Home))
	st, srv, svc, queue, builds, err := c.newServer(unpackErr == nil, func() error {
		start.Migrating(true) // whoever asks it to stop from now on waits
		return ctx.Err()
	})
	start.Migrating(false)
	if err != nil {
		if rl.Listener != nil {
			_ = rl.Listener.Close()
		}
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return nil
		}
		return err
	}
	defer func() {
		// the requests that a stop cut are no failure, and this is one
		if err := st.Close(); err != nil && failed == nil {
			failed = fmt.Errorf("closing the database: %w", err)
		}
	}()
	if err := svc.KnowProjects(ctx); err != nil {
		log.Printf("giving the projects their handles: %v", err)
	}
	if err := svc.TurnPicturesUpright(ctx); err != nil {
		log.Printf("turning the pictures upright as their EXIF says: %v", err)
	}
	if warnings, err := svc.StartupWarnings(ctx); err != nil {
		log.Printf("checking the settings: %v", err)
	} else {
		for _, w := range warnings {
			log.Printf("warning: %s", w)
		}
	}
	// the queue and the build lane stop with the server, however it stops,
	// and before the database closes
	working, stopWorking := context.WithCancel(ctx)
	var worked sync.WaitGroup
	worked.Go(func() { queue.Run(working) })
	worked.Go(func() {
		if err := queue.Backfill(working); err != nil && working.Err() == nil {
			log.Printf("queueing what the latest versions lack: %v", err)
		}
	})
	worked.Go(func() {
		if err := builds.Run(working); err != nil {
			log.Printf("profile builds: %v", err)
		}
	})
	worked.Go(func() { collect(working, svc) })
	srv.UseReach(reachAddress)
	srv.UseQuickTunnel(install.NewQuickTunnel(c.cfg))
	if env, err := install.FromOS(c.cfg, io.Discard); err != nil {
		log.Printf("the quick tunnel: %v", err)
	} else {
		worked.Go(func() { install.KeepTunnel(working, env, srv.Remote) })
	}
	worked.Go(func() { svc.WatchAssetsFiles(working) })
	defer func() {
		stopWorking()
		worked.Wait()
	}()
	c.println(fmt.Sprintf("%s listening on %s%s", config.Name, c.cfg.URL(), remoteWords(c.cfg.Remote, srv.RemoteDown(rl))))
	start.Ready()
	return srv.Serve(ctx, ln, rl)
}

// reachAddress waits until a quick tunnel's address answers from the
// internet, which no test asks.
var reachAddress = tunnel.NewReach().Await

// remoteWords end the server's first line: how it serves remote access as r
// gives it, or that it is off, or why it is down.
func remoteWords(r config.Remote, down string) string {
	switch {
	case r.Mode == config.RemoteOff:
		return "; remote access is off"
	case down != "":
		return " only: " + down + ", so paired devices cannot reach it"
	case r.Mode == config.RemoteDirect:
		return fmt.Sprintf(", and directly at %s on %s", r.URL(), r.Listen)
	case r.Mode == config.RemoteURL:
		return fmt.Sprintf(", and for %s on %s", r.URL(), r.Listen)
	}
	return ", and for the quick tunnel on " + r.Listen
}

// leaveOutOwners has a server that an agent starts, by any command, go by
// spiffa.env alone for the settings that are the owner's to give
// (config.OwnersInEnvironment): what the agent's environment says of them
// besides would be the agent's word.
func (c *command) leaveOutOwners() error {
	if c.agent == "" {
		return nil
	}
	names, err := config.OwnersInEnvironment(c.cfg.Home, os.Getenv)
	if err != nil || len(names) == 0 {
		return err
	}
	for _, name := range names {
		if err := os.Unsetenv(name); err != nil {
			return err
		}
	}
	log.Printf("%s started this server: what its environment says of %s is left out, as that is the owner's to say, in %s",
		c.agent, strings.Join(names, ", "), filepath.Join(c.cfg.Home, config.SettingsFile))
	c.cfg, err = config.Load(c.cfg.Version)
	return err
}

// endWait is how long spiffa serve has to end once it was asked to
// (endAtLast), far longer than what it finishes takes.
var endWait = time.Minute

// endAtLast ends the process when serve, which closes returned as it
// returns, has not returned endWait after ctx ended: something in it hangs, as
// a read from a disk that is gone does. A migration of the database is not cut
// short: the time runs from its end. So whoever stops the server, such as its
// service's manager, can give it as long as a migration takes (svc.StopWait).
func endAtLast(ctx context.Context, returned <-chan struct{}, migrates func() bool) {
	select {
	case <-returned:
		return
	case <-ctx.Done():
	}
	for until := time.Now().Add(endWait); time.Now().Before(until); {
		select {
		case <-returned:
			return
		case <-time.After(min(endWait, time.Second) / 4):
		}
		if migrates() {
			until = time.Now().Add(endWait)
		}
	}
	log.Printf("the server has not ended %s after it was asked to, as something in it hangs: it ends now", endWait)
	os.Exit(0)
}

// homeLockWait is how long spiffa serve waits for the server before it to
// let go of the home (lockHome).
const homeLockWait = 2 * time.Minute

// lockHome holds the home's lock, the file lock in it, for this server's
// life, so that one server owns the home: the server it took the port
// over from may still finish its requests and stop its queue, and lets go
// of the lock only once it ends. It waits for that up to homeLockWait.
// Servers of earlier versions lock the same file the same way, so a
// server of any version waits for any other.
func (c *command) lockHome(ctx context.Context) (unlock func(), err error) {
	path := filepath.Join(c.cfg.Home, "lock")
	if err := os.MkdirAll(c.cfg.Home, 0o700); err != nil {
		return nil, fmt.Errorf("creating %s: %w", c.cfg.Home, err)
	}
	// an ended context tries once: a lock another holds is its error, and
	// any other error ends here
	tried, cancel := context.WithCancel(ctx)
	cancel()
	if unlock, err := filelock.Lock(tried, path); !errors.Is(err, context.Canceled) {
		return unlock, err
	}
	c.println(fmt.Sprintf("waiting for the server before this one to let go of %s", path))
	waiting, stop := context.WithTimeout(ctx, homeLockWait)
	defer stop()
	unlock, err = filelock.Lock(waiting, path)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return nil, fmt.Errorf("another Spiffa server still holds %s after %s", path, homeLockWait)
	}
	return unlock, err
}

// newServer opens the database and the file store, and the server on them
// with the hub, which the server closes when it stops, its service, the
// queue of derived files and the build lane. Unless unpacked, as the tools of
// derived files are to be this version's, no job runs them. migrating is
// called before the database is migrated, and may refuse it (store.OpenTold).
func (c *command) newServer(unpacked bool, migrating func() error) (*store.Store, *server.Server, *service.Service, *derive.Queue, *derive.Builds, error) {
	st, err := store.OpenAs(c.cfg.Version, c.cfg.Home, migrating)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	fs, err := files.Open(c.cfg.Home)
	if err != nil {
		st.Close()
		return nil, nil, nil, nil, nil, err
	}
	h := hub.New(st)
	tools := derive.ToolsFor(c.cfg)
	if !unpacked {
		tools = tools.Refused()
	}
	queue := derive.New(st, fs, tools, derive.Recipes(c.cfg)...)
	builds := derive.NewBuilds(st, fs, tools)
	svc := service.New(c.cfg, st, fs)
	svc.UseHub(h)
	svc.UseDerive(queue)
	svc.UseBuilds(builds)
	srv, err := server.New(c.cfg, svc, h, c.Page)
	if err != nil {
		h.Close()
		st.Close()
		return nil, nil, nil, nil, nil, err
	}
	return st, srv, svc, queue, builds, nil
}

// listen takes the port. A Spiffa server of an older version for the same
// reviews is asked to stop, once it has started, and replaced (client.Newer),
// and so is one of this version when runner runs this server: spiffa install's service is to
// be the server on the port, and systemd would start it again every 2 seconds
// were it to end as already running. A port held by anything else is a
// portHeldError.
func (c *command) listen(ctx context.Context, runner svc.Kind) (*net.TCPListener, error) {
	ln, err := c.takePort()
	if err == nil {
		return ln, nil
	}
	h, herr := c.client.Running(ctx)
	if herr != nil {
		return nil, portHeldError{herr}
	}
	if h == nil {
		// what held the port may have let it go since; else it does not
		// answer as a web server does
		if ln, err = c.takePort(); err == nil {
			return ln, nil
		}
		err = fmt.Errorf("listening on %s: %w", c.cfg.HostPort(), err)
		if oserr.AddrInUse(err) {
			return nil, portHeldError{err}
		}
		return nil, err
	}
	if client.Newer(h.Version, c.cfg.Version) {
		return nil, portHeldError{errors.New(client.OfNewer(h, c.cfg.Version))}
	}
	if !client.Newer(c.cfg.Version, h.Version) {
		if runner == "" {
			return nil, errAlreadyRunning
		}
		c.println(fmt.Sprintf("taking %s over from the server %swhich %s does not run", c.cfg.URL(), client.Pid(h, ", "), runner))
	}
	// it may be migrating the database that this one then opens
	if h, err := c.client.Started(ctx, h); err != nil {
		return nil, err
	} else if h != nil {
		_ = c.client.Shutdown(ctx)
	}
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		if ln, err := c.takePort(); err == nil {
			return ln, nil
		}
	}
	return nil, c.client.DidNotStop(h)
}

// takePort listens on the local address, which is a TCP one.
func (c *command) takePort() (*net.TCPListener, error) {
	ln, err := net.Listen("tcp", c.cfg.HostPort())
	if err != nil {
		return nil, err
	}
	return ln.(*net.TCPListener), nil
}

// openURL opens a page in the default browser, and openInApp in the Spiffa
// app; the tests put their own here, so that none opens the browser or the
// app of the machine they run on.
var (
	openURL   = opener.Open
	openInApp = install.OpenInApp
)

// openLink shows url, a page of the server: the page of an asset in the
// Spiffa app's window when the app is installed, on this Mac, on this Windows
// or on the one WSL is in, else, or when the app does not take it, in the
// default browser. When nothing opens it, it says so with the address.
func (c *command) openLink(ctx context.Context, url string) {
	if link, ok := install.AppLink(url, c.cfg.URL()+"/"); ok {
		env, err := c.appEnv()
		opened := false
		if err == nil {
			opened, err = openInApp(ctx, env, link)
		}
		if opened {
			return
		}
		if err != nil {
			fmt.Fprintf(c.stderr, "spiffa: the Spiffa app did not open %s (%v); opening the browser\n", link, err)
		}
	}
	if err := openURL(ctx, url); err != nil {
		fmt.Fprintf(c.stderr, "open %s in your browser (%v)\n", url, err)
	}
}
