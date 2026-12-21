package remote

import "testing"

// A listener is public when other networks may reach it: on every address,
// or on one that is not loopback, private, link-local or the shared space
// that carrier-grade NAT and Tailscale use.
func TestPublic(t *testing.T) {
	for _, c := range []struct {
		listen string
		want   bool
	}{
		{"0.0.0.0:7533", true},
		{"[::]:7533", true},
		{"203.0.113.7:7533", true},
		{"[2001:db8::1]:7533", true},
		{"192.168.1.20:7533", false},    // leak-scan: allow private-ip
		{"10.0.0.5:7533", false},        // leak-scan: allow private-ip
		{"172.16.0.1:7533", false},      // leak-scan: allow private-ip
		{"100.101.102.103:7533", false}, // leak-scan: allow private-ip
		{"127.0.0.1:7532", false},
		{"[fd7a:115c:a1e0::1]:7533", false}, // leak-scan: allow private-ip
		{"[fe80::1]:7533", false},           // leak-scan: allow private-ip
		{"", false},
	} {
		if got := Public(c.listen); got != c.want {
			t.Errorf("Public(%q) = %v, want %v", c.listen, got, c.want)
		}
	}
}
