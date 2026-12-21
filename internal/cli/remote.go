package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/hostos"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/service"
)

// remoteLines are how remote access is, as spiffa status tells it: the
// address and the mode, with whose certificate direct mode serves, or why
// it is off or down, with where the log is (logs). h is local health; the
// address is a link answer's, which reads it again first where it can move,
// as health tells only what the last read found.
func (c *command) remoteLines(ctx context.Context, h *api.Health, logs string) []string {
	var l api.LinkAnswer
	if err := c.client.Do(ctx, http.MethodGet, linkPath("", 0, ""), nil, &l); err != nil {
		return []string{"remote: cannot tell: " + err.Error()}
	}
	r := h.Remote
	var lines []string
	switch l.State {
	case "off":
		return []string{"remote: off (" + service.RemoteOffHow + ")"}
	case "up":
		lines = append(lines, fmt.Sprintf("remote: %s (%s)", origin(l.Remote), remoteMode(r)))
		if r.Certificate != nil && r.Certificate.SelfSigned {
			lines = append(lines, "certificate: SHA-256 "+r.Certificate.Fingerprint)
		}
	default:
		lines = append(lines, "remote: down: "+c.withTunnelHint(l.Why)+"; see "+logs)
	}
	if r.Public && r.Listening {
		lines = append(lines, fmt.Sprintf("warning: the remote listener answers on %s, which other networks may reach; only pairing keeps them out (%s/docs/remote-access)", r.Listen, c.cfg.URL()))
	}
	if r.Mode == string(config.RemoteDirect) && hostos.WSLNAT(ctx) {
		lines = append(lines, fmt.Sprintf("note: in WSL's NAT networking other devices cannot reach %s; see %s/docs/remote-access#wsl-2", r.Listen, c.cfg.URL()))
	}
	return lines
}

// remoteMode is how devices come in while remote access is up.
func remoteMode(r api.RemoteStatus) string {
	switch config.RemoteMode(r.Mode) {
	case config.RemoteURL:
		return "url: your front door forwards to " + r.Listen
	case config.RemoteDirect:
		if cert := r.Certificate; cert != nil && !cert.SelfSigned {
			end, _, _ := strings.Cut(cert.NotAfter, "T")
			if cert.Expired {
				return fmt.Sprintf("direct on %s, your certificate expired %s", r.Listen, end)
			}
			return fmt.Sprintf("direct on %s, your certificate until %s", r.Listen, end)
		}
		return fmt.Sprintf("direct on %s, self-signed: safe on your own network only", r.Listen)
	}
	return "quick tunnel"
}

// origin is a link's scheme and host.
func origin(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return link
	}
	return u.Scheme + "://" + u.Host
}

// withTunnelHint is why remote access is down, with how to start the quick
// tunnel when that is what is missing.
func (c *command) withTunnelHint(why string) string {
	if why != service.QuickTunnelDown {
		return why
	}
	return why + " (" + install.TunnelHint(c.cfg) + ")"
}
