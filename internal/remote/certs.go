package remote

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
)

// checkEvery is the least time between two looks at the certificate, each
// made on a handshake or a Status: whether the user's files changed, or
// whether a self-signed certificate nears its end.
const checkEvery = 10 * time.Second

// Certs is the certificate direct mode serves. It is the user's, from the
// files SPIFFA_REMOTE_CERT and SPIFFA_REMOTE_KEY, read again once their
// size or time changes, such as when certbot renews them; or else a
// self-signed certificate for the host devices open, kept in <home>/remote
// across restarts and made again when that host changes or its end nears.
type Certs struct {
	now func() time.Time
	// certFile and keyFile are the user's files, both "" for self-signed.
	certFile, keyFile string
	// dir is the self-signed certificate's folder, and host the name it
	// gives: an IP address or a host name, without a port.
	dir, host string

	mu      sync.Mutex
	current *tls.Certificate // what handshakes get, its Leaf set
	checked time.Time        // when the last look was
	stamps  [2]stamp         // the user's files as current was read from them
	failure string           // the failure the log told last, "" after a look that worked
}

// stamp is a file's size and time, which a write changes; a file that
// cannot be read has the zero stamp.
type stamp struct {
	size, mod int64
}

func stampOf(path string) stamp {
	info, err := os.Stat(path)
	if err != nil {
		return stamp{}
	}
	return stamp{info.Size(), info.ModTime().UnixNano()}
}

// NewCerts is direct mode's certificate as cfg gives it, reading the clock
// now (time.Now when nil). Files that do not load are an error that says
// which setting names which file and why: Spiffa never makes a self-signed
// certificate in their place. Without files it is the self-signed
// certificate kept in the home, or a new one.
func NewCerts(cfg config.Config, now func() time.Time) (*Certs, error) {
	if cfg.Remote.Mode != config.RemoteDirect {
		return nil, fmt.Errorf("remote access in %s mode serves no certificate of Spiffa's", cfg.Remote.Mode)
	}
	if now == nil {
		now = time.Now
	}
	c := &Certs{now: now, certFile: cfg.Remote.Cert, keyFile: cfg.Remote.Key}
	var err error
	if c.certFile != "" {
		// the stamps from before the read: a write during it is seen next time
		c.stamps = c.stampFiles()
		c.current, err = c.readFiles()
	} else {
		c.dir, c.host = filepath.Join(cfg.Home, Dir), hostname(cfg.Remote.Host)
		c.current, err = c.keptOrNew(now())
	}
	if err != nil {
		return nil, err
	}
	c.checked = now()
	return c, nil
}

// TLSConfig is the remote listener's TLS in direct mode: TLS 1.2 and up,
// and HTTP/1.1 only, so WebSocket upgrades and tus uploads behave as they
// do behind a front door. Each handshake gets the certificate as it is
// then.
func (c *Certs) TLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}, GetCertificate: c.certificate}
}

// Status is the certificate a handshake would get now.
func (c *Certs) Status() api.Certificate {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refresh()
	return api.Certificate{SelfSigned: c.certFile == "", Fingerprint: Fingerprint(c.current.Certificate[0]),
		NotAfter: notAfter(c.current), Expired: c.now().After(c.current.Leaf.NotAfter)}
}

// Fingerprint is the SHA-256 of a certificate's DER as browsers show it:
// 32 uppercase hex pairs joined by colons, 95 characters.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	digits := strings.ToUpper(hex.EncodeToString(sum[:]))
	pairs := make([]string, len(sum))
	for i := range pairs {
		pairs[i] = digits[2*i : 2*i+2]
	}
	return strings.Join(pairs, ":")
}

// certificate is what a handshake gets.
func (c *Certs) certificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refresh()
	return c.current, nil
}

// refresh looks at the certificate again when the last look is 10 s old or
// older. The caller holds mu.
func (c *Certs) refresh() {
	if now := c.now(); now.Sub(c.checked) >= checkEvery {
		c.checked = now
		c.look(now)
	}
}

// look reads the user's files again if they changed, or makes the
// self-signed certificate again if fewer than 30 days of it are left. A
// failure keeps the certificate as it was; the log tells it once, until a
// look works or another failure comes. The caller holds mu.
func (c *Certs) look(now time.Time) {
	var err error
	switch {
	case c.certFile != "":
		err = c.reloadFiles()
	case !c.fits(c.current.Leaf, now):
		var made *tls.Certificate
		if made, err = c.makeSelfSigned(now, true); err == nil {
			c.current = made
		} else {
			err = fmt.Errorf("remote access keeps its self-signed certificate, which ends %s: a new one could not be made in %s: %w",
				notAfter(c.current), c.dir, err)
		}
	}
	if err == nil {
		c.failure = ""
		return
	}
	if err.Error() != c.failure {
		c.failure = err.Error()
		log.Print(err)
	}
}

// reloadFiles reads the user's files again when their stamps changed
// since the certificate served was read from them. A pair that does not
// load is an error, such as a renewed certificate written before its key,
// and the next look reads them again.
func (c *Certs) reloadFiles() error {
	stamps := c.stampFiles()
	if stamps == c.stamps {
		return nil
	}
	cert, err := c.readFiles()
	if err != nil {
		return fmt.Errorf("remote access keeps the certificate it serves, as the changed files do not load: %w", err)
	}
	c.current, c.stamps = cert, stamps
	log.Printf("remote access serves the certificate in SPIFFA_REMOTE_CERT %s, until %s: SHA-256 %s",
		c.certFile, notAfter(cert), Fingerprint(cert.Certificate[0]))
	return nil
}

func (c *Certs) stampFiles() [2]stamp {
	return [2]stamp{stampOf(c.certFile), stampOf(c.keyFile)}
}

// readFiles reads the user's certificate and its key.
func (c *Certs) readFiles() (*tls.Certificate, error) {
	certPEM, err := readSetting("SPIFFA_REMOTE_CERT", c.certFile)
	if err != nil {
		return nil, err
	}
	keyPEM, err := readSetting("SPIFFA_REMOTE_KEY", c.keyFile)
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err == nil {
		err = parseLeaf(&cert)
	}
	if err != nil {
		return nil, fmt.Errorf("SPIFFA_REMOTE_CERT %s and SPIFFA_REMOTE_KEY %s are not a certificate and its key: %w",
			c.certFile, c.keyFile, err)
	}
	return &cert, nil
}

// readSetting reads the file at path, which the setting name names; its
// error names both, then why, without the path again.
func readSetting(name, path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		err = pathErr.Err
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s %s: %w", name, path, err)
	}
	return data, nil
}

// parseLeaf sets cert's Leaf, which tls.X509KeyPair sets already unless
// GODEBUG turns that off.
func parseLeaf(cert *tls.Certificate) error {
	if cert.Leaf != nil {
		return nil
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	cert.Leaf = leaf
	return err
}

// notAfter is when cert ends, RFC 3339 in UTC.
func notAfter(cert *tls.Certificate) string {
	return cert.Leaf.NotAfter.UTC().Format(time.RFC3339)
}
