package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/svc"
)

// The states of a Check.
const (
	// OK is a part that works, or that nothing is wrong with.
	OK = "ok"
	// Missing is a part that is not installed.
	Missing = "missing"
	// Fail is a part that is there and does not work.
	Fail = "fail"
)

// HomeCheck is the name of the check that Spiffa's home can be used, the one
// part without which nothing works.
const HomeCheck = "home"

// Check is how a part of Spiffa, or a program it uses, is on this machine:
// its State, and Detail, such as its version and path or why it does not
// work. Off is what does not work without it, and Fix what to do; both are ""
// for one that is OK.
type Check struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	Off    string `json:"off"`
	Fix    string `json:"fix"`
}

// What does not work without a tool.
const (
	offPictures = "thumbnails and previews of pictures, models and scenes, and captures"
	offBrowser  = "thumbnails of models and scenes, the pictures of notes, and captures"
	offMedia    = "video and sound previews"
)

// Doctor checks this spiffa, its home, server and service, remote access to
// the server, and the programs the server uses, each as the server finds it
// (served), in that order. It changes nothing.
func Doctor(ctx context.Context, cfg config.Config) []Check {
	running, err := client.New(cfg).Running(ctx)
	if err != nil {
		running = nil // another program's, or another home's
	}
	its := served(ctx, cfg, running)
	var checks []Check
	for _, check := range []func() Check{
		func() Check { return program(cfg) },
		func() Check { return home(ctx, cfg) },
		func() Check { return server(cfg, running, err) },
		func() Check { return service(ctx, cfg) },
		func() Check { return Check(install.CheckRemote(ctx, cfg, running)) },
		func() Check { return git(ctx, its) },
		func() Check { return node(ctx, its.Config) },
		func() Check { return thumbnailTools(ctx, its.Config) },
		func() Check { return browser(ctx, its.Config) },
		func() Check { return ffmpeg(ctx, its.Config) },
		func() Check { return ffprobe(ctx, its.Config) },
	} {
		checks = append(checks, check())
	}
	return checks
}

// serverConfig is the Config of this window with the programs the server
// uses: Here are still this window's own.
type serverConfig struct {
	config.Config
	git, gitHere string
}

// served is cfg as the server has it: as the one that runs tells (running,
// nil without one), else as the service finds it that starts the next one,
// else as this window does, whose commands start it.
func served(ctx context.Context, cfg config.Config, running *api.Health) serverConfig {
	git := func(path string) string {
		at, _ := proc.LookPathIn("git", path)
		return at
	}
	here := git(os.Getenv("PATH"))
	if running != nil && running.Programs != nil {
		p := running.Programs
		cfg.Programs = config.Programs{Node: p.Node, FFmpeg: p.FFmpeg, FFprobe: p.FFprobe}
		cfg.Chromium, cfg.DeriveDir, cfg.BuildPath = p.Chromium, p.DeriveDir, p.BuildPath
		return serverConfig{cfg, p.Git, here}
	}
	if its, path, ok := install.ServiceConfig(ctx, cfg); ok {
		return serverConfig{its, git(path), here}
	}
	return serverConfig{cfg, here, here}
}

// compared is the check c of a program that the server finds at its, with
// what this window finds in its place, at here, when that is another: one
// that only this window finds is the server's once spiffa setup has run.
func compared(c Check, its, here string) Check {
	switch {
	case sameProgram(its, here):
	case here == "":
		c.Detail += "; this window finds none"
	case its == "":
		c.Detail = "the server finds none; this window finds " + here
		c.Fix = "run spiffa setup, which notes it for the server"
	default:
		c.Detail += "; this window finds " + here
		if c.State != OK {
			c.Fix = "run spiffa setup, which notes this window's for the server if it works"
		}
	}
	return c
}

// sameProgram tells whether two paths, or two "", are of one program: of one
// name in one folder, such as /bin and the /usr/bin it leads to.
func sameProgram(a, b string) bool {
	if a == b {
		return true
	}
	one, err := os.Stat(filepath.Dir(a))
	if err != nil || filepath.Base(a) != filepath.Base(b) {
		return false
	}
	other, err := os.Stat(filepath.Dir(b))
	return err == nil && os.SameFile(one, other)
}

func program(cfg config.Config) Check {
	detail := cfg.Version + ", " + cfg.Layout.Exe
	if cfg.Layout.Checkout != "" {
		detail += ", in the checkout " + cfg.Layout.Checkout
	}
	return Check{Name: "spiffa", State: OK, Detail: detail}
}

func home(ctx context.Context, cfg config.Config) Check {
	c := Check{Name: HomeCheck, State: OK, Detail: cfg.Home}
	if err := usable(cfg.Home); err != nil {
		c.State, c.Detail = Fail, fmt.Sprintf("%s: %v", cfg.Home, err)
		c.Off, c.Fix = "all of Spiffa", "let your user write there, or set SPIFFA_HOME to another folder"
	} else if err := store.Check(ctx, cfg.Home, cfg.Version); err != nil {
		c.State, c.Detail = Fail, err.Error()
		c.Off, c.Fix = "all of Spiffa", "let your user read and write it; for a damaged one, stop Spiffa and put the newest copy in "+filepath.Join(cfg.Home, "snapshots")+" in its place"
		if _, newer := errors.AsType[store.Newer](err); newer {
			c.Fix = "use the newer Spiffa, or update this one"
		}
	}
	return c
}

// usable tells why Spiffa cannot keep files in the folder dir, or make it
// where it is not there yet.
func usable(dir string) error {
	for {
		info, err := os.Stat(dir)
		if err == nil && !info.IsDir() {
			return fmt.Errorf("%s is not a folder", dir)
		}
		if err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if !errors.Is(err, fs.ErrNotExist) || parent == dir {
			return err
		}
		dir = parent
	}
	probe, err := os.MkdirTemp(dir, ".spiffa-doctor-")
	if err != nil {
		return err
	}
	return os.Remove(probe)
}

// server is how the server is: h, its health, or nil, and err, as
// client.Client.Running tells.
func server(cfg config.Config, h *api.Health, err error) Check {
	c := Check{Name: "server", State: OK}
	switch {
	case err != nil:
		c.State, c.Detail = Fail, err.Error()
		c.Off, c.Fix = "everything the server does", "stop what holds port "+fmt.Sprint(cfg.Port)+", or set SPIFFA_PORT to another"
	case h == nil:
		c.Detail = "not running; a command that needs it starts it"
	case h.Starting:
		c.Detail = fmt.Sprintf("starting on %s (%sversion %s); its log: %s", cfg.URL(), client.Pid(h, ", "), h.Version, h.Log)
	default:
		c.Detail = fmt.Sprintf("running on %s (%sversion %s)", cfg.URL(), client.Pid(h, ", "), h.Version)
	}
	return c
}

func service(ctx context.Context, cfg config.Config) Check {
	c := Check{Name: "service", State: OK, Detail: install.ServiceSummary(cfg)}
	if c.Detail == "" {
		c.Detail = "none; a command that needs the server starts it"
		return c
	}
	state, err := install.ServiceState(ctx, cfg)
	if err != nil {
		c.State, c.Detail = Fail, c.Detail+": "+err.Error()
		c.Off, c.Fix = "starting Spiffa by itself, as after a restart of this machine", "run spiffa install again"
		_, another := errors.AsType[svc.Another](err)
		switch {
		case another:
			c.Fix = "start this one with spiffa start"
		case errors.Is(err, svc.ErrStopped):
			c.Fix = "run spiffa start"
		case errors.Is(err, svc.ErrFailing):
			c.Fix = "mend what its log says, then run spiffa start"
		}
	} else if state != "" {
		c.Detail += " (" + state + ")"
	}
	return c
}

func git(ctx context.Context, cfg serverConfig) Check {
	c := version(ctx, Check{Name: "git", Off: "code reviews, and projects", Fix: "install git, and put it on the PATH"}, cfg.git, "--version")
	if c = compared(c, cfg.git, cfg.gitHere); cfg.git == "" && cfg.gitHere != "" {
		c.Fix = "run spiffa install again in this window, which gives the service its PATH; without a service, run spiffa stop, then spiffa start"
	}
	return c
}

func node(ctx context.Context, cfg config.Config) Check {
	fix := fmt.Sprintf("install Node.js %d.%d or later, put it on the PATH or set SPIFFA_NODE, then run spiffa setup", oldestNode[0], oldestNode[1])
	c := version(ctx, Check{Name: "node", Off: offPictures, Fix: fix}, cfg.Node, "--version")
	if v, _, _ := strings.Cut(c.Detail, ","); c.State == OK && !nodeWorks(v) {
		c = Check{Name: c.Name, State: Fail, Detail: oldNode(cfg.Node, v), Off: offPictures, Fix: fix}
	}
	return compared(c, cfg.Node, cfg.Here.Node)
}

func thumbnailTools(ctx context.Context, cfg config.Config) Check {
	c := Check{Name: "thumbnail tools", State: Missing, Off: offPictures, Fix: "run spiffa setup"}
	if err := derive.Installed(cfg.DeriveDir); err != nil {
		c.Detail = "not all installed in " + cfg.DeriveDir + ", or older than this Spiffa"
		return c
	}
	if cfg.Node == "" {
		c.Detail, c.Fix = "not tried, as there is no node to run them: "+cfg.DeriveDir, "install Node.js, then run spiffa setup"
		return c
	}
	sharp, err := picturesWork(ctx, cfg)
	if err != nil {
		c.State, c.Detail = Fail, "they make no pictures: "+err.Error()
		return c
	}
	return Check{Name: c.Name, State: OK, Detail: "sharp " + sharp + ", " + cfg.DeriveDir}
}

func browser(ctx context.Context, cfg config.Config) Check {
	c := Check{Name: "headless browser", State: Missing, Off: offBrowser, Fix: "run spiffa setup"}
	switch {
	case cfg.Node == "":
		c.Detail, c.Fix = "not looked for, as there is no node to run it", "install Node.js, then run spiffa setup"
		return c
	case derive.Installed(cfg.DeriveDir) != nil:
		c.Detail = "not looked for, as the thumbnail tools are not installed"
		return c
	}
	// the one the server draws with
	found, err := browserWorks(ctx, cfg, derive.Chromium(cfg))
	if err == nil {
		return Check{Name: c.Name, State: OK, Detail: "Chromium " + found.Version + ", " + found.Path}
	}
	c.Detail = err.Error()
	e := told(err)
	if !e.missing {
		c.State = Fail
	}
	switch {
	case e.fix != "":
		c.Detail, c.Fix = e.why, e.fix
	case cfg.Chromium != "":
		c.Fix = "set SPIFFA_CHROMIUM to a headless Chromium that runs here, or unset it and run spiffa setup"
	}
	return c
}

func ffmpeg(ctx context.Context, cfg config.Config) Check {
	c := Check{Name: "ffmpeg", Off: offMedia, Fix: "install ffmpeg, put it on the PATH or set SPIFFA_FFMPEG, then run spiffa setup"}
	return compared(version(ctx, c, cfg.FFmpeg, "-hide_banner", "-version"), cfg.FFmpeg, cfg.Here.FFmpeg)
}

func ffprobe(ctx context.Context, cfg config.Config) Check {
	c := Check{Name: "ffprobe", Off: offMedia, Fix: "install ffmpeg, which it comes with, put it on the PATH or set SPIFFA_FFPROBE, then run spiffa setup"}
	return compared(version(ctx, c, cfg.FFprobe, "-hide_banner", "-version"), cfg.FFprobe, cfg.Here.FFprobe)
}

// version is c for the tool at path, "" for one that is not there, which
// prints its version with args: OK with the version and path, and without
// what c has for one that does not work.
func version(ctx context.Context, c Check, path string, args ...string) Check {
	if path == "" {
		c.State, c.Detail = Missing, "not installed"
		return c
	}
	line, err := firstLine(ctx, path, args...)
	if err != nil {
		c.State, c.Detail = Fail, path+" does not run: "+err.Error()
		return c
	}
	// ffmpeg's goes on with its copyright
	line, _, _ = strings.Cut(line, " Copyright")
	return Check{Name: c.Name, State: OK, Detail: line + ", " + path}
}
