package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// NormalHost gives a host as a browser sends it, as one form: lowercase, no
// trailing dot, no :443, IPv6 in brackets.
func TestNormalHost(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Spiffa.Example.COM", "spiffa.example.com"},
		{"spiffa.example.com:443", "spiffa.example.com"},
		{"spiffa.example.com.", "spiffa.example.com"},
		{"192.0.2.20:7533", "192.0.2.20:7533"},
		{"[FE80::1]:443", "[fe80::1]"}, // leak-scan: allow private-ip
		{"[2001:DB8::1]:7533", "[2001:db8::1]:7533"},
		{"2001:db8::1", "[2001:db8::1]"},
		{"", "error: no host"},
		{"exa mple.com", "error"},
		{"bücher.example", "error: give the host in its ASCII form"},
		{"host:0", "error"},
		{"host:99999", "error"},
		{"host:abc", "error"},
	} {
		got, err := NormalHost(c.in)
		if want, isErr := strings.CutPrefix(c.want, "error"); isErr {
			want = strings.TrimPrefix(want, ": ")
			if err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("NormalHost(%q) = %q, %v; want an error starting %q", c.in, got, err, want)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("NormalHost(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

// ParseRemote reads remote access's settings into one Remote, off without
// them, and refuses settings that would serve plain HTTP beyond this
// machine or that a mode cannot work with, saying what to give instead.
func TestParseRemote(t *testing.T) {
	type env = map[string]string
	// absolute paths on every OS: "/x/cert.pem" is not one on Windows
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	direct := func(more env) env {
		e := env{"SPIFFA_REMOTE": "direct", "SPIFFA_REMOTE_LISTEN": "192.0.2.20:7533"}
		for k, v := range more {
			e[k] = v
		}
		return e
	}
	quick := Remote{Mode: RemoteQuickTunnel, Listen: "127.0.0.1:7532", Metrics: DefaultTunnelMetrics}
	for _, c := range []struct {
		name     string
		env      env
		want     Remote
		err      string
		warnings []string
	}{
		{name: "off by default", env: env{}, want: Remote{Mode: RemoteOff, Metrics: DefaultTunnelMetrics}},
		{name: "off", env: env{"SPIFFA_REMOTE": "off"}, want: Remote{Mode: RemoteOff, Metrics: DefaultTunnelMetrics}},
		{name: "quick tunnel", env: env{"SPIFFA_REMOTE": "quick-tunnel"}, want: quick},
		{name: "quick tunnel on another port", env: env{"SPIFFA_REMOTE": "quick-tunnel", "SPIFFA_REMOTE_LISTEN": "127.0.0.1:8532"},
			want: Remote{Mode: RemoteQuickTunnel, Listen: "127.0.0.1:8532", Metrics: DefaultTunnelMetrics}},
		{name: "quick tunnel on the local port", env: env{"SPIFFA_REMOTE": "quick-tunnel", "SPIFFA_REMOTE_LISTEN": "127.0.0.1:7531"},
			err: "SPIFFA_REMOTE_LISTEN 127.0.0.1:7531: port 7531 is Spiffa's local one, where whoever asks is the owner: give the remote listener another port"},
		{name: "quick tunnel on a local port of the owner's", env: env{"SPIFFA_REMOTE": "quick-tunnel", "SPIFFA_REMOTE_LISTEN": "[::1]:8000", "SPIFFA_PORT": "8000"},
			err: "SPIFFA_REMOTE_LISTEN [::1]:8000: port 8000 is Spiffa's local one, where whoever asks is the owner: give the remote listener another port"},
		{name: "quick tunnel, with the local port where the remote one is by default", env: env{"SPIFFA_REMOTE": "quick-tunnel", "SPIFFA_PORT": "7532"},
			err: "SPIFFA_REMOTE_LISTEN 127.0.0.1:7532: port 7532 is Spiffa's local one, where whoever asks is the owner: give the remote listener another port"},
		{name: "direct on the local port", env: direct(env{"SPIFFA_REMOTE_LISTEN": "192.0.2.20:7531"}),
			err: "SPIFFA_REMOTE_LISTEN 192.0.2.20:7531: port 7531 is Spiffa's local one, where whoever asks is the owner: give the remote listener another port"},
		{name: "off, with the local port in the setting", env: env{"SPIFFA_REMOTE": "off", "SPIFFA_REMOTE_LISTEN": "127.0.0.1:7531"},
			want: Remote{Mode: RemoteOff, Metrics: DefaultTunnelMetrics}, warnings: []string{"SPIFFA_REMOTE_LISTEN is set, but off mode does not read it"}},
		{name: "quick tunnel on IPv6 loopback", env: env{"SPIFFA_REMOTE": "quick-tunnel", "SPIFFA_REMOTE_LISTEN": "[::1]:8532"},
			want: Remote{Mode: RemoteQuickTunnel, Listen: "[::1]:8532", Metrics: DefaultTunnelMetrics}},
		{name: "quick tunnel on IPv4-mapped loopback", env: env{"SPIFFA_REMOTE": "quick-tunnel", "SPIFFA_REMOTE_LISTEN": "[::ffff:127.0.0.1]:8532"},
			want: Remote{Mode: RemoteQuickTunnel, Listen: "127.0.0.1:8532", Metrics: DefaultTunnelMetrics}},
		{name: "quick tunnel metrics", env: env{"SPIFFA_REMOTE": "quick-tunnel", "SPIFFA_TUNNEL_METRICS": "http://127.0.0.1:30000"},
			want: Remote{Mode: RemoteQuickTunnel, Listen: "127.0.0.1:7532", Metrics: "http://127.0.0.1:30000"}},
		{name: "quick tunnel beyond loopback", env: env{"SPIFFA_REMOTE": "quick-tunnel", "SPIFFA_REMOTE_LISTEN": "192.0.2.20:7532"},
			err: "SPIFFA_REMOTE_LISTEN 192.0.2.20:7532: in quick-tunnel mode the remote listener serves plain HTTP to a front door on this machine, so give a loopback address such as 127.0.0.1:7532"},
		{name: "url beyond loopback", env: env{"SPIFFA_REMOTE": "url", "SPIFFA_REMOTE_URL": "https://spiffa.example.com", "SPIFFA_REMOTE_LISTEN": "192.0.2.20:7532"},
			err: "SPIFFA_REMOTE_LISTEN 192.0.2.20:7532: in url mode the remote listener serves plain HTTP to a front door on this machine, so give a loopback address such as 127.0.0.1:7532"},
		{name: "quick tunnel on port 0", env: env{"SPIFFA_REMOTE": "quick-tunnel", "SPIFFA_REMOTE_LISTEN": "127.0.0.1:0"},
			err: "SPIFFA_REMOTE_LISTEN 127.0.0.1:0: give an IP address and a port, such as 127.0.0.1:7532"},
		{name: "quick tunnel on a name", env: env{"SPIFFA_REMOTE": "quick-tunnel", "SPIFFA_REMOTE_LISTEN": "localhost:7532"},
			err: "SPIFFA_REMOTE_LISTEN localhost:7532: give an IP address and a port, such as 127.0.0.1:7532"},
		{name: "url without its address", env: env{"SPIFFA_REMOTE": "url"},
			err: "SPIFFA_REMOTE=url needs SPIFFA_REMOTE_URL, the https:// address of your front door, such as https://spiffa.example.com"},
		{name: "url over plain HTTP", env: env{"SPIFFA_REMOTE": "url", "SPIFFA_REMOTE_URL": "http://spiffa.example.com"},
			err: "SPIFFA_REMOTE_URL http://spiffa.example.com: give an https:// address; Spiffa never serves plain HTTP remotely"},
		{name: "url with a path", env: env{"SPIFFA_REMOTE": "url", "SPIFFA_REMOTE_URL": "https://spiffa.example.com/spiffa"},
			err: "SPIFFA_REMOTE_URL https://spiffa.example.com/spiffa: give the address without a path; Spiffa answers at the root of its host"},
		{name: "url with a user", env: env{"SPIFFA_REMOTE": "url", "SPIFFA_REMOTE_URL": "https://me@spiffa.example.com"},
			err: "SPIFFA_REMOTE_URL https://me@spiffa.example.com: give the address without a user name, a query or a fragment"},
		{name: "url with a query", env: env{"SPIFFA_REMOTE": "url", "SPIFFA_REMOTE_URL": "https://spiffa.example.com/?a=1"},
			err: "SPIFFA_REMOTE_URL https://spiffa.example.com/?a=1: give the address without a user name, a query or a fragment"},
		{name: "url with a fragment", env: env{"SPIFFA_REMOTE": "url", "SPIFFA_REMOTE_URL": "https://spiffa.example.com/#a"},
			err: "SPIFFA_REMOTE_URL https://spiffa.example.com/#a: give the address without a user name, a query or a fragment"},
		{name: "url without a scheme", env: env{"SPIFFA_REMOTE": "url", "SPIFFA_REMOTE_URL": "spiffa.example.com"},
			err: "SPIFFA_REMOTE_URL spiffa.example.com: give an https:// address, such as https://spiffa.example.com"},
		{name: "url in another script", env: env{"SPIFFA_REMOTE": "url", "SPIFFA_REMOTE_URL": "https://bücher.example"},
			err: "SPIFFA_REMOTE_URL https://bücher.example: give the host in its ASCII form"},
		{name: "url", env: env{"SPIFFA_REMOTE": "url", "SPIFFA_REMOTE_URL": "https://Spiffa.Example.com:443/"},
			want: Remote{Mode: RemoteURL, Listen: "127.0.0.1:7532", Host: "spiffa.example.com", Metrics: DefaultTunnelMetrics}},
		{name: "url on its own port", env: env{"SPIFFA_REMOTE": "url", "SPIFFA_REMOTE_URL": "https://spiffa.example.com:8443"},
			want: Remote{Mode: RemoteURL, Listen: "127.0.0.1:7532", Host: "spiffa.example.com:8443", Metrics: DefaultTunnelMetrics}},
		{name: "direct without its address", env: env{"SPIFFA_REMOTE": "direct"},
			err: "SPIFFA_REMOTE=direct needs SPIFFA_REMOTE_LISTEN, the address and port other devices reach, such as <LAN address>:7533"},
		{name: "direct", env: direct(nil),
			want: Remote{Mode: RemoteDirect, Listen: "192.0.2.20:7533", Host: "192.0.2.20:7533", Metrics: DefaultTunnelMetrics}},
		{name: "direct on IPv6", env: env{"SPIFFA_REMOTE": "direct", "SPIFFA_REMOTE_LISTEN": "[2001:DB8::1]:7533"},
			want: Remote{Mode: RemoteDirect, Listen: "[2001:db8::1]:7533", Host: "[2001:db8::1]:7533", Metrics: DefaultTunnelMetrics}},
		{name: "direct on every address", env: env{"SPIFFA_REMOTE": "direct", "SPIFFA_REMOTE_LISTEN": "0.0.0.0:7533"},
			err: "SPIFFA_REMOTE_LISTEN 0.0.0.0:7533 answers on every address, so give SPIFFA_REMOTE_URL, the https:// address devices open, such as https://<LAN address>:7533"},
		{name: "direct on every IPv6 address", env: env{"SPIFFA_REMOTE": "direct", "SPIFFA_REMOTE_LISTEN": "[::]:7533"},
			err: "SPIFFA_REMOTE_LISTEN [::]:7533 answers on every address, so give SPIFFA_REMOTE_URL, the https:// address devices open, such as https://<LAN address>:7533"},
		{name: "direct on every IPv4-mapped address", env: env{"SPIFFA_REMOTE": "direct", "SPIFFA_REMOTE_LISTEN": "[::ffff:0.0.0.0]:7533"},
			err: "SPIFFA_REMOTE_LISTEN [::ffff:0.0.0.0]:7533 answers on every address, so give SPIFFA_REMOTE_URL, the https:// address devices open, such as https://<LAN address>:7533"},
		{name: "direct on an IPv4-mapped address", env: env{"SPIFFA_REMOTE": "direct", "SPIFFA_REMOTE_LISTEN": "[::ffff:192.0.2.20]:7533"},
			want: Remote{Mode: RemoteDirect, Listen: "192.0.2.20:7533", Host: "192.0.2.20:7533", Metrics: DefaultTunnelMetrics}},
		{name: "direct on every address with its URL",
			env:  env{"SPIFFA_REMOTE": "direct", "SPIFFA_REMOTE_LISTEN": "0.0.0.0:7533", "SPIFFA_REMOTE_URL": "https://192.0.2.20:7533"},
			want: Remote{Mode: RemoteDirect, Listen: "0.0.0.0:7533", Host: "192.0.2.20:7533", Metrics: DefaultTunnelMetrics}},
		{name: "direct on a name", env: env{"SPIFFA_REMOTE": "direct", "SPIFFA_REMOTE_LISTEN": "spiffa.lan:7533"},
			err: "SPIFFA_REMOTE_LISTEN spiffa.lan:7533: give an IP address and a port, such as <LAN address>:7533"},
		{name: "direct with a certificate alone", env: direct(env{"SPIFFA_REMOTE_CERT": cert}),
			err: "SPIFFA_REMOTE_CERT and SPIFFA_REMOTE_KEY go together: give both, or neither for a self-signed certificate"},
		{name: "direct with a key alone", env: direct(env{"SPIFFA_REMOTE_KEY": key}),
			err: "SPIFFA_REMOTE_CERT and SPIFFA_REMOTE_KEY go together: give both, or neither for a self-signed certificate"},
		{name: "direct with a relative certificate", env: direct(env{"SPIFFA_REMOTE_CERT": "cert.pem", "SPIFFA_REMOTE_KEY": key}),
			err: "SPIFFA_REMOTE_CERT is not an absolute path: cert.pem"},
		{name: "direct with a relative key", env: direct(env{"SPIFFA_REMOTE_CERT": cert, "SPIFFA_REMOTE_KEY": "key.pem"}),
			err: "SPIFFA_REMOTE_KEY is not an absolute path: key.pem"},
		{name: "direct with its certificate", env: direct(env{"SPIFFA_REMOTE_CERT": cert, "SPIFFA_REMOTE_KEY": key}),
			want: Remote{Mode: RemoteDirect, Listen: "192.0.2.20:7533", Host: "192.0.2.20:7533", Cert: cert, Key: key,
				Metrics: DefaultTunnelMetrics}},
		{name: "another mode", env: env{"SPIFFA_REMOTE": "tunnel"}, err: "SPIFFA_REMOTE is off, quick-tunnel, url or direct, not tunnel"},
		{name: "a setting the quick tunnel does not read", env: env{"SPIFFA_REMOTE": "quick-tunnel", "SPIFFA_REMOTE_URL": "https://x.example"},
			want: quick, warnings: []string{"SPIFFA_REMOTE_URL is set, but quick-tunnel mode does not read it"}},
		{name: "settings off mode does not read", env: env{"SPIFFA_REMOTE_LISTEN": "127.0.0.1:8532", "SPIFFA_REMOTE_KEY": key},
			want: Remote{Mode: RemoteOff, Metrics: DefaultTunnelMetrics}, warnings: []string{
				"SPIFFA_REMOTE_LISTEN is set, but off mode does not read it", "SPIFFA_REMOTE_KEY is set, but off mode does not read it"}},
		{name: "a certificate url mode does not read",
			env:      env{"SPIFFA_REMOTE": "url", "SPIFFA_REMOTE_URL": "https://spiffa.example.com", "SPIFFA_REMOTE_CERT": cert},
			want:     Remote{Mode: RemoteURL, Listen: "127.0.0.1:7532", Host: "spiffa.example.com", Metrics: DefaultTunnelMetrics},
			warnings: []string{"SPIFFA_REMOTE_CERT is set, but url mode does not read it"}},
		{name: "metrics without a scheme", env: env{"SPIFFA_TUNNEL_METRICS": "127.0.0.1:20242"},
			err: "SPIFFA_TUNNEL_METRICS is not an http:// address: 127.0.0.1:20242"},
		{name: "metrics over another scheme", env: env{"SPIFFA_TUNNEL_METRICS": "ftp://127.0.0.1:20242"},
			err: "SPIFFA_TUNNEL_METRICS is not an http:// address: ftp://127.0.0.1:20242"},
		{name: "metrics without a host", env: env{"SPIFFA_TUNNEL_METRICS": "http://"}, err: "SPIFFA_TUNNEL_METRICS is not an http:// address: http://"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, warnings, err := ParseRemote(func(name string) string { return c.env[name] })
			if c.err != "" {
				if err == nil || err.Error() != c.err {
					t.Fatalf("ParseRemote = %+v, %v\nwant the error %s", got, err, c.err)
				}
				return
			}
			if err != nil || got != c.want || !reflect.DeepEqual(warnings, c.warnings) {
				t.Errorf("ParseRemote = %+v, %q, %v\nwant %+v, %q", got, warnings, err, c.want, c.warnings)
			}
		})
	}
}

// What a Remote tells of itself: its port, whether its address stays and
// the address devices open.
func TestRemoteMethods(t *testing.T) {
	for _, c := range []struct {
		r      Remote
		port   int
		stable bool
		url    string
	}{
		{Remote{Mode: RemoteOff}, 0, false, ""},
		{Remote{Mode: RemoteQuickTunnel, Listen: "127.0.0.1:7532"}, 7532, false, ""},
		{Remote{Mode: RemoteURL, Listen: "127.0.0.1:7532", Host: "spiffa.example.com"}, 7532, true, "https://spiffa.example.com"},
		{Remote{Mode: RemoteDirect, Listen: "[2001:db8::1]:7533", Host: "[2001:db8::1]:7533"}, 7533, true, "https://[2001:db8::1]:7533"},
	} {
		if port, stable, url := c.r.ListenPort(), c.r.Stable(), c.r.URL(); port != c.port || stable != c.stable || url != c.url {
			t.Errorf("%+v: ListenPort %d, Stable %t, URL %q; want %d, %t, %q", c.r, port, stable, url, c.port, c.stable, c.url)
		}
	}
}

// The remote settings reach Load, from the environment or spiffa.env, and
// a bad one stops it.
func TestLoadReadsTheRemoteSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SPIFFA_HOME", home)
	clearSettings(t)
	file := "SPIFFA_REMOTE=url\nSPIFFA_REMOTE_URL=https://spiffa.example.com\n"
	if err := os.WriteFile(filepath.Join(home, SettingsFile), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load("test")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Remote{Mode: RemoteURL, Listen: DefaultRemoteListen, Host: "spiffa.example.com", Metrics: DefaultTunnelMetrics}); cfg.Remote != want {
		t.Errorf("the remote settings from %s: %+v, want %+v", SettingsFile, cfg.Remote, want)
	}
	t.Setenv("SPIFFA_REMOTE", "quick-tunnel")
	if cfg, err = Load("test"); err != nil || len(cfg.Warnings) != 1 || cfg.Warnings[0] != "SPIFFA_REMOTE_URL is set, but quick-tunnel mode does not read it" {
		t.Errorf("the environment's mode over the file's: %+v, %q, %v", cfg.Remote, cfg.Warnings, err)
	}
	t.Setenv("SPIFFA_REMOTE", "tunnel")
	if _, err := Load("test"); err == nil || err.Error() != "SPIFFA_REMOTE is off, quick-tunnel, url or direct, not tunnel" {
		t.Errorf("SPIFFA_REMOTE=tunnel: %v", err)
	}
}

// Whatever the mode, the local listener is on 127.0.0.1: remote access has
// its own listener.
func TestLocalListenerStaysOnLoopback(t *testing.T) {
	t.Setenv("SPIFFA_HOME", t.TempDir())
	t.Setenv("SPIFFA_PORT", "")
	clearSettings(t)
	for _, settings := range []map[string]string{
		{},
		{"SPIFFA_REMOTE": "off"},
		{"SPIFFA_REMOTE": "quick-tunnel"},
		{"SPIFFA_REMOTE": "url", "SPIFFA_REMOTE_URL": "https://spiffa.example.com"},
		{"SPIFFA_REMOTE": "direct", "SPIFFA_REMOTE_LISTEN": "0.0.0.0:7533", "SPIFFA_REMOTE_URL": "https://spiffa.example.com:7533"},
		{"SPIFFA_REMOTE": "direct", "SPIFFA_REMOTE_LISTEN": "[::]:7533", "SPIFFA_REMOTE_URL": "https://spiffa.example.com:7533"},
	} {
		t.Run(settings["SPIFFA_REMOTE"]+" "+settings["SPIFFA_REMOTE_LISTEN"], func(t *testing.T) {
			for name, value := range settings {
				t.Setenv(name, value)
			}
			cfg, err := Load("test")
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Host != "127.0.0.1" || !strings.HasPrefix(cfg.HostPort(), "127.0.0.1:") {
				t.Errorf("%v: the local listener on %s (%s), want 127.0.0.1", settings, cfg.HostPort(), cfg.Host)
			}
		})
	}
}

// SPIFFA_TUNNEL_PORT, which 0.3.0 no longer reads, is warned of as the
// server starts, naming the setting that does its work.
func TestTunnelPortIsARemovedSetting(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SPIFFA_HOME", home)
	clearSettings(t)
	t.Setenv("SPIFFA_TUNNEL_PORT", "8532")
	cfg, err := Load("test")
	if err != nil {
		t.Fatal(err)
	}
	want := "SPIFFA_TUNNEL_PORT is set, in the environment or " + filepath.Join(home, SettingsFile) +
		", but Spiffa no longer reads it (0.3.0): give SPIFFA_REMOTE_LISTEN=127.0.0.1:<port> for the remote listener"
	if len(cfg.Warnings) != 1 || cfg.Warnings[0] != want {
		t.Errorf("warnings = %q, want %q", cfg.Warnings, want)
	}
	if cfg.Remote != (Remote{Mode: RemoteOff, Metrics: DefaultTunnelMetrics}) {
		t.Errorf("remote access with SPIFFA_TUNNEL_PORT alone: %+v, want off", cfg.Remote)
	}
}

// clearSettings takes the remote settings, and every removed setting
// (removedSettings), out of the test's environment, such as the ones a test
// wrapper or a developer's shell sets, so the tests that count warnings
// count only their own.
func clearSettings(t *testing.T) {
	t.Helper()
	for _, name := range append(slices.Clone(remoteSettings), "SPIFFA_REMOTE", "SPIFFA_TUNNEL_METRICS") {
		t.Setenv(name, "")
	}
	for _, r := range removedSettings {
		t.Setenv(r.name, "")
	}
}
