package install

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/svc"
	"github.com/spiffa/spiffa/internal/testenv"
)

// Install carries the server it runs in into what it writes: the units run
// the server of its SPIFFA_HOME on its port, the tunnel's to its remote
// listener and with its metrics, and the agents reach that server, their
// commands told its home and port.
func TestInstallCarriesTheEnvironment(t *testing.T) {
	f := newFixture(t)
	f.env.Server.Home = filepath.Join(f.root, "my spiffa%home")
	f.env.Server.Port = 7600
	f.spiffaEnv("SPIFFA_REMOTE=quick-tunnel\nSPIFFA_REMOTE_LISTEN=127.0.0.1:7601\n")
	f.vars["SPIFFA_TUNNEL_METRICS"] = "http://127.0.0.1:20300"
	f.env.Server.Roots, f.env.Roots = []string{"/home/u/art", "/tmp/my art"}, true
	cloudflared := filepath.Join(f.root, "cloud flare$d", "cloudflared")
	f.write(cloudflared, "#!/bin/sh\n", 0o755)
	f.vars["SPIFFA_CLOUDFLARED"] = cloudflared
	f.install(Options{NoWindows: true})

	home := f.env.Server.Home
	f.wantFile(f.home(".config", "systemd", "user", "spiffa.service"), `[Unit]
Description=Spiffa, the owner's review suite

[Service]
ExecStart=`+f.home(".local", "bin", "spiffa")+` serve --service systemd
Environment="SPIFFA_HOME=`+strings.ReplaceAll(home, "%", "%%")+`"
Environment=SPIFFA_PORT=7600
Environment="SPIFFA_ROOTS=/home/u/art:/tmp/my art"
Environment=PATH=`+f.servicePath()+`
Restart=always
RestartSec=2
TimeoutStopSec=600
RestartPreventExitStatus=78

[Install]
WantedBy=default.target
`)
	f.wantFile(f.home(".config", "systemd", "user", "spiffa-tunnel.service"), `[Unit]
Description=Spiffa's quick tunnel, which paired devices reach Spiffa through

[Service]
ExecStart=`+wantCleanly+` "`+strings.ReplaceAll(cloudflared, "$", "$$")+`" tunnel --config "`+strings.ReplaceAll(tunnelConfig(home), "%", "%%")+`" --no-autoupdate --metrics 127.0.0.1:20300 --url http://127.0.0.1:7601
Restart=always
RestartSec=5

[Install]
WantedBy=default.target
`)
	if s, ok := ServerService(f.env.Server); !ok || s.Name != "spiffa.service" {
		t.Errorf("ServerService for the home installed from: %+v %v", s, ok)
	}

	prefix := "env SPIFFA_HOME='" + home + "' SPIFFA_PORT=7600 "
	var server struct {
		URL           string `json:"url"`
		HeadersHelper string `json:"headersHelper"`
	}
	if err := json.Unmarshal(f.claudeServers()["spiffa"], &server); err != nil {
		t.Fatal(err)
	}
	if server.URL != "http://127.0.0.1:7600/mcp" || server.HeadersHelper != prefix+"spiffa token --headers-json --agent claude-code" {
		t.Errorf("Claude Code's MCP server: %+v", server)
	}
	var codex struct {
		MCPServers map[string]struct {
			URL               string `toml:"url"`
			HTTPHeadersHelper string `toml:"http_headers_helper"`
		} `toml:"mcp_servers"`
	}
	if _, err := toml.Decode(f.read(f.home(".codex", "config.toml")), &codex); err != nil {
		t.Fatal(err)
	}
	if got := codex.MCPServers["spiffa"]; got.URL != "http://127.0.0.1:7600/mcp" || got.HTTPHeadersHelper != prefix+"spiffa token --headers-json --agent codex" {
		t.Errorf("Codex's MCP server: %+v", got)
	}
	if settings := f.read(f.home(".claude", "settings.json")); !strings.Contains(settings, `"command": "`+prefix+`spiffa inbox --brief --hook --as claude-code"`) {
		t.Errorf("settings.json:\n%s", settings)
	}

	// uninstall finds and removes each as written
	f.uninstall()
	f.wantFile(f.home(".claude", "settings.json"), settingsBefore)
	f.wantFile(f.home(".codex", "config.toml"), codexBefore)
	if servers := f.claudeServers(); servers["spiffa"] != nil {
		t.Errorf("Claude Code's MCP servers: %s", f.read(f.home(".claude.json")))
	}
	f.wantGone(f.home(".config", "systemd", "user", "spiffa.service"))
}

// serverUnitText is the text of the server's unit for env.
func serverUnitText(env Env) (string, error) {
	j, err := (&installer{env: env}).serverJob(svc.Systemd)
	if err != nil {
		return "", err
	}
	return unitText(j)
}

// The server's unit carries SPIFFA_ROOTS when install runs with it set, as the
// folders it names; without it the server keeps its default folders.
func TestUnitCarriesSPIFFA_ROOTSWhenSet(t *testing.T) {
	testenv.SkipOnWindows(t, "systemd's units, with Linux' paths")
	t.Setenv("SPIFFA_ROOTS", "/home/u/art:/tmp")
	cfg, err := config.Load("1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	env, err := FromOS(cfg, nil)
	if err != nil || !env.Roots {
		t.Fatalf("FromOS with SPIFFA_ROOTS set: Roots %t, %v", env.Roots, err)
	}
	text, err := serverUnitText(env)
	if err != nil || !strings.Contains(text, "\nEnvironment=SPIFFA_ROOTS=/home/u/art:/tmp\n") {
		t.Errorf("the server's unit with SPIFFA_ROOTS: %v\n%s", err, text)
	}

	t.Setenv("SPIFFA_ROOTS", "")
	if env, err = FromOS(cfg, nil); err != nil || env.Roots {
		t.Fatalf("FromOS without SPIFFA_ROOTS: Roots %t, %v", env.Roots, err)
	}
	if text, err := serverUnitText(env); err != nil || strings.Contains(text, "SPIFFA_ROOTS") {
		t.Errorf("the server's unit without SPIFFA_ROOTS: %v\n%s", err, text)
	}
}

// A path or value that systemd would read otherwise goes into a unit quoted
// and escaped: spaces and quotes in double quotes, backslashes and quotes
// escaped, a specifier's % as %%, and in an argument of ExecStart= a
// variable's $ as $$; the program's path keeps its $, as systemd reads it.
func TestUnitTextIsEscaped(t *testing.T) {
	testenv.SkipOnWindows(t, "systemd's units, with Linux' paths")
	for _, c := range []struct{ arg, program, exec, env string }{
		{"/home/u/.local/bin/spiffa", "/home/u/.local/bin/spiffa", "/home/u/.local/bin/spiffa", "Environment=X=/home/u/.local/bin/spiffa\n"},
		{"/home/my user/bin", `"/home/my user/bin"`, `"/home/my user/bin"`, "Environment=\"X=/home/my user/bin\"\n"},
		{"/home/100%/bin", "/home/100%%/bin", "/home/100%%/bin", "Environment=X=/home/100%%/bin\n"},
		{"/opt/$HOME/bin", "/opt/$HOME/bin", "/opt/$$HOME/bin", "Environment=X=/opt/$HOME/bin\n"},
		{"/a;b*c~d/é", `"/a;b*c~d/é"`, `"/a;b*c~d/é"`, "Environment=\"X=/a;b*c~d/é\"\n"},
		{`/a"b\c`, "", `"/a\"b\\c"`, "Environment=\"X=/a\\\"b\\\\c\"\n"},
		{"/a'b\td", "", "\"/a'b\\x09d\"", "Environment=\"X=/a'b\\x09d\"\n"},
	} {
		program, err := execProgram(c.arg)
		if c.program == "" {
			if err == nil || !strings.Contains(err.Error(), "systemd cannot run") {
				t.Errorf("execProgram(%q) = %s, %v; want it refused", c.arg, program, err)
			}
		} else if err != nil || program != c.program {
			t.Errorf("execProgram(%q) = %s, %v; want %s", c.arg, program, err, c.program)
		}
		if got := execArg(c.arg); got != c.exec {
			t.Errorf("execArg(%q) = %s, want %s", c.arg, got, c.exec)
		}
		if got := environment("X", c.arg); got != c.env {
			t.Errorf("environment(X, %q) = %q, want %q", c.arg, got, c.env)
		}
	}
	home := "/home/my 100% user"
	server := config.Config{Home: home + "/.spiffa", Host: "127.0.0.1", Port: 7531, Remote: config.Remote{Mode: config.RemoteOff, Metrics: config.DefaultTunnelMetrics}}
	text, err := serverUnitText(Env{OS: "linux", Home: home, Server: server})
	if err != nil || !strings.Contains(text, "\nExecStart=\"/home/my 100%% user/.local/bin/spiffa\" serve --service systemd\nEnvironment=\"SPIFFA_HOME=/home/my 100%% user/.spiffa\"\n") {
		t.Errorf("the server's unit: %v\n%s", err, text)
	}
}

// A program systemd would refuse to run stops install before it writes
// anything.
func TestInstallRefusesAProgramSystemdCannotRun(t *testing.T) {
	f := newFixture(t)
	cloudflared := filepath.Join(f.root, `it's`, "cloudflared")
	f.write(cloudflared, "#!/bin/sh\n", 0o755)
	f.vars["SPIFFA_CLOUDFLARED"] = cloudflared
	before := f.snapshot()
	f.confined()
	if err := Install(context.Background(), f.env, Options{}); err == nil || !strings.Contains(err.Error(), "systemd cannot run") || !strings.Contains(err.Error(), "it's") {
		t.Fatalf("install with cloudflared in %s: %v", cloudflared, err)
	}
	if after := f.snapshot(); !reflect.DeepEqual(after, before) {
		t.Errorf("install wrote before it refused")
	}
	f.wantCalls("install", unitCalls()[0])
}

// An install over a unit an older install wrote restarts it only when what
// it runs changed: a new Description alone takes the daemon-reload, as
// restarting the tunnel would move its address and cost every paired
// device a new pairing; a changed [Service] section restarts the unit.
func TestInstallRestartsAUnitOnlyWhenItsProgramChanged(t *testing.T) {
	f := newFixture(t)
	f.install(Options{NoWindows: true})
	f.newCalls()
	tunnel := f.home(".config", "systemd", "user", "spiffa-tunnel.service")
	want := f.read(tunnel)

	described := strings.Replace(want, "\nDescription=Spiffa's quick tunnel, which paired devices reach", "\nDescription=Spiffa's quick tunnel, which paired browsers reach", 1)
	if described == want {
		t.Fatalf("the tunnel's unit has no Description to change:\n%s", want)
	}
	f.recordFileAs(tunnel, described)
	f.out.Reset()
	f.install(Options{NoWindows: true})
	f.wantFile(tunnel, want)
	f.wantCalls("an install over the tunnel's unit with another Description", unitCalls()...)
	if out := f.out.String(); !strings.Contains(out, "Rewrote "+tunnel) || strings.Contains(out, "Restarted") {
		t.Errorf("an install over the tunnel's unit with another Description says:\n%s", out)
	}

	ran := strings.Replace(want, "\nRestartSec=5\n", "\nRestartSec=9\n", 1)
	if ran == want {
		t.Fatalf("the tunnel's unit has no RestartSec to change:\n%s", want)
	}
	f.recordFileAs(tunnel, ran)
	f.out.Reset()
	f.install(Options{NoWindows: true})
	f.wantFile(tunnel, want)
	f.wantCalls("an install over the tunnel's unit with another [Service]",
		append(unitCalls(), []string{"systemctl", "--user", "restart", "spiffa-tunnel.service"})...)
	if out := f.out.String(); !strings.Contains(out, "Restarted spiffa-tunnel.service, as what it runs changed.") {
		t.Errorf("an install over the tunnel's unit with another [Service] says:\n%s", out)
	}
}
