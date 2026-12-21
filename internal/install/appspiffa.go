package install

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/svc"
)

// AppsSpiffa is the Spiffa that the desktop app is of: its home and the port
// it answers on. The app, which a desktop starts, has none of a terminal's
// variables, so this one rule tells, for the app (spiffa start --app) and for
// who hands it a link (OpenInApp): the home that the app's own environment
// names (getenv), else the one whose server runs as this log-in session's
// service, with the port it has there, else the standard one. A server that
// runs for that home is it wherever it is (client.Where).
func AppsSpiffa(ctx context.Context, env Env, getenv func(string) string) (home string, port int, err error) {
	home, at := getenv("SPIFFA_HOME"), getenv("SPIFFA_PORT")
	in := &installer{ctx: ctx, env: env}
	if home == "" {
		if s, ok := sessionService(env); ok {
			variables, err := s.Kind.Variables(cmp.Or(s.ManagersFile(ctx), s.File))
			if err == nil {
				home, at = orStandard(variables["SPIFFA_HOME"], in.standard()), cmp.Or(at, variables["SPIFFA_PORT"])
			}
		}
	}
	if home = orStandard(home, in.standard()); home == "" {
		return "", 0, fmt.Errorf("finding the home folder: the system names none")
	}
	if home, err = filepath.Abs(home); err != nil {
		return "", 0, err
	}
	port = config.DefaultPort
	if at = cmp.Or(at, portSetting(home)); at != "" {
		if port, err = strconv.Atoi(at); err != nil {
			return "", 0, fmt.Errorf("SPIFFA_PORT is not a port number: %s", at)
		}
	}
	// the server that runs may have another port than the settings name by now
	there, _ := client.Where(ctx, config.Config{Home: home, Host: "127.0.0.1", Port: port})
	return home, there.Port, nil
}

// sessionService is the service that spiffa install has run the server on
// this system, by the file it writes; what the manager runs under the name may
// be another file's (svc.Service.ManagersFile). Windows has none.
func sessionService(env Env) (svc.Service, bool) {
	switch env.OS {
	case "darwin":
		return svc.Service{Kind: svc.Launchd, Name: launchdLabel, File: filepath.Join(env.LaunchAgents, launchdLabel+".plist")}, true
	case "windows":
		return svc.Service{}, false
	}
	return svc.Service{Kind: svc.Systemd, Name: serverUnit, File: filepath.Join(env.ConfigHome, "systemd", "user", serverUnit)}, true
}

// SpiffaIn tells whether a Spiffa is in the folder home (spiffaIn).
func SpiffaIn(home string) bool { return spiffaIn(home) }

// appOpens tells whether the app, which is installed, would go to env's
// Spiffa. In WSL that takes the Windows task that starts this distribution: the
// app goes to a Spiffa on Windows itself without it. Windows starts the app
// with the user's own variables; macOS, and a command that the app runs in WSL,
// with none of Spiffa's.
func appOpens(ctx context.Context, env Env) bool {
	getenv := func(string) string { return "" }
	switch {
	case env.OS == "windows" && env.userEnv != nil:
		getenv = func(name string) string { value, _, _, _ := env.userEnv.get(name); return value }
	case env.Distro != "":
		in := &installer{ctx: ctx, env: env}
		if !strings.Contains(in.taskRuns(taskName), " -d "+env.Distro+" ") {
			return false
		}
	}
	home, port, err := AppsSpiffa(ctx, env, getenv)
	return err == nil && links.Same(home, env.Server.Home) && port == env.Server.Port
}
