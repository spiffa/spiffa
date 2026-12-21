package install

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/svc"
)

// job is one program a service runs, as each system's manager writes it: a
// systemd unit (unitText) or a launchd agent.
type job struct {
	// name is serverJobName or tunnelJobName.
	name, description string
	program           string
	args              []string
	env               []envVar
	// clean has the program get tunnelVars alone of the environment.
	clean bool
	// restartSec is how long after its end the program is started again.
	restartSec int
	// exitNoRestart is the exit status after which it is not; 0 for none.
	exitNoRestart int
	// stopSec is how long the program has to end once it was asked to before
	// it is killed; 0 for what the manager gives any.
	stopSec int
}

type envVar struct{ name, value string }

// The jobs' names. A systemd unit is named after its job.
const (
	serverJobName = "spiffa"
	tunnelJobName = "spiffa-tunnel"
)

// manager is the system that runs Spiffa's server as a service.
type manager interface {
	// name is the system's name; "" when none runs the server, which then
	// starts when a command needs it.
	name() string
	// check refuses, before anything is written, jobs the system cannot run.
	check(jobs []job) error
	// install writes the jobs, starts them, and restarts those that run
	// something else than before (installer.restarts).
	install(jobs []job) error
}

// manager is the manager for this system: none with --no-service, nor where
// systemd or launchd has no session of this user's, as in a container or on
// a Mac nobody is logged in to, or runs another Spiffa's service
// (svc.Service.Ours).
func (in *installer) manager(opts Options) manager {
	if opts.NoService {
		return noManager{in: in, why: "--no-service"}
	}
	switch in.env.OS {
	case "linux":
		if err := svc.Systemd.Session(in.ctx); err != nil {
			return noManager{in: in, why: err.Error()}
		}
		units := filepath.Join(in.env.ConfigHome, "systemd", "user")
		return in.unless(systemd{in}, Item{Kind: kindUnit, Path: filepath.Join(units, serverUnit)}, Item{Kind: kindUnit, Path: filepath.Join(units, tunnelUnit)})
	case "darwin":
		if err := svc.Launchd.Session(in.ctx); err != nil {
			return noManager{in: in, why: err.Error()}
		}
		agents := in.env.LaunchAgents
		return in.unless(launchd{in}, Item{Kind: kindLaunchd, Path: filepath.Join(agents, launchdLabel+".plist")}, Item{Kind: kindLaunchd, Path: filepath.Join(agents, launchdTunnelLabel+".plist")})
	case "windows":
		if opts.NoWindows {
			return noManager{in: in, why: "--no-windows"}
		}
		return logonTask{in}
	}
	return noManager{in: in, why: "Spiffa knows none for " + in.env.OS}
}

// unless is m, unless it runs another Spiffa's service under the name of one
// of items, the ones install is to write.
func (in *installer) unless(m manager, items ...Item) manager {
	for _, it := range items {
		if another, ok := errors.AsType[svc.Another](in.service(it).Ours(in.ctx)); ok {
			return noManager{in: in, another: &another}
		}
	}
	return m
}

// tookAlong says that the service name, which ran the Spiffa of the home was
// until that was moved here, runs this one's, and how to undo it, as nothing
// tells a folder that is gone from one that is away; nothing where was is "".
func (in *installer) tookAlong(name, was string) {
	home := in.env.Server.Home
	switch {
	case was == "":
	case in.empties(was):
		in.say("%s ran the Spiffa of %s, which is empty: it runs the one of %s now.", name, was, home)
	default:
		in.say("%s ran the Spiffa of %s, which is not there: it runs the one of %s now.", name, was, home)
		in.say("If that folder is only away, as on a disk that is not mounted, give it the service back once it is there: SPIFFA_HOME=%s spiffa uninstall, then SPIFFA_HOME=%s spiffa install.",
			shellQuote(home), shellQuote(was))
	}
}

// anothers tells whether it is a service whose name the manager has for
// another Spiffa's, whatever install.json says: nothing of this one's runs
// there (svc.Service.Ours).
func (in *installer) anothers(it Item) bool {
	_, another := in.another(it)
	return another
}

func (in *installer) another(it Item) (another svc.Another, ok bool) {
	if it.Kind != kindUnit && it.Kind != kindLaunchd {
		return svc.Another{}, false
	}
	return errors.AsType[svc.Another](in.service(it).Ours(in.ctx))
}

// removeService removes the file of a service that was stopped, as removeFile
// does, unless another Spiffa runs from it: two of one user's have one file
// for a name, and the tunnel's unit of an older Spiffa is the same text for
// both.
func (in *installer) removeService(it Item) error {
	if another, ok := in.another(it); ok && filepath.Clean(another.File) == filepath.Clean(it.Path) {
		return nil
	}
	return in.removeFile(it)
}

// jobs are what is to run with manager m: the server, under systemd and
// launchd, and the quick tunnel in quick-tunnel mode, which the server runs
// where neither does (keepProcess).
func (in *installer) jobs(m manager) (jobs []job, err error) {
	if serviceRuns(m) {
		server, err := in.serverJob(svc.Kind(m.name()))
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, server)
	}
	if in.env.Server.Remote.Mode == config.RemoteQuickTunnel {
		tunnel, err := in.tunnelJob()
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, tunnel)
	}
	return jobs, nil
}

// sameJob tells whether the service of it runs what j does.
func (in *installer) sameJob(it Item, j job) bool {
	switch it.Kind {
	case kindUnit:
		text, err := unitText(j)
		return err == nil && serviceSection(it.Content) == serviceSection(text)
	case kindLaunchd:
		agent, err := launchd{in}.plist(j)
		return err == nil && it.Content == agent.Content
	case kindProcess:
		return it.Content == j.program
	}
	return false
}

// serverJob runs spiffa serve as the service of kind, for the server's home
// and port, with the folders agents may publish from when SPIFFA_ROOTS gave
// them, and with a PATH that has the programs it runs (servicePath): a
// service's own is short, and neither git nor node need be on it. Remote
// access's settings are in spiffa.env alone. It is started again 2 seconds
// after it ends, unless its port is someone else's, and has svc.StopWait to
// stop.
func (in *installer) serverJob(kind svc.Kind) (job, error) {
	program, err := in.program()
	if err != nil {
		return job{}, err
	}
	server := in.env.Server
	env := []envVar{{"SPIFFA_HOME", server.Home}, {"SPIFFA_PORT", strconv.Itoa(server.Port)}}
	if in.env.Roots {
		env = append(env, envVar{"SPIFFA_ROOTS", strings.Join(server.Roots, string(os.PathListSeparator))})
	}
	env = append(env, envVar{"PATH", in.servicePath()})
	return job{
		name:          serverJobName,
		description:   "Spiffa, the owner's review suite",
		program:       program,
		args:          []string{"serve", "--service", string(kind)},
		env:           env,
		restartSec:    2,
		exitNoRestart: ExitPortHeld,
		stopSec:       int(svc.StopWait / time.Second),
	}, nil
}
