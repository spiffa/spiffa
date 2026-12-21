package install

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/config"
)

func TestAppLink(t *testing.T) {
	const base = "http://127.0.0.1:7531/"
	slug120 := strings.Repeat("a", 120)
	for local, want := range map[string]string{
		base + "a/char-06":                     "spiffa://a/char-06",
		base + "a/char-06/v/3#t-1a2b3c4d":      "spiffa://a/char-06/v/3#t-1a2b3c4d",
		base + "a/game/chars/char-06.hat/v/12": "spiffa://a/game/chars/char-06.hat/v/12",
		base + "a/x/../hero":                   "spiffa://a/hero",
		base + "a/" + slug120:                  "spiffa://a/" + slug120,
		// the addresses the server gives asset pages, in a project and in none
		base + "p/repo/a/repo/feat":                    "spiffa://p/repo/a/repo/feat",
		base + "p/my-game/a/char-06/v/3#t-1a2b3c4d":    "spiffa://p/my-game/a/char-06/v/3#t-1a2b3c4d",
		base + "p/-/a/hero/v/2":                        "spiffa://p/-/a/hero/v/2",
		base + "p/" + strings.Repeat("h", 40) + "/a/x": "spiffa://p/" + strings.Repeat("h", 40) + "/a/x",
	} {
		if got, ok := AppLink(local, base); !ok || got != want {
			t.Errorf("AppLink(%q) = %q, %t; want %q", local, got, ok, want)
		}
	}
	for _, local := range []string{
		base + "devices",
		base + "devices?pair=1",
		base + "a/../devices",
		"http://127.0.0.2:7531/a/hero",
		"http://127.0.0.1:7532/a/hero",
		"https://127.0.0.1:7531/a/hero",
		"http://u@127.0.0.1:7531/a/hero",
		base + "a/hero/v/1?from=0123abc#1",
		base + "a/hero?x=1",
		base + "a/hero?",
		base + "a/",
		base + "a",
		base + "a//x",
		base + "a/hero/",
		base + "a/.x",
		base + "a/-x",
		base + "a/Hero",
		base + "a/hero%2Fx",
		base + "a/hero#other",
		base + "a/hero#t-xyz1",
		base + "a/hero#t-12",
		base + "a/hero#",
		base + "a/hero/v/3x",
		base + "a/hero/v/",
		base + "a/" + slug120 + "a",
		base + "p/repo/",
		base + "p/repo/a/",
		base + "p/repo/assets",
		base + "p/Repo/a/hero",
		base + "p/-repo/a/hero",
		base + "p/repo-/a/hero",
		base + "p/re--po/a/hero",
		base + "p/--/a/hero",
		base + "p//a/hero",
		base + "p/re.po/a/hero",
		base + "p/" + strings.Repeat("h", 41) + "/a/x",
		base + "p/repo/a/hero?x=1",
		base + "p/repo/a/hero#other",
		base + "p/repo/a/Hero",
		base + "p/repo/a/" + slug120 + "a",
	} {
		if got, ok := AppLink(local, base); ok {
			t.Errorf("AppLink(%q) = %q, want it refused", local, got)
		}
	}
}

// hasApp has the fixture's Windows, beside this WSL, have the task that starts
// WSL for the app.
func (f *fixture) hasApp() {
	f.t.Helper()
	f.t.Setenv("SPIFFA_FAKE_TASK_XML", "1")
	f.write(filepath.Join(f.root, "tasks.json"), `{"Spiffa WSL": {"Command": "conhost.exe --headless wsl.exe -d Ubuntu --exec /bin/true"}}`, 0o644)
	f.write(filepath.Join(f.env.Server.Home, config.SettingsFile), "SPIFFA_PORT="+strconv.Itoa(testPort)+"\n", 0o600)
}

// unit writes the server's unit of this log-in session, which names home and
// port.
func (f *fixture) unit(home string, port int) {
	f.write(filepath.Join(f.env.ConfigHome, "systemd", "user", serverUnit),
		"[Service]\nEnvironment=SPIFFA_HOME="+home+"\nEnvironment=SPIFFA_PORT="+strconv.Itoa(port)+"\n", 0o644)
}

// opens has OpenInApp take link, and tells whether the app was handed it: by
// the last program that ran.
func (f *fixture) opens(link string) bool {
	f.t.Helper()
	f.confined()
	opened, err := OpenInApp(context.Background(), f.env, link)
	if err != nil {
		f.t.Fatalf("OpenInApp: %v", err)
	}
	calls := f.newCalls()
	last := []string{""}
	if len(calls) > 0 {
		last = calls[len(calls)-1]
	}
	if handed := slices.Contains([]string{"rundll32.exe", "open"}, last[0]); handed != opened || handed && last[len(last)-1] != link {
		f.t.Errorf("OpenInApp says %t, and ran\n%s", opened, callLines(calls))
	}
	return opened
}

func TestOpenInAppWhenRegistered(t *testing.T) {
	f := newFixture(t)
	f.hasApp()
	if !f.opens("spiffa://a/char-06/v/3#t-1a2b3c4d") {
		t.Error("the app did not get the link")
	}
}

func TestOpenInAppWithoutApp(t *testing.T) {
	f := newFixture(t)
	f.hasApp()
	f.confined()
	t.Setenv("SPIFFA_FAKE_NO_APP", "1")
	if opened, err := OpenInApp(context.Background(), f.env, "spiffa://a/char-06"); opened || err != nil {
		t.Fatalf("OpenInApp without the app: %t, %v", opened, err)
	}
	f.wantCalls("OpenInApp without the app", []string{"reg.exe", "query", `HKCU\Software\Classes\spiffa`})
}

// A link names no Spiffa, as any web page may open one: the app shows it in
// the one it goes to. So it gets only the links of that one: the one of this
// session's service, else the standard one.
func TestOpenInAppOnlyFromItsOwnSpiffa(t *testing.T) {
	const link = "spiffa://p/repo/a/char-06"
	f := newFixture(t)
	f.hasApp()
	home := f.env.Server.Home
	other := filepath.Join(f.root, "other")

	f.env.Server.Port = testPort + 1
	if f.opens(link) {
		t.Error("the link of a Spiffa on another port went to the app")
	}
	f.env.Server.Port = testPort
	f.env.Server.Home = other
	if f.opens(link) {
		t.Error("the link of a Spiffa of another home went to the app")
	}

	// the session's service is that one's
	f.unit(other, testPort+1)
	f.env.Server.Port = testPort + 1
	if !f.opens(link) {
		t.Error("the link of the service's Spiffa did not go to the app")
	}
	f.env.Server.Home, f.env.Server.Port = home, testPort
	if f.opens(link) {
		t.Error("the link of the standard Spiffa went to the app, which goes to the service's")
	}
}

// In WSL the app goes to the Spiffa of the distribution that the Windows task
// starts, and to one on Windows itself without the task.
func TestOpenInAppOfAnotherDistribution(t *testing.T) {
	f := newFixture(t)
	f.hasApp()
	f.env.Distro = "Debian"
	if f.opens("spiffa://a/char-06") {
		t.Error("a link of a distribution that the task does not start went to the app")
	}
	f.env.Distro = "Ubuntu"
	f.write(filepath.Join(f.root, "tasks.json"), `{}`, 0o644)
	if f.opens("spiffa://a/char-06") {
		t.Error("a link went to the app, which has no task to reach this WSL by")
	}
}

// On Windows itself the registry tells whether the app is there, with no
// reg.exe and no distribution; and what variables the app has, as the user's
// own are.
func TestOpenInAppOnWindows(t *testing.T) {
	f := newFixture(t)
	e := f.onWindows()
	e.values["SPIFFA_PORT"] = strconv.Itoa(testPort)
	before := appRegistered
	t.Cleanup(func() { appRegistered = before })
	link := "spiffa://a/char-06"
	for _, there := range []bool{false, true} {
		appRegistered = func() bool { return there }
		if opened := f.opens(link); opened != there {
			t.Errorf("OpenInApp with the app there %t: %t", there, opened)
		}
	}
	// this terminal has a variable that the app has not, or the other way round
	e.values["SPIFFA_HOME"] = filepath.Join(f.root, "other")
	if f.opens(link) {
		t.Error("a link went to the app, whose SPIFFA_HOME is another")
	}
}

// On macOS the app is known by its identifier; open fails where it is not
// installed, and the link is the browser's then.
func TestOpenInAppOnMacOS(t *testing.T) {
	f := newFixture(t)
	f.env.OS, f.env.WSL, f.env.Distro = "darwin", false, ""
	before := macOpen
	t.Cleanup(func() { macOpen = before })
	macOpen = filepath.Join(f.env.Path, "open")
	link := "spiffa://p/repo/a/char-06/v/3#t-1a2b3c4d"
	f.write(filepath.Join(f.env.LaunchAgents, launchdLabel+".plist"), "<plist><dict><key>EnvironmentVariables</key><dict>"+
		"<key>SPIFFA_HOME</key><string>"+f.env.Server.Home+"</string><key>SPIFFA_PORT</key><string>"+strconv.Itoa(testPort)+"</string></dict></dict></plist>", 0o644)
	if !f.opens(link) {
		t.Error("the app did not get the link")
	}
	t.Setenv("SPIFFA_FAKE_NO_APP", "1")
	if opened, err := OpenInApp(context.Background(), f.env, link); opened || err != nil {
		t.Fatalf("OpenInApp without the app: %t, %v", opened, err)
	}
	if calls := f.newCalls(); !slices.Equal(calls[len(calls)-1], []string{"open", "-b", config.AppID, link}) {
		t.Errorf("OpenInApp ran\n%s", callLines(calls))
	}
}

// The app names what it shares with install as install does: the task it
// starts WSL by, the port it expects Spiffa on there, and the scheme of its links, by which its installer
// registers them. Its identifier is config.AppID's test.
func TestAppNamesMatchTheApp(t *testing.T) {
	app := filepath.Join("..", "..", "app")
	source, err := os.ReadFile(filepath.Join(app, "core", "src", "launch.rs"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`pub const WSL_TASK: &str = "` + taskName + `";`, `pub const DEFAULT_PORT: u16 = ` + strconv.Itoa(config.DefaultPort) + `;`} {
		if !strings.Contains(string(source), want) {
			t.Errorf("app/core/src/launch.rs has no %s", want)
		}
	}
	data, err := os.ReadFile(filepath.Join(app, "src-tauri", "tauri.conf.json"))
	if err != nil {
		t.Fatal(err)
	}
	var conf struct {
		Plugins struct {
			DeepLink struct {
				Desktop struct{ Schemes []string }
			} `json:"deep-link"`
		}
	}
	if err := json.Unmarshal(data, &conf); err != nil {
		t.Fatal(err)
	}
	scheme := path.Base(strings.ReplaceAll(appKey, `\`, "/"))
	if got := conf.Plugins.DeepLink.Desktop.Schemes; !slices.Equal(got, []string{scheme}) {
		t.Errorf("the app's links have the schemes %q, want %q alone", got, scheme)
	}
}

func TestOpenInAppOutsideWSL(t *testing.T) {
	f := newFixture(t)
	f.confined()
	f.env.Distro = ""
	if opened, err := OpenInApp(context.Background(), f.env, "spiffa://a/char-06"); opened || err != nil {
		t.Fatalf("OpenInApp outside WSL: %t, %v", opened, err)
	}
	f.wantCalls("OpenInApp outside WSL")
}
