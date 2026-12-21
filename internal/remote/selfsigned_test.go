package remote

import (
	"crypto/x509"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/logtest"
	"github.com/spiffa/spiffa/internal/testenv"
)

// The self-signed certificate is kept in the home, so a restart serves the
// one each device's browser has accepted.
func TestSelfSignedIsKeptAcrossRestarts(t *testing.T) {
	logtest.Capture(t)
	home := t.TempDir()
	first, err := NewCerts(selfSignedConfig(home, "192.0.2.20:7533"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	again, err := NewCerts(selfSignedConfig(home, "192.0.2.20:7533"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := first.Status(), again.Status(); !a.SelfSigned || a != b {
		t.Fatalf("two starts gave %+v and %+v; want the same self-signed certificate", a, b)
	}
}

// Only the user reads the self-signed certificate's key.
func TestSelfSignedFilesArePrivate(t *testing.T) {
	testenv.SkipOnWindows(t, "POSIX file modes")
	logtest.Capture(t)
	home := t.TempDir()
	if _, err := NewCerts(selfSignedConfig(home, "192.0.2.20:7533"), time.Now); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(home, Dir)); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("%s: %v, %v; want a folder with mode 0700", Dir, info, err)
	}
	if info, err := os.Stat(filepath.Join(home, Dir, "self-signed.key")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("self-signed.key: %v, %v; want mode 0600", info, err)
	}
}

// The self-signed certificate names the host devices open, an IP address
// or a name, and is a server's certificate that browsers accept the form
// of: ECDSA, for serving, and valid for 397 days.
func TestSelfSignedCoversItsHost(t *testing.T) {
	logtest.Capture(t)
	for _, c := range []struct{ host, name string }{
		{"192.0.2.20:7533", "192.0.2.20"},
		{"spiffa.lan", "spiffa.lan"},
		{"[2001:db8::1]:7533", "2001:db8::1"},
	} {
		certs, err := NewCerts(selfSignedConfig(t.TempDir(), c.host), time.Now)
		if err != nil {
			t.Fatal(err)
		}
		leaf := served(t, certs.TLSConfig())
		roots := x509.NewCertPool()
		roots.AddCert(leaf)
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: c.name}); err != nil {
			t.Errorf("%s: the certificate does not verify for %s: %v", c.host, c.name, err)
		}
		if !slices.Equal(leaf.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}) ||
			leaf.KeyUsage != x509.KeyUsageDigitalSignature || leaf.PublicKeyAlgorithm != x509.ECDSA ||
			!leaf.BasicConstraintsValid || leaf.IsCA {
			t.Errorf("%s: ExtKeyUsage %v, KeyUsage %v, key %v, IsCA %v (valid %v); want a server's ECDSA certificate, no CA",
				c.host, leaf.ExtKeyUsage, leaf.KeyUsage, leaf.PublicKeyAlgorithm, leaf.IsCA, leaf.BasicConstraintsValid)
		}
		if life := leaf.NotAfter.Sub(leaf.NotBefore); life > 397*24*time.Hour+time.Hour {
			t.Errorf("%s: valid for %v, want at most 397 days and the hour before its making", c.host, life)
		}
		if leaf.Subject.CommonName != c.name || !slices.Equal(leaf.Subject.Organization, []string{"Spiffa (self-signed)"}) {
			t.Errorf("%s: subject %v, want CN %s, O Spiffa (self-signed)", c.host, leaf.Subject, c.name)
		}
		if got := certs.Status(); !got.SelfSigned || got.Fingerprint != Fingerprint(leaf.Raw) ||
			got.NotAfter != leaf.NotAfter.UTC().Format(time.RFC3339) {
			t.Errorf("%s: Status() = %+v, not the certificate served", c.host, got)
		}
	}
}

// A host other than the one the kept certificate names gets a new one, and
// the log says that each device's browser asks to accept it again.
func TestSelfSignedRemadeForANewHost(t *testing.T) {
	logged := logtest.Capture(t)
	home := t.TempDir()
	first, err := NewCerts(selfSignedConfig(home, "192.0.2.20:7533"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	fp := first.Status().Fingerprint
	if s := logged.String(); strings.Contains(s, "made a new") ||
		!strings.Contains(s, "remote access uses a self-signed certificate for 192.0.2.20, safe on your own network only: SHA-256 "+fp) {
		t.Fatalf("the first certificate logged %q", s)
	}
	moved, err := NewCerts(selfSignedConfig(home, "spiffa.lan"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if moved.Status().Fingerprint == fp {
		t.Fatal("a new host kept the certificate made for another")
	}
	if s := logged.String(); !strings.Contains(s, "made a new self-signed certificate for spiffa.lan: each device's browser asks to accept it again") {
		t.Fatalf("the new host's certificate logged %q", s)
	}
}

// A self-signed certificate with fewer than 30 days left is made again, at
// the start or on a handshake while Spiffa runs; one with more is kept.
func TestSelfSignedRemadeNearItsEnd(t *testing.T) {
	logged := logtest.Capture(t)
	start := time.Now()
	home := t.TempDir()
	first, err := NewCerts(selfSignedConfig(home, "192.0.2.20:7533"), func() time.Time { return start })
	if err != nil {
		t.Fatal(err)
	}
	fp := first.Status().Fingerprint
	at := func(days int) string {
		t.Helper()
		certs, err := NewCerts(selfSignedConfig(home, "192.0.2.20:7533"),
			func() time.Time { return start.Add(time.Duration(days) * 24 * time.Hour) })
		if err != nil {
			t.Fatal(err)
		}
		return certs.Status().Fingerprint
	}
	if got := at(300); got != fp {
		t.Fatalf("300 days on, the certificate was made again: %s, was %s", got, fp)
	}
	if got := at(368); got == fp {
		t.Fatal("368 days on, with 29 days left, the certificate was kept")
	}

	// while Spiffa runs, the next handshake makes it again
	home = t.TempDir()
	clk := newClock(start)
	running, err := NewCerts(selfSignedConfig(home, "192.0.2.20:7533"), clk.now)
	if err != nil {
		t.Fatal(err)
	}
	fp = running.Status().Fingerprint
	conf := running.TLSConfig()
	clk.add(368 * 24 * time.Hour)
	before := len(lines(logged.String()))
	fresh := Fingerprint(served(t, conf).Raw)
	if fresh == fp || running.Status().Fingerprint != fresh {
		t.Fatalf("368 days on, a handshake served %s and Status() says %s; want a new certificate, not %s",
			fresh, running.Status().Fingerprint, fp)
	}
	if s := strings.Join(lines(logged.String())[before:], "\n"); !strings.Contains(s, "made a new self-signed certificate for 192.0.2.20: each device's browser asks to accept it again") {
		t.Fatalf("the certificate made again logged %q", s)
	}
	restarted, err := NewCerts(selfSignedConfig(home, "192.0.2.20:7533"), clk.now)
	if err != nil {
		t.Fatal(err)
	}
	if got := restarted.Status().Fingerprint; got != fresh {
		t.Fatalf("a restart after the certificate was made again serves %s, want the new one %s", got, fresh)
	}
}
