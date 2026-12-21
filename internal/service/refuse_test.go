package service_test

import (
	"fmt"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/config"
)

// fatalTB is a test whose Fatal records its message and ends the goroutine
// it is called on, as a test's Fatal does; the rest is the test it wraps.
type fatalTB struct {
	testing.TB
	msg string
}

func (f *fatalTB) Helper() {}

func (f *fatalTB) Fatal(args ...any) {
	f.msg = fmt.Sprint(args...)
	runtime.Goexit()
}

func (f *fatalTB) Fatalf(format string, args ...any) {
	f.msg = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// fatalOf runs do with a fatalTB on t and answers the message its Fatal
// ended with, or "" when it ended without one.
func fatalOf(t *testing.T, do func(testing.TB)) string {
	f := &fatalTB{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		do(f)
	}()
	<-done
	return f.msg
}

// The service tests' helpers refuse the live install's home and ports
// before they open a store or start a server (livetest.Refuse).
func TestTheHelpersRefuseTheLiveInstall(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skip("no user to tell the real home by:", err)
	}
	live := filepath.Join(u.HomeDir, ".spiffa")
	scratch := t.TempDir()
	quickTunnel := func(listen string) config.Remote {
		return config.Remote{Mode: config.RemoteQuickTunnel, Listen: listen}
	}
	for _, c := range []struct {
		cfg  config.Config
		want string
	}{
		{config.Config{Home: live, Port: 8170, Remote: quickTunnel("127.0.0.1:8171")}, "refusing to test on " + live},
		{config.Config{Home: scratch, Port: 7531, Remote: quickTunnel("127.0.0.1:8171")}, "refusing to test on port 7531"},
		{config.Config{Home: scratch, Port: 8170, Remote: quickTunnel("127.0.0.1:7532")}, "refusing to test on port 7532"},
		{config.Config{Home: scratch, Port: 8170, Remote: quickTunnel("127.0.0.1:8171")}, ""},
		{config.Config{Home: scratch, Port: 8170, Remote: config.Remote{Mode: config.RemoteOff}}, ""},
	} {
		if got := fatalOf(t, func(tb testing.TB) { refuseLive(tb, c.cfg) }); !strings.Contains(got, c.want) || (c.want == "") != (got == "") {
			t.Errorf("refuseLive(%+v): %q, want %q", c.cfg, got, c.want)
		}
	}

	// servePictures refuses before it serves anything
	d := newDeriving(t, "20971520")
	d.cfg.Home = live
	if got := fatalOf(t, func(tb testing.TB) { servePictures(tb, d) }); !strings.Contains(got, "refusing to test on "+live) {
		t.Errorf("servePictures on %s: %q, want refused", live, got)
	}
}
