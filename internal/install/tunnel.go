package install

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/tunnel"
)

// Where no service runs the quick tunnel, as on Windows itself, whose log-on
// tasks would show a window for it, Spiffa's server starts cloudflared
// (KeepTunnel), detached, so that the tunnel keeps its address as the server
// restarts. It does only where install set that up: an item of kindProcess
// says so. SPIFFA_REMOTE=quick-tunnel alone starts nothing.

// tunnelMark are the arguments that tell this home's cloudflared from any
// other, wherever its program is: no other has home's settings file. So it is
// known also behind a shim, as version managers put one before a program,
// which runs it under another path or in another process; and after a kill of
// the server that started it, which could note nothing.
func tunnelMark(home string) []string {
	return []string{"tunnel", "--config", tunnelConfig(home)}
}

// tunnelRuns tells whether a cloudflared of home's runs, or a shim of it.
func tunnelRuns(home string) bool {
	pids, err := proc.WithArgs(tunnelMark(home)...)
	if err != nil {
		log.Printf("the quick tunnel: %v", err)
	}
	return len(pids) > 0
}

// QuickTunnelRuns tells whether the quick tunnel of cfg's home is up: one
// that its server ran, or one at its metrics address.
func QuickTunnelRuns(ctx context.Context, cfg config.Config) bool {
	return cfg.Remote.Mode == config.RemoteQuickTunnel && (tunnelRuns(cfg.Home) || metricsAnswer(ctx, cfg))
}

// TunnelLog is where the cloudflared that the server or launchd runs writes.
func TunnelLog(home string) string { return filepath.Join(home, "tunnel.log") }

// tunnelStop is how long cloudflared gets to end its connections.
const tunnelStop = 5 * time.Second

// stopTunnel ends every cloudflared of home's, and its shims, and tells
// whether one ran that it ended. It looks again until there is none, as a shim
// may have started another meanwhile. One that it may not end, as another
// user's with the same arguments, keeps it from none of the others: its error
// says what is left.
func stopTunnel(home string) (stopped bool, err error) {
	left := map[int]error{}
	for until := time.Now().Add(2 * tunnelStop); ; {
		pids, err := proc.WithArgs(tunnelMark(home)...)
		if err != nil {
			return stopped, err
		}
		pids = slices.DeleteFunc(pids, func(pid int) bool { return left[pid] != nil })
		if len(pids) == 0 {
			return stopped, leftOver(left)
		}
		if time.Now().After(until) {
			return stopped, fmt.Errorf("cloudflared (pid %d) does not end", pids[0])
		}
		endTunnel(home, pids, left)
		stopped = stopped || slices.ContainsFunc(pids, func(pid int) bool { return left[pid] == nil })
	}
}

// leftOver is the error of the processes that could not be ended, each with
// why, nil for none; one that ended since by itself is none.
func leftOver(left map[int]error) error {
	var all []error
	for _, pid := range slices.Sorted(maps.Keys(left)) {
		if proc.Alive(pid) {
			all = append(all, fmt.Errorf("cloudflared (pid %d) runs on: %w", pid, left[pid]))
		}
	}
	return errors.Join(all...)
}

// endProcess tells a process to end; a test has one that it may not.
var endProcess = func(p *os.Process, how os.Signal) error { return p.Signal(how) }

// endTunnel ends the processes pids, and returns once they are gone: one that
// is ending runs no program any more, and has its sockets still. Those that it
// cannot end it notes in left, with why.
func endTunnel(home string, pids []int, left map[int]error) {
	runs := func(pid int) bool { return proc.HasArgs(pid, tunnelMark(home)...) }
	wait := func(still func(pid int) bool) {
		ending := func(pid int) bool { return left[pid] == nil && still(pid) }
		for until := time.Now().Add(tunnelStop); slices.ContainsFunc(pids, ending) && time.Now().Before(until); {
			time.Sleep(20 * time.Millisecond)
		}
	}
	signal := func(how os.Signal) {
		for _, pid := range pids {
			if left[pid] != nil || !runs(pid) {
				continue
			}
			process, err := os.FindProcess(pid)
			if err == nil {
				err = endProcess(process, how)
			}
			if err != nil && !errors.Is(err, os.ErrProcessDone) {
				left[pid] = err
			}
		}
	}
	if runtime.GOOS != "windows" {
		signal(syscall.SIGTERM)
		wait(runs)
	}
	signal(os.Kill)
	wait(proc.Alive)
}

// silent waits until nothing answers at the address of cloudflared's metrics,
// after the tunnel it was told of by install.json was ended, or with no Item
// where none is this home's for all that is known, and is an error
// when something still does: a tunnel that Spiffa cannot tell for its own, as
// behind a shim that changes its arguments. Its address would lead to whatever
// takes the remote listener's port next. Another Spiffa's tunnel, which has
// the same address for its metrics, may answer there for ever: one that leads
// elsewhere is (anothersAnswers), and one that leads here may be (mayBe).
func (in *installer) silent(it Item) error {
	if in.env.Answers == nil {
		return nil
	}
	cfg := in.env.Server
	if in.anothers(it) {
		return nil // what answers there is the other's
	}
	if it.Kind == kindUnit || it.Kind == kindLaunchd {
		// the service's own, whatever the settings are to be
		cfg.Remote.Metrics = cmp.Or(tunnelSettings(it.Content)["SPIFFA_TUNNEL_METRICS"], config.DefaultTunnelMetrics)
	}
	for until := time.Now().Add(tunnelStop); in.env.Answers(in.ctx, cfg); time.Sleep(50 * time.Millisecond) {
		if in.ctx.Err() != nil {
			return in.ctx.Err()
		}
		if in.anothersAnswers(cfg, it) {
			return nil
		}
		if time.Now().After(until) {
			return in.mayBe(cfg.Remote.Metrics)
		}
	}
	return nil
}

// mayBe is the error of a tunnel that answers at metrics and that Spiffa cannot
// tell for its own: whose it may be, of the Spiffas whose tunnel has its
// metrics there too, or else that it is the user's to end.
func (in *installer) mayBe(metrics string) error {
	homes := slices.DeleteFunc(in.others(), func(home string) bool {
		get, _ := config.Readable(home, func(string) string { return "" })
		return !in.empties(home) && cmp.Or(get("SPIFFA_TUNNEL_METRICS"), config.DefaultTunnelMetrics) != metrics
	})
	if in.empty != "" && !slices.ContainsFunc(homes, in.empties) {
		homes = append(homes, in.empty)
	}
	if len(homes) == 0 {
		return fmt.Errorf("a tunnel still answers at %s, which Spiffa cannot tell for its own: end its cloudflared yourself", metrics)
	}
	err := fmt.Errorf("a tunnel still answers at %s: it may be the one of the Spiffa of %s, so it was left as it is", metrics, strings.Join(homes, ", or of "))
	if in.empty != "" {
		err = fmt.Errorf("%w. %s", err, in.emptyWords())
	}
	return err
}

// anothersAnswers tells whether the tunnel that answers at the metrics of cfg
// is another Spiffa's: it leads to none of the addresses that this one's
// remote listener has, or had as the tunnel of it was set up.
func (in *installer) anothersAnswers(cfg config.Config, it Item) bool {
	get, _ := config.Readable(cfg.Home, func(string) string { return "" })
	mine := []string{cmp.Or(get("SPIFFA_REMOTE_LISTEN"), config.DefaultRemoteListen), cfg.Remote.Listen, in.env.Server.Remote.Listen}
	if it.Kind == kindUnit || it.Kind == kindLaunchd {
		mine = append(mine, cmp.Or(tunnelSettings(it.Content)["SPIFFA_REMOTE_LISTEN"], config.DefaultRemoteListen))
	}
	for _, listen := range mine {
		if listen != "" && tunnel.LeadsElsewhere(in.ctx, cfg.Remote.Metrics, "http://"+listen) == "" {
			return false
		}
	}
	return true
}

// startTunnel starts program as the quick tunnel of cfg, detached, its output
// in TunnelLog.
func startTunnel(cfg config.Config, program string) error {
	args, err := tunnelArgs(cfg)
	if err == nil {
		err = writeTunnelConfig(cfg.Home)
	}
	if err != nil {
		return err
	}
	out, err := os.OpenFile(TunnelLog(cfg.Home), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	cmd := exec.Command(program, args...)
	cmd.Stdout, cmd.Stderr, cmd.Dir, cmd.Env = out, out, cfg.Home, thisEnviron(os.Environ())
	process, err := client.StartDetached(cmd)
	if err != nil {
		return fmt.Errorf("starting cloudflared: %w", err)
	}
	go func() { _, _ = process.Wait() }() // its end is heard, or it would count as running
	return nil
}

// StopTunnel has no tunnel outlive a server that is stopped for good: it ends
// the cloudflared that the server of cfg ran, which the next server starts
// again, at a new address, and says so. One that a service runs it leaves,
// and says how to end it. It says nothing where there is no tunnel. ended
// waits until that server is gone.
func StopTunnel(ctx context.Context, cfg config.Config, ended func() error) (says string, err error) {
	in, err := open(ctx, Env{Server: cfg, Answers: metricsAnswer})
	if err != nil {
		return "", err
	}
	by := ""
	in.takeTunnelIn(true)
	it, _ := in.tunnelItem()
	switch {
	case in.anothers(it) || it.Kind != kindUnit && it.Kind != kindLaunchd:
		// no service of this home's runs it: what runs, its server started
		if it.Kind != kindProcess && !tunnelRuns(cfg.Home) {
			return "", nil
		}
		if err := ended(); err != nil {
			return "", err
		}
		stopped, err := stopTunnel(cfg.Home)
		if err == nil && it.Kind == kindProcess {
			err = in.silent(it)
		}
		if err != nil || !stopped {
			return "", err
		}
		return "stopped the quick tunnel: the next one has a new address, where each device pairs again", nil
	case it.Kind == kindUnit:
		by = "systemctl --user stop spiffa-tunnel"
	default:
		by = "launchctl bootout " + in.service(it).Target()
	}
	if !metricsAnswer(ctx, cfg) {
		return "", nil
	}
	return "the quick tunnel runs on as a service, and keeps its address, where nothing answers now; " + by + " ends it", nil
}

// How KeepTunnel waits: between two looks at a tunnel that is up, and before
// it starts cloudflared again, twice as long each time to the longest, as
// Cloudflare refuses who asks too often.
const (
	tunnelLook  = 10 * time.Second
	tunnelAgain = 5 * time.Second
	tunnelRest  = time.Minute
)

// KeepTunnel keeps the quick tunnel of env's server up until ctx ends, while
// remote access, which remote tells, is by quick tunnel and install.json has
// it that the server runs it: it starts cloudflared, and starts it again when
// it has ended. One that runs, as a server before this one started it, it
// leaves, and so does it as ctx ends.
func KeepTunnel(ctx context.Context, env Env, remote func() config.Remote) {
	for again := tunnelAgain; ; {
		wait := tunnelLook
		if env.Server.Remote = remote(); env.Server.Remote.Mode != config.RemoteQuickTunnel {
			again = tunnelAgain
		} else if !tunnelRuns(env.Server.Home) && !metricsAnswer(ctx, env.Server) {
			started, err := startRecorded(ctx, env)
			if err != nil && ctx.Err() == nil {
				log.Printf("the quick tunnel: %v", err)
			}
			if started || err != nil {
				wait, again = again, min(2*again, tunnelRest)
			}
		} else {
			again = tunnelAgain
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// startRecorded starts the quick tunnel that install.json has the server run,
// and tells whether it has one. It takes the lock of what changes the record
// (openLocked), so that a tunnel an uninstall just stopped stays so.
func startRecorded(ctx context.Context, env Env) (started bool, err error) {
	in, err := open(ctx, env)
	if err != nil {
		return false, err
	}
	if it, _ := in.tunnelItem(); it.Kind != kindProcess {
		return false, nil
	}
	env.Out = io.Discard
	in, unlock, err := openLocked(ctx, env)
	if err != nil {
		return false, err
	}
	defer unlock()
	it, _ := in.tunnelItem()
	if it.Kind != kindProcess || tunnelRuns(env.Server.Home) {
		return false, nil
	}
	return true, startTunnel(env.Server, it.Content)
}

// metricsAnswer tells whether cloudflared's metrics server answers for cfg:
// then a quick tunnel runs already, or still starts, whoever runs it.
func metricsAnswer(ctx context.Context, cfg config.Config) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.Remote.Metrics, nil)
	if err != nil {
		return false
	}
	res, err := (&http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}).Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return true
}

// keepProcess records that the server runs the quick tunnel of j itself,
// unless the service of an earlier install does, which then stays. One of the
// home that this one was moved from goes.
func (in *installer) keepProcess(j job) error {
	home := in.env.Server.Home
	item := Item{Kind: kindProcess, Path: tunnelConfig(home), Content: j.program}
	it, ok := in.tunnelItem()
	var err error
	switch {
	case ok && it.Kind == kindProcess && it.Path != item.Path:
		err = in.forget(it)
	case ok && it.Kind != kindProcess && !in.anothers(it) && in.service(it).Was == "":
		return nil
	case ok && it.Kind != kindProcess:
		err = in.removeTunnel()
	}
	if err != nil {
		return err
	}
	if earlier, ok := in.earlier(item); ok && earlier.Content != item.Content {
		// the server starts the other one
		if _, err := stopTunnel(home); err != nil {
			return err
		}
	}
	return in.keep(item)
}

// removeProcess stops the cloudflared the server started.
func (in *installer) removeProcess() error {
	stopped, err := stopTunnel(in.env.Server.Home)
	if stopped {
		in.say("Stopped the quick tunnel.")
	}
	return err
}
