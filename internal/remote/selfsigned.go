package remote

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Dir is the folder in Spiffa's home that keeps direct mode's self-signed
// certificate, self-signed.crt, and its key, self-signed.key: only the
// user reads it.
const Dir = "remote"

const (
	selfSignedCert = "self-signed.crt"
	selfSignedKey  = "self-signed.key"
	// selfSignedLife is how long a self-signed certificate is valid: within
	// the 398 days browsers accept for publicly trusted server
	// certificates.
	selfSignedLife = 397 * 24 * time.Hour
	// renewBefore is how much of a self-signed certificate's life must be
	// left for it to be served; one with less is made again.
	renewBefore = 30 * 24 * time.Hour
)

// hostname is host, as config.NormalHost writes it, without its port or an
// IPv6 address's brackets: the name a certificate gives.
func hostname(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
}

// keptOrNew is the self-signed certificate kept in dir if it may still be
// served at now (fits), else a new one, kept there in its place.
func (c *Certs) keptOrNew(now time.Time) (*tls.Certificate, error) {
	if c.host == "" {
		return nil, errors.New("direct mode names no host for its self-signed certificate")
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return nil, fmt.Errorf("keeping the self-signed certificate: %w", err)
	}
	// MkdirAll leaves a folder that exists as it is
	if err := os.Chmod(c.dir, 0o700); err != nil {
		return nil, fmt.Errorf("keeping the self-signed certificate: %w", err)
	}
	certFile := filepath.Join(c.dir, selfSignedCert)
	if kept, err := tls.LoadX509KeyPair(certFile, filepath.Join(c.dir, selfSignedKey)); err == nil &&
		parseLeaf(&kept) == nil && c.fits(kept.Leaf, now) {
		return &kept, nil
	}
	_, statErr := os.Lstat(certFile)
	cert, err := c.makeSelfSigned(now, statErr == nil)
	if err != nil {
		return nil, fmt.Errorf("making a self-signed certificate in %s: %w", c.dir, err)
	}
	return cert, nil
}

// fits tells whether a self-signed certificate may still be served at now:
// it names the host, it has begun, and 30 days or more of it are left.
func (c *Certs) fits(leaf *x509.Certificate, now time.Time) bool {
	return leaf.VerifyHostname(c.host) == nil && !now.Before(leaf.NotBefore) && leaf.NotAfter.Sub(now) >= renewBefore
}

// makeSelfSigned makes a self-signed certificate for the host, valid from
// an hour before now for 397 days, and keeps it in dir, the key first,
// each file written whole and renamed into place. replacing tells that it
// takes the place of one kept there, which each device's browser accepted
// and now asks to accept again.
func (c *Certs) makeSelfSigned(now time.Time, replacing bool) (*tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: c.host, Organization: []string{"Spiffa (self-signed)"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(selfSignedLife),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	if ip, err := netip.ParseAddr(c.host); err == nil {
		tmpl.IPAddresses = []net.IP{ip.AsSlice()}
	} else {
		tmpl.DNSNames = []string{c.host}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := writeFile(filepath.Join(c.dir, selfSignedKey), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return nil, err
	}
	if err := writeFile(filepath.Join(c.dir, selfSignedCert), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return nil, err
	}
	if replacing {
		log.Printf("made a new self-signed certificate for %s: each device's browser asks to accept it again", c.host)
	}
	log.Printf("remote access uses a self-signed certificate for %s, safe on your own network only: SHA-256 %s", c.host, Fingerprint(der))
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, nil
}

// writeFile puts data at path whole: written to a new file beside it, with
// mode perm, then renamed over it.
func writeFile(path string, data []byte, perm fs.FileMode) error {
	// CreateTemp's file has mode 0600 from the start
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(perm)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}
