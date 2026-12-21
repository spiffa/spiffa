package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/store"
)

// appAnswer is what spiffa start --app tells the desktop app, as one line of
// JSON: how its Spiffa is, at which address and in which home, and when it
// does not run, why, what to do and what spiffa says itself (explain).
type appAnswer struct {
	State appState `json:"state"`
	URL   string   `json:"url,omitempty"`
	Home  string   `json:"home,omitempty"`
	Why   string   `json:"why,omitempty"`
	Do    string   `json:"do,omitempty"`
	Said  string   `json:"said,omitempty"`
}

// appState is how the app's Spiffa is. The app knows the same words.
type appState string

const (
	appRunning appState = "running"
	// appStarting is a server that has the port and takes longer to be ready,
	// as one does that migrates its database: health tells the rest.
	appStarting appState = "starting"
	// appStopped is a Spiffa that the user stopped (client.WasStopped), which
	// --unless-stopped leaves so.
	appStopped appState = "stopped"
	// appNotSetUp is a home with no Spiffa in it: the app makes none.
	appNotSetUp appState = "not-set-up"
	appFailed   appState = "failed"
)

// appPatience is how long start --app waits for the server it started to be
// ready, before it says that it is starting.
const appPatience = 2 * time.Second

// startForApp is spiffa start --app: it has the Spiffa run that the desktop
// app is of, and prints how that went (appAnswer). It ends with status 0
// whatever it says.
func (p Program) startForApp(ctx context.Context, opts options, stdout, stderr io.Writer) error {
	line, err := json.Marshal(p.appsStart(ctx, opts, stderr))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, string(line))
	return err
}

// goByApps has this process go by the app's Spiffa (install.AppsSpiffa), whose
// home it returns: every setting read from then on is that one's.
func goByApps(ctx context.Context) (home string, err error) {
	env, err := install.FromOS(config.Config{}, io.Discard)
	if err != nil {
		return "", err
	}
	home, port, err := install.AppsSpiffa(ctx, env, os.Getenv)
	if err != nil {
		return "", err
	}
	return home, errors.Join(os.Setenv("SPIFFA_HOME", home), os.Setenv("SPIFFA_PORT", strconv.Itoa(port)))
}

func (p Program) appsStart(ctx context.Context, opts options, stderr io.Writer) (a appAnswer) {
	var cfg config.Config
	failed := func(err error) appAnswer {
		a.explain(err, cfg)
		return a
	}
	if len(opts.args) > 0 {
		return failed(errors.New("usage: spiffa start --app [--unless-stopped]"))
	}
	home, err := goByApps(ctx)
	if err != nil {
		return failed(err)
	}
	a.Home = home
	if !install.SpiffaIn(home) {
		a.State = appNotSetUp
		return a
	}
	if cfg, err = config.Load(p.Version); err != nil {
		return failed(settingsError{err})
	}
	a.URL = cfg.URL() + "/"
	c := client.New(cfg)
	c.Notify(func(what string) { fmt.Fprintln(stderr, what) })
	if service, ok := install.ServerService(cfg); ok {
		c.UseService(service)
	}
	// there tells how a server that answers is, "" for none
	there := func() (appState, error) {
		h, err := c.Running(ctx)
		switch {
		case err != nil || h == nil:
			return "", err
		case h.Starting:
			return appStarting, nil
		}
		return appRunning, nil
	}
	if a.State, err = there(); err != nil {
		return failed(err)
	}
	if a.State != "" {
		return a
	}
	if opts.set["unless-stopped"] && client.WasStopped(home) {
		a.State = appStopped
		return a
	}
	if newer, ok := errors.AsType[store.Newer](store.Check(ctx, home, p.Version)); ok {
		return failed(newer)
	}
	ran := make(chan error, 1)
	go func() { ran <- c.EnsureAny(ctx) }()
	for began := time.Now(); ; {
		select {
		case err := <-ran:
			if err != nil {
				return failed(err)
			}
			a.State = appRunning
			return a
		case <-time.After(200 * time.Millisecond):
		}
		if time.Since(began) < appPatience {
			continue
		}
		if state, _ := there(); state == appStarting {
			a.State = state
			return a
		}
	}
}
