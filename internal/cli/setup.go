package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/setup"
)

// setup installs what thumbnails and previews need (setUp). Stopped with
// Ctrl+C, it says how to go on.
func (c *command) setup(ctx context.Context) error {
	unfinished, stopped := c.setUp(ctx, "")
	if unfinished != nil && ctx.Err() != nil {
		unfinished = errors.New("stopped, with no " + offWithout(unfinished) + " until spiffa setup has run, which goes on from here")
	}
	return errors.Join(unfinished, stopped)
}

// setUp installs what thumbnails and previews need (setup.Setup);
// unfinished is why not all of it is there. A server that runs is started
// again when there is anything new for it, also when the rest failed or was
// stopped, or when it could not make something for want of a tool that works
// now: it takes the tools as it starts, and then makes that. So it is when it
// runs another file than program, "" for any, as one that was replaced since.
// stopped is why that server does not run again.
func (c *command) setUp(ctx context.Context, program string) (unfinished, stopped error) {
	installed, unfinished := setup.Setup(ctx, c.cfg, c.Tools, c.stdout)
	ctx = context.WithoutCancel(ctx)
	h, err := c.client.Running(ctx)
	if err != nil || h == nil {
		return unfinished, nil // none of this home's to start again
	}
	if program != "" {
		same, known := proc.Runs(h.PID, program)
		installed = installed || known && !same
	}
	if !installed && (unfinished != nil || c.making(ctx).Wanting == 0) {
		return unfinished, nil
	}
	c.println("Restarting Spiffa ...")
	restarted, stopped := c.client.Restart(ctx)
	switch {
	case restarted && unfinished == nil && c.makes(ctx):
		c.println("Spiffa now makes the missing thumbnails.")
	case restarted:
		c.println("Spiffa runs again.")
	}
	return unfinished, stopped
}

// making is what the server has to make (GET /api/derivatives); nothing
// where it does not tell, as one of an older version.
func (c *command) making(ctx context.Context) api.Making {
	var now api.Making
	if c.client.DoWithin(ctx, 10*time.Second, http.MethodGet, "/api/derivatives", nil, &now) != nil {
		return api.Making{}
	}
	return now
}

// makes tells whether the server that just started makes anything: what it
// queued again as its queue began, or what waited in it.
func (c *command) makes(ctx context.Context) bool {
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		now := c.making(ctx)
		if now.Again > 0 || now.Queued > 0 {
			return true
		}
		if now.Begun || time.Now().After(until) {
			return false
		}
	}
}

// offWithout is what does not work without what setup.Setup did not install.
func offWithout(err error) string {
	u, _ := errors.AsType[setup.Unfinished](err)
	return u.Off
}

// setupInstalled is setUp once install is done. What it cannot install is a
// warning, and so is Ctrl+C, which ends the downloads alone: Spiffa is
// installed, and runs without them. That it does not run again is an error.
// program is what the server is to run.
func (c *command) setupInstalled(ctx context.Context, program string) error {
	unfinished, stopped := c.setUp(ctx, program)
	switch {
	case unfinished == nil:
	case ctx.Err() != nil:
		c.println("Stopped. Spiffa is installed, with no " + offWithout(unfinished) + " until spiffa setup has run, which goes on from here.")
	default:
		c.println("warning: " + offWithout(unfinished) + " are off: " + strings.Join(strings.Fields(unfinished.Error()), " ") +
			". Spiffa is installed, and runs without them. Once that is mended, run spiffa setup.")
	}
	return stopped
}

// doctor prints how each part of Spiffa and each program it uses is here
// (setup.Doctor), and for one that does not work what is off without it and
// what to do; --json prints the checks. It fails when the home cannot be
// used, as nothing works then, and with --strict when anything is not ok.
func (c *command) doctor(ctx context.Context) error {
	checks := setup.Doctor(ctx, c.cfg)
	if c.has("json") {
		if err := c.printJSON(checks); err != nil {
			return err
		}
	} else {
		var lines []string
		for _, check := range checks {
			lines = append(lines, fmt.Sprintf("%-8s %-17s %s", check.State, check.Name, strings.Join(strings.Fields(check.Detail), " ")))
			if check.State != setup.OK {
				lines = append(lines, fmt.Sprintf("%26s off: %s", "", check.Off), fmt.Sprintf("%26s fix: %s", "", check.Fix))
			}
		}
		c.println(lines...)
	}
	var not []string
	for _, check := range checks {
		if check.State == setup.OK {
			continue
		}
		if check.Name == setup.HomeCheck {
			return errors.New("Spiffa's home cannot be used: " + check.Detail)
		}
		not = append(not, check.Name)
	}
	if c.has("strict") && len(not) > 0 {
		return errors.New("not ok: " + strings.Join(not, ", "))
	}
	return nil
}
