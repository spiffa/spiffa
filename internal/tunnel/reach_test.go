package tunnel

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testZone = "tunnels.example"
	testHost = "made-up-words.tunnels.example"
)

// world is the internet as Reach sees it: the zone's name server and the
// servers that answer for it, and what each was asked.
type world struct {
	t   *testing.T
	dns *net.UDPConn
	web *httptest.Server
	ca  *x509.CertPool

	mu sync.Mutex
	// asked are the questions, "dns A name", "web name" and, of what this
	// machine looks up for itself, "ns name" and "host name".
	asked []string
	// named and opens are when the name can be looked up, and its page opens:
	// after that many questions; never when negative.
	named, opens int
	// flags are set in each answer of the name server; silent has it give none.
	flags  uint16
	silent bool
	closed bool // the zone's servers refuse connections
}

func newWorld(t *testing.T) *world {
	t.Helper()
	dns, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, dns: dns, flags: flagAnswer | flagAuthority}
	go w.answer()
	w.web = httptest.NewUnstartedServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if !w.note("web "+r.Host+r.URL.Path, &w.opens) {
			rw.WriteHeader(530)
		}
	}))
	var cert tls.Certificate
	cert, w.ca = certificateFor(t, "*."+testZone)
	w.web.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	w.web.StartTLS()
	t.Cleanup(func() { w.web.Close(); dns.Close() })
	return w
}

// note notes a question, and tells whether left counts down to a yes.
func (w *world) note(question string, left *int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asked = append(w.asked, question)
	if left == nil || *left == 0 {
		return true
	}
	if *left > 0 {
		*left--
	}
	return false
}

func (w *world) questions() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.asked)
}

func (w *world) answer() {
	query := make([]byte, 512)
	for {
		n, from, err := w.dns.ReadFromUDP(query)
		if err != nil {
			return
		}
		var labels []string
		at := 12
		for at < n && query[at] != 0 {
			labels = append(labels, string(query[at+1:at+1+int(query[at])]))
			at += 1 + int(query[at])
		}
		name, kind := strings.Join(labels, "."), map[uint16]string{typeA: "A", typeSOA: "SOA"}[binary.BigEndian.Uint16(query[at+1:])]
		if binary.BigEndian.Uint16(query[2:]) != 0 {
			w.t.Errorf("the question for %s has the flags %x: it must not ask the server to look it up", name, query[2:4])
		}
		left := &w.named
		if name == testZone {
			left = nil
		}
		there := w.note("dns "+kind+" "+name, left)
		w.mu.Lock()
		flags, silent := w.flags, w.silent
		w.mu.Unlock()
		if silent {
			continue
		}
		res := slices.Clone(query[:n])
		if there {
			res[7] = 1
		} else {
			flags |= codeNoName
		}
		binary.BigEndian.PutUint16(res[2:], flags)
		_, _ = w.dns.WriteToUDP(res, from)
	}
}

// reach is a Reach for w. What it looks up by the system it looks up here,
// where the tunnel's name is never to be asked for.
func (w *world) reach() *Reach {
	remembers := func(what, name string) error {
		w.note(what+" "+name, nil)
		if strings.Contains(name, testHost) {
			w.t.Errorf("%q was looked up where an answer is remembered", name)
			return errors.New("no such name")
		}
		return nil
	}
	_, dnsPort, _ := net.SplitHostPort(w.dns.LocalAddr().String())
	_, webPort, _ := net.SplitHostPort(w.web.Listener.Addr().String())
	return &Reach{dnsPort: dnsPort, webPort: webPort, roots: w.ca, every: time.Millisecond, settle: time.Hour,
		lookupNS: func(_ context.Context, zone string) ([]*net.NS, error) {
			return []*net.NS{{Host: "ns1.example."}}, remembers("ns", zone)
		},
		lookupHost: func(_ context.Context, host string) ([]string, error) {
			if host == testZone && w.closed {
				return []string{"127.0.0.1:0"}, remembers("host", host)
			}
			return []string{"127.0.0.1"}, remembers("host", host)
		}}
}

// certificateFor is a certificate for the host names, and the pool that
// trusts it.
func certificateFor(t *testing.T, names ...string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	like := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, like, like, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

// Reach waits while the zone's own name server has no such name, and then
// until the page opens. It asks for the name nowhere else (world.reach), and
// opens nothing before the name is there.
func TestReachWaitsForTheNameAndThePage(t *testing.T) {
	w := newWorld(t)
	w.named, w.opens = 3, 2
	if err := w.reach().Await(t.Context(), testHost); err != nil {
		t.Fatal(err)
	}
	var names, pages int
	for _, q := range w.questions() {
		switch q {
		case "dns A " + testHost:
			names++
		case "web " + testHost + "/pair":
			pages++
			if names < 4 {
				t.Errorf("the page was opened after %d questions for the name, before it was there", names)
			}
		}
	}
	if names < 4 || pages != 3 {
		t.Errorf("%d questions for the name and %d for the page, want 4 and more, and 3: %q", names, pages, w.questions())
	}
}

// An address that never answers is waited for until ctx ends, however long
// that is after the time an unanswered question gets.
func TestReachOfAnAddressThatNeverAnswers(t *testing.T) {
	for name, set := range map[string]func(*world){
		"the name is not there":  func(w *world) { w.named = -1 },
		"the page does not open": func(w *world) { w.opens = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			set(w)
			r := w.reach()
			r.settle = 10 * time.Millisecond
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()
			if err := r.Await(ctx, testHost); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Await = %v, want the end of ctx", err)
			}
		})
	}
}

// A network that answers in the name server's place, from a memory of its
// own, is never asked for the name; nor is the name asked for elsewhere when
// no name server answers. Reach goes by the page then, and by time.
func TestReachWhereNoNameServerAnswers(t *testing.T) {
	for name, set := range map[string]func(*world){
		"a resolver answers instead":            func(w *world) { w.flags = flagAnswer | flagRecursion },
		"one that claims to be the zone's, too": func(w *world) { w.flags = flagAnswer | flagAuthority | flagRecursion },
		"nothing answers":                       func(w *world) { w.silent = true },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			set(w)
			w.named, w.opens = -1, 1
			r := w.reach()
			r.settle = 100 * time.Millisecond
			began := time.Now()
			if err := r.Await(t.Context(), testHost); err != nil {
				t.Fatal(err)
			}
			if took := time.Since(began); took < r.settle {
				t.Errorf("it took the address for good after %s, before the %s it gives one it cannot ask about", took, r.settle)
			}
			asked := w.questions()
			if slices.Contains(asked, "dns A "+testHost) {
				t.Errorf("what answers in the name server's place was asked for the name: %q", asked)
			}
			if !slices.Contains(asked, "web "+testHost+"/pair") {
				t.Errorf("the page was not opened: %q", asked)
			}
		})
	}
}

// Where the zone's servers cannot be reached from here, the name being there
// counts, after the same time.
func TestReachWhereThePageCannotBeOpened(t *testing.T) {
	w := newWorld(t)
	w.closed = true
	r := w.reach()
	r.settle = 50 * time.Millisecond
	began := time.Now()
	if err := r.Await(t.Context(), testHost); err != nil || time.Since(began) < r.settle {
		t.Errorf("Await = %v after %s", err, time.Since(began))
	}
}

// An address of digits has no name to look up; its certificate counts.
func TestReachOfAnAddressOfDigits(t *testing.T) {
	w := newWorld(t)
	w.web.Close()
	w.web = httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	r := w.reach()
	r.roots = x509.NewCertPool()
	r.roots.AddCert(w.web.Certificate())
	host := w.web.Listener.Addr().String()
	if err := r.Await(t.Context(), host); err != nil {
		t.Fatal(err)
	}
	if asked := w.questions(); len(asked) != 0 {
		t.Errorf("for an address of digits it asked %q", asked)
	}
	r.roots = x509.NewCertPool()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := r.Await(ctx, host); err == nil {
		t.Error("an address with another's certificate answers")
	}
}

func TestSplit(t *testing.T) {
	for host, want := range map[string][3]string{
		testHost:         {testHost, "", testZone},
		testHost + ":84": {testHost, "84", testZone},
		"192.0.2.7":      {"192.0.2.7", "", ""},
		"192.0.2.7:84":   {"192.0.2.7", "84", ""},
		"[2001:db8::1]":  {"[2001:db8::1]", "", ""},
		"localhost:84":   {"localhost", "84", ""},
	} {
		name, port, zone := split(host)
		if got := [3]string{name, port, zone}; got != want {
			t.Errorf("split(%q) = %q, want %q", host, got, want)
		}
	}
}

// Answers waits for the address of a tunnel that came up while the watcher
// followed it, once; not for one that was there at its first read, nor again
// after a read that failed.
func TestAnswersOfANewAddress(t *testing.T) {
	m := newMetrics(t, "first.example.com")
	w := NewWatcher(m.ts.URL, time.Hour)
	w.SetRefreshGap(0)
	var reached []string
	fails := errors.New("not yet")
	w.SetReach(func(_ context.Context, host string) error { reached = append(reached, host); return fails })
	at := func(host string, down bool) {
		m.mu.Lock()
		m.host, m.down = host, down
		m.mu.Unlock()
		w.Refresh(t.Context())
	}
	want := func(what string, err error, hosts ...string) {
		t.Helper()
		reached = nil
		if got := w.Answers(t.Context()); !errors.Is(got, err) || !slices.Equal(reached, hosts) {
			t.Errorf("%s: Answers = %v and waited for %q, want %v and %q", what, got, reached, err, hosts)
		}
	}
	at("first.example.com", false)
	want("the address at the first read", nil)
	at("first.example.com", true)
	at("first.example.com", false)
	want("the same after a failed read", nil)
	at("second.example.com", false)
	want("a new address", fails, "second.example.com")
	fails = nil
	want("the new address again", nil, "second.example.com")
	want("once it has answered", nil)

	// Await is for a tunnel just started, whose address is new at any read
	if err := w.Await(t.Context()); err != nil {
		t.Fatal(err)
	}
	want(fmt.Sprintf("after Await at %s", w.Host()), nil, "second.example.com")
}
