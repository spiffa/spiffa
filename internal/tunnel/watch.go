// Package tunnel follows the address of the Cloudflare quick tunnel that
// cloudflared runs, separately from Spiffa, in front of the remote listener.
package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spiffa/spiffa/internal/config"
)

const (
	// refreshGap is the least time between two reads Refresh makes, so a
	// flood of requests that name another host cannot hammer cloudflared.
	refreshGap = 5 * time.Second
	// readTimeout bounds a read of cloudflared's metrics server.
	readTimeout = 2 * time.Second
	// firstRetry is how soon the watcher reads again after a failed read;
	// each failure after it doubles the wait, up to the watcher's period.
	firstRetry = time.Second
)

// Watcher knows the quick tunnel's hostname, which cloudflared's metrics
// server answers to GET /quicktunnel, in the form Spiffa compares hosts in
// (config.NormalHost). A new quick tunnel has a new random hostname. The log
// tells each change: the tunnel up at an address, or down and why. Another
// tunnel than Spiffa's, as of two Spiffas with one address for cloudflared's
// metrics, counts as down (SetTo).
type Watcher struct {
	url    string
	every  time.Duration
	client *http.Client
	host   atomic.Value // string: what the last read learnt, "" for down
	known  atomic.Value // string: the last hostname a read learnt
	// elsewhere is where another's tunnel leads that the last read found in
	// this one's place, "" for none.
	elsewhere atomic.Value
	// failures counts the reads that failed in a row: 0 after a read that
	// learnt the hostname.
	failures atomic.Int32
	// failed tells Run that a read failed, so that it reads again soon.
	failed chan struct{}

	mu         sync.Mutex // one read at a time
	told       bool       // the log told what a finished read learnt
	refreshed  time.Time  // when a read of Refresh last finished
	refreshGap time.Duration
	onNewHost  func(host string) error
	settled    string // the hostname onNewHost last took
	to         string // where the tunnel leads, "" for anywhere
	mine       string // the last hostname whose cloudflared led there
	// unproven is the hostname of a tunnel that came up while the watcher
	// followed it, until it is known to answer (Answers).
	unproven string
	reach    func(ctx context.Context, host string) error
}

// NewWatcher is a watcher of the cloudflared whose metrics server is at
// metricsURL, which reads the hostname every every once it runs.
func NewWatcher(metricsURL string, every time.Duration) *Watcher {
	w := &Watcher{url: strings.TrimSuffix(metricsURL, "/") + "/quicktunnel", every: every,
		client: &http.Client{Timeout: readTimeout}, failed: make(chan struct{}, 1), refreshGap: refreshGap, reach: NewReach().Await}
	w.host.Store("")
	w.known.Store("")
	w.elsewhere.Store("")
	return w
}

// SetTo has the watcher take for Spiffa's the tunnel alone that leads to the
// address to, the remote listener's, as cloudflared tells. Set it before Run.
func (w *Watcher) SetTo(to string) {
	w.mu.Lock()
	w.to = to
	w.mu.Unlock()
}

// Elsewhere is where another's tunnel leads that answers at the address of
// cloudflared's metrics in place of Spiffa's, "" for none.
func (w *Watcher) Elsewhere() string {
	return w.elsewhere.Load().(string)
}

// Run reads the hostname at once, then every so often until ctx ends: once
// a period, and after a failed read, its own or Refresh's, again after 1
// second, then 2, 4… up to the period, so a tunnel that starts or restarts
// is known within seconds.
func (w *Watcher) Run(ctx context.Context) {
	for {
		w.mu.Lock()
		w.read(ctx)
		w.mu.Unlock()
		if !w.sleep(ctx) {
			return
		}
	}
}

// sleep waits until Run's next read is due (wait); a read of Refresh that
// fails meanwhile starts the wait again, as Run's own failed read would. It
// is false once ctx ends.
func (w *Watcher) sleep(ctx context.Context) bool {
	// Run's own failed read is counted in wait already
	select {
	case <-w.failed:
	default:
	}
	timer := time.NewTimer(w.wait())
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return true
		case <-w.failed:
			timer.Reset(w.wait())
		}
	}
}

// Host is the quick tunnel's hostname, "" while cloudflared is down or has
// no tunnel, as the last read found it.
func (w *Watcher) Host() string {
	return w.host.Load().(string)
}

// Known is the last hostname a read learnt, "" before any did, which a read
// that fails leaves as it is: the remote listener's Host check. A request
// there came through cloudflared, so a read that failed meanwhile (cloudflared
// busy, say) is no reason to refuse it; a tunnel that moved is learnt from a
// read that names its new hostname.
func (w *Watcher) Known() string {
	return w.known.Load().(string)
}

// Current is the hostname as an answer that gives the remote address
// gives it: read again first (Refresh, so at most once in 5 seconds), and
// "" unless the latest read learnt it, while cloudflared is down or
// restarting. So a tunnel that restarted at a new address, even with no
// failed read in between, is given at its new address once 5 seconds have
// passed since the last read, never at its old one for longer.
func (w *Watcher) Current(ctx context.Context) string {
	w.Refresh(ctx)
	return w.Host()
}

// wait is how long Run waits for its next read: the watcher's period, or
// after reads that failed in a row firstRetry, doubled for each failure
// after the first, up to the period.
func (w *Watcher) wait() time.Duration {
	n := w.failures.Load()
	if n == 0 {
		return w.every
	}
	d := firstRetry
	for i := int32(1); i < n && d < w.every; i++ {
		d *= 2
	}
	return min(d, w.every)
}

// Refresh reads the hostname now, unless a read of Refresh finished less
// than 5 seconds ago. A call while another reads waits for that read. A read
// whose caller went away does not count, as it learnt nothing.
func (w *Watcher) Refresh(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if time.Since(w.refreshed) < w.refreshGap {
		return
	}
	if w.read(ctx) {
		w.refreshed = time.Now()
	}
}

// awaitEvery is how long Await waits between two reads.
const awaitEvery = 300 * time.Millisecond

// Elsewhere is Await's error for a tunnel that leads to another address than
// it is to: the service that cloudflared names.
type Elsewhere string

func (service Elsewhere) Error() string {
	return "cloudflared's tunnel leads to " + Plain(string(service))
}

// Await waits until the cloudflared that was just started has a quick tunnel
// and is ready, connected to Cloudflare, or ctx ends, which is its error. Its
// address may not answer yet (Answers). One that leads elsewhere than it is to
// (SetTo) is an Elsewhere at once.
func (w *Watcher) Await(ctx context.Context) error {
	for {
		w.mu.Lock()
		w.read(ctx)
		w.mu.Unlock()
		if service := w.Elsewhere(); service != "" {
			return Elsewhere(service)
		}
		host := w.Host()
		if host != "" && w.ready(ctx) {
			w.mu.Lock()
			w.unproven = host
			w.mu.Unlock()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(awaitEvery):
		}
	}
}

// Answers waits until the tunnel's address answers from the internet (Reach),
// or ctx ends, which is its error. It waits for the address of a tunnel that
// came up while the watcher followed it, and only until it has answered once:
// an address the watcher found at its first read is an older one.
func (w *Watcher) Answers(ctx context.Context) error {
	w.mu.Lock()
	host := w.unproven
	w.mu.Unlock()
	if host == "" {
		return nil
	}
	if err := w.reach(ctx, host); err != nil {
		return err
	}
	w.mu.Lock()
	if w.unproven == host {
		w.unproven = ""
	}
	w.mu.Unlock()
	return nil
}

// SetReach sets what waits until an address answers, NewReach's Await unless
// set; tests have theirs, which asks nobody. Set it before Run.
func (w *Watcher) SetReach(reach func(ctx context.Context, host string) error) {
	w.mu.Lock()
	w.reach = reach
	w.mu.Unlock()
}

// check is an Elsewhere for a tunnel at host that leads to another address
// than it is to. Each tunnel is asked once, as a new one has a new hostname.
// The caller holds mu.
func (w *Watcher) check(ctx context.Context, host string) error {
	if w.to == "" || host == w.mine {
		return nil
	}
	service, err := leadsElsewhere(ctx, w.client, strings.TrimSuffix(w.url, "/quicktunnel"), w.to)
	if err != nil {
		return err
	}
	if service != "" {
		return Elsewhere(service)
	}
	w.mine = host
	return nil
}

// LeadsElsewhere is where the tunnel of the cloudflared whose metrics server
// is at metricsURL leads, when that is not the address to, the remote
// listener's; "" when it is, when cloudflared does not tell, or when none
// answers.
func LeadsElsewhere(ctx context.Context, metricsURL, to string) string {
	service, _ := leadsElsewhere(ctx, &http.Client{Timeout: readTimeout}, strings.TrimSuffix(metricsURL, "/"), to)
	return service
}

func leadsElsewhere(ctx context.Context, client *http.Client, metrics, to string) (string, error) {
	all, err := services(ctx, client, metrics)
	for _, service := range all {
		if !sameListener(service, to) {
			return service, nil
		}
	}
	return "", err
}

// sameListener tells whether a tunnel's service is the address to, by
// whichever name of this machine.
func sameListener(service, to string) bool {
	a, errA := url.Parse(service)
	b, errB := url.Parse(to)
	if errA != nil || errB != nil {
		return service == to
	}
	loopback := func(u *url.URL) bool {
		ip := net.ParseIP(u.Hostname())
		return u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	}
	return a.Scheme == b.Scheme && a.Port() == b.Port() && (a.Hostname() == b.Hostname() || loopback(a) && loopback(b))
}

// services are where the cloudflared whose metrics server is at metrics says
// its tunnel leads (GET /config), none for one that does not know the
// question.
func services(ctx context.Context, client *http.Client, metrics string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, metrics+"/config", nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var answer struct {
		Config struct {
			Ingress []struct {
				Service string `json:"service"`
			} `json:"ingress"`
		} `json:"config"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&answer) != nil {
		return nil, nil
	}
	var all []string
	for _, rule := range answer.Config.Ingress {
		all = append(all, rule.Service)
	}
	return all, nil
}

// ready asks cloudflared whether it is connected (GET /ready); one that does
// not know the question counts as ready.
func (w *Watcher) ready(ctx context.Context) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(w.url, "/quicktunnel")+"/ready", nil)
	if err != nil {
		return false
	}
	res, err := w.client.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK || res.StatusCode == http.StatusNotFound
}

// OnNewHost has a read that learns a hostname other than the one fn last
// took call fn with it, the first hostname learnt among them, before the read
// ends: a tunnel at a new address is one where every device pairs again. A
// call that fails is made again on the next read. Set it before Run.
func (w *Watcher) OnNewHost(fn func(host string) error) {
	w.mu.Lock()
	w.onNewHost = fn
	w.mu.Unlock()
}

// SetRefreshGap sets the least time between two reads of Refresh, 5 seconds
// unless set; tests shorten it.
func (w *Watcher) SetRefreshGap(gap time.Duration) {
	w.mu.Lock()
	w.refreshGap = gap
	w.mu.Unlock()
}

// read asks cloudflared for the hostname, and tells whether it learnt it,
// or that cloudflared is down: a failed read means cloudflared is down
// (Host "", Known as it was), unless the caller went away, which leaves the
// hostname as it was and returns false. The first read, and each that
// changes the hostname, is logged. A failed read is counted (failures), and
// tells Run to read again soon. The caller holds mu.
func (w *Watcher) read(ctx context.Context) bool {
	host, err := w.fetch(ctx)
	if err == nil {
		if err = w.check(ctx, host); err != nil {
			host = ""
		}
	}
	if err != nil && ctx.Err() != nil {
		return false
	}
	elsewhere, _ := errors.AsType[Elsewhere](err)
	if w.elsewhere.Swap(string(elsewhere)) != string(elsewhere) && elsewhere != "" {
		w.told = false // it says why, also after one that was down
	}
	if !w.told || host != w.Host() {
		if err != nil {
			log.Printf("the quick tunnel's address cannot be read from %s: %v", w.url, err)
		} else {
			log.Printf("the quick tunnel is at %s", host)
		}
	}
	if w.told && err == nil && host != w.Known() {
		w.unproven = host
	}
	w.told = true
	w.host.Store(host)
	if err == nil {
		w.known.Store(host)
		if w.onNewHost != nil && host != w.settled && w.onNewHost(host) == nil {
			w.settled = host
		}
		w.failures.Store(0)
		return true
	}
	w.failures.Add(1)
	select {
	case w.failed <- struct{}{}:
	default: // Run has yet to hear of an earlier one
	}
	return true
}

func (w *Watcher) fetch(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.url, nil)
	if err != nil {
		return "", err
	}
	res, err := w.client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("cloudflared answered %s", res.Status)
	}
	var answer struct {
		Hostname string `json:"hostname"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&answer); err != nil {
		return "", fmt.Errorf("reading cloudflared's answer: %w", err)
	}
	if answer.Hostname == "" {
		return "", errors.New("cloudflared has no quick tunnel")
	}
	host, err := config.NormalHost(answer.Hostname)
	if err != nil {
		return "", fmt.Errorf("cloudflared named a host Spiffa cannot use: %w", err)
	}
	return host, nil
}
