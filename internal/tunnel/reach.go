package tunnel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
)

const (
	// reachEvery is how long Reach waits between two looks.
	reachEvery = 500 * time.Millisecond
	// reachSettle is how long Reach gives an address to which a question has
	// no answer here, as on a network that blocks it.
	reachSettle = 10 * time.Second
	askTimeout  = time.Second
	openTimeout = 5 * time.Second
)

// Reach finds out whether a quick tunnel's new address answers, before anyone
// is told of it. Cloudflare names the address some seconds before the world
// can look it up, and a resolver that is asked too early is told "no such
// name" and remembers that: whoever asks it next, as the device that scans
// the pairing code, does not get in until it forgets. So Reach never looks
// the name up where an answer is remembered, on this machine, its router or
// any public resolver. It asks the name servers of the name's own zone, which
// remember nothing, and opens the address at the zone's servers without a
// lookup.
type Reach struct {
	lookupNS   func(ctx context.Context, zone string) ([]*net.NS, error)
	lookupHost func(ctx context.Context, host string) ([]string, error)
	dnsPort    string
	webPort    string
	roots      *x509.CertPool // the system's when nil
	every      time.Duration
	settle     time.Duration
}

// NewReach is a Reach for the internet.
func NewReach() *Reach {
	return &Reach{lookupNS: net.DefaultResolver.LookupNS, lookupHost: net.DefaultResolver.LookupHost, dnsPort: "53", webPort: "443",
		every: reachEvery, settle: reachSettle}
}

// verdict is what a question learnt: no is not yet, and unknown that nobody
// could be asked.
type verdict int

const (
	unknown verdict = iota
	no
	yes
)

// Await waits until host, a quick tunnel's hostname, can be looked up and its
// page opens from the internet, or ctx ends, which is its error. Where one of
// the two cannot be told from here it goes by the other, and by time.
func (r *Reach) Await(ctx context.Context, host string) error {
	began := time.Now()
	for {
		named, opens := r.named(ctx, host), no
		if named != no {
			opens = r.opens(ctx, host)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if named == yes && opens == yes || named != no && opens != no && time.Since(began) >= r.settle {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(r.every):
		}
	}
}

// split is host's name, and its port where it names one; zone is what the
// name is in, "" for an address of digits, which nobody looks up.
func split(host string) (name, port, zone string) {
	name = host
	if n, p, err := net.SplitHostPort(host); err == nil {
		name, port = n, p
	}
	if _, err := netip.ParseAddr(strings.Trim(name, "[]")); err != nil {
		_, zone, _ = strings.Cut(name, ".")
	}
	return name, port, zone
}

// named asks a name server of the zone host is in whether host is there.
func (r *Reach) named(ctx context.Context, host string) verdict {
	name, _, zone := split(host)
	if zone == "" {
		return yes
	}
	for _, server := range r.nameServers(ctx, zone) {
		// A network may answer in a name server's place, out of a memory of its
		// own. It is found out by a question about the zone, which is there, and
		// is not asked about the name.
		if there, err := ask(ctx, server, zone, typeSOA); err != nil || !there {
			continue
		}
		there, err := ask(ctx, server, name, typeA)
		switch {
		case err != nil:
			continue
		case there:
			return yes
		}
		return no
	}
	return unknown
}

// nameServers are addresses of zone's name servers, IPv4 first, the most that
// are worth a try.
func (r *Reach) nameServers(ctx context.Context, zone string) []string {
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	servers, err := r.lookupNS(ctx, zone)
	if err != nil {
		return nil
	}
	var ips []string
	for _, s := range servers {
		at, err := r.lookupHost(ctx, s.Host)
		if err == nil {
			ips = append(ips, at...)
		}
	}
	slices.SortStableFunc(ips, func(a, b string) int { return strings.Count(a, ":") - strings.Count(b, ":") })
	ips = ips[:min(len(ips), 4)]
	for i, ip := range ips {
		ips[i] = net.JoinHostPort(ip, r.dnsPort)
	}
	return ips
}

// opens opens host's pairing page as a device would, from the servers that
// answer for its zone: an answer of theirs that is not the page's is a no.
func (r *Reach) opens(ctx context.Context, host string) verdict {
	name, port, zone := split(host)
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	ips := []string{strings.Trim(name, "[]")}
	if zone != "" {
		var err error
		if ips, err = r.lookupHost(ctx, zone); err != nil {
			return unknown
		}
	}
	if port == "" {
		port = r.webPort
	}
	transport := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: r.roots, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, _ string) (c net.Conn, err error) {
			err = errors.New("no address")
			for _, ip := range ips {
				if c, err = (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip, port)); err == nil {
					return c, nil
				}
			}
			return nil, err
		}}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/pair", nil)
	if err != nil {
		return unknown
	}
	res, err := client.Do(req)
	if err != nil {
		return unknown
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return no
	}
	return yes
}

// The types of record Reach asks for, and what an answer's flags tell
// (RFC 1035, section 4.1.1).
const (
	typeA   = 1
	typeSOA = 6

	flagAnswer    = 1 << 15
	flagAuthority = 1 << 10 // the server answers for its own zone
	flagRecursion = 1 << 7  // it looks names up for others
	maskCode      = 0xf
	codeNoName    = 3
)

// errNoAuthority is an answer that is not of the zone's own name server.
var errNoAuthority = errors.New("the answer is not the name server's own")

// ask asks the name server at server, without having it ask others, whether
// name has a record of type kind. Only its own word counts.
func ask(ctx context.Context, server, name string, kind uint16) (there bool, err error) {
	id := uint16(rand.Uint32())
	query := binary.BigEndian.AppendUint16(nil, id)
	query = append(query, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0) // no flag, one question
	for label := range strings.SplitSeq(strings.TrimSuffix(name, "."), ".") {
		if label == "" || len(label) > 63 {
			return false, fmt.Errorf("%q is no name", name)
		}
		query = append(append(query, byte(len(label))), label...)
	}
	query = append(query, 0)
	query = binary.BigEndian.AppendUint16(query, kind)
	query = binary.BigEndian.AppendUint16(query, 1) // of the internet

	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp", server)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })()
	if _, err := conn.Write(query); err != nil {
		return false, err
	}
	answer := make([]byte, 4096)
	for {
		n, err := conn.Read(answer)
		if err != nil {
			return false, err
		}
		if n < 12 || binary.BigEndian.Uint16(answer) != id {
			continue // another question's
		}
		flags := binary.BigEndian.Uint16(answer[2:])
		if flags&flagAnswer == 0 || flags&flagAuthority == 0 || flags&flagRecursion != 0 {
			return false, errNoAuthority
		}
		switch code := flags & maskCode; code {
		case 0:
			return binary.BigEndian.Uint16(answer[6:]) > 0, nil
		case codeNoName:
			return false, nil
		default:
			return false, fmt.Errorf("the name server answered with the code %d", code)
		}
	}
}
