package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/cloudflared"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/tunnel"
)

// What turning remote access on means, before it is asked for; Devices says
// the same.
const (
	turnOnMeans   = "This opens an address on the internet through Cloudflare, and lets in only devices you pair, which can do nearly everything you can. Cloudflare can read the traffic."
	turnOffMeans  = "Paired devices are cut off at once. They pair again once remote access is back on, as its address is a new one then."
	downloadMeans = "It downloads Cloudflare's program for it, cloudflared (about %d MB)."
)

// errRemoteOwners refuses an agent that would turn remote access on or off.
var errRemoteOwners = errors.New("remote access is the owner's to turn on or off: run spiffa remote in your own terminal, or use Devices")

// remoteCommand is spiffa remote: how remote access is, or, with a mode, the
// owner's turning it on by quick tunnel, or off.
func (c *command) remoteCommand(ctx context.Context) error {
	args := c.opts.args
	usage := errors.New("usage: spiffa remote [quick-tunnel|off]")
	if len(args) > 1 {
		return usage
	}
	if len(args) == 0 {
		if err := c.connect(ctx); err != nil {
			return err
		}
		h, err := c.client.Running(ctx)
		if err != nil {
			return err
		}
		if h == nil {
			return errors.New("the server does not answer")
		}
		c.println(c.remoteLines(ctx, h, h.Log)...)
		if c.agent != "" {
			return nil
		}
		a, err := c.remoteAccess(ctx, http.MethodGet, "")
		if err != nil || !a.Unfinished {
			return err
		}
		return c.notOff(a)
	}
	if c.agent != "" {
		return errRemoteOwners
	}
	mode, err := config.ParseRemoteMode("", args[0])
	if err != nil {
		return usage
	}
	if mode == config.RemoteURL || mode == config.RemoteDirect {
		return fmt.Errorf("%s has settings of its own: spiffa install --remote %s sets it up", mode, mode)
	}
	if c.unread != nil {
		// no server can be started, or take the place of an older one
		h, err := c.running(ctx)
		if err == nil {
			h, err = c.client.Started(ctx, h)
		}
		if err != nil {
			return err
		}
		if h == nil {
			return c.offHere(ctx)
		}
	} else if err := c.connect(ctx); err != nil {
		return err
	}
	a, err := c.remoteAccess(ctx, http.MethodGet, "")
	if err != nil {
		return err
	}
	if a.Mode == string(mode) && a.Step == "" && !a.Unfinished && !(mode == config.RemoteOff && a.CanTurnOff) {
		c.println("remote access is " + onOff(mode) + " already")
		return nil
	}
	if mode == config.RemoteOff {
		if (a.Fixed == "" || a.CanTurnOff) && c.terminal && !c.has("owner") && !c.agree(turnOffMeans, "Turn remote access off?") {
			return nil
		}
		if a, err = c.remoteAccess(ctx, http.MethodPost, mode); err != nil {
			return err
		}
		if err := c.notOff(a); err != nil {
			return err
		}
		c.println("remote access is off")
		return nil
	}
	if err := c.turnOn(ctx); err != nil {
		return err
	}
	h, err := c.client.Running(ctx)
	if err != nil || h == nil {
		return err
	}
	c.println(append(c.remoteLines(ctx, h, h.Log), "spiffa pair pairs a device")...)
	return nil
}

func onOff(mode config.RemoteMode) string {
	if mode == config.RemoteOff {
		return "off"
	}
	return "on"
}

// remoteAccess asks the server how remote access is, or with POST to turn
// it to mode.
func (c *command) remoteAccess(ctx context.Context, method string, mode config.RemoteMode) (a api.RemoteAccess, err error) {
	var body any
	if method == http.MethodPost {
		body = map[string]string{"mode": string(mode)}
	}
	return a, c.client.Do(ctx, method, "/api/remote", body, &a)
}

// agree tells what something means and asks the owner, whose answer is no
// unless it says yes.
func (c *command) agree(means, question string) bool {
	fmt.Fprintf(c.stdout, "%s\n%s [y/N] ", means, question)
	answer, _ := bufio.NewReader(c.stdin).ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}

// means is what turning remote access on means now.
func means(a api.RemoteAccess) string {
	if a.Download == 0 {
		return turnOnMeans
	}
	return turnOnMeans + " " + fmt.Sprintf(downloadMeans, megabytes(a.Download))
}

func megabytes(bytes int64) int64 { return (bytes + 5e5) / 1e6 }

// turnOn turns remote access on and waits until it is, telling each step. An
// end of ctx, as Ctrl+C, has the server take back what was done.
func (c *command) turnOn(ctx context.Context) error {
	a, err := c.remoteAccess(ctx, http.MethodPost, config.RemoteQuickTunnel)
	told, quarter := "", int64(-1)
	for ; err == nil && a.Step != ""; a, err = c.remoteAccess(ctx, http.MethodGet, "") {
		if a.Step == "download" && a.Total > 0 {
			if q := a.Done * 4 / a.Total; q != quarter {
				quarter = q
				c.println(fmt.Sprintf("downloading cloudflared: %d of %d MB", megabytes(a.Done), megabytes(a.Total)))
			}
		} else if words := stepWords[a.Step]; words != told && words != "" {
			told = words
			c.println(words)
		}
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
	}
	if ctx.Err() != nil {
		back, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if a, err = c.remoteAccess(back, http.MethodPost, config.RemoteOff); err != nil {
			return err
		}
		if err := c.notOff(a); err != nil {
			return err
		}
		return errors.New("remote access stays off")
	}
	if err != nil {
		return err
	}
	if a.Mode != string(config.RemoteQuickTunnel) {
		return c.notTurnedOn(a)
	}
	return nil
}

// offHere turns remote access off while no server runs, nor can: the settings
// say off, and what is left of the tunnel ends.
func (c *command) offHere(ctx context.Context) error {
	q := install.NewQuickTunnel(c.cfg)
	if fixed := q.Fixed(); fixed != "" && !q.Left() {
		return errors.New("remote access is not turned on or off here: " + fixed)
	}
	if c.terminal && !c.has("owner") && !c.agree(turnOffMeans, "Turn remote access off?") {
		return nil
	}
	if err := errors.Join(q.Off(ctx), q.Stop(ctx)); err != nil {
		return fmt.Errorf("remote access is not turned off completely: %w", err)
	}
	c.println("remote access is off")
	return nil
}

// notTurnedOn is why remote access was not turned on: in plain words as
// Devices has it, then the technical line and the way round.
func (c *command) notTurnedOn(a api.RemoteAccess) error {
	return c.told("remote access was not turned on: "+a.Why, a)
}

// notOff is what is wrong with remote access that was turned off, as the
// server has it: that it is on, or that something of it is left; nil when it
// is off.
func (c *command) notOff(a api.RemoteAccess) error {
	switch {
	case a.Mode != string(config.RemoteOff):
		return errors.New("remote access is still on: " + a.Mode)
	case a.Unfinished:
		return c.told(a.Why+" spiffa remote off tries again.", a)
	}
	return nil
}

// told is an error that says what, then a's technical line and way round.
func (c *command) told(what string, a api.RemoteAccess) error {
	// a server of another version may pass on what cloudflared said as it is
	lines := []string{tunnel.Plain(what)}
	if a.Detail != "" {
		lines = append(lines, "  "+tunnel.Plain(a.Detail))
	}
	if a.Help == tunnel.HelpDownload {
		lines = append(lines, "  you can also "+cloudflared.YourOwn)
	}
	if a.Help != "" {
		lines = append(lines, "  more: "+c.cfg.URL()+"/docs/remote-access#"+a.Help)
	}
	return errors.New(strings.Join(lines, "\n"))
}

// stepWords tell the steps of turning remote access on.
var stepWords = map[string]string{"start": "connecting to Cloudflare", "address": "connecting to Cloudflare", "answer": "waiting until the address answers"}
