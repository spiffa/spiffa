package config

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// RemoteMode is how other devices reach Spiffa: SPIFFA_REMOTE.
type RemoteMode string

// The modes of remote access, one at a time. Without SPIFFA_REMOTE it is off.
const (
	// RemoteOff has no remote listener: local access alone.
	RemoteOff RemoteMode = "off"
	// RemoteQuickTunnel serves cloudflared's quick tunnel, on a loopback
	// listener; cloudflared's metrics tell its address, which changes
	// whenever the tunnel restarts.
	RemoteQuickTunnel RemoteMode = "quick-tunnel"
	// RemoteURL serves a front door on this machine, such as a reverse
	// proxy or a named tunnel, on a loopback listener; devices open it at
	// SPIFFA_REMOTE_URL.
	RemoteURL RemoteMode = "url"
	// RemoteDirect serves other devices on SPIFFA_REMOTE_LISTEN itself,
	// over HTTPS only.
	RemoteDirect RemoteMode = "direct"
)

// remoteModes are the modes SPIFFA_REMOTE may name.
var remoteModes = []RemoteMode{RemoteOff, RemoteQuickTunnel, RemoteURL, RemoteDirect}

// ParseRemoteMode is the mode named s. what names the setting or the flag
// that gives it, for the error.
func ParseRemoteMode(what, s string) (RemoteMode, error) {
	if m := RemoteMode(s); slices.Contains(remoteModes, m) {
		return m, nil
	}
	return "", fmt.Errorf("%s is off, quick-tunnel, url or direct, not %s", what, s)
}

// DefaultRemoteListen is the remote listener's address in quick-tunnel and
// url mode without SPIFFA_REMOTE_LISTEN.
const DefaultRemoteListen = "127.0.0.1:7532"

// DefaultTunnelMetrics is cloudflared's metrics server without
// SPIFFA_TUNNEL_METRICS.
const DefaultTunnelMetrics = "http://127.0.0.1:20242"

// RemoteSettings are the settings of remote access beside its mode, which
// spiffa install keeps in the settings file (WriteSettings). It alone reads
// SPIFFA_CLOUDFLARED, the program of the quick tunnel.
var RemoteSettings = append([]string{"SPIFFA_TUNNEL_METRICS", "SPIFFA_CLOUDFLARED"}, remoteSettings...)

// The remote settings, each read in the modes remoteReads names.
var remoteSettings = []string{"SPIFFA_REMOTE_LISTEN", "SPIFFA_REMOTE_URL", "SPIFFA_REMOTE_CERT", "SPIFFA_REMOTE_KEY"}

// remoteReads are the remote settings each mode reads; one set that its
// mode does not read is a warning.
var remoteReads = map[RemoteMode][]string{
	RemoteOff:         nil,
	RemoteQuickTunnel: {"SPIFFA_REMOTE_LISTEN"},
	RemoteURL:         {"SPIFFA_REMOTE_LISTEN", "SPIFFA_REMOTE_URL"},
	RemoteDirect:      remoteSettings,
}

// Remote is remote access as the settings give it (ParseRemote).
type Remote struct {
	// Mode is SPIFFA_REMOTE, RemoteOff without it.
	Mode RemoteMode
	// Listen is the remote listener's address, host:port with an IP
	// literal: SPIFFA_REMOTE_LISTEN, DefaultRemoteListen without it in
	// quick-tunnel and url mode; "" when off.
	Listen string
	// Host is the address devices open, normalised (NormalHost): the host of
	// SPIFFA_REMOTE_URL, or in direct mode without it the listener's own;
	// "" off and in quick-tunnel mode, whose address cloudflared tells.
	Host string
	// Cert and Key are SPIFFA_REMOTE_CERT and SPIFFA_REMOTE_KEY, absolute
	// paths read in direct mode; both "" for a self-signed certificate.
	Cert, Key string
	// Metrics is cloudflared's metrics server, which tells the quick
	// tunnel's address: SPIFFA_TUNNEL_METRICS or DefaultTunnelMetrics.
	Metrics string
}

// ListenPort is the port of the remote listener's address, 0 when off.
func (r Remote) ListenPort() int {
	_, port, err := net.SplitHostPort(r.Listen)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(port)
	return n
}

// Stable tells whether remote access keeps its address: in url and direct
// mode the settings give it, while a quick tunnel gets a new one as it
// restarts.
func (r Remote) Stable() bool {
	return r.Mode == RemoteURL || r.Mode == RemoteDirect
}

// URL is the address devices open, https://Host, "" when the settings give
// none.
func (r Remote) URL() string {
	if r.Host == "" {
		return ""
	}
	return "https://" + r.Host
}

// ParseRemote reads remote access's settings through getenv: SPIFFA_REMOTE,
// then the settings its mode reads, SPIFFA_REMOTE_LISTEN, SPIFFA_REMOTE_URL,
// SPIFFA_REMOTE_CERT and SPIFFA_REMOTE_KEY, and SPIFFA_TUNNEL_METRICS. It
// refuses a listener that would serve plain HTTP beyond this machine, or on
// the local port, SPIFFA_PORT, and settings its mode cannot work with, saying what to give instead. A remote
// setting that the mode does not read is a warning.
func ParseRemote(getenv func(string) string) (Remote, []string, error) {
	r := Remote{Mode: RemoteOff, Metrics: DefaultTunnelMetrics}
	if m := getenv("SPIFFA_TUNNEL_METRICS"); m != "" {
		if u, err := url.Parse(m); err != nil || u.Scheme != "http" || u.Host == "" {
			return Remote{}, nil, fmt.Errorf("SPIFFA_TUNNEL_METRICS is not an http:// address: %s", m)
		}
		r.Metrics = m
	}
	var err error
	if m := getenv("SPIFFA_REMOTE"); m != "" {
		if r.Mode, err = ParseRemoteMode("SPIFFA_REMOTE", m); err != nil {
			return Remote{}, nil, err
		}
	}
	switch r.Mode {
	case RemoteQuickTunnel:
		r.Listen, err = loopbackListen(r.Mode, getenv("SPIFFA_REMOTE_LISTEN"))
	case RemoteURL:
		if r.Listen, err = loopbackListen(r.Mode, getenv("SPIFFA_REMOTE_LISTEN")); err != nil {
			break
		}
		raw := getenv("SPIFFA_REMOTE_URL")
		if raw == "" {
			return Remote{}, nil, errors.New("SPIFFA_REMOTE=url needs SPIFFA_REMOTE_URL, the https:// address of your front door, " +
				"such as https://spiffa.example.com")
		}
		r.Host, err = remoteURLHost(raw)
	case RemoteDirect:
		err = r.direct(getenv)
	}
	if err != nil {
		return Remote{}, nil, err
	}
	if port := cmp.Or(getenv("SPIFFA_PORT"), strconv.Itoa(DefaultPort)); r.Listen != "" && strconv.Itoa(r.ListenPort()) == port {
		return Remote{}, nil, fmt.Errorf("SPIFFA_REMOTE_LISTEN %s: port %s is Spiffa's local one, where whoever asks is the owner: "+
			"give the remote listener another port", r.Listen, port)
	}
	var warnings []string
	for _, name := range remoteSettings {
		if getenv(name) != "" && !slices.Contains(remoteReads[r.Mode], name) {
			warnings = append(warnings, fmt.Sprintf("%s is set, but %s mode does not read it", name, r.Mode))
		}
	}
	return r, warnings, nil
}

// ReadableRemote is remote access as getenv gives it, and off where its
// settings do not go together, with the tunnel's metrics where they read.
func ReadableRemote(getenv func(string) string) Remote {
	if r, _, err := ParseRemote(getenv); err == nil {
		return r
	}
	r, _, err := ParseRemote(func(name string) string {
		if name == "SPIFFA_TUNNEL_METRICS" {
			return getenv(name)
		}
		return ""
	})
	if err != nil {
		return Remote{Mode: RemoteOff, Metrics: DefaultTunnelMetrics}
	}
	return r
}

// direct reads direct mode's settings into r: the listener's address, which
// devices open unless SPIFFA_REMOTE_URL names another, and the certificate's
// files, both or neither.
func (r *Remote) direct(getenv func(string) string) error {
	listen := getenv("SPIFFA_REMOTE_LISTEN")
	if listen == "" {
		return errors.New("SPIFFA_REMOTE=direct needs SPIFFA_REMOTE_LISTEN, the address and port other devices reach, " +
			"such as <LAN address>:7533")
	}
	addr, err := parseListen(listen, "<LAN address>:7533")
	if err != nil {
		return err
	}
	r.Listen = addr.String()
	switch raw := getenv("SPIFFA_REMOTE_URL"); {
	case raw != "":
		if r.Host, err = remoteURLHost(raw); err != nil {
			return err
		}
	case addr.Addr().IsUnspecified():
		return fmt.Errorf("SPIFFA_REMOTE_LISTEN %s answers on every address, so give SPIFFA_REMOTE_URL, "+
			"the https:// address devices open, such as https://<LAN address>:%d", listen, addr.Port())
	default:
		if r.Host, err = NormalHost(r.Listen); err != nil {
			return fmt.Errorf("SPIFFA_REMOTE_LISTEN %s: %w", listen, err)
		}
	}
	r.Cert, r.Key = getenv("SPIFFA_REMOTE_CERT"), getenv("SPIFFA_REMOTE_KEY")
	if (r.Cert == "") != (r.Key == "") {
		return errors.New("SPIFFA_REMOTE_CERT and SPIFFA_REMOTE_KEY go together: give both, or neither for a self-signed certificate")
	}
	for _, file := range []struct {
		name string
		path *string
	}{{"SPIFFA_REMOTE_CERT", &r.Cert}, {"SPIFFA_REMOTE_KEY", &r.Key}} {
		if *file.path == "" {
			continue
		}
		if !filepath.IsAbs(*file.path) {
			return fmt.Errorf("%s is not an absolute path: %s", file.name, *file.path)
		}
		*file.path = filepath.Clean(*file.path)
	}
	return nil
}

// loopbackListen is the remote listener's address in quick-tunnel and url
// mode, listen or else DefaultRemoteListen: a loopback IP and a port, as
// the listener serves plain HTTP to a front door on this machine.
func loopbackListen(mode RemoteMode, listen string) (string, error) {
	listen = cmp.Or(listen, DefaultRemoteListen)
	addr, err := parseListen(listen, DefaultRemoteListen)
	if err != nil {
		return "", err
	}
	if !addr.Addr().IsLoopback() {
		return "", fmt.Errorf("SPIFFA_REMOTE_LISTEN %s: in %s mode the remote listener serves plain HTTP to a front door on this machine, "+
			"so give a loopback address such as %s", listen, mode, DefaultRemoteListen)
	}
	return addr.String(), nil
}

// parseListen reads SPIFFA_REMOTE_LISTEN's value: an IP literal, without an
// IPv6 zone, and a port from 1 to 65535. Its error names example as the
// form to give. An IPv4-mapped IPv6 address is read as its IPv4 address:
// [::ffff:0.0.0.0] answers on every address, as 0.0.0.0 does, and the
// listener and the host devices open have the IPv4 form.
func parseListen(listen, example string) (netip.AddrPort, error) {
	addr, err := netip.ParseAddrPort(listen)
	if err != nil || addr.Port() == 0 || addr.Addr().Zone() != "" {
		return netip.AddrPort{}, fmt.Errorf("SPIFFA_REMOTE_LISTEN %s: give an IP address and a port, such as %s", listen, example)
	}
	return netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port()), nil
}

// remoteURLHost is the normalised host (NormalHost) of SPIFFA_REMOTE_URL's
// value raw, the host devices open. The address is an https:// one at the
// root of its host, with no user name, query or fragment.
func remoteURLHost(raw string) (string, error) {
	u, err := url.Parse(raw)
	switch {
	case err == nil && u.Scheme == "http":
		return "", fmt.Errorf("SPIFFA_REMOTE_URL %s: give an https:// address; Spiffa never serves plain HTTP remotely", raw)
	case err != nil || u.Scheme != "https" || u.Opaque != "":
		return "", fmt.Errorf("SPIFFA_REMOTE_URL %s: give an https:// address, such as https://spiffa.example.com", raw)
	case u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return "", fmt.Errorf("SPIFFA_REMOTE_URL %s: give the address without a user name, a query or a fragment", raw)
	case u.Path != "" && u.Path != "/":
		return "", fmt.Errorf("SPIFFA_REMOTE_URL %s: give the address without a path; Spiffa answers at the root of its host", raw)
	}
	host, err := NormalHost(u.Host)
	if err != nil {
		return "", fmt.Errorf("SPIFFA_REMOTE_URL %s: %w", raw, err)
	}
	return host, nil
}

// NormalHost is hostport, a host with or without its port as a URL or a
// Host header gives it, in the one form Spiffa compares and keeps hosts in:
// lowercase, without a trailing dot or the port 443, an IP literal as
// netip writes it, an IPv6 one in brackets. A bare IPv6 address has no
// port. A host that is not ASCII, has a character no host name has, or a
// port outside 1-65535 is an error.
func NormalHost(hostport string) (string, error) {
	if hostport == "" {
		return "", errors.New("no host")
	}
	if strings.ContainsFunc(hostport, func(r rune) bool { return r > unicode.MaxASCII }) {
		return "", errors.New("give the host in its ASCII form")
	}
	host, port, bracketed := hostport, "", false
	switch {
	case strings.HasPrefix(hostport, "["):
		var err error
		if host, port, err = net.SplitHostPort(hostport); err != nil {
			inner, ok := strings.CutSuffix(hostport[1:], "]")
			if !ok || strings.ContainsAny(inner, "[]") {
				return "", fmt.Errorf("%s is not a host", hostport)
			}
			host, port = inner, ""
		} else if port == "" {
			return "", fmt.Errorf("%s: the port is not a number from 1 to 65535", hostport)
		}
		bracketed = true
	case strings.Count(hostport, ":") == 1:
		host, port, _ = strings.Cut(hostport, ":")
		if port == "" {
			return "", fmt.Errorf("%s: the port is not a number from 1 to 65535", hostport)
		}
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strings.ContainsAny(port, "+-") {
			return "", fmt.Errorf("%s: the port is not a number from 1 to 65535", hostport)
		}
		port = strconv.Itoa(n)
		if n == 443 {
			port = ""
		}
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" {
		return "", errors.New("no host")
	}
	if ip, err := netip.ParseAddr(host); err == nil && (ip.Is6() || !bracketed) {
		if ip.Zone() != "" {
			return "", fmt.Errorf("%s: give the address without its IPv6 zone", hostport)
		}
		host = ip.String()
		if ip.Is6() {
			host = "[" + host + "]"
		}
	} else if bracketed || strings.ContainsFunc(host, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '.' && r != '_'
	}) {
		return "", fmt.Errorf("%s is not a host", hostport)
	}
	if port == "" {
		return host, nil
	}
	return host + ":" + port, nil
}
