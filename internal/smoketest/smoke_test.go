//go:build smoke

package smoketest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/livetest"
	"github.com/spiffa/spiffa/internal/proc"
)

// How long a command may take, one that downloads, and what a server makes
// after it.
const (
	commandWait  = 2 * time.Minute
	downloadWait = 20 * time.Minute
	thumbWait    = 2 * time.Minute
)

// spiffa is the program under test, as one user of it has it.
type spiffa struct {
	t *testing.T
	// program is a copy of the program, outside any checkout, and dir the
	// folder that its commands run in.
	program, dir string
	home         string
	port         int
	env          []string
}

// binary is a copy of SPIFFA_SMOKE_BIN in a folder of its own: in a checkout
// spiffa uses the checkout's tools, and here it is to bring its own.
func binary(t *testing.T) string {
	t.Helper()
	named := os.Getenv("SPIFFA_SMOKE_BIN")
	if named == "" {
		t.Fatal("set SPIFFA_SMOKE_BIN to the spiffa binary to test")
	}
	if !filepath.IsAbs(named) {
		named = filepath.Join("..", "..", named)
	}
	data, err := os.ReadFile(named)
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "spiffa")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	if err := os.WriteFile(program, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return program
}

// freePort is a port that nothing listens on now.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// clean is this process's environment without any setting of Spiffa's, and
// without an agent's session, whose commands would be that agent's.
func clean() []string {
	return slices.DeleteFunc(os.Environ(), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return strings.HasPrefix(name, "SPIFFA_") || slices.Contains(agents.MarkerEnv(), name)
	})
}

// newSpiffa is the program with a user's folder of its own, which has a space
// in its name, as a person's may, and nothing in it, and with free ports.
func newSpiffa(t *testing.T) *spiffa {
	t.Helper()
	user := filepath.Join(t.TempDir(), "a user")
	s := &spiffa{t: t, program: binary(t), dir: filepath.Join(user, "repo"), home: filepath.Join(user, ".spiffa"), port: freePort(t)}
	remote := freePort(t)
	if err := livetest.Refuse(s.home, s.port, remote); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s.env = append(clean(), "HOME="+user, "USERPROFILE="+user, "APPDATA="+filepath.Join(user, "AppData", "Roaming"), "LOCALAPPDATA="+filepath.Join(user, "AppData", "Local"),
		"XDG_CONFIG_HOME="+filepath.Join(user, ".config"), "XDG_CACHE_HOME="+filepath.Join(user, ".cache"),
		"SPIFFA_HOME="+s.home, "SPIFFA_PORT="+strconv.Itoa(s.port), "SPIFFA_REMOTE_LISTEN=127.0.0.1:"+strconv.Itoa(remote))
	return s
}

// run runs a command of the program, and is what it says.
func (s *spiffa) run(limit time.Duration, args ...string) (string, error) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.program, args...)
	cmd.Dir, cmd.Env = s.dir, s.env
	// a server that it starts holds no pipe of this test open
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	s.t.Logf("$ spiffa %s\n%s", strings.Join(args, " "), out.String())
	return out.String(), err
}

// ok is run of a command that is to work and say want, a regular expression.
func (s *spiffa) ok(limit time.Duration, want string, args ...string) []string {
	s.t.Helper()
	said, err := s.run(limit, args...)
	found := regexp.MustCompile(want).FindStringSubmatch(said)
	if err != nil || found == nil {
		s.t.Fatalf("spiffa %s: %v, want it to say %s; the server's log:\n%s", strings.Join(args, " "), err, want, s.log())
	}
	return found
}

func (s *spiffa) log() []byte {
	data, _ := os.ReadFile(filepath.Join(s.home, "server.log"))
	return data
}

// check is one of spiffa doctor's.
type check struct{ Name, State, Detail, Off, Fix string }

// doctor is what spiffa doctor says, by the checks' names.
func (s *spiffa) doctor() map[string]check {
	s.t.Helper()
	said, err := s.run(commandWait, "doctor", "--json")
	var all []check
	if jsonErr := json.Unmarshal([]byte(said), &all); err != nil || jsonErr != nil {
		s.t.Fatalf("spiffa doctor --json: %v, %v", err, jsonErr)
	}
	checks := map[string]check{}
	for _, c := range all {
		checks[c.Name] = c
	}
	return checks
}

func (s *spiffa) url() string { return "http://127.0.0.1:" + strconv.Itoa(s.port) }

// get is what the server answers at path, which is to be there.
func (s *spiffa) get(path string) []byte {
	s.t.Helper()
	res, err := http.Get(s.url() + path)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK {
		s.t.Fatalf("GET %s: %s, %v\n%.300s", path, res.Status, err, data)
	}
	return data
}

// stop stops the server, and waits until its process, pid, has ended.
func (s *spiffa) stop(pid int) {
	s.t.Helper()
	s.ok(commandWait, `(?m)^stopped`, "stop")
	for until := time.Now().Add(time.Minute); proc.Alive(pid); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(until) {
			s.t.Fatalf("the server, pid %d, runs a minute after it was stopped", pid)
		}
	}
	s.ok(commandWait, `(?m)^not running`, "status")
}

// The program alone is all of Spiffa: it starts its server, which has the page
// in it, takes a picture an agent publishes from a git repository, answers for
// it and stops.
func TestABuiltSpiffa(t *testing.T) {
	s := newSpiffa(t)
	version := s.ok(commandWait, `(?m)^spiffa (\S+)\r?$`, "version")[1]
	checks := s.doctor()
	for _, name := range []string{"spiffa", "home", "remote", "git"} {
		if c := checks[name]; c.State != "ok" {
			t.Errorf("doctor before the first start says of %s: %+v", name, c)
		}
	}

	s.ok(commandWait, "^running on "+regexp.QuoteMeta(s.url())+` \(version `+regexp.QuoteMeta(version)+`\)`, "start")
	status := s.ok(commandWait, `(?m)^running on \S+ \(pid (\d+), version \S+ reviews in (.*)\)\r?\n(?:.*\n)*remote: off`, "status")
	pid, _ := strconv.Atoi(status[1])
	running := true
	defer func() {
		if running {
			_, _ = s.run(commandWait, "stop") // a failure above leaves no server behind
		}
	}()
	if status[2] != s.home {
		t.Errorf("the reviews are in %s, want %s", status[2], s.home)
	}

	page := s.get("/")
	script := regexp.MustCompile(`src="(/dist/[^"]+\.js)"`).FindSubmatch(page)
	if script == nil {
		t.Fatalf("the page names no script, so this binary has none built in (make page, then make binary):\n%.1500s", page)
	}
	if code := s.get(string(script[1])); len(code) < 1000 {
		t.Errorf("the page's script is %d bytes", len(code))
	}

	picture, err := os.ReadFile(filepath.Join("testdata", "dot.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "dot.png"), picture, 0o644); err != nil {
		t.Fatal(err)
	}
	init := exec.Command("git", "init", "--quiet")
	init.Dir, init.Env = s.dir, s.env
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	address := s.ok(commandWait, `(?m)^Published dot v1: (\S+)`, "publish", "dot", "--kind", "image", "--file", "image=dot.png", "--note", "smoke")[1]
	if want := s.url() + "/p/repo/a/dot/v/1"; address != want {
		t.Errorf("the version is at %s, want %s", address, want)
	}
	s.ok(commandWait, `(?m)^No open comments\.`, "threads", "dot")

	if os.Getenv("SPIFFA_SMOKE_SETUP") == "1" {
		s.setUp()
		status := s.ok(commandWait, `(?m)^running on \S+ \(pid (\d+)`, "status")
		pid, _ = strconv.Atoi(status[1]) // setup started the server again
	}
	s.stop(pid)
	running = false
}

// setUp has spiffa setup install what thumbnails need, and the server make the
// picture's: with node, sharp and the headless Chromium of this system.
func (s *spiffa) setUp() {
	s.t.Helper()
	s.ok(downloadWait, `(?m)^The headless Chromium works`, "setup")
	checks := s.doctor()
	for _, name := range []string{"node", "thumbnail tools", "headless browser"} {
		if c := checks[name]; c.State != "ok" {
			s.t.Errorf("doctor after setup: %+v", c)
		}
	}
	if tools := checks["thumbnail tools"].Detail; !strings.Contains(tools, s.home) {
		s.t.Errorf("the thumbnail tools are %s, want the program's own, in %s", tools, s.home)
	}
	for until := time.Now().Add(thumbWait); ; time.Sleep(200 * time.Millisecond) {
		var assets []api.AssetSummary
		if err := json.Unmarshal(s.get("/api/assets"), &assets); err != nil || len(assets) != 1 {
			s.t.Fatalf("the assets are %+v, %v; want the picture alone", assets, err)
		}
		if assets[0].Thumb != "" {
			if thumb := s.get("/api/blobs/" + assets[0].Thumb); !bytes.HasPrefix(thumb, []byte("RIFF")) {
				s.t.Errorf("the thumbnail is no WebP: %.20q", thumb)
			}
			return
		}
		if time.Now().After(until) {
			s.t.Fatalf("no thumbnail after %s; the server's log:\n%s", thumbWait, s.log())
		}
	}
}

// services are the services that spiffa install sets up, as doctor names them.
var services = map[string]string{
	"linux":   "systemd unit spiffa.service",
	"darwin":  "LaunchAgent com.timokorkalainen.spiffa.server",
	"windows": "Windows log-on task Spiffa",
}

// Spiffa install has the system run the server, and uninstall takes that back.
// It is for this user, as anyone installs it: with the standard home and port,
// which a machine that is kept may have a Spiffa on.
func TestInstallAndUninstall(t *testing.T) {
	asked, throwaway := os.Getenv("SPIFFA_SMOKE_SERVICE") == "1", os.Getenv("CI") == "true"
	if !asked {
		t.Skip("SPIFFA_SMOKE_SERVICE=1 with CI=true has it install a service for this user")
	}
	if !throwaway {
		t.Fatal("SPIFFA_SMOKE_SERVICE=1 installs a service for this user: it is for a machine that is thrown away, and needs CI=true too")
	}
	user, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	s := &spiffa{t: t, program: binary(t), dir: t.TempDir(), home: config.DefaultHome(user), port: config.DefaultPort, env: clean()}
	if _, err := os.Lstat(s.home); err == nil {
		t.Fatalf("%s is there already: this machine has a Spiffa", s.home)
	}
	if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", s.port)); err != nil {
		t.Fatalf("this machine has a Spiffa, or another program on its port: %v", err)
	} else {
		ln.Close()
	}
	service, known := services[runtime.GOOS]
	if !known {
		t.Skip("spiffa install sets up no service on " + runtime.GOOS)
	}

	uninstalled := false
	defer func() {
		if !uninstalled {
			_, _ = s.run(commandWait, "uninstall")
		}
		_, _ = s.run(commandWait, "stop")
	}()
	s.ok(downloadWait, `(?m)^Spiffa is installed from `, "install", "--agents", "none")
	s.ok(commandWait, `(?m)^running on `+regexp.QuoteMeta(s.url())+" ", "status")
	if c := s.doctor()["service"]; c.State != "ok" || !strings.HasPrefix(c.Detail, service) {
		t.Errorf("after install doctor says of the service: %+v, want %s", c, service)
	}
	s.ok(commandWait, `(?m)^Spiffa is uninstalled; its data stays in `, "uninstall")
	uninstalled = true
	if c := s.doctor()["service"]; strings.HasPrefix(c.Detail, service) {
		t.Errorf("after uninstall doctor still says of the service: %+v", c)
	}
}
