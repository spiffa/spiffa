package cli

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/testenv"
)

// spiffa uninstall stops this home's server, whoever started it, and on
// whichever port it runs: none is left that listens, for local or for remote
// access.
func TestUninstallStopsTheServer(t *testing.T) {
	t.Parallel()
	for name, moved := range map[string]bool{"on the settings' port": false, "on another, which a program has now": true} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			home := t.TempDir()
			e = e.with("HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"))
			e.ok("start")
			h := e.health()
			if h == nil {
				t.Fatal("no server runs")
			}
			now := e
			if moved {
				other := *e
				now, other.ports = &other, &ports{tunnelPort: e.tunnelPort}
				ln := now.listen() // which answers nothing
				defer ln.Close()
			}
			out := now.ok("uninstall")
			if !strings.HasPrefix(out, "Stopped the server.\n") {
				t.Errorf("uninstall says\n%s", out)
			}
			if now := e.health(); now != nil {
				t.Errorf("after uninstall the server answers: %+v", now)
			}
			derivetest.Eventually(t, "the server's process to end", func() bool { return !proc.Alive(h.PID) })
			if !moved {
				e.wantApp("after uninstall", appStopped, unlessStopped)
			}
		})
	}
}

// A unit that install.json does not list, one of install's after a backup of
// the home was restored, or the user's own, runs the server all the same, and
// starts it again whenever it ends: stop and uninstall have systemd stop it.
// Its file was there before, for all that is known, and stays.
func TestAUnitThatInstallJSONDoesNotList(t *testing.T) {
	for name, serve := range map[string]string{"install's": "serve --service systemd", "the user's": "serve"} {
		t.Run(name, func(t *testing.T) {
			u := newEnv(t).withUnit()
			u.vars = append(u.vars, "XDG_CONFIG_HOME="+filepath.Dir(filepath.Dir(filepath.Dir(u.file))))
			text := "[Service]\nExecStart=" + u.program + " " + serve + "\nEnvironment=SPIFFA_HOME=" + u.home + "\nEnvironment=SPIFFA_PORT=" + strconv.Itoa(u.port) + "\nRestart=always\n"
			if err := errors.Join(os.WriteFile(u.file, []byte(text), 0o600), os.Remove(filepath.Join(u.home, "install.json"))); err != nil {
				t.Fatal(err)
			}
			for _, act := range []string{"stop", "uninstall"} {
				u.ok("start")
				if h := u.health(); h == nil || h.PID != u.pid() {
					t.Fatalf("the server is %+v, want the unit's %d", h, u.pid())
				}
				out := u.ok(act)
				want := "stopped spiffa.service\n"
				if act == "uninstall" {
					want = "Stopped spiffa.service. Its file stays, as install.json does not list it: it starts Spiffa again at the next log in.\n"
				}
				if !strings.Contains(out, want) {
					t.Errorf("%s says\n%s\nwant %q", act, out, want)
				}
				time.Sleep(time.Second) // the unit would have started it again
				if h := u.startingHealth(); h != nil {
					t.Errorf("after %s the server is %+v", act, h)
				}
			}
			if got, err := os.ReadFile(u.file); err != nil || string(got) != text {
				t.Errorf("the unit's file after uninstall: %q, %v", got, err)
			}
		})
	}
}

// A program on the port that gives a version and no home is no server of this
// home's: stop asks nothing of it, and does not say that it stopped it.
func TestStopAsksNothingOfAnotherProgram(t *testing.T) {
	t.Parallel()
	testenv.Tool(t, "git")
	e := newEnv(t)
	ln := e.listen()
	var asked atomic.Int32
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			asked.Add(1)
		}
		_ = json.NewEncoder(w).Encode(api.Health{OK: true, Version: e.version, PID: os.Getpid()})
	})}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	defer func() { _ = srv.Close(); <-served }()
	for _, args := range [][]string{{"stop"}, {"remote", "off", "--owner"}} {
		out, errOut, code := e.run(args...)
		if code != 1 || out != "" || errOut != "spiffa: "+e.url()+" is another program; set SPIFFA_PORT to a free port\n" {
			t.Errorf("%q beside another program: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	if n := asked.Load(); n > 0 {
		t.Errorf("another program was asked %d times for more than how it is", n)
	}
}
