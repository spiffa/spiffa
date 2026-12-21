package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/cloudflared"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/tunnel"
)

// QuickTunnel turns remote access by quick tunnel on and off beside a server
// that runs, with what install --remote does: the settings in spiffa.env,
// cloudflared, and the service or the record that runs it. The server itself
// takes the listener and lets it go, so it restarts for neither. Its steps on
// the way on are Prepare, Start and Keep: until Keep the settings say off, so
// that one cut short leaves remote access off, which Finish makes whole.
type QuickTunnel struct {
	// env is the machine's, made anew for each step, as a program may have
	// come since.
	env func() (Env, error)
	cfg config.Config
	// online tells whether the internet is there, by a host of it.
	online func(ctx context.Context, host string) bool
	// nothing tells that the turn on under way has started nothing yet: what
	// answers where its tunnel would was there before. One turn goes on at a
	// time, and its steps one after another.
	nothing bool
}

// NewQuickTunnel is the quick tunnel of the server of cfg.
func NewQuickTunnel(cfg config.Config) *QuickTunnel {
	return &QuickTunnel{env: func() (Env, error) { return FromOS(cfg, io.Discard) }, cfg: cfg, online: online}
}

// Two hosts, each to tell whether the internet is there when the other cannot
// be reached.
const (
	downloadHost = "github.com"
	tunnelHost   = "api.trycloudflare.com"
)

// online tells whether host can be reached. Where a proxy is between, it
// cannot tell, and says yes.
func online(ctx context.Context, host string) bool {
	if req, err := http.NewRequest(http.MethodGet, "https://"+host+"/", nil); err == nil {
		if proxy, err := http.ProxyFromEnvironment(req); proxy != nil || err != nil {
			return true
		}
	}
	c, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(host, "443"))
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// turning is the file in the home that is there from Prepare until Keep or
// Stop has ended, and holds the mode that was turned to.
func (q *QuickTunnel) turning() string { return filepath.Join(q.cfg.Home, "remote-turning") }

func (q *QuickTunnel) begin(mode config.RemoteMode) error {
	return writeAtomic(q.turning(), []byte(mode), 0o600)
}

// open is the installer for turning it on, with the lock install takes, until
// unlock.
func (q *QuickTunnel) open(ctx context.Context) (in *installer, unlock func(), err error) {
	env, err := q.env()
	if err != nil {
		return nil, nil, err
	}
	if in, unlock, err = openLocked(ctx, env); err != nil {
		return nil, nil, err
	}
	if err := in.checkRemote(Options{Remote: config.RemoteQuickTunnel}); err != nil {
		unlock()
		return nil, nil, err
	}
	return in, unlock, nil
}

// kept are the settings in spiffa.env, as far as they read.
func (q *QuickTunnel) kept() func(string) string {
	get, _ := config.Readable(q.cfg.Home, func(string) string { return "" })
	return get
}

// Unread is what in spiffa.env does not read, and where, "" for nothing: it
// keeps Spiffa from starting, and from turning remote access on, but not off.
func (q *QuickTunnel) Unread() string {
	if _, err := config.Readable(q.cfg.Home, func(string) string { return "" }); err != nil {
		return err.Error()
	}
	return ""
}

// Fixed is why the page cannot turn remote access on or off here, "" when it
// can: the owner set up a mode of his own, or the environment says which.
func (q *QuickTunnel) Fixed() string {
	env, err := q.env()
	if err != nil {
		return err.Error()
	}
	path := filepath.Join(q.cfg.Home, config.SettingsFile)
	if mode := env.Getenv("SPIFFA_REMOTE"); mode != "" {
		return q.inEnvironment(mode)
	}
	if mode := config.RemoteMode(q.kept()("SPIFFA_REMOTE")); mode == config.RemoteURL || mode == config.RemoteDirect {
		return fmt.Sprintf("you set it up as %s in %s", mode, path)
	}
	return ""
}

// inEnvironment is what keeps mode, which the environment gives, from being
// changed in the settings.
func (q *QuickTunnel) inEnvironment(mode string) string {
	return fmt.Sprintf("SPIFFA_REMOTE=%s is set in the environment Spiffa's server started with, which goes before %s", mode, filepath.Join(q.cfg.Home, config.SettingsFile))
}

// Left tells whether a quick tunnel of this home's is set up or runs, which is
// Off's and Stop's to end, whatever mode the settings say by now.
func (q *QuickTunnel) Left() bool {
	in, err := open(context.Background(), Env{Server: q.cfg})
	if err == nil {
		if _, ok := in.tunnelItem(); ok {
			return true
		}
	}
	return tunnelRuns(q.cfg.Home)
}

// Download is how many bytes of cloudflared turning it on downloads, 0 when
// one is here.
func (q *QuickTunnel) Download() int64 {
	env, err := q.env()
	if err != nil {
		return 0
	}
	in, err := open(context.Background(), env)
	if err == nil {
		err = in.checkRemote(Options{Remote: config.RemoteQuickTunnel})
	}
	if err != nil {
		return 0
	}
	if found, err := in.findCloudflared(); err == nil && found[0] != cloudflared.Path(q.cfg.Home) || err != nil && !errors.Is(err, errNoCloudflared) {
		return 0
	}
	return cloudflared.Size(q.cfg.Home)
}

// Settings are remote access's with mode, for the server to go on with.
func (q *QuickTunnel) Settings(mode config.RemoteMode) (config.Remote, error) {
	env, err := q.env()
	if err != nil {
		return config.Remote{}, err
	}
	in, err := open(context.Background(), env)
	if err != nil {
		return config.Remote{}, err
	}
	err = in.checkRemote(Options{Remote: mode})
	return in.env.Server.Remote, err
}

// Prepare finds cloudflared, or downloads Spiffa's own copy of it (progress).
func (q *QuickTunnel) Prepare(ctx context.Context, progress func(done, total int64)) error {
	if unread := q.Unread(); unread != "" {
		return &tunnel.Failure{Why: "Spiffa cannot read a line of its settings. Mend it and try again.", Detail: unread}
	}
	q.nothing = true
	if err := q.begin(config.RemoteQuickTunnel); err != nil {
		return err
	}
	env, err := q.env()
	if err != nil {
		return err
	}
	// without install's lock, which a download would hold for long; it has
	// one of its own
	in, err := open(ctx, env)
	if err == nil {
		err = in.checkRemote(Options{Remote: config.RemoteQuickTunnel})
	}
	if err != nil {
		return err
	}
	return q.downloadFailure(ctx, in.getCloudflared(progress))
}

// downloadFailure tells in plain words why there is no cloudflared.
func (q *QuickTunnel) downloadFailure(ctx context.Context, err error) error {
	if none, ok := errors.AsType[noProgram](err); ok {
		return &tunnel.Failure{Why: "Your settings name a cloudflared that is not there.", Detail: "no program at " + string(none), Help: tunnel.HelpDownload}
	}
	e, ok := errors.AsType[*cloudflared.Error](err)
	if !ok {
		return err
	}
	f := &tunnel.Failure{Why: "Cloudflare's program could not be downloaded. Try again in a few minutes.", Detail: e.Err.Error(), Help: tunnel.HelpDownload}
	switch e.Fault {
	case cloudflared.Unreached:
		if !q.online(ctx, tunnelHost) {
			return tunnel.Offline(f.Detail)
		}
		f.Why = "This network does not let Spiffa download Cloudflare's program."
	case cloudflared.Broken:
		f.Why = "The download of Cloudflare's program broke off. Try again."
	case cloudflared.Wrong:
		f.Why = "What was downloaded is not Cloudflare's program as Spiffa knows it, so Spiffa deleted it."
	case cloudflared.NoRoom:
		f.Why, f.Help = "There is no room on the disk for Cloudflare's program. Make some and try again.", ""
	case cloudflared.Unknown:
		f.Why = "Spiffa knows no download of Cloudflare's program for this kind of machine."
	}
	return f
}

// Start runs cloudflared: by a service where install set one up for the
// server, else detached (KeepTunnel keeps it up from then on). It refuses
// where another program has the address of its metrics.
func (q *QuickTunnel) Start(ctx context.Context) error {
	in, unlock, err := q.open(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	in.takeTunnelIn(true)
	it, recorded := in.tunnelItem()
	ours := recorded && !in.anothers(it)
	if !ours {
		// what a server left that was killed as it started it
		if _, err := stopTunnel(q.cfg.Home); err != nil {
			return err
		}
	}
	if !ours && metricsAnswer(ctx, in.env.Server) {
		// the address of a tunnel that is not this server's would be taken for
		// its own
		q.nothing = true
		return &tunnel.Failure{Why: "Another tunnel is on this machine already, where Spiffa's is to be. Close it and try again.",
			Detail: "another program answers at " + in.env.Server.Remote.Metrics, Help: tunnel.HelpInTheWay}
	}
	q.nothing = false
	j, err := in.tunnelJob()
	if err == nil {
		err = in.tunnelConfigFor([]job{j})
	}
	if err != nil {
		return err
	}
	m := in.serversManager()
	if err := m.check([]job{j}); err != nil {
		return err
	}
	if err := m.install([]job{j}); err != nil {
		return err
	}
	if it, _ := in.tunnelItem(); it.Kind != kindProcess || tunnelRuns(q.cfg.Home) {
		return nil
	}
	return startTunnel(in.env.Server, j.program)
}

// serversManager is the manager whose service runs the server, as
// install.json lists it, and is to run the tunnel: without one, or where it
// runs another Spiffa's under either name, the server does (noManager). So it
// does where the service is still the one of the home that this one was moved
// from: that is install's to change, the server's and the tunnel's at once, as
// whose the tunnel is, is told by the server's file beside it.
func (in *installer) serversManager() manager {
	for _, it := range in.rec.Items {
		switch {
		case in.service(it).Was != "":
			return noManager{in: in}
		case it.Kind == kindUnit && filepath.Base(it.Path) == serverUnit:
			return in.unless(systemd{in}, it, Item{Kind: kindUnit, Path: filepath.Join(filepath.Dir(it.Path), tunnelUnit)})
		case it.Kind == kindLaunchd && in.service(it).Name == launchdLabel:
			return in.unless(launchd{in}, it, Item{Kind: kindLaunchd, Path: filepath.Join(filepath.Dir(it.Path), launchdTunnelLabel+".plist")})
		}
	}
	return noManager{in: in}
}

// Keep has spiffa.env say quick-tunnel, so that remote access is on from now
// on.
func (q *QuickTunnel) Keep(ctx context.Context) error {
	in, unlock, err := q.open(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	// the server goes on with them, and needs no restart
	if _, err := config.WriteSettings(q.cfg.Home, in.remote.set, nil); err != nil {
		return err
	}
	return q.done()
}

// Off has spiffa.env say off, so that the next server starts so whatever
// fails from then on; and it notes for that one what is left to do, which Stop
// does. Where the environment says another mode, which goes before, it is an
// error that says so.
func (q *QuickTunnel) Off(context.Context) error {
	// the note first: a kill between the two then leaves nothing on; and
	// without install's lock, whose holder may take its time
	err := errors.Join(q.begin(config.RemoteOff), config.WriteRemoteOff(q.cfg.Home))
	if env, e := q.env(); e == nil {
		if mode := env.Getenv("SPIFFA_REMOTE"); mode != "" && mode != string(config.RemoteOff) {
			err = errors.Join(err, errors.New(q.inEnvironment(mode)))
		}
	}
	return err
}

// Stop ends cloudflared, after Off, and takes its service and record away. It
// is an error while a tunnel answers still that may be this home's, whether or
// not any is known for that.
func (q *QuickTunnel) Stop(ctx context.Context) error {
	env, err := q.env()
	if err != nil {
		return err
	}
	// of the settings it needs to know where the tunnel's metrics are alone
	get, _ := config.Readable(q.cfg.Home, env.Getenv)
	env.Server.Remote = config.ReadableRemote(get)
	in, unlock, err := openLocked(ctx, env)
	if err != nil {
		return err
	}
	defer unlock()
	if err := in.removeTunnel(); err != nil {
		return err
	}
	if !q.nothing {
		if err := in.silent(Item{}); err != nil {
			return err
		}
	}
	q.nothing = false
	if q.kept()("SPIFFA_REMOTE") != string(config.RemoteOff) {
		return nil // Off failed, and the note stays for the next server to try again
	}
	return q.done()
}

func (q *QuickTunnel) done() error {
	if err := os.Remove(q.turning()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// CutShort is the mode that a turn was on its way to as the server before
// this one stopped, "" for none: where it is off, nobody is let in before
// Finish has ended it, whatever the settings say.
func (q *QuickTunnel) CutShort() config.RemoteMode {
	mode, _ := os.ReadFile(q.turning())
	return config.RemoteMode(mode)
}

// Finish ends what a turn that was cut short left, as the server or the
// machine stopped meanwhile, and returns the mode that was turned to, "" when
// none was: remote access is off then. One on its way on whose settings were
// written already had ended.
func (q *QuickTunnel) Finish(ctx context.Context) (cut config.RemoteMode, err error) {
	mode, err := os.ReadFile(q.turning())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	cut = config.RemoteMode(mode)
	if cut == config.RemoteQuickTunnel && q.kept()("SPIFFA_REMOTE") == string(cut) {
		return "", q.done()
	}
	return cut, errors.Join(q.Off(ctx), q.Stop(ctx))
}

// look is the record as it is, without the lock.
func (q *QuickTunnel) look(ctx context.Context) (*installer, error) {
	env, err := q.env()
	if err != nil {
		return nil, err
	}
	return open(ctx, env)
}

// Ended tells whether the cloudflared that Start ran has ended: the server's
// own, or a systemd unit's, which is started again after it did. launchd
// does not tell.
func (q *QuickTunnel) Ended(ctx context.Context) bool {
	in, err := q.look(ctx)
	if err != nil {
		return false
	}
	switch it, _ := in.tunnelItem(); it.Kind {
	case kindProcess:
		return !tunnelRuns(q.cfg.Home)
	case kindUnit:
		restarts, err := in.run("systemctl", "--user", "show", "--property=NRestarts", "--value", tunnelUnit)
		n, _ := strconv.Atoi(strings.TrimSpace(restarts))
		return err == nil && n > 0
	}
	return false
}

// Trouble is the failure that cloudflared wrote of last, in plain words, nil
// when it wrote of none.
func (q *QuickTunnel) Trouble(ctx context.Context) *tunnel.Failure {
	said := q.lastWords(ctx)
	if said == "" {
		return nil
	}
	f := &tunnel.Failure{Why: "The connection to Cloudflare failed. Try again in a few minutes.", Detail: "cloudflared: " + said}
	switch {
	case limited.MatchString(said):
		f.Why = "Cloudflare is giving out no new addresses right now. Try again in a few minutes."
	case unconnected.MatchString(said):
		if !q.online(ctx, downloadHost) {
			return tunnel.Offline(f.Detail)
		}
		f.Why, f.Help = "This network does not let Spiffa connect to Cloudflare.", tunnel.HelpNetwork
	}
	return f
}

// What cloudflared writes when Cloudflare refuses who asks too often, and
// when no connection comes about.
var (
	limited     = regexp.MustCompile(`(?i)\bstatus(_code=|:)? ?"?429\b|too many requests|error code: 1015`)
	unconnected = regexp.MustCompile(`(?i)\b(lookup|dial|timeout|timed out|unreachable|connection (refused|reset)|no such host|x509|tls)\b`)
)

// lastWords are what cloudflared last wrote of a failure, "" when nothing
// tells.
func (q *QuickTunnel) lastWords(ctx context.Context) string {
	in, err := q.look(ctx)
	if err != nil {
		return ""
	}
	var out []byte
	if it, _ := in.tunnelItem(); it.Kind == kindUnit {
		// the unit's processes alone: with -u systemd has a last word of its own
		text, _ := in.run("journalctl", "--user", "_SYSTEMD_USER_UNIT="+tunnelUnit, "-n", "50", "-o", "cat", "--since", "-2min")
		out = []byte(text)
	} else {
		out, _ = os.ReadFile(TunnelLog(q.cfg.Home))
	}
	return lastFailure(out)
}

// lastFailure is the last line of cloudflared's log that tells of a failure,
// without its time and level, at most 200 characters of it; the advice it
// prints under one, indented, is passed over.
func lastFailure(log []byte) string {
	lines := bytes.Split(log, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(tunnel.Plain(string(lines[i])))
		if _, after, ok := strings.Cut(line, " ERR "); ok {
			line = strings.TrimSuffix(after, " event=0")
			if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "Please try") {
				continue
			}
		} else if !strings.Contains(strings.ToLower(line), "failed") {
			continue
		}
		if len(line) > 200 {
			line = strings.ToValidUTF8(line[:200], "") + "…"
		}
		return line
	}
	return ""
}
