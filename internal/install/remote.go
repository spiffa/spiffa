package install

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/cloudflared"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/remote"
	"github.com/spiffa/spiffa/internal/svc"
	"github.com/spiffa/spiffa/internal/tunnel"
)

// Remote access, as install sets it up: its mode and settings in spiffa.env,
// which the server and the CLI both read, and in quick-tunnel mode alone the
// service that runs cloudflared.

// remoteSetup is remote access as an install is to leave it (checkRemote).
type remoteSetup struct {
	// set are the settings it keeps in spiffa.env.
	set map[string]string
	// kept tells that an install from before SPIFFA_REMOTE set up a quick
	// tunnel, which stays.
	kept bool
	// warnings are of settings the mode does not read, and of a key that
	// everybody can.
	warnings []string
	// cloudflared is the program SPIFFA_CLOUDFLARED names, "" to find one
	// (findCloudflared).
	cloudflared string
	// turned tells that this install turns remote access to its mode, and does
	// not only keep it: --remote or the environment gives it, or the quick
	// tunnel was on.
	turned bool
}

// checkRemote reads how remote access is to be: the mode --remote gives, else
// SPIFFA_REMOTE of the environment or spiffa.env, else quick-tunnel where an
// earlier install set one up, else off. It refuses settings the mode cannot
// work with before anything is written. The settings the environment gives
// go into spiffa.env too, as the service does not have them otherwise.
func (in *installer) checkRemote(opts Options) error {
	getenv := in.env.Getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	here := getenv("SPIFFA_REMOTE")
	if opts.Remote != "" && here != "" && here != string(opts.Remote) {
		return fmt.Errorf("SPIFFA_REMOTE=%s is set in the environment, which Spiffa reads before spiffa.env: take it away, or give --remote %s", here, here)
	}
	kept, err := config.Settings(in.env.Server.Home, getenv)
	if err != nil {
		return err
	}
	set := map[string]string{"SPIFFA_REMOTE": cmp.Or(string(opts.Remote), kept("SPIFFA_REMOTE"))}
	if set["SPIFFA_REMOTE"] == "" {
		set["SPIFFA_REMOTE"] = string(config.RemoteOff)
		// one that install.json does not list was left by a home that is gone
		if tunnel, ok := in.tunnelItem(); ok && !in.found {
			set["SPIFFA_REMOTE"], in.remote.kept = string(config.RemoteQuickTunnel), true
			for name, value := range tunnelSettings(tunnel.Content) {
				if kept(name) == "" {
					set[name] = value
				}
			}
		}
	}
	for _, name := range config.RemoteSettings {
		value := getenv(name)
		if value == "" {
			continue
		}
		switch name {
		case "SPIFFA_REMOTE_CERT", "SPIFFA_REMOTE_KEY", "SPIFFA_CLOUDFLARED":
			// the server reads them in another folder
			if value, err = filepath.Abs(value); err != nil {
				return err
			}
		}
		set[name] = value
	}
	setting := func(name string) string { return cmp.Or(set[name], kept(name)) }
	if set["SPIFFA_REMOTE"] == string(config.RemoteDirect) && setting("SPIFFA_REMOTE_LISTEN") == "" {
		return in.errNoListen()
	}
	r, warnings, err := config.ParseRemote(setting)
	if err != nil {
		return err
	}
	if r.Key != "" && remote.OpenKey(r.Key) {
		warnings = append(warnings, openKey(r.Key)+": chmod 600 "+r.Key)
	}
	in.env.Server.Remote = r
	in.remote.set, in.remote.warnings, in.remote.cloudflared = set, warnings, setting("SPIFFA_CLOUDFLARED")
	before, _ := config.Readable(in.env.Server.Home, func(string) string { return "" })
	in.remote.turned = opts.Remote != "" || here != "" || before("SPIFFA_REMOTE") == string(config.RemoteQuickTunnel)
	return nil
}

// openKey says that the key file at path is no secret (remote.OpenKey).
func openKey(path string) string { return "everybody on this machine can read the key " + path }

// tunnelCommand is the part of a tunnel's command, as a unit or a property
// list has it, that names cloudflared's metrics and the remote listener.
var tunnelCommand = regexp.MustCompile(`--metrics (\S+) --url http://(\S+)`)

// tunnelSettings are the settings that the quick tunnel of a unit's text was
// set up with, where they are not the defaults.
func tunnelSettings(text string) map[string]string {
	m := tunnelCommand.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	set := map[string]string{}
	if metrics := "http://" + m[1]; metrics != config.DefaultTunnelMetrics {
		set["SPIFFA_TUNNEL_METRICS"] = metrics
	}
	if m[2] != config.DefaultRemoteListen {
		set["SPIFFA_REMOTE_LISTEN"] = m[2]
	}
	return set
}

func (in *installer) errNoListen() error {
	text := "spiffa install --remote direct needs SPIFFA_REMOTE_LISTEN, the address and port other devices reach: give it in " +
		filepath.Join(in.env.Server.Home, config.SettingsFile) + " or the environment, such as SPIFFA_REMOTE_LISTEN=<LAN address>:7533"
	if in.env.Addresses != nil {
		if addresses := in.env.Addresses(); len(addresses) > 0 {
			text += " (this machine's addresses: " + strings.Join(addresses, ", ") + ")"
		}
	}
	return errors.New(text)
}

// machineAddresses are this machine's IP addresses that another may reach it
// at, the private ones first.
func machineAddresses() []string {
	found, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var ips []net.IP
	for _, addr := range found {
		if n, ok := addr.(*net.IPNet); ok {
			ips = append(ips, n.IP)
		}
	}
	return reachable(ips)
}

func reachable(ips []net.IP) []string {
	var private, public []string
	for _, ip := range ips {
		switch {
		case !ip.IsGlobalUnicast():
		case ip.IsPrivate():
			private = append(private, ip.String())
		default:
			public = append(public, ip.String())
		}
	}
	return append(private, public...)
}

// setUpRemote keeps the settings of remote access in spiffa.env, and takes
// away the quick tunnel's service in every mode but its own. When the
// settings change, that the server's service is to be restarted is recorded
// first (Item.Restart); where m runs no service, a server that has other
// settings is stopped, and the next command starts it with these.
func (in *installer) setUpRemote(m manager) error {
	changed, err := config.WriteSettings(in.env.Server.Home, in.remote.set, in.serverToRestart)
	if err != nil {
		return err
	}
	path := filepath.Join(in.env.Server.Home, config.SettingsFile)
	if changed {
		in.say("Wrote %s.", path)
	}
	if in.remote.kept {
		in.say("Kept the quick tunnel an earlier install set up: SPIFFA_REMOTE=quick-tunnel is now in %s.", path)
	}
	for _, w := range in.remote.warnings {
		in.say("warning: %s", w)
	}
	if !serviceRuns(m) && in.env.StopOutdated != nil {
		// before the tunnel goes, as that server may run it (KeepTunnel)
		stopped, err := in.env.StopOutdated(in.ctx, in.env.Server.Remote, changed)
		if err != nil {
			return err
		}
		if stopped {
			in.say("Stopped the server, which ran with other settings of remote access.")
		}
	}
	it, _ := in.tunnelItem()
	if in.env.Server.Remote.Mode == config.RemoteQuickTunnel && (it.Kind != kindProcess || !serviceRuns(m)) {
		return nil
	}
	// in quick-tunnel mode, the one the server ran before a service does
	if err := in.removeTunnel(); err != nil {
		return err
	}
	if in.remote.turned && in.env.Server.Remote.Mode != config.RemoteQuickTunnel {
		if err := in.silent(Item{}); in.ctx.Err() != nil {
			return in.ctx.Err()
		} else if err != nil {
			in.say("warning: %v", err)
		}
	}
	return nil
}

// serviceRuns tells whether m runs the server, and the tunnel, as services.
func serviceRuns(m manager) bool {
	kind := svc.Kind(m.name())
	return kind == svc.Systemd || kind == svc.Launchd
}

// stopOutdated stops the running server of cfg when it serves remote access
// otherwise than r has it, or, as changed tells, than its settings do now:
// while it is off, and stays so, the server reads none of them.
func stopOutdated(cfg config.Config) func(context.Context, config.Remote, bool) (bool, error) {
	return func(ctx context.Context, r config.Remote, changed bool) (stopped bool, err error) {
		c := client.New(cfg)
		h, err := c.Running(ctx)
		if err != nil || h == nil {
			return false, nil // none of this home's runs
		}
		if h.Remote.Mode == string(r.Mode) && (r.Mode == config.RemoteOff ||
			!changed && h.Remote.Listen == r.Listen && (!r.Stable() || h.Remote.Host == r.Host)) {
			return false, nil
		}
		return c.StopAndWait(ctx)
	}
}

// stopServer stops the server of cfg's home, whoever started it, on whichever
// port it runs, and waits until it has ended; it tells out what it waits for.
func stopServer(cfg config.Config, out io.Writer) func(context.Context) (client.Stopped, error) {
	return func(ctx context.Context) (client.Stopped, error) {
		at, _ := client.Where(ctx, cfg)
		c := client.New(at)
		c.Notify(func(what string) { fmt.Fprintln(out, what) })
		if service, ok := ServerService(at); ok {
			c.UseService(service)
		}
		stopped, err := c.Stop(ctx)
		if _, none := os.Stat(filepath.Join(cfg.Home, "lock")); none != nil {
			return stopped, nil // no server ever had this home
		}
		// the home's lock tells whether one has it still, and not what answers
		// on the port, which may be another program's
		if ended := c.Ended(ctx, stopped.Found); ended != nil {
			return stopped, cmp.Or(err, ended)
		}
		return stopped, nil
	}
}

// removeTunnel stops the quick tunnel that install set up, with every
// cloudflared of this home's that runs beside it, makes sure that nothing of
// it answers (silent), and removes its service and its record, which stay
// while it does not stop.
func (in *installer) removeTunnel() error {
	in.takeTunnelIn(true)
	tunnel, ok := in.tunnelItem()
	if !ok {
		// one that install.json does not know of, should there be any, or that
		// runs beside another Spiffa's service
		return in.removeProcess()
	}
	reload := false
	var err error
	switch {
	case in.anothers(tunnel): // it goes on
	case tunnel.Kind == kindUnit:
		reload, err = in.stopUnits(tunnel)
	case tunnel.Kind == kindLaunchd:
		err = in.stopAgent(tunnel)
	}
	if err == nil {
		err = in.removeProcess()
	}
	// that of a home this one is a copy of, or was moved from, is told of as
	// any that may be this one's
	if copied := tunnel.Kind == kindProcess && !links.Same(filepath.Dir(tunnel.Path), in.env.Server.Home); err == nil && !copied {
		err = in.silent(tunnel)
	}
	if err == nil && tunnel.Kind != kindProcess {
		err = in.removeService(tunnel)
	}
	if err == nil {
		err = in.forget(tunnel)
	}
	if err == nil {
		err = in.removeTunnelConfig()
	}
	if err == nil && reload {
		err = in.systemctl(nil, "daemon-reload") // its file, which told whose it was, is gone
	}
	return err
}

// tunnelItem is install.json's item of the quick tunnel: its service, or that
// the server runs it.
func (in *installer) tunnelItem() (Item, bool) {
	i := slices.IndexFunc(in.rec.Items, isTunnel)
	if i < 0 {
		return Item{}, false
	}
	return in.rec.Items[i], true
}

func isTunnel(it Item) bool {
	return it.Kind == kindUnit && filepath.Base(it.Path) == tunnelUnit ||
		it.Kind == kindLaunchd && filepath.Base(it.Path) == launchdTunnelLabel+".plist" || it.Kind == kindProcess
}

// remoteWords say how remote access is now, as install's last line.
func (in *installer) remoteWords(m manager) []string {
	r, page := in.env.Server.Remote, in.env.Server.URL()
	documentation := page + "/docs/remote-access"
	switch r.Mode {
	case config.RemoteQuickTunnel:
		runs := "which Spiffa's server runs"
		switch svc.Kind(m.name()) {
		case svc.Systemd:
			runs = tunnelUnit
		case svc.Launchd:
			runs = launchdTunnelLabel
		}
		return []string{"Remote access: a Cloudflare quick tunnel (" + runs + "). Its address changes whenever it restarts; spiffa status shows it."}
	case config.RemoteURL:
		return []string{fmt.Sprintf("Remote access: through your front door at %s, which is to forward to %s.", r.URL(), r.Listen)}
	case config.RemoteDirect:
		words := []string{fmt.Sprintf("Remote access: directly at %s on %s; spiffa status shows its certificate.", r.URL(), r.Listen)}
		if r.Cert == "" {
			words = append(words, "With no SPIFFA_REMOTE_CERT and SPIFFA_REMOTE_KEY it uses a self-signed certificate: safe on your own network only.")
		}
		if in.env.WSLNAT != nil && in.env.WSLNAT(in.ctx) {
			words = append(words, fmt.Sprintf("In WSL's NAT networking other devices cannot reach %s: see %s#wsl-2", r.Listen, documentation))
		}
		return words
	}
	return []string{"Remote access is off. To review from your other devices, open " + page + "/devices and press Turn on remote access. Other ways: " + documentation}
}

// errNoCloudflared is a quick tunnel without the program that makes it.
var errNoCloudflared = errors.New("remote access by quick tunnel needs cloudflared: spiffa install --remote quick-tunnel downloads it, or name yours with SPIFFA_CLOUDFLARED")

// noProgram is a path SPIFFA_CLOUDFLARED names where there is none.
type noProgram string

func (path noProgram) Error() string { return "SPIFFA_CLOUDFLARED names no program: " + string(path) }

// findCloudflared are the cloudflared programs the quick tunnel may run, the
// one to take first: the one SPIFFA_CLOUDFLARED names and no other, else the
// one on the PATH, the one in ~/.local/bin and Spiffa's own copy
// (getCloudflared).
func (in *installer) findCloudflared() ([]string, error) {
	if path := in.remote.cloudflared; path != "" {
		if !isProgram(in.env.OS, path) {
			return nil, noProgram(path)
		}
		return []string{path}, nil
	}
	var found []string
	for _, folder := range []string{in.programFolder("cloudflared"), filepath.Join(in.env.Home, ".local", "bin")} {
		if folder == "" {
			continue
		}
		if path, err := proc.LookPathIn("cloudflared", folder); err == nil && !slices.Contains(found, path) {
			found = append(found, path)
		}
	}
	if own := cloudflared.Path(in.env.Server.Home); isProgram(in.env.OS, own) {
		found = append(found, own)
	}
	if len(found) == 0 {
		return nil, errNoCloudflared
	}
	return found, nil
}

// getCloudflared downloads Spiffa's own copy of cloudflared where there is no
// other, and brings an older copy up to date, but never under the tunnel that
// runs it. Only who turns the quick tunnel on asks for it.
func (in *installer) getCloudflared(progress func(done, total int64)) error {
	found, err := in.findCloudflared()
	own := cloudflared.Path(in.env.Server.Home)
	if err != nil && !errors.Is(err, errNoCloudflared) {
		return err
	}
	if _, set := in.tunnelItem(); len(found) > 0 && (set || found[0] != own) {
		return nil
	}
	if in.env.Download == nil {
		return err
	}
	_, err = in.env.Download(in.ctx, in.env.Server.Home, progress)
	return err
}

// isProgram tells whether there is a program at path, which names it whole.
func isProgram(goos, path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && (goos == "windows" || info.Mode().Perm()&0o111 != 0)
}

// tunnelConfig is the file in the home that cloudflared reads as its settings
// in place of the user's own: a ~/.cloudflared/config.yml with the rules of a
// tunnel of his would lead the quick tunnel to his services, and one that is
// not valid would end it. Its {} sets nothing.
//
// The running cloudflared is known by it (tunnelMark), so a home has one name
// for it, whichever link it was reached by.
func tunnelConfig(home string) string { return filepath.Join(resolved(home), "cloudflared.yml") }

// resolved is where path leads with every link in it followed, as far as it is
// there.
func resolved(path string) string {
	if real, err := links.Resolve(path); err == nil {
		return real
	}
	if parent := filepath.Dir(path); parent != path {
		return filepath.Join(resolved(parent), filepath.Base(path))
	}
	return path
}

const nothing = "{}\n"

func writeTunnelConfig(home string) error {
	if data, err := os.ReadFile(tunnelConfig(home)); err == nil && string(data) == nothing {
		return nil
	}
	return writeAtomic(tunnelConfig(home), []byte(nothing), 0o600)
}

// tunnelConfigFor writes tunnelConfig when the tunnel among jobs reads it.
func (in *installer) tunnelConfigFor(jobs []job) error {
	for _, j := range jobs {
		if j.name == tunnelJobName && slices.Contains(j.args, "--config") {
			return writeTunnelConfig(in.env.Server.Home)
		}
	}
	return nil
}

// removeTunnelConfig removes tunnelConfig with the tunnel that read it, while
// it is as spiffa wrote it.
func (in *installer) removeTunnelConfig() error {
	path := tunnelConfig(in.env.Server.Home)
	if data, err := os.ReadFile(path); err != nil || string(data) != nothing {
		return nil
	}
	return os.Remove(path)
}

// tunnelArgs are cloudflared's arguments for the quick tunnel of cfg: to the
// remote listener, with no settings but these (tunnelConfig), and with its
// metrics, which tell the tunnel's address, where the server reads them.
func tunnelArgs(cfg config.Config) ([]string, error) {
	metrics, err := url.Parse(cfg.Remote.Metrics)
	if err != nil || metrics.Port() == "" {
		return nil, fmt.Errorf("SPIFFA_TUNNEL_METRICS %s names no host and port for cloudflared's metrics", cfg.Remote.Metrics)
	}
	return []string{"tunnel", "--config", tunnelConfig(cfg.Home), "--no-autoupdate", "--metrics", metrics.Host, "--url", "http://" + cmp.Or(cfg.Remote.Listen, config.DefaultRemoteListen)}, nil
}

// tunnelJob runs cloudflared's quick tunnel (tunnelArgs), started again 5
// seconds after it ends. Where the tunnel there is runs a cloudflared that
// would do (findCloudflared), it stays as it is, also without a --config or
// with the whole environment, as an install before those wrote it: another
// command would restart the tunnel, whose address then changes.
func (in *installer) tunnelJob() (job, error) {
	programs, err := in.findCloudflared()
	if err != nil {
		return job{}, err
	}
	args, err := tunnelArgs(in.env.Server)
	if err != nil {
		return job{}, err
	}
	var jobs []job
	for _, program := range programs {
		j := job{
			name:        tunnelJobName,
			description: "Spiffa's quick tunnel, which paired devices reach Spiffa through",
			program:     program,
			args:        args,
			clean:       true,
			restartSec:  5,
		}
		before := j
		before.clean = false
		first := before
		first.args = slices.Delete(slices.Clone(args), 1, 3)
		jobs = append(jobs, j, before, first)
	}
	if tunnel, ok := in.tunnelItem(); ok {
		if i := slices.IndexFunc(jobs, func(j job) bool { return in.sameJob(tunnel, j) }); i >= 0 {
			return jobs[i], nil
		}
	}
	return jobs[0], nil
}

// TunnelHint says how to start the quick tunnel to the server of cfg: by the
// service install wrote for it, as install.json lists it, else cloudflared by
// hand, with its metrics where the server reads them. One that the server
// runs it starts itself.
func TunnelHint(cfg config.Config) string {
	in, err := open(context.Background(), Env{Server: cfg})
	if err != nil {
		in = &installer{}
	}
	if tunnel, ok := in.tunnelItem(); ok && !in.anothers(tunnel) {
		if was := in.service(tunnel).Was; was != "" {
			return "run spiffa install: its service is still the one of " + was + ", which is not there"
		}
		switch tunnel.Kind {
		case kindUnit:
			return "start it with systemctl --user start spiffa-tunnel"
		case kindLaunchd:
			return "start it with launchctl kickstart " + in.service(tunnel).Target()
		case kindProcess:
			return "Spiffa's server starts it again by itself; " + TunnelLog(cfg.Home) + " says why it ended"
		}
	}
	metrics := cfg.Remote.Metrics
	if u, err := url.Parse(metrics); err == nil && u.Host != "" {
		metrics = u.Host
	}
	return "start cloudflared: cloudflared tunnel --no-autoupdate --metrics " + metrics +
		" --url http://" + cmp.Or(cfg.Remote.Listen, config.DefaultRemoteListen)
}

// RemoteCheck is how remote access is, as spiffa doctor tells of each part
// of Spiffa (setup.Check): its State, "ok", "missing" or "fail", with Detail,
// and what is Off without it and what to do (Fix) when it is not ok.
type RemoteCheck struct{ Name, State, Detail, Off, Fix string }

// certDays is how many days before its end a certificate of the user's own
// is told of as wrong.
const certDays = 7

// CheckRemote checks remote access to the server of cfg, whose health is h,
// nil while none runs. It changes nothing.
func CheckRemote(ctx context.Context, cfg config.Config, h *api.Health) RemoteCheck {
	c := RemoteCheck{Name: "remote", State: "ok", Detail: string(cfg.Remote.Mode)}
	if h != nil && !h.Starting && h.Remote.Mode != "" && h.Remote.Mode != c.Detail {
		return RemoteCheck{c.Name, "fail", fmt.Sprintf("%s by the settings, and %s in the server that runs, which read them before", c.Detail, h.Remote.Mode),
			"what the settings say of remote access", "run spiffa stop, then spiffa start"}
	}
	if cfg.Remote.Mode == config.RemoteOff {
		return c
	}
	if cfg.Remote.Mode == config.RemoteQuickTunnel {
		env, err := FromOS(cfg, io.Discard)
		if err != nil {
			return RemoteCheck{c.Name, "fail", err.Error(), "remote access by quick tunnel", "set HOME"}
		}
		return checkTunnel(ctx, env)
	}
	c.Detail += ", " + cfg.Remote.URL()
	switch {
	case h == nil:
		c.Detail += "; the server is not running"
	case h.Starting:
		c.Detail += "; the server is starting"
	case !h.Remote.Listening:
		c.State, c.Detail = "fail", c.Detail+": "+h.Remote.Why
		c.Off, c.Fix = "remote access", "change the settings in "+filepath.Join(cfg.Home, config.SettingsFile)+" and restart the server"
	case h.Remote.Certificate != nil && !h.Remote.Certificate.SelfSigned:
		end, err := time.Parse(time.RFC3339, h.Remote.Certificate.NotAfter)
		if err != nil {
			break
		}
		days := int(time.Until(end).Hours() / 24)
		c.Detail += fmt.Sprintf(", its certificate for %d more days", max(days, 0))
		if days < certDays {
			c.State, c.Off, c.Fix = "fail", "remote access once the certificate ends", "renew "+cfg.Remote.Cert
		}
	}
	if c.State == "ok" && cfg.Remote.Key != "" && remote.OpenKey(cfg.Remote.Key) {
		c.State, c.Detail = "fail", c.Detail+": "+openKey(cfg.Remote.Key)
		c.Off, c.Fix = "the proof to your devices that it is Spiffa they talk to", "chmod 600 "+cfg.Remote.Key
	}
	return c
}

// checkTunnel checks the quick tunnel: its program, and whether it runs.
func checkTunnel(ctx context.Context, env Env) RemoteCheck {
	c := RemoteCheck{Name: "remote", State: "ok", Detail: string(config.RemoteQuickTunnel)}
	const off = "remote access by quick tunnel"
	in, err := open(ctx, env)
	if err == nil {
		err = in.checkRemote(Options{})
	}
	var programs []string
	if err == nil {
		programs, err = in.findCloudflared()
	}
	switch {
	case errors.Is(err, errNoCloudflared):
		return RemoteCheck{c.Name, "missing", "no cloudflared", off, "run spiffa remote quick-tunnel, which downloads it"}
	case err != nil:
		return RemoteCheck{c.Name, "fail", err.Error(), off, "change the settings in " + filepath.Join(env.Server.Home, config.SettingsFile)}
	}
	c.Detail += ", " + programs[0]
	r := env.Server.Remote
	if !metricsAnswer(ctx, env.Server) {
		c.State, c.Off, c.Fix = "fail", off, TunnelHint(env.Server)
		c.Detail += ": not running"
	} else if leads := tunnel.LeadsElsewhere(ctx, r.Metrics, "http://"+cmp.Or(r.Listen, config.DefaultRemoteListen)); leads != "" {
		c.State, c.Off, c.Fix = "fail", off, "stop that one, or give this Spiffa another SPIFFA_TUNNEL_METRICS in "+filepath.Join(env.Server.Home, config.SettingsFile)
		c.Detail += ": another tunnel answers at " + r.Metrics + ", and leads to " + tunnel.Plain(leads)
	}
	return c
}
