package install

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/svc"
	"github.com/spiffa/spiffa/internal/testenv"
)

// readPlist reads a property list as launchd does, by its XML: a dict as a
// map, an array as a slice, a string, an integer or a bool.
func readPlist(t *testing.T, text string) map[string]any {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(text))
	var value func(start xml.StartElement) any
	// next is the next element in the one that is open, or nil at its end
	next := func() *xml.StartElement {
		for {
			token, err := d.Token()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				t.Fatalf("the property list: %v\n%s", err, text)
			}
			switch token := token.(type) {
			case xml.StartElement:
				return &token
			case xml.EndElement:
				return nil
			}
		}
	}
	value = func(start xml.StartElement) any {
		switch start.Name.Local {
		case "dict":
			dict := map[string]any{}
			for key := next(); key != nil; key = next() {
				name := value(*key).(string)
				dict[name] = value(*next())
			}
			return dict
		case "array":
			list := []any{}
			for item := next(); item != nil; item = next() {
				list = append(list, value(*item))
			}
			return list
		case "true", "false":
			if next() != nil {
				t.Fatalf("a bool with something in it:\n%s", text)
			}
			return start.Name.Local == "true"
		}
		var s string
		if err := d.DecodeElement(&s, &start); err != nil {
			t.Fatal(err)
		}
		if start.Name.Local == "integer" {
			n, err := strconv.Atoi(s)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		return s
	}
	root := next()
	if root == nil || root.Name.Local != "plist" {
		t.Fatalf("no plist:\n%s", text)
	}
	dict, _ := value(*next()).(map[string]any)
	return dict
}

// The agent runs the server from the log in on, as launchd's service, with
// its home and install's PATH, whatever is in their names, and starts it
// again only after an error.
func TestPlistCarriesInstallsPath(t *testing.T) {
	testenv.SkipOnWindows(t, "macOS' paths")
	home := "/Users/u/Art & <Review> \"é\""
	env := Env{OS: "darwin", Home: "/Users/u", SystemFolders: []string{"/opt/homebrew/bin", "/Users/u/it's a <bin>"}}
	path := "/Users/u/.local/bin:/opt/homebrew/bin:/Users/u/it's a <bin>"
	env.Server.Home, env.Server.Port = home, 7531
	j, err := (&installer{env: env}).serverJob(svc.Launchd)
	if err != nil {
		t.Fatal(err)
	}
	text, err := plistText(launchdLabel, j, home+"/server.log")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"Label":                "com.timokorkalainen.spiffa.server",
		"ProgramArguments":     []any{binaryPath("/Users/u"), "serve", "--service", "launchd"},
		"EnvironmentVariables": map[string]any{"SPIFFA_HOME": home, "SPIFFA_PORT": "7531", "PATH": path},
		"RunAtLoad":            true,
		"KeepAlive":            map[string]any{"SuccessfulExit": false},
		"ThrottleInterval":     10,
		"ExitTimeOut":          600,
		"StandardOutPath":      home + "/server.log",
		"StandardErrorPath":    home + "/server.log",
	}
	if got := readPlist(t, text); !reflect.DeepEqual(got, want) {
		t.Errorf("the agent's property list holds\n%v\nwant\n%v\n%s", got, want, text)
	}
	j.env[0].value = "/Users/u/a\x01b"
	if text, err := plistText(launchdLabel, j, "/x"); err == nil || !strings.Contains(err.Error(), `\x01`) {
		t.Errorf("a home with a control character: %v, want it refused\n%s", err, text)
	}
}

// On macOS install writes the server's agent and loads it, with no systemd,
// no quick tunnel and no cloudflared. Installing again leaves it running;
// another PATH or another program loads it again. Uninstall unloads it and
// removes its file.
func TestInstallOnMacOS(t *testing.T) {
	f := newFixture(t)
	f.env.OS, f.env.WSL, f.env.Distro = "darwin", false, ""
	f.spiffaEnv("")
	domain := "gui/" + strconv.Itoa(os.Getuid())
	target := domain + "/com.timokorkalainen.spiffa.server"
	file := f.home("Library", "LaunchAgents", "com.timokorkalainen.spiffa.server.plist")
	session := []string{"launchctl", "print", domain}
	opts := Options{Agents: "none"}

	f.install(opts)
	// the first load looks for an agent of its label, whose file is gone
	load := [][]string{session, {"launchctl", "bootout", target}, {"launchctl", "print", target}, {"launchctl", "bootstrap", domain, file}}
	f.wantCalls("install", load...)
	link := f.home(".local", "bin", "spiffa")
	if got, want := f.recorded(), []string{"link " + link, "launchd-agent " + file}; !slices.Equal(got, want) {
		t.Errorf("install.json records %q, want %q", got, want)
	}
	plist := readPlist(t, f.read(file))
	if args := plist["ProgramArguments"]; !reflect.DeepEqual(args, []any{link, "serve", "--service", "launchd"}) {
		t.Errorf("the agent runs %q", args)
	}
	want := svc.Service{Kind: svc.Launchd, Name: "com.timokorkalainen.spiffa.server", Program: link, File: file,
		Home: f.env.Server.Home, Standard: standard(t)}
	if s, ok := ServerService(f.env.Server); !ok || s != want {
		t.Errorf("ServerService = %+v %v, want %+v", s, ok, want)
	}

	f.install(opts)
	f.wantCalls("the second install", session, []string{"launchctl", "print", target})

	f.env.Path = pathOf(f.programs("more", "git"), f.env.Path)
	f.install(opts)
	f.wantCalls("an install with another PATH", session, []string{"launchctl", "bootout", target}, []string{"launchctl", "bootstrap", domain, file})

	f.from(f.checkout("main"))
	f.install(opts)
	f.wantCalls("an install of another program", session, []string{"launchctl", "bootout", target}, []string{"launchctl", "bootstrap", domain, file})

	f.uninstall()
	f.wantCalls("uninstall", []string{"launchctl", "bootout", target})
	f.wantGone(file)
	f.wantGone(link)
	f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))
}

// Without a log-in session to run an agent in, as over ssh to a Mac nobody
// is logged in to, no service runs the server. An agent someone else wrote
// in its place stops install.
func TestInstallOnMacOSWithoutASession(t *testing.T) {
	f := newFixture(t)
	f.env.OS, f.env.WSL = "darwin", false
	t.Setenv("SPIFFA_FAKE_NO_SESSION", "1")
	f.install(Options{Agents: "none"})
	f.said("Spiffa starts when a command needs it")
	f.wantGone(f.env.LaunchAgents)

	t.Setenv("SPIFFA_FAKE_NO_SESSION", "")
	file := filepath.Join(f.env.LaunchAgents, launchdLabel+".plist")
	f.write(file, "someone else's", 0o644)
	if err := Install(context.Background(), f.env, Options{Agents: "none"}); err == nil || !strings.Contains(err.Error(), file) {
		t.Errorf("install over someone else's agent: %v", err)
	}
	f.wantFile(file, "someone else's")
}
