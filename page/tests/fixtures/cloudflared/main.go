// Command cloudflared stands in for Cloudflare's in the smoke tests: a quick
// tunnel from an address on this machine, Front (an IP and a port), to --url.
// It answers as cloudflared's metrics server on --metrics, connected Wait
// milliseconds after it started, and its address answers as Cloudflare does
// for a tunnel it does not know yet, with a 530, for Late milliseconds more.
// The address's certificate is Cert, made on the first run, with its key
// beside it, for SSL_CERT_FILE to have the server trust. It runs until it is
// told to end; with Fails it writes that as its error and ends at once. All
// this is in a JSON file beside it, its name and .json, as the server gives
// cloudflared none of its variables.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

func main() {
	var is struct {
		Front, Cert, Fails string
		Wait, Late         int
	}
	data, err := os.ReadFile(os.Args[0] + ".json")
	check(err)
	check(json.Unmarshal(data, &is))
	if is.Fails != "" {
		fmt.Fprintln(os.Stderr, is.Fails)
		os.Exit(1)
	}
	for _, v := range os.Environ() {
		if strings.HasPrefix(strings.ToUpper(v), "TUNNEL_") || strings.HasPrefix(v, "SPIFFA_") {
			name, _, _ := strings.Cut(v, "=")
			check(fmt.Errorf("the server gave cloudflared its variable %s", name))
		}
	}
	front, cert := is.Front, is.Cert
	target, err := url.Parse(argument("--url"))
	check(err)
	ready := time.Now().Add(time.Duration(is.Wait) * time.Millisecond)
	answers := ready.Add(time.Duration(is.Late) * time.Millisecond)
	check(certify(cert, front))

	metrics := http.NewServeMux()
	metrics.HandleFunc("GET /quicktunnel", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"hostname":%q}`, front)
	})
	metrics.HandleFunc("GET /config", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"version":-1,"config":{"ingress":[{"service":%q}]}}`, argument("--url"))
	})
	metrics.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) {
		if time.Now().Before(ready) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	tunnel := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Host = r.In.Host
		r.Out.Header.Set("Cf-Connecting-Ip", "203.0.113.9")
	}}
	go func() { check(http.ListenAndServe(argument("--metrics"), metrics)) }()
	check(http.ListenAndServeTLS(front, cert, cert+".key", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if time.Now().Before(answers) {
			w.WriteHeader(530)
			return
		}
		tunnel.ServeHTTP(w, r)
	})))
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// argument is the value after the flag name.
func argument(name string) string {
	i := slices.Index(os.Args, name)
	if i < 0 || i+1 == len(os.Args) {
		check(fmt.Errorf("no %s", name))
	}
	return os.Args[i+1]
}

// certify makes the certificate for front's IP at path, unless it is there.
func certify(path, front string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	ip, _, err := net.SplitHostPort(front)
	if err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	like := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "the smoke tests' tunnel"}, IPAddresses: []net.IP{net.ParseIP(ip)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, like, like, &key.PublicKey, key)
	if err != nil {
		return err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), 0o600); err != nil {
		return err
	}
	return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
}
