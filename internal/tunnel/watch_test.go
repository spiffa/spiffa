package tunnel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// metrics is cloudflared's metrics server as the watcher reads it: GET
// /quicktunnel answers the hostname, /config where the tunnel leads, unless
// service is "", as for one that does not know the question, and /ready that
// it is connected, or 503 while down. While it hangs, it answers no read until
// its client goes away. reads counts those of the hostname.
type metrics struct {
	ts    *httptest.Server
	mu    sync.Mutex
	host  string
	down  bool
	hang  bool
	reads atomic.Int32

	service string
}

func newMetrics(t *testing.T, host string) *metrics {
	t.Helper()
	m := &metrics{host: host}
	m.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/quicktunnel" {
			m.reads.Add(1)
		}
		m.mu.Lock()
		host, down, hang, service := m.host, m.down, m.hang, m.service
		m.mu.Unlock()
		if hang {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		if r.URL.Path == "/ready" && !down {
			return // connected to Cloudflare
		}
		if r.URL.Path == "/config" && !down && service != "" {
			_, _ = w.Write([]byte(`{"version":-1,"config":{"ingress":[{"hostname":"","path":null,"service":"` + service + `"}]}}`))
			return
		}
		if r.URL.Path != "/quicktunnel" || down {
			http.Error(w, "no", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"hostname":"` + host + `"}`))
	}))
	t.Cleanup(m.ts.Close)
	return m
}

func (m *metrics) set(host string, down bool) {
	m.mu.Lock()
	m.host, m.down = host, down
	m.mu.Unlock()
}

func (m *metrics) lead(service string) {
	m.mu.Lock()
	m.service = service
	m.mu.Unlock()
}

func (m *metrics) setHang(hang bool) {
	m.mu.Lock()
	m.hang = hang
	m.mu.Unlock()
}

// quiet keeps the watcher's log lines out of go test's output for the rest
// of the test.
func quiet(t *testing.T) {
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
}

// eventually waits until cond holds, failing the test after 5 seconds.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	within(t, 5*time.Second, what, cond)
}

// within waits until cond holds, failing the test after d.
func within(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(d); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("still not %s after %s", what, d)
		}
	}
}

// Run reads the hostname at once and then every so often; Host is "" while
// cloudflared is down.
func TestWatcherFollowsTheTunnel(t *testing.T) {
	quiet(t)
	m := newMetrics(t, "first.trycloudflare.com")
	w := NewWatcher(m.ts.URL+"/", 10*time.Millisecond)
	if got := w.Host(); got != "" {
		t.Fatalf("Host before a read = %q", got)
	}
	ctx, stop := context.WithCancel(t.Context())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		w.Run(ctx)
	}()
	eventually(t, "at the first address", func() bool { return w.Host() == "first.trycloudflare.com" })
	m.set("second.trycloudflare.com", false)
	eventually(t, "at the second address", func() bool { return w.Host() == "second.trycloudflare.com" })
	m.set("second.trycloudflare.com", true)
	eventually(t, `"" while cloudflared is down`, func() bool { return w.Host() == "" })
	stop()
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not end with its context")
	}
}

// Refresh reads at once, but at most once in 5 seconds however many call
// it, and those that call while it reads get what it read.
func TestRefreshAtMostOnceIn5Seconds(t *testing.T) {
	quiet(t)
	m := newMetrics(t, "first.trycloudflare.com")
	w := NewWatcher(m.ts.URL, time.Hour)
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			w.Refresh(t.Context())
			if got := w.Host(); got != "first.trycloudflare.com" {
				t.Errorf("Host after Refresh = %q", got)
			}
		})
	}
	wg.Wait()
	if n := m.reads.Load(); n != 1 {
		t.Fatalf("50 refreshes read the metrics %d times, want 1", n)
	}
	m.set("second.trycloudflare.com", false)
	w.Refresh(t.Context())
	if got, n := w.Host(), m.reads.Load(); got != "first.trycloudflare.com" || n != 1 {
		t.Errorf("a refresh within 5 seconds: Host %q after %d reads, want no read", got, n)
	}

	w.refreshGap = 0
	w.Refresh(t.Context())
	if got := w.Host(); got != "second.trycloudflare.com" {
		t.Errorf("a refresh after the gap: Host %q", got)
	}
	m.set("", true)
	w.Refresh(t.Context())
	if got := w.Host(); got != "" {
		t.Errorf("a refresh while cloudflared is down: Host %q", got)
	}
}

// A refresh whose caller goes away, before or during its read, leaves the
// hostname as it was and uses up none of the 5 seconds: the next refresh
// reads at once. A read that cloudflared answers, even with a failure, does.
func TestCanceledRefreshKeepsTheHost(t *testing.T) {
	quiet(t)
	m := newMetrics(t, "first.trycloudflare.com")
	w := NewWatcher(m.ts.URL, time.Hour)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	w.Refresh(canceled)
	if got := w.Host(); got != "" {
		t.Errorf("Host after a refresh canceled before its read = %q", got)
	}

	m.setHang(true)
	reading, cancel := context.WithCancel(t.Context())
	refreshed := make(chan struct{})
	go func() {
		defer close(refreshed)
		w.Refresh(reading)
	}()
	eventually(t, "reading", func() bool { return m.reads.Load() == 1 })
	cancel()
	select {
	case <-refreshed:
	case <-time.After(5 * time.Second):
		t.Fatal("Refresh did not end with its caller")
	}
	m.setHang(false)
	w.Refresh(t.Context())
	if got, n := w.Host(), m.reads.Load(); got != "first.trycloudflare.com" || n != 2 {
		t.Fatalf("a refresh after one canceled during its read: Host %q after %d reads, want a read at once", got, n)
	}

	// a read cloudflared fails counts as one: a flood while it is down reads
	// once
	down := newMetrics(t, "")
	down.set("", true)
	w = NewWatcher(down.ts.URL, time.Hour)
	w.Refresh(t.Context())
	down.set("first.trycloudflare.com", false)
	w.Refresh(t.Context())
	if got, n := w.Host(), down.reads.Load(); got != "" || n != 1 {
		t.Errorf("a refresh within 5 seconds of a failed read: Host %q after %d reads, want no read", got, n)
	}
}

// The log tells when the tunnel comes up, at which address, moves, and goes
// down or is never up, with the reason: once a change, never once a read.
func TestWatcherLogsEachChangeOnce(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	m := newMetrics(t, "")
	m.set("", true)
	w := NewWatcher(m.ts.URL, time.Millisecond)
	w.refreshGap = 0
	var want []string
	expect := func(when string, line string) {
		t.Helper()
		if line != "" {
			want = append(want, line)
		}
		got := strings.Split(strings.TrimSpace(logged.String()), "\n")
		if logged.Len() == 0 {
			got = nil
		}
		ok := len(got) == len(want)
		for i := 0; ok && i < len(want); i++ {
			ok = strings.Contains(got[i], want[i])
		}
		if !ok {
			t.Fatalf("%s: the log says\n%s\nwant lines with %q", when, logged.String(), want)
		}
	}
	refresh := func(host string, down bool) {
		m.set(host, down)
		for range 3 {
			w.Refresh(t.Context())
		}
	}
	unread := "the quick tunnel's address cannot be read from " + m.ts.URL + "/quicktunnel: "
	refresh("", true)
	expect("never up", unread+"cloudflared answered 503 Service Unavailable")
	refresh("first.trycloudflare.com", false)
	expect("up", "the quick tunnel is at first.trycloudflare.com")
	refresh("second.trycloudflare.com", false)
	expect("moved", "the quick tunnel is at second.trycloudflare.com")
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	w.Refresh(canceled)
	expect("a canceled read", "")
	refresh("", false)
	expect("no tunnel", unread+"cloudflared has no quick tunnel")
	refresh("", true)
	expect("down", "")
	refresh("second.trycloudflare.com", false)
	expect("up again", "the quick tunnel is at second.trycloudflare.com")

	// polling an address that stays logs nothing
	reads := m.reads.Load()
	ctx, stop := context.WithCancel(t.Context())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		w.Run(ctx)
	}()
	eventually(t, "polled 20 times", func() bool { return m.reads.Load() >= reads+20 })
	stop()
	<-ran
	expect("polling", "")
}

// A failed read leaves the last address learnt for the tunnel listener's
// Host check (Known): a request there came through cloudflared, so it guards
// nothing. Host, which health reports, is "" meanwhile. Only a read that
// names another address replaces it.
func TestFailedReadKeepsTheKnownHost(t *testing.T) {
	quiet(t)
	m := newMetrics(t, "first.trycloudflare.com")
	w := NewWatcher(m.ts.URL, time.Hour)
	w.refreshGap = 0
	m.set("", true)
	w.Refresh(t.Context())
	if got := w.Known(); got != "" {
		t.Fatalf("Known before any read got an address = %q", got)
	}
	m.set("first.trycloudflare.com", false)
	w.Refresh(t.Context())
	for _, c := range []struct {
		why  string
		down bool
	}{{"cloudflared answers 503", true}, {"cloudflared has no tunnel", false}} {
		if c.down {
			m.set("first.trycloudflare.com", true)
		} else {
			m.set("", false)
		}
		w.Refresh(t.Context())
		if got, known := w.Host(), w.Known(); got != "" || known != "first.trycloudflare.com" {
			t.Errorf("%s: Host %q, Known %q; want \"\" and the last address", c.why, got, known)
		}
	}
	m.set("second.trycloudflare.com", false)
	w.Refresh(t.Context())
	if got, known := w.Host(), w.Known(); got != "second.trycloudflare.com" || known != got {
		t.Errorf("a read that names another address: Host %q, Known %q", got, known)
	}
}

// OnNewHost hears the first address a read learns, and each other one after
// it, once, also after a restart (a new watcher); never a failed read. A call
// that fails is made again on the next read.
func TestOnNewHostHearsEachNewAddressOnce(t *testing.T) {
	quiet(t)
	m := newMetrics(t, "first.trycloudflare.com")
	w := NewWatcher(m.ts.URL, time.Hour)
	w.refreshGap = 0
	var heard []string
	fail := false
	w.OnNewHost(func(host string) error {
		heard = append(heard, host)
		if fail {
			return errors.New("the database is busy")
		}
		return nil
	})
	read := func(host string, down bool) {
		m.set(host, down)
		w.Refresh(t.Context())
	}
	read("first.trycloudflare.com", false)
	read("first.trycloudflare.com", false)
	read("first.trycloudflare.com", true)
	read("", false)
	read("first.trycloudflare.com", false)
	fail = true
	read("second.trycloudflare.com", false)
	fail = false
	read("second.trycloudflare.com", false)
	read("second.trycloudflare.com", false)
	want := []string{"first.trycloudflare.com", "second.trycloudflare.com", "second.trycloudflare.com"}
	if !slices.Equal(heard, want) {
		t.Errorf("OnNewHost heard %q, want %q", heard, want)
	}

	restarted := NewWatcher(m.ts.URL, time.Hour)
	heard = nil
	restarted.OnNewHost(func(host string) error {
		heard = append(heard, host)
		return nil
	})
	restarted.Refresh(t.Context())
	if !slices.Equal(heard, []string{"second.trycloudflare.com"}) {
		t.Errorf("a new watcher's first read: OnNewHost heard %q", heard)
	}
}

// After a failed read the watcher reads again within seconds, not a whole
// period later: a tunnel that starts, or restarts, is known soon after
// cloudflared answers with it, and the next answer that asks (Current)
// gives its new address.
func TestWatcherRetriesSoonAfterAFailedRead(t *testing.T) {
	quiet(t)
	const first, second = "first.trycloudflare.com", "second.trycloudflare.com"
	m := newMetrics(t, "")
	m.set("", true) // cloudflared is starting
	w := NewWatcher(m.ts.URL, time.Hour)
	ctx, stop := context.WithCancel(t.Context())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		w.Run(ctx)
	}()
	defer func() {
		stop()
		<-ran
	}()
	eventually(t, "read once", func() bool { return m.reads.Load() >= 1 })
	m.set(first, false)
	within(t, 3*time.Second, "at the first address", func() bool { return w.Host() == first })

	// the tunnel restarts: a request's read finds cloudflared down, and the
	// new quick tunnel takes a while to come up
	m.set("", true)
	w.Refresh(t.Context())
	time.Sleep(1500 * time.Millisecond)
	m.set(second, false)
	within(t, 3*time.Second, "at the second address", func() bool { return w.Current(t.Context()) == second })
}

// After reads that failed in a row the watcher waits 1 second, then twice
// as long after each further failure, up to its period.
func TestWatcherWaitsLongerAfterEachFailure(t *testing.T) {
	w := NewWatcher("http://127.0.0.1:9", 30*time.Second)
	for failures, want := range []time.Duration{30 * time.Second, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second,
		16 * time.Second, 30 * time.Second, 30 * time.Second} {
		w.failures.Store(int32(failures))
		if got := w.wait(); got != want {
			t.Errorf("after %d failed reads the watcher waits %s, want %s", failures, got, want)
		}
	}
}

// Current, which every link answer asks, reads the hostname again first,
// at most once in Refresh's 5 seconds, and gives it only while the latest
// read found the tunnel: a tunnel that restarted at a new address with no
// failed read in between is given at its new address by the first answer
// more than 5 seconds after the last read, never its old one; a failed
// read gives "" (not running or restarting), while Known keeps the last
// address for the Host check.
func TestCurrentReadsAgainAtMostOnceIn5Seconds(t *testing.T) {
	quiet(t)
	const first, second = "first.trycloudflare.com", "second.trycloudflare.com"
	m := newMetrics(t, first)
	w := NewWatcher(m.ts.URL, time.Hour)
	check := func(when, wantHost string, wantReads int32) {
		t.Helper()
		if got, n := w.Current(t.Context()), m.reads.Load(); got != wantHost || n != wantReads {
			t.Errorf("%s: Current = %q after %d reads, want %q after %d", when, got, n, wantHost, wantReads)
		}
	}
	// the last read of Refresh finished just over 5 seconds ago
	fiveSecondsPass := func() { w.refreshed = time.Now().Add(-refreshGap - 100*time.Millisecond) }
	check("none known", first, 1)
	check("within 5 seconds", first, 1)
	m.set(second, false) // the tunnel restarted between two reads
	check("moved, within 5 seconds", first, 1)
	fiveSecondsPass()
	check("moved, 5 seconds after the last read", second, 2)

	m.set("", true) // restarting again
	fiveSecondsPass()
	check("cloudflared down", "", 3)
	if got := w.Known(); got != second {
		t.Errorf("Known after a failed read = %q, want the last address", got)
	}
	m.set(first, false)
	check("up again, within 5 seconds of the failed read", "", 3)
	fiveSecondsPass()
	check("up again, 5 seconds after", first, 4)
}

// The hostname cloudflared names is normalised as the remote listener
// compares hosts: lowercase, without a trailing dot. One Spiffa cannot use
// is a failed read that says so.
func TestWatcherNormalisesTheHost(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	m := newMetrics(t, "ABC-def.TryCloudflare.com.")
	w := NewWatcher(m.ts.URL, time.Hour)
	w.refreshGap = 0
	w.Refresh(t.Context())
	if got, host := w.Known(), w.Host(); got != "abc-def.trycloudflare.com" || host != got {
		t.Errorf("Known %q, Host %q, want abc-def.trycloudflare.com", got, host)
	}
	m.set("not a host", false)
	w.Refresh(t.Context())
	if got, host := w.Known(), w.Host(); got != "abc-def.trycloudflare.com" || host != "" {
		t.Errorf("after a host Spiffa cannot use: Known %q, Host %q, want the last one known and none", got, host)
	}
	if want := "cloudflared named a host Spiffa cannot use: "; !strings.Contains(logged.String(), want) {
		t.Errorf("the log lacks %q:\n%s", want, logged.String())
	}
}

// Where two Spiffas give cloudflared's metrics one address, the tunnel that
// answers there is the other's for one of them: its address is never taken for
// this one's, and nobody hears of it as a new one. Where the tunnel leads
// tells, by whichever name of this machine; a cloudflared that does not know
// the question is taken as it is.
func TestAnothersTunnelIsNotTaken(t *testing.T) {
	quiet(t)
	const other = "http://127.0.0.1:7599"
	m := newMetrics(t, "others.trycloudflare.com")
	m.lead(other)
	w := NewWatcher(m.ts.URL, time.Hour)
	w.SetTo("http://127.0.0.1:7532")
	w.SetRefreshGap(0)
	var heard []string
	w.OnNewHost(func(host string) error { heard = append(heard, host); return nil })
	is := func(when, host, known, elsewhere string) {
		t.Helper()
		if got := w.Current(t.Context()); got != host || w.Known() != known || w.Elsewhere() != elsewhere {
			t.Errorf("%s: Current = %q, Known = %q, Elsewhere = %q; want %q, %q, %q", when, got, w.Known(), w.Elsewhere(), host, known, elsewhere)
		}
	}
	is("another's tunnel", "", "", other)
	if err := w.Await(t.Context()); err != Elsewhere(other) {
		t.Errorf("Await beside another's tunnel: %v, want %v", err, Elsewhere(other))
	}
	m.set("mine.trycloudflare.com", false)
	m.lead("http://localhost:7532/")
	is("this one's", "mine.trycloudflare.com", "mine.trycloudflare.com", "")
	m.set("others.trycloudflare.com", false)
	m.lead(other)
	is("another's in its place", "", "mine.trycloudflare.com", other)
	m.set("others.trycloudflare.com", true)
	is("none", "", "mine.trycloudflare.com", "")
	for _, service := range []string{"http://192.0.2.20:7532", "https://127.0.0.1:7532", "http_status:404", "unix:/run/x"} {
		m.set("others.trycloudflare.com", false)
		m.lead(service)
		is(service, "", "mine.trycloudflare.com", service)
	}
	m.set("older.trycloudflare.com", false)
	m.lead("")
	is("one that does not say", "older.trycloudflare.com", "older.trycloudflare.com", "")
	if want := []string{"mine.trycloudflare.com", "older.trycloudflare.com"}; !slices.Equal(heard, want) {
		t.Errorf("OnNewHost heard %q, want %q", heard, want)
	}
}
