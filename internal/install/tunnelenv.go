package install

import (
	"runtime"
	"slices"
	"strings"
)

// cloudflared reads the variables TUNNEL_… as flags, in capitals or not, and
// some of them, such as TUNNEL_BASTION, even when they say false, lead
// visitors past the remote listener to any address on this machine, Spiffa's
// local one among them, where whoever asks is the owner. So it never gets the
// environment it is started in, only those of tunnelVars that are set there.

// tunnelVars are the variables cloudflared gets: where its programs and its
// folders are, the proxies it goes through and the certificates it trusts.
var tunnelVars = []string{"PATH", "HOME", "TMPDIR", "SSL_CERT_FILE", "SSL_CERT_DIR",
	"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy"}

// windowsTunnelVars are those on Windows besides, whose names have no case.
var windowsTunnelVars = []string{"SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "USERPROFILE", "HOMEDRIVE", "HOMEPATH",
	"APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "TEMP", "TMP"}

// tunnelEnviron is what cloudflared gets of the environment environ, lines of
// NAME=VALUE, on the system goos.
func tunnelEnviron(environ []string, goos string) []string {
	var kept []string
	for _, v := range environ {
		name, _, _ := strings.Cut(v, "=")
		if goos == "windows" {
			if name = strings.ToUpper(name); slices.Contains(windowsTunnelVars, name) {
				kept = append(kept, v)
				continue
			}
		}
		if slices.Contains(tunnelVars, name) {
			kept = append(kept, v)
		}
	}
	return kept
}

// cleanly is the shell script that a service runs cloudflared by, its path and
// its arguments after it: with tunnelVars alone, as they are when it starts.
// systemd and launchd can take variables out by their names only.
var cleanly = func() string {
	var b strings.Builder
	b.WriteString("exec /usr/bin/env -i")
	for _, name := range tunnelVars {
		b.WriteString(" ${" + name + `+"` + name + "=$" + name + `"}`)
	}
	// env would take a path with a = for one more variable
	b.WriteString(` /bin/sh -c 'exec "$0" "$@"' "$0" "$@"`)
	return b.String()
}()

// command is what a service runs for j: its program and arguments, by way of
// cleanly for a tunnel that is set up anew.
func (j job) command() (program string, args []string) {
	if !j.clean {
		return j.program, j.args
	}
	return "/bin/sh", append([]string{"-c", cleanly, j.program}, j.args...)
}

// thisEnviron is tunnelEnviron on this system.
func thisEnviron(environ []string) []string { return tunnelEnviron(environ, runtime.GOOS) }
