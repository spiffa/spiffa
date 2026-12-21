package install

import (
	"database/sql"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/layout"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// used gives f's home a database, as its first start does, with something of
// the user's in it: a paired device.
func (f *fixture) used() {
	f.t.Helper()
	f.started()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(f.env.Server.Home, "spiffa.db")))
	if err != nil {
		f.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO devices (id, principal_id, label, cookie_hash, created) SELECT 'd', id, 'tablet', x'00', created FROM principals WHERE kind = 'owner'`); err != nil {
		f.t.Fatal(err)
	}
}

// started gives f's home a database as a server makes it that nobody used yet.
func (f *fixture) started() {
	f.t.Helper()
	s, err := store.Open(f.env.Server.Home)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		f.t.Fatal(err)
	}
}

// copiedTo is the fixture of a copy of f's home, as a backup is, at home.
func (f *fixture) copiedTo(home string) *fixture {
	f.t.Helper()
	if err := os.CopyFS(home, os.DirFS(f.env.Server.Home)); err != nil {
		f.t.Fatal(err)
	}
	return f.beside(f.env.Home, home)
}

// leftAlone fails the test unless what act does, as g, changes nothing of
// what is outside g's home: no file, no service, no Windows task.
func (f *fixture) leftAlone(g *fixture, act func()) {
	f.t.Helper()
	files, tasks := f.snapshot(), f.tasks()
	g.out.Reset()
	g.newCalls()
	act()
	after := f.snapshot()
	for path := range maps.Keys(files) {
		if after[path] != files[path] {
			f.t.Errorf("%s was changed or removed", path)
		}
	}
	for path := range maps.Keys(after) {
		if _, ok := files[path]; !ok {
			f.t.Errorf("%s was made", path)
		}
	}
	if got := f.tasks(); !reflect.DeepEqual(got, tasks) {
		f.t.Errorf("the Windows tasks are %v, were %v", got, tasks)
	}
	for _, act := range g.acts() {
		if !strings.Contains(act, "show-environment") && !strings.Contains(act, "/Query") {
			f.t.Errorf("it ran %s", act)
		}
	}
}

// everywhere are the systems whose installs differ, each as it sets a fixture
// up, with the options that install all there is.
var everywhere = map[string]struct {
	set  func(f *fixture)
	opts Options
}{
	"WSL":     {func(*fixture) {}, Options{WSLConfig: true, Remote: config.RemoteQuickTunnel}},
	"macOS":   {func(f *fixture) { f.env.OS, f.env.WSL, f.env.Distro = "darwin", false, "" }, Options{Remote: config.RemoteQuickTunnel}},
	"Windows": {func(f *fixture) { f.onWindows() }, Options{}},
}

// A copy of a home, as a backup is, lists in its install.json what the first
// one's install wrote. Its uninstall takes none of that away, and says what it
// left and whose that is; the first one's then takes all of it.
func TestUninstallOfACopyLeavesTheFirstAlone(t *testing.T) {
	for system, c := range everywhere {
		for _, standard := range []bool{true, false} {
			t.Run(system+map[bool]string{true: "", false: ", another home than the standard one"}[standard], func(t *testing.T) {
				f := newFixture(t)
				c.set(f)
				if !standard {
					f.env.Server.Home = filepath.Join(f.root, "reviews")
					t.Setenv("SPIFFA_HOME", f.env.Server.Home)
					if f.env.OS == "windows" {
						if err := f.env.userEnv.set("SPIFFA_HOME", f.env.Server.Home, false); err != nil {
							t.Fatal(err)
						}
					}
				}
				before := f.snapshot()
				f.install(c.opts)
				f.used()
				path, _ := f.userPathNow()
				items := f.record().Items
				g := f.copiedTo(filepath.Join(f.root, "backup"))
				f.leftAlone(g, g.uninstall)
				if now, _ := f.userPathNow(); now != path {
					t.Errorf("the user's PATH is %q, was %q", now, path)
				}
				for _, it := range items {
					if it.Kind == kindSkillCopy || it.Kind == kindProcess {
						continue // the copy's own
					}
					name := it.Path
					if it.Kind == kindUserPath {
						name = it.Content
					}
					if !slices.ContainsFunc(strings.Split(g.out.String(), "\n"), func(line string) bool {
						return strings.HasPrefix(line, "Left ") && strings.Contains(line, name) && strings.Contains(line, "the Spiffa of "+f.env.Server.Home)
					}) {
						t.Errorf("it does not say that it left %s %s, and whose it is:\n%s", it.Kind, name, g.out)
					}
				}
				g.wantGone(filepath.Join(g.env.Server.Home, "install.json"))

				f = f.beside(f.env.Home, f.env.Server.Home)
				f.uninstall()
				after := f.snapshot()
				for path, text := range before {
					if after[path] != text && filepath.Base(path) != ".claude.json" { // its own command orders it anew
						t.Errorf("after the first one's uninstall %s is not as it was", path)
					}
				}
				if tasks := f.tasks(); len(tasks) > 0 {
					t.Errorf("after the first one's uninstall the tasks are %v", tasks)
				}
			})
		}
	}
}

// userPathNow is the Windows user's own PATH, "" where there is none.
func (f *fixture) userPathNow() (string, bool) {
	if f.env.OS != "windows" {
		return "", false
	}
	list, _, there, err := f.env.userEnv.get("Path")
	if err != nil {
		f.t.Fatal(err)
	}
	return list, there
}

// So it is with what a copy's other commands take back, and with an install
// of it: the clients of the first home stay the first one's.
func TestACopyTakesNoClientOver(t *testing.T) {
	f := newFixture(t)
	f.install(Options{NoWindows: true})
	f.used()
	g := f.copiedTo(filepath.Join(f.root, "backup"))
	for what, act := range map[string]func(){
		"disconnect": func() {
			if err := Disconnect(t.Context(), g.env, []string{"claude-code", "codex"}); err != nil {
				t.Error(err)
			}
		},
		"connect --no-hook --no-skill": func() {
			no := false
			if _, err := Connect(t.Context(), g.env, nil, ConnectOptions{Hook: &no}); err != nil {
				t.Error(err)
			}
		},
		"install": func() { g.install(Options{NoWindows: true}) },
	} {
		f.leftAlone(g, act)
		if t.Failed() {
			t.Fatalf("that was %s, which says\n%s", what, g.out)
		}
	}
}

// A home that was moved has no other Spiffa where it was: all that its
// install.json lists is its own, also an entry that names no home, which led
// to the standard one it was in.
func TestUninstallOfAMovedHomeTakesAll(t *testing.T) {
	for system, c := range everywhere {
		t.Run(system, func(t *testing.T) {
			f := newFixture(t)
			c.set(f)
			before := f.snapshot()
			f.install(c.opts)
			f.used()
			g := f.movedTo(filepath.Join(f.root, "moved"))
			g.uninstall()
			after := f.snapshot()
			for path, text := range after {
				if filepath.Base(path) == ".claude.json" { // its own command orders it anew
					if strings.Contains(text, "inbox") || strings.Contains(text, `"spiffa"`) {
						t.Errorf("after uninstall %s holds\n%s", path, text)
					}
				} else if was, ok := before[path]; !ok && !strings.HasSuffix(path, ".spiffa-backup") || ok && was != text {
					t.Errorf("after uninstall %s is there, or changed:\n%s", path, g.out)
				}
			}
			if tasks := f.tasks(); len(tasks) > 0 {
				t.Errorf("after uninstall the tasks are %v", tasks)
			}
		})
	}
}

// onMacOS is fixtureOf's on a Mac.
func onMacOS(fixtureOf func(t *testing.T) *fixture) func(t *testing.T) *fixture {
	return func(t *testing.T) *fixture {
		f := fixtureOf(t)
		everywhere["macOS"].set(f)
		return f
	}
}

// The server that a service runs holds the lock of its own home, whatever
// name that has by now. While it holds another's than this one's, the service
// is that Spiffa's, though the folder that its file names is not to be found,
// as on a disk that is away for the moment: a copy of that home takes nothing
// of it.
func TestTheServiceOfARunningServerIsNotTaken(t *testing.T) {
	for system, fixtureOf := range map[string]func(t *testing.T) *fixture{"linux": newFixture, "linux, behind a link": behindALink, "darwin": onMacOS(newFixture),
		"darwin, behind a link": onMacOS(behindALink)} {
		for what, c := range map[string]struct {
			// lock is the home whose lock the service's server holds: the
			// one it was started for, now elsewhere, or this one's
			ours bool
			runs bool
		}{"another's server runs": {false, true}, "this one's server runs, which was moved": {true, true}, "no server runs": {false, false}} {
			t.Run(system+", "+what, func(t *testing.T) {
				f := fixtureOf(t)
				f.install(Options{NoWindows: true, Remote: config.RemoteQuickTunnel})
				f.used()
				was := f.env.Server.Home
				unlock, err := filelock.Lock(t.Context(), filepath.Join(was, "lock"))
				if err != nil {
					t.Fatal(err)
				}
				defer unlock()
				if c.runs {
					t.Setenv("SPIFFA_FAKE_SERVICE_PID", strconv.Itoa(os.Getpid()))
				}
				var g *fixture
				if c.ours {
					g = f.movedTo(filepath.Join(f.root, "moved"))
				} else {
					g = f.copiedTo(filepath.Join(f.root, "backup"))
					if err := os.Rename(was, filepath.Join(f.root, "away")); err != nil {
						t.Fatal(err)
					}
				}
				takes := c.ours || !c.runs
				if !takes {
					f.leftAlone(g, func() { g.install(Options{NoWindows: true}) })
					g.said("The Spiffa of " + was + " runs as the service here")
					f.leftAlone(g, g.uninstall)
					return
				}
				g.install(Options{NoWindows: true, Agents: "none"})
				g.said("ran the Spiffa of " + was)
				if s, ok := ServerService(g.env.Server); !ok || s.Home != g.env.Server.Home {
					t.Errorf("the service is %+v, want this home's", s)
				}
			})
		}
	}
}

// A folder has a Spiffa in it, and the service stays its own, also while its
// database is a link, or the folder itself is, that leads nowhere just now,
// and while its first start has not made the database yet.
func TestAFolderWithASpiffaThatIsAway(t *testing.T) {
	for what, leave := range map[string]func(t *testing.T, was string){
		"its database is elsewhere": func(t *testing.T, was string) {
			if err := os.MkdirAll(was, 0o700); err != nil {
				t.Fatal(err)
			}
			testenv.Symlink(t, filepath.Join(t.TempDir(), "away", "spiffa.db"), filepath.Join(was, "spiffa.db"))
		},
		"the folder is elsewhere": func(t *testing.T, was string) { testenv.Symlink(t, filepath.Join(t.TempDir(), "away"), was) },
		"it was installed, and not started yet": func(t *testing.T, was string) {
			if err := os.MkdirAll(was, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(was, "install.json"), []byte(`{"items": []}`), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(what, func(t *testing.T) {
			f := newFixture(t)
			f.install(Options{NoWindows: true, Agents: "none"})
			f.used()
			was := f.env.Server.Home
			g := f.movedTo(filepath.Join(f.root, "moved"))
			leave(t, was)
			g.newCalls()
			g.install(Options{NoWindows: true, Agents: "none"})
			if acts := g.acts(); len(acts) > 0 {
				t.Errorf("install ran %q", acts)
			}
			g.said("The Spiffa of " + was + " runs as the service here")
		})
	}
}

// Whether a folder is gone for good or its disk is only away, nothing tells:
// what takes its service over says how to give that back, and it is so.
func TestAServiceThatWasTakenIsGivenBack(t *testing.T) {
	f := newFixture(t)
	opts := Options{NoWindows: true}
	f.install(opts)
	f.used()
	first := f.snapshot()
	was, away, copied := f.env.Server.Home, filepath.Join(f.root, "away"), filepath.Join(f.root, "backup")
	g := f.copiedTo(copied)
	if err := os.Rename(was, away); err != nil {
		t.Fatal(err)
	}
	g.install(opts)
	g.said("If that folder is only away, as on a disk that is not mounted, give it the service back once it is there: SPIFFA_HOME=" +
		copied + " spiffa uninstall, then SPIFFA_HOME=" + was + " spiffa install.")
	if err := os.Rename(away, was); err != nil {
		t.Fatal(err)
	}
	g.uninstall()
	f = f.beside(f.env.Home, was)
	f.install(opts)
	for path, text := range f.snapshot() {
		if !strings.HasPrefix(path, was) && first[path] != text {
			t.Errorf("%s is not as it was, but\n%s\nwas\n%s", path, text, first[path])
		}
	}
	if s, ok := ServerService(f.env.Server); !ok || s.Ours(t.Context()) != nil {
		t.Errorf("the service is %+v, want the first one's", s)
	}
}

// A log-in after a home was moved, and before its install, has the service
// start an empty Spiffa in the folder it was in. Install tells it from one
// that somebody uses, and says so; it takes the service over only when it is
// told to, and from no other.
func TestAnEmptySpiffaWhereTheHomeWas(t *testing.T) {
	moved := func(t *testing.T) (g, there *fixture, was string) {
		f := newFixture(t)
		f.install(Options{NoWindows: true})
		f.used()
		was = f.env.Server.Home
		g = f.movedTo(filepath.Join(f.root, "moved"))
		return g, f, was
	}
	opts := Options{NoWindows: true}
	t.Run("empty", func(t *testing.T) {
		g, f, was := moved(t)
		f.started()
		// its server runs
		unlock, err := filelock.Lock(t.Context(), filepath.Join(was, "lock"))
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		t.Setenv("SPIFFA_FAKE_SERVICE_PID", strconv.Itoa(os.Getpid()))
		says := "The Spiffa of " + was + " is empty, as one is that the service makes when it starts after its home was moved: " +
			"spiffa install --take-service has the service run this one instead, and leaves that folder as it is."
		f.leftAlone(g, func() { g.install(opts) })
		g.said(says)
		f.leftAlone(g, g.uninstall)
		g.said(says)

		opts := opts
		opts.TakeService = true
		g.install(opts)
		g.said("spiffa.service ran the Spiffa of " + was + ", which is empty: it runs the one of " + g.env.Server.Home + " now.")
		if s, ok := ServerService(g.env.Server); !ok || s.Ours(t.Context()) != nil {
			t.Errorf("the service is %+v, want this home's", s)
		}
		for _, path := range []string{g.home(".claude.json"), g.home(".codex", "config.toml")} {
			if text := g.read(path); !strings.Contains(text, g.env.Server.Home) {
				t.Errorf("%s does not lead to this home:\n%s", path, text)
			}
		}
		if _, err := os.Stat(filepath.Join(was, "spiffa.db")); err != nil {
			t.Errorf("the empty one's folder: %v", err)
		}
	})
	t.Run("used", func(t *testing.T) {
		g, f, was := moved(t)
		f.used()
		f.leftAlone(g, func() { g.install(opts) })
		if strings.Contains(g.out.String(), "--take-service") {
			t.Errorf("install offers to take the service of a Spiffa that is used:\n%s", g.out)
		}
		opts := opts
		opts.TakeService = true
		f.leftAlone(g, func() {
			if err := Install(t.Context(), g.env, opts); err == nil || err.Error() != "--take-service takes the service over from an empty Spiffa alone, and the Spiffa of "+was+" is not empty, or runs" {
				t.Errorf("install --take-service: %v", err)
			}
		})
	})
}

// The program's link is the first home's, which its service runs, and so is
// the skill's. An install from another program, in a copy of that home or in a
// home of its own, leaves them, says whose they are, and tells the user to move
// nothing: it goes on with its own program by that one's whole path.
func TestInstallBesideAnotherSpiffasLinks(t *testing.T) {
	for what, c := range map[string]struct {
		home func(f *fixture) *fixture
		opts Options
	}{
		"a copy, where the first one's service runs": {func(f *fixture) *fixture { return f.copiedTo(filepath.Join(f.root, "backup")) }, Options{NoWindows: true}},
		"a home of its own":                          {func(f *fixture) *fixture { return f.beside(f.env.Home, filepath.Join(f.root, "other reviews")) }, Options{NoWindows: true}},
		"a copy, with no service at all":             {func(f *fixture) *fixture { return f.copiedTo(filepath.Join(f.root, "backup")) }, Options{NoWindows: true, NoService: true}},
	} {
		t.Run(what, func(t *testing.T) {
			f := newFixture(t)
			f.install(c.opts)
			f.used()
			g := c.home(f)
			exe := filepath.Join(f.root, "another version", "spiffa")
			g.write(exe, "#!/bin/sh\n# another\n", 0o755)
			g.env.Server.Layout = layout.Layout{Exe: exe}
			f.leftAlone(g, func() { g.install(c.opts) })
			link, whose := f.home(".local", "bin", "spiffa"), "the Spiffa of "+f.env.Server.Home
			g.said("Left " + link + ": it is the one of " + whose + ". This Spiffa runs as " + exe + ".")
			if out := g.out.String(); strings.Contains(out, "move it away") || strings.Contains(out, "did not make") || !strings.Contains(out, "skills/spiffa is the one of "+whose) {
				t.Errorf("install says\n%s", out)
			}
			if target, err := LocalTarget(g.env); err != nil || target.Spiffa != exe {
				t.Errorf("the clients that this home connects start %q, %v; want %s", target.Spiffa, err, exe)
			}
			// and the first one's goes on as ever
			f = f.beside(f.env.Home, f.env.Server.Home)
			f.out.Reset()
			f.install(c.opts)
			if strings.Contains(f.out.String(), "Left "+link) {
				t.Errorf("the first one's next install says\n%s", f.out)
			}
		})
	}
}
