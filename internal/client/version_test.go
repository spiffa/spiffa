package client_test

import (
	"testing"

	"github.com/spiffa/spiffa/internal/client"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.4.0", "0.3.0", true},
		{"0.3.0", "0.4.0", false},
		{"0.3.0", "0.3.0", false},
		{"0.10.0", "0.9.9", true},
		// a pre-release comes before its release
		{"0.3.0", "0.3.0-dev", true},
		{"0.3.0-dev", "0.3.0", false},
		{"0.3.0-dev", "0.2.4", true},
		// a build with no version, such as go build makes
		{"dev", "0.3.0", false},
		{"0.3.0", "dev", false},
		{"0.3.0", "", false},
	} {
		if got := client.Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %t, want %t", c.a, c.b, got, c.want)
		}
	}
}
