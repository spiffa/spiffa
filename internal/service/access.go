package service

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
)

const (
	// pairingTTL is how long a pairing link works.
	pairingTTL = 10 * time.Minute
	// maxLabel is the most characters a device's label has.
	maxLabel = 100
	// maxUserAgent is the most bytes of a device's User-Agent kept.
	maxUserAgent = 512
)

// errNotPaired refuses a request for remote access without the cookie of a
// paired device that was not revoked.
var errNotPaired = kindError{"this device is not paired: open a pairing link made on the local machine", ErrUnauthorized}

// RemoteCaller is who a request on the remote listener comes from: the
// principal of the paired device whose cookie it carries, at the remote
// address host, from address ip, which it notes as the device's last sight
// at most once a minute. A missing cookie, one of no device, one of a
// revoked device and one of a device paired at another address are an
// ErrUnauthorized.
func (s *Service) RemoteCaller(ctx context.Context, cookie, host, ip string) (Who, error) {
	if cookie == "" {
		return Who{}, errNotPaired
	}
	d, err := s.st.DeviceByCookie(ctx, cookie, host)
	if errors.Is(err, store.ErrNotFound) {
		return Who{}, errNotPaired
	}
	if err != nil {
		return Who{}, err
	}
	s.noted.note(ctx, "device "+d.ID, time.Now(), func() error { return s.st.DeviceSeen(ctx, d.ID, ip) })
	return Who{Principal: d.Principal, DeviceID: d.ID}, nil
}

// MayTurnRemote refuses everyone but the owner on the local machine to turn
// remote access on or off: an agent misled by something it read could open
// Spiffa to the internet, and a paired device is let in only by it.
func MayTurnRemote(who Who) error {
	if err := ownerOnly(who, "turn remote access on or off"); err != nil {
		return err
	}
	if who.DeviceID != "" {
		return forbiddenf("remote access is turned on and off on the local machine only")
	}
	return nil
}

// RemoteHost tells the address of remote access, a host with its port
// unless it is 443, read again first where it can move; while remote access
// is off or down its error is a *RemoteDown.
type RemoteHost func(ctx context.Context) (string, error)

// RemoteDown is why there is no remote access.
type RemoteDown struct {
	State string // "off" or "down"
	Why   string
}

func (e *RemoteDown) Error() string { return e.Why }

const (
	// RemoteOffHow says how to turn remote access on.
	RemoteOffHow = "the owner turns it on in Devices, or with spiffa remote quick-tunnel"
	// RemoteOffWhy is why there is no remote access while it is off.
	RemoteOffWhy = "remote access is off (" + RemoteOffHow + ")"
	// QuickTunnelDown is why there is none while no quick tunnel has an
	// address: the latest read of it failed.
	QuickTunnelDown = "the quick tunnel is not running or restarting"
)

// AnothersTunnel is why there is none while the tunnel that answers at metrics,
// the address of cloudflared's metrics, is not this Spiffa's and leads to
// leads, as where two Spiffas have one SPIFFA_TUNNEL_METRICS.
func AnothersTunnel(metrics, leads string) string {
	return "another tunnel answers at " + metrics + ", where Spiffa's is to tell its address, and leads to " + leads +
		": stop it, or give this Spiffa another SPIFFA_TUNNEL_METRICS in spiffa.env"
}

// NewPairing makes a one-time link that pairs a device, for 10 minutes, at
// the address remoteHost tells. The code is in the link's fragment, so no
// server's log ever has it. Only the owner makes one, and remoteHost is asked
// only for the owner; while remote access is off or down there is none to
// make, an ErrConflict that says why.
func (s *Service) NewPairing(ctx context.Context, who Who, remoteHost RemoteHost) (api.Pairing, error) {
	if err := ownerOnly(who, "pair a device"); err != nil {
		return api.Pairing{}, err
	}
	host, err := remoteHost(ctx)
	if down, ok := errors.AsType[*RemoteDown](err); ok {
		return api.Pairing{}, kindError{down.Why, store.ErrConflict}
	}
	if err != nil {
		return api.Pairing{}, err
	}
	// before the store's own expiry, so the link never says it works longer
	expires := time.Now().Add(pairingTTL).UTC().Format(store.TimeFormat)
	var code string
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		code, err = tx.NewPairingCode(who.Principal.ID, pairingTTL)
		return err
	})
	if err != nil {
		return api.Pairing{}, err
	}
	return api.Pairing{URL: "https://" + host + "/pair#" + code, Expires: expires}, nil
}

// EndPairingCodes ends every pairing link made until now: the server calls it
// as remote access goes off.
func (s *Service) EndPairingCodes(ctx context.Context) error {
	return s.st.Write(ctx, func(tx *store.Tx) error { return tx.EndPairingCodes() })
}

// PairInput is what the pairing screen sends: the code from its link, and
// the label the device is listed by.
type PairInput struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

// PairingCodeWorks tells whether Pair would take a code now, without using
// it.
func (s *Service) PairingCodeWorks(ctx context.Context, code string) (bool, error) {
	return s.st.PairingCodeWorks(ctx, code)
}

// Pair pairs the device that sends a pairing code to the remote address
// host, and returns the cookie that lets it in there. A code that was used,
// is out of date or is wrong is an ErrForbidden.
func (s *Service) Pair(ctx context.Context, in PairInput, host, userAgent string) (string, error) {
	label := strings.TrimSpace(in.Label)
	if utf8.RuneCountInString(label) > maxLabel {
		return "", invalidf("label: at most %d characters", maxLabel)
	}
	if len(userAgent) > maxUserAgent {
		userAgent = strings.ToValidUTF8(userAgent[:maxUserAgent], "")
	}
	var cookie string
	err := s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		_, cookie, err = tx.ClaimPairingCode(in.Code, host, label, userAgent)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return "", forbiddenf("the pairing link is used, out of date or wrong: make a new one on the local machine")
	}
	return cookie, err
}

// Devices lists the paired devices, revoked ones too, the newest first.
// Only the owner manages devices.
func (s *Service) Devices(ctx context.Context, who Who) ([]api.Device, error) {
	if err := ownerOnly(who, "manage devices"); err != nil {
		return nil, err
	}
	list, err := s.st.Devices(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]api.Device, len(list))
	for i, d := range list {
		out[i] = api.Device{ID: d.ID, Label: d.Label, UserAgent: d.UserAgent, Created: d.Created, LastSeen: d.LastSeen,
			LastIP: d.LastIP, Revoked: d.Revoked}
	}
	return out, nil
}

// RevokeDevice stops a paired device from coming in: its next request is
// refused. The caller closes its open sockets.
func (s *Service) RevokeDevice(ctx context.Context, who Who, id string) error {
	if err := ownerOnly(who, "manage devices"); err != nil {
		return err
	}
	return s.st.Write(ctx, func(tx *store.Tx) error { return tx.RevokeDevice(id) })
}

// RevokeDevicesElsewhere revokes every device paired at another address than
// host, the remote address now, and returns their IDs: there every device
// pairs again. The server calls it when it learns a new address, or starts
// with one the settings give.
func (s *Service) RevokeDevicesElsewhere(ctx context.Context, host string) ([]string, error) {
	var ids []string
	err := s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		ids, err = tx.RevokeDevicesElsewhere(host)
		return err
	})
	return ids, err
}

// OnDevicesRevoked has a garbage collection that revoked devices, unseen for
// store.DeviceUnseenLimit, call fn with their IDs once its write is done: the
// server closes their open sockets. Set it before the service is used.
func (s *Service) OnDevicesRevoked(fn func(ids []string)) { s.devicesRevoked = fn }

// TokenInput names the agent a token is made for.
type TokenInput struct {
	Agent string `json:"agent"`
}

// Tokens lists the agents' tokens, revoked ones too, the newest first,
// without the tokens. Only the owner manages tokens.
func (s *Service) Tokens(ctx context.Context, who Who) ([]api.Token, error) {
	if err := ownerOnly(who, "manage tokens"); err != nil {
		return nil, err
	}
	list, err := s.st.Tokens(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]api.Token, len(list))
	for i, t := range list {
		out[i] = api.Token{ID: t.ID, Agent: t.PrincipalID, Created: t.Created, LastUsed: t.LastUsed, Revoked: t.Revoked}
	}
	return out, nil
}

// NewToken makes a token for an agent, which is added on its first token,
// and returns it: the one time it is seen.
func (s *Service) NewToken(ctx context.Context, who Who, in TokenInput) (api.NewToken, error) {
	if err := ownerOnly(who, "manage tokens"); err != nil {
		return api.NewToken{}, err
	}
	var token string
	err := s.st.Write(ctx, func(tx *store.Tx) error {
		if err := tx.EnsureAgent(in.Agent); err != nil {
			return err
		}
		var err error
		token, err = tx.NewToken(in.Agent)
		return err
	})
	if err != nil {
		return api.NewToken{}, err
	}
	return api.NewToken{Agent: in.Agent, Token: token}, nil
}

// RevokeToken stops an agent's token from working, at once.
func (s *Service) RevokeToken(ctx context.Context, who Who, id string) error {
	if err := ownerOnly(who, "manage tokens"); err != nil {
		return err
	}
	return s.st.Write(ctx, func(tx *store.Tx) error { return tx.RevokeToken(id) })
}
