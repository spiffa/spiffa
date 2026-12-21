// Package remote holds what remote access needs beside the server: the
// remote listener's address (Take), the certificate direct mode serves
// (Certs), the address url and direct mode give (Fixed), and whether a
// listener may be reached from other networks (Public). The quick tunnel's
// address, which moves, is package tunnel's.
package remote

import (
	"errors"
	"net"

	"github.com/spiffa/spiffa/internal/config"
)

// Take takes the remote listener's address, SPIFFA_REMOTE_LISTEN: no
// listener and no error when remote access is off. Direct mode's TLS is the
// server's, over this listener. An error says why without the address,
// such as "bind: address already in use", as the caller names it.
func Take(cfg config.Config) (net.Listener, error) {
	if cfg.Remote.Mode == config.RemoteOff {
		return nil, nil
	}
	if cfg.Remote.Listen == "" {
		// net.Listen would take a port on every address
		return nil, errors.New("the settings give no address")
	}
	l, err := net.Listen("tcp", cfg.Remote.Listen)
	if op, ok := errors.AsType[*net.OpError](err); ok && op.Err != nil {
		return nil, op.Err
	}
	return l, err
}
