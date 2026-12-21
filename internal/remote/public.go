package remote

import "net/netip"

// sharedSpace is the shared address space of carrier-grade NAT, which
// Tailscale also gives its devices: reached only within such a network.
var sharedSpace = netip.MustParsePrefix("100.64.0.0/10") // leak-scan: allow private-ip

// Public tells whether a listener on listen, an IP address and a port, may
// be reached from other networks: one on every address (0.0.0.0 or ::), or
// on an address that is not loopback, private, link-local or in the shared
// space. Spiffa allows it, with a warning. An address it cannot read is
// not public.
func Public(listen string) bool {
	addr, err := netip.ParseAddrPort(listen)
	if err != nil {
		return false
	}
	ip := addr.Addr().Unmap()
	return !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() && !sharedSpace.Contains(ip)
}
