package service_test

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/url"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// pairedAt is the remote address the tests' devices pair on.
const pairedAt = "spiffa-test.trycloudflare.com"

// pairDevice pairs a device through the service, as the owner's link and the
// pairing screen do, and returns its cookie.
func pairDevice(t *testing.T, svc *service.Service, label string) string {
	t.Helper()
	p, err := svc.NewPairing(t.Context(), owner, func(context.Context) (string, error) { return pairedAt, nil })
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := svc.Pair(t.Context(), service.PairInput{Code: u.Fragment, Label: label}, pairedAt, "a browser")
	if err != nil {
		t.Fatal(err)
	}
	return cookie
}

// A paired device's cookie lets it in only at the remote address it
// paired on: copied to a later address, it is not paired there,
// until the devices of other addresses are revoked too.
func TestDeviceWorksAtItsAddressOnly(t *testing.T) {
	svc, st := newService(t)
	cookie := pairDevice(t, svc, "Paired")
	const moved = "moved-spiffa.trycloudflare.com"
	if _, err := svc.RemoteCaller(t.Context(), cookie, moved, "203.0.113.7"); !errors.Is(err, service.ErrUnauthorized) {
		t.Errorf("the cookie at another address: %v, want ErrUnauthorized", err)
	}
	if who, err := svc.RemoteCaller(t.Context(), cookie, pairedAt, "203.0.113.7"); err != nil || !who.IsOwner() {
		t.Errorf("the cookie at its own address: %+v, %v", who, err)
	}
	ids, err := svc.RevokeDevicesElsewhere(t.Context(), moved)
	if err != nil || len(ids) != 1 {
		t.Fatalf("RevokeDevicesElsewhere = %v, %v; want the paired device", ids, err)
	}
	if _, err := svc.RemoteCaller(t.Context(), cookie, pairedAt, "203.0.113.7"); !errors.Is(err, service.ErrUnauthorized) {
		t.Errorf("the revoked cookie at its own address: %v, want ErrUnauthorized", err)
	}
	if devices, err := st.Devices(t.Context()); err != nil || len(devices) != 1 || devices[0].Revoked == "" || devices[0].Host != pairedAt {
		t.Errorf("devices %+v (%v), want the paired device revoked, with its address", devices, err)
	}
}

// A device's last sight and a token's last use are written at most once a
// minute each, not once a request.
func TestLastUseNotedOnceAMinute(t *testing.T) {
	svc, st := newService(t)
	cookie := pairDevice(t, svc, "Paired")
	for _, ip := range []string{"203.0.113.7", "203.0.113.8"} {
		if _, err := svc.RemoteCaller(t.Context(), cookie, pairedAt, ip); err != nil {
			t.Fatal(err)
		}
	}
	devices, err := st.Devices(t.Context())
	if err != nil || len(devices) != 1 || devices[0].LastIP != "203.0.113.7" || devices[0].LastSeen == "" {
		t.Errorf("devices %+v (%v), want only the paired device's first sight written", devices, err)
	}

	var token string
	err = st.Write(t.Context(), func(tx *store.Tx) error {
		var err error
		token, err = tx.NewToken("claude-code")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.LocalCaller(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	tokens, err := st.Tokens(t.Context())
	if err != nil || len(tokens) != 1 || tokens[0].LastUsed == "" {
		t.Fatalf("tokens %+v (%v) after a use", tokens, err)
	}
	first := tokens[0].LastUsed
	time.Sleep(5 * time.Millisecond) // a write now would write another time
	if _, err := svc.LocalCaller(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	if tokens, _ := st.Tokens(t.Context()); tokens[0].LastUsed != first {
		t.Errorf("a second use within the minute wrote last_used %s, after %s", tokens[0].LastUsed, first)
	}
}

// runsNow tells whether some goroutine is in the function now, which is named
// as a stack trace names it.
func runsNow(function string) bool {
	stacks := make([]byte, 1<<20)
	return bytes.Contains(stacks[:runtime.Stack(stacks, true)], []byte(function+"("))
}

// A request whose note of the device cannot be written goes on: a caller
// that goes away while the note waits for the database gets no error, and
// the log no failure.
func TestRemoteCallerGoesOnWhenItsNoteFails(t *testing.T) {
	svc, st := newService(t)
	cookie := pairDevice(t, svc, "Paired")
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	held, release := make(chan struct{}), make(chan struct{})
	writing := make(chan error, 1)
	go func() {
		writing <- st.Write(context.Background(), func(*store.Tx) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	ctx, goAway := context.WithCancel(t.Context())
	defer goAway()
	type caller struct {
		who service.Who
		err error
	}
	called := make(chan caller, 1)
	go func() {
		who, err := svc.RemoteCaller(ctx, cookie, pairedAt, "203.0.113.7")
		called <- caller{who, err}
	}()
	derivetest.Eventually(t, "the note to wait for the database", func() bool { return len(called) == 1 || runsNow("store.(*Store).DeviceSeen") })
	if len(called) == 1 {
		t.Fatalf("the note did not wait for the database: %+v", <-called)
	}
	goAway()
	it := <-called
	who, err := it.who, it.err
	close(release)
	if err := <-writing; err != nil {
		t.Fatal(err)
	}
	if err != nil || who.DeviceID == "" || !who.IsOwner() {
		t.Fatalf("RemoteCaller while its note could not be written = %+v, %v; want the owner's device", who, err)
	}
	if logged.Len() != 0 {
		t.Errorf("the log says %q for a caller that went away", logged.String())
	}
}
