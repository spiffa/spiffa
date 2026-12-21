package remote

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/logtest"
)

// The user's certificate files are read again on a handshake once they
// change, at most every 10 s, and a pair that does not load, such as a
// renewed certificate written before its key, keeps the pair served before.
func TestCertFilesReloadWhenChanged(t *testing.T) {
	logged := logtest.Capture(t)
	clk := newClock(time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC))
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	ca := newCA(t)
	end := time.Now().Add(90 * 24 * time.Hour).Truncate(time.Second)
	a, b, c := ca.pair(t, 2, end), ca.pair(t, 3, end.Add(time.Hour)), ca.pair(t, 4, end.Add(2*time.Hour))
	writeAt(t, certFile, a.cert, clk.now())
	writeAt(t, keyFile, a.key, clk.now())

	certs, err := NewCerts(filesConfig(t.TempDir(), certFile, keyFile), clk.now)
	if err != nil {
		t.Fatal(err)
	}
	conf := certs.TLSConfig()
	servedIs := func(when string, want pair) {
		t.Helper()
		if got := Fingerprint(served(t, conf).Raw); got != Fingerprint(want.der) {
			t.Fatalf("%s: a handshake served %s, want %s", when, got, Fingerprint(want.der))
		}
	}
	servedIs("at the start", a)

	// a renewal writes the certificate first: B's certificate with A's key
	// does not load, so A stays, and the log says why once
	clk.add(time.Second)
	writeAt(t, certFile, b.cert, clk.now())
	clk.add(10 * time.Second)
	before := len(lines(logged.String()))
	servedIs("with B's certificate and A's key", a)
	added := lines(logged.String())[before:]
	if len(added) != 1 || !strings.Contains(added[0], "SPIFFA_REMOTE_CERT "+certFile) ||
		!strings.Contains(added[0], "private key does not match public key") {
		t.Fatalf("the half-written pair logged %q; want one line naming the files and the failure", added)
	}
	clk.add(11 * time.Second)
	servedIs("with the same half-written pair 11 s later", a)
	if again := lines(logged.String())[before:]; len(again) != 1 {
		t.Fatalf("the same failure logged again: %q", again)
	}

	// then the key: B loads on the first handshake after 10 s
	clk.add(time.Second)
	writeAt(t, keyFile, b.key, clk.now())
	clk.add(10 * time.Second)
	servedIs("with B's certificate and key", b)
	want := api.Certificate{SelfSigned: false, Fingerprint: Fingerprint(b.der), NotAfter: end.Add(time.Hour).UTC().Format(time.RFC3339)}
	if got := certs.Status(); got != want {
		t.Fatalf("Status() = %+v, want %+v", got, want)
	}

	// C written 5 s after that look waits for the next, 10 s after it
	clk.add(5 * time.Second)
	writeAt(t, certFile, c.cert, clk.now())
	writeAt(t, keyFile, c.key, clk.now())
	servedIs("5 s after the last look", b)
	clk.add(6 * time.Second)
	servedIs("11 s after the last look", c)

	// Status looks too, so it tells of a renewal no handshake has seen yet
	clk.add(time.Second)
	writeAt(t, certFile, a.cert, clk.now())
	writeAt(t, keyFile, a.key, clk.now())
	if got := certs.Status().Fingerprint; got != Fingerprint(c.der) {
		t.Fatalf("Status() 1 s after the last look names %s, want %s", got, Fingerprint(c.der))
	}
	clk.add(10 * time.Second)
	if got := certs.Status().Fingerprint; got != Fingerprint(a.der) {
		t.Fatalf("Status() 11 s after the last look names %s, want %s", got, Fingerprint(a.der))
	}
}

// A certificate of the user's that ended is served on, as Spiffa has no
// other, and Status says that it expired from that moment; a renewed one is
// not expired.
func TestAnExpiredCertificateSaysSo(t *testing.T) {
	logtest.Capture(t)
	end := time.Now().Add(24 * time.Hour).Truncate(time.Second)
	clk := newClock(end.Add(-time.Second))
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	ca := newCA(t)
	ending, renewed := ca.pair(t, 2, end), ca.pair(t, 3, end.Add(90*24*time.Hour))
	writeAt(t, certFile, ending.cert, clk.now())
	writeAt(t, keyFile, ending.key, clk.now())
	certs, err := NewCerts(filesConfig(t.TempDir(), certFile, keyFile), clk.now)
	if err != nil {
		t.Fatal(err)
	}
	if got := certs.Status(); got.Expired {
		t.Errorf("a second before its end: %+v", got)
	}
	clk.add(2 * time.Second)
	if got := certs.Status(); !got.Expired || got.Fingerprint != Fingerprint(ending.der) {
		t.Errorf("a second after its end: %+v, want it expired", got)
	}
	writeAt(t, certFile, renewed.cert, clk.now())
	writeAt(t, keyFile, renewed.key, clk.now())
	clk.add(10 * time.Second)
	if got := certs.Status(); got.Expired || got.Fingerprint != Fingerprint(renewed.der) {
		t.Errorf("renewed: %+v", got)
	}
}

// Files named but unreadable at the start are an error that says which
// setting names which file and why; Spiffa never makes a self-signed
// certificate in their place.
func TestCertFilesMissingIsAnError(t *testing.T) {
	home := t.TempDir()
	// an absolute path on every OS
	missing := filepath.Join(t.TempDir(), "nope", "cert.pem")
	_, readErr := os.ReadFile(missing)
	pathErr, ok := errors.AsType[*fs.PathError](readErr)
	if !ok {
		t.Fatalf("reading a missing file gave %v", readErr)
	}
	certs, err := NewCerts(filesConfig(home, missing, filepath.Join(filepath.Dir(missing), "key.pem")), time.Now)
	if want := "reading SPIFFA_REMOTE_CERT " + missing + ": " + pathErr.Err.Error(); err == nil || err.Error() != want {
		t.Fatalf("NewCerts = %v, %v; want the error %q", certs, err, want)
	}
	if _, err := os.Stat(filepath.Join(home, Dir)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing files made %s: %v", filepath.Join(home, Dir), err)
	}
}

// A fingerprint is the SHA-256 of the certificate's DER as browsers show
// it: 32 uppercase hex pairs joined by colons.
func TestFingerprintFormat(t *testing.T) {
	der := newCA(t).cert.Raw
	got := Fingerprint(der)
	if len(got) != 95 || !regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`).MatchString(got) {
		t.Fatalf("Fingerprint = %q, want 32 uppercase hex pairs joined by ':'", got)
	}
	sum := sha256.Sum256(der)
	if hex.EncodeToString(sum[:]) != strings.ToLower(strings.ReplaceAll(got, ":", "")) {
		t.Fatalf("Fingerprint = %q is not the SHA-256 %x", got, sum)
	}
}

// Direct mode speaks TLS 1.2 and up, and HTTP/1.1 only, so WebSocket
// upgrades and tus uploads work as they do behind a front door.
func TestTLSConfigIsHTTP11AndTLS12Up(t *testing.T) {
	logtest.Capture(t)
	certs, err := NewCerts(selfSignedConfig(t.TempDir(), "192.0.2.20:7533"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	conf := certs.TLSConfig()
	if conf.MinVersion != tls.VersionTLS12 || !slices.Equal(conf.NextProtos, []string{"http/1.1"}) {
		t.Fatalf("TLSConfig: MinVersion %#x, NextProtos %q; want TLS 1.2 and [http/1.1]", conf.MinVersion, conf.NextProtos)
	}
	state, err := handshake(t, conf, &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"h2", "http/1.1"}})
	if err != nil || state.NegotiatedProtocol != "http/1.1" {
		t.Fatalf("a client offering h2 and HTTP/1.1 got %q, %v; want http/1.1", state.NegotiatedProtocol, err)
	}
	if _, err := handshake(t, conf, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10,
		MaxVersion: tls.VersionTLS11}); err == nil {
		t.Fatal("a TLS 1.1 client got a connection")
	}
}
