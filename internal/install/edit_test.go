package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/testenv"
)

// jsonClient is a client that keeps its settings in the JSON file at path: to
// change one of its keys it reads the file, and puts the whole of it back, at
// once by a rename, or by emptying the file first.
type jsonClient struct {
	path    string
	empties bool
	// wrote has what it wrote and has not found gone, by key.
	wrote        map[string]int
	writes, lost int
}

// settings is what the client finds in its file; it counts what is gone of what it
// wrote.
func (c *jsonClient) settings() (map[string]any, error) {
	conf := map[string]any{}
	data, err := os.ReadFile(c.path)
	if err == nil {
		err = json.Unmarshal(data, &conf)
	}
	if err != nil {
		return nil, fmt.Errorf("the client finds its file broken: %w\n%s", err, data)
	}
	if conf["theme"] != "dark" {
		return nil, fmt.Errorf("the client's theme is gone:\n%s", data)
	}
	for key, value := range c.wrote {
		if conf[key] != float64(value) {
			c.lost++
			delete(c.wrote, key)
		}
	}
	return conf, nil
}

func (c *jsonClient) change() error {
	conf, err := c.settings()
	if err != nil {
		return err
	}
	key := fmt.Sprintf("key%d", c.writes%40)
	conf[key] = c.writes
	data, err := json.MarshalIndent(conf, "", "  ")
	if err != nil {
		return err
	}
	if !c.empties {
		next := c.path + ".client"
		err = errors.Join(os.WriteFile(next, data, 0o600), os.Rename(next, c.path))
	} else {
		var f *os.File
		if f, err = os.OpenFile(c.path, os.O_WRONLY|os.O_TRUNC, 0); err != nil {
			return err
		}
		// the file is empty, then half there, for a moment
		time.Sleep(100 * time.Microsecond)
		_, first := f.Write(data[:len(data)/2])
		time.Sleep(100 * time.Microsecond)
		_, second := f.Write(data[len(data)/2:])
		err = errors.Join(first, second, f.Close())
	}
	c.wrote[key] = c.writes
	c.writes++
	return err
}

// eachClient runs a test with spiffa's hook in the settings of a client, once
// for each way in which that writes them.
func eachClient(t *testing.T, test func(t *testing.T, c *jsonClient, add func() (bool, error), remove func() error)) {
	for _, empties := range []bool{false, true} {
		t.Run(fmt.Sprintf("a client that empties the file first: %v", empties), func(t *testing.T) {
			f := newFixture(t)
			c := &jsonClient{path: f.home(".claude", "settings.json"), empties: empties, wrote: map[string]int{}}
			in, err := open(t.Context(), f.env)
			if err != nil {
				t.Fatal(err)
			}
			target, err := in.target()
			if err != nil {
				t.Fatal(err)
			}
			claude, _ := agents.Lookup("claude-code")
			add := func() (bool, error) { return in.hook(claude, target, false) }
			remove := func() error {
				it, ok := in.earlier(Item{Kind: kindAgentHook, Path: c.path})
				if !ok {
					return nil
				}
				return errors.Join(in.removeHook(it), in.forget(it))
			}
			test(t, c, add, remove)
			if entries, _ := filepath.Glob(filepath.Join(filepath.Dir(c.path), ".settings.json.spiffa-*")); len(entries) > 0 {
				t.Errorf("left beside the settings: %q", entries)
			}
		})
	}
}

// What a client writes while spiffa adds or removes its hook is there once
// spiffa is done, and so is spiffa's change, at whatever moment it comes.
func TestAWriteDuringAnEditIsKept(t *testing.T) {
	testenv.SkipOnWindows(t, "it swaps no two files in one step, so what a client writes in that moment can be lost there")
	oldWrite, oldStale := writeWait, staleWait
	writeWait, staleWait = 2*time.Second, 100*time.Millisecond // as they are in spiffa
	t.Cleanup(func() { writeWait, staleWait = oldWrite, oldStale })
	eachClient(t, func(t *testing.T, c *jsonClient, add func() (bool, error), remove func() error) {
		for round := range 20 {
			done := make(chan error)
			go func() {
				time.Sleep(time.Duration(rand.IntN(15000)) * time.Microsecond)
				done <- c.change()
			}()
			there := round%2 == 0
			var err error
			if there {
				_, err = add()
			} else {
				err = remove()
			}
			if err := errors.Join(err, <-done); err != nil {
				t.Fatal(err)
			}
			conf, err := c.settings()
			if err != nil {
				t.Fatal(err)
			}
			if c.lost > 0 {
				t.Fatalf("what the client wrote in round %d is lost", round)
			}
			if now, _ := json.Marshal(conf); strings.Contains(string(now), "spiffa inbox") != there {
				t.Fatalf("after round %d the hook is there: %v, want %v\n%s", round, !there, there, now)
			}
		}
	})
}

// A client that never rests gets no broken file, and spiffa may give up, and
// says so. Such a client may read the file in the moment in which spiffa's
// stands in for one that changed, and then writes back what it read there, so
// that now and then its own last change is lost.
func TestAClientThatNeverRests(t *testing.T) {
	testenv.SkipOnWindows(t, "it swaps no two files in one step, so what a client writes in that moment can be lost there")
	oldWrite, oldStale := writeWait, staleWait
	writeWait, staleWait = 2*time.Second, 20*time.Millisecond
	t.Cleanup(func() { writeWait, staleWait = oldWrite, oldStale })
	eachClient(t, func(t *testing.T, c *jsonClient, add func() (bool, error), remove func() error) {
		stop, done := make(chan struct{}), make(chan error)
		go func() {
			for {
				select {
				case <-stop:
					done <- nil
					return
				case <-time.After(time.Duration(1+c.writes%4) * time.Millisecond):
					if err := c.change(); err != nil {
						done <- err
						return
					}
				}
			}
		}()
		there, gaveUp := 0, 0
		try := func(err error) {
			if err != nil {
				gaveUp++
				if !strings.Contains(err.Error(), "another program keeps") {
					t.Error(err)
				}
			}
		}
		for range 20 {
			ok, err := add()
			try(err)
			if ok {
				there++
			}
			try(remove())
		}
		close(stop)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		conf, err := c.settings()
		if err != nil {
			t.Fatal(err)
		}
		if now, _ := json.Marshal(conf); gaveUp == 0 && strings.Contains(string(now), "spiffa inbox") {
			t.Errorf("the hook is back after it was taken out:\n%s", now)
		}
		if t.Logf("%d of the %d things the client wrote are lost", c.lost, c.writes); c.lost*100 > c.writes {
			t.Error("that is more than now and then")
		}
		if c.writes < 20 || there < 5 {
			t.Errorf("the client wrote %d times, and the hook was there %d times: the test tells nothing", c.writes, there)
		}
	})
}

// A client that writes after spiffa's last look and before its file is in
// place gets its own back at once, however it writes, and spiffa's change
// then goes into that.
func TestAWriteBetweenTheLooksIsPutBack(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no system but Linux and macOS swaps two files in one step")
	}
	for how, write := range map[string]func(path, text string) error{
		"by a rename": func(path, text string) error {
			return errors.Join(os.WriteFile(path+".client", []byte(text), 0o600), os.Rename(path+".client", path))
		},
		"in place": func(path, text string) error { return os.WriteFile(path, []byte(text), 0o600) },
	} {
		t.Run(how, func(t *testing.T) {
			f := newFixture(t)
			settings := f.home(".claude", "settings.json")
			changed := strings.Replace(settingsBefore, `"dark"`, `"neon"`, 1) // as long as it was
			times := 0
			otherProgram = func(at step) {
				if at != looked {
					return
				}
				if times++; times == 1 {
					if err := write(settings, changed); err != nil {
						t.Error(err)
					}
				}
			}
			t.Cleanup(func() { otherProgram = nil })
			s, err := readSettings(t.Context(), settings, jsonFormat)
			if err != nil {
				t.Fatal(err)
			}
			if replaced, err := s.replace([]byte("{}"), 0o600, true); replaced || err != nil {
				t.Errorf("replace over a file that changed: %v, %v", replaced, err)
			}
			f.wantFile(settings, changed)

			times = 0
			f.write(settings, settingsBefore, 0o600)
			f.connect(ConnectOptions{Skill: true}, "claude-code")
			f.wantFile(settings, strings.Replace(settingsAfter, `"dark"`, `"neon"`, 1))
		})
	}
}

// A client that has opened a file just as spiffa takes it out of its place
// writes into it there, where nobody would find it: that file goes back, and
// spiffa's change then goes into what the client wrote.
func TestAWriteIntoAFileTakenOutIsPutBack(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no system but Linux and macOS swaps two files in one step")
	}
	// client opens the file at a step, the first time it comes, and empties
	// and writes it once it is compared
	client := func(t *testing.T, path, text string, opens step) {
		var file *os.File
		done := false
		otherProgram = func(at step) {
			var err error
			if at == opens && file == nil && !done {
				file, err = os.OpenFile(path, os.O_WRONLY, 0)
			}
			if at == compared && file != nil {
				err = file.Truncate(0)
				_, werr := file.WriteString(text)
				if runtime.GOOS == "linux" {
					// the file's time is the one at which its opening began
					began := time.Now().Add(-time.Second)
					werr = errors.Join(werr, os.Chtimes(fmt.Sprintf("/proc/self/fd/%d", file.Fd()), began, began))
				}
				err, file, done = errors.Join(err, werr, file.Close()), nil, true
			}
			if err != nil {
				t.Error(err)
			}
		}
		t.Cleanup(func() {
			otherProgram = nil
			if !done {
				t.Error("the client never wrote: the test tells nothing")
			}
		})
	}
	neon := strings.NewReplacer(`"dark"`, `"neon"`)
	t.Run("the settings", func(t *testing.T) {
		f := newFixture(t)
		settings := f.home(".claude", "settings.json")
		client(t, settings, neon.Replace(settingsBefore), looked)
		f.connect(ConnectOptions{Skill: true}, "claude-code")
		f.wantFile(settings, neon.Replace(settingsAfter))
	})
	t.Run("what stood in for settings that changed", func(t *testing.T) {
		f := newFixture(t)
		settings := f.home(".claude", "settings.json")
		client(t, settings, neon.Replace(settingsBefore), swapped)
		second, first := otherProgram, true
		otherProgram = func(at step) {
			if at == looked && first {
				first = false
				f.write(settings, strings.Replace(settingsBefore, `"dark"`, `"pale"`, 1), 0o600)
			}
			second(at)
		}
		f.connect(ConnectOptions{Skill: true}, "claude-code")
		f.wantFile(settings, neon.Replace(settingsAfter))
	})
	t.Run("a file that spiffa made and removes", func(t *testing.T) {
		f := newFixture(t)
		hooks, mine := f.home(".codex", "hooks.json"), `{"mine": true}`
		f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "codex")
		client(t, hooks, mine, looked)
		if err := Disconnect(t.Context(), f.env, []string{"codex"}); err != nil {
			t.Fatal(err)
		}
		f.wantFile(hooks, mine)
	})
}

// A file that is empty, or does not read as a whole one, and was written a
// moment ago is waited for; so is TOML, whose start may read as a whole file,
// until it has stood still for a while. One that has been so for long is as
// it is meant to be.
func TestAHalfWrittenFileIsWaitedFor(t *testing.T) {
	old := writeWait
	writeWait = 30 * time.Second
	t.Cleanup(func() { writeWait = old })
	path := filepath.Join(t.TempDir(), "settings")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, half := range []string{"", `{"a": `} {
		write(half)
		go func() {
			time.Sleep(50 * time.Millisecond)
			_ = os.WriteFile(path, []byte(`{"a": 1}`), 0o600) // the read below tells
		}()
		if s, err := readSettings(t.Context(), path, jsonFormat); err != nil || string(s.data) != `{"a": 1}` {
			t.Errorf("a client's file that held %q reads as %q, %v", half, s.data, err)
		}
	}

	write("[a]\nb = 1\n")
	s, err := readSettings(t.Context(), path, tomlFormat)
	if err != nil || string(s.data) != "[a]\nb = 1\n" {
		t.Fatalf("the TOML reads as %q, %v", s.data, err)
	}
	if age := time.Since(s.info.ModTime()); age < steadyFor {
		t.Errorf("TOML written %v ago is taken for whole", age)
	}

	// an old file is no longer being written
	for _, f := range []format{jsonFormat, tomlFormat} {
		write("")
		long := time.Now().Add(-time.Hour)
		if err := os.Chtimes(path, long, long); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if s, err := readSettings(t.Context(), path, f); err != nil || !s.exists() || len(s.data) > 0 {
			t.Errorf("an old empty file reads as %q, %v", s.data, err)
		}
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("an old empty file was waited for %v", took)
		}
	}
}

// Two connects at once each record what they wrote: one lock in spiffa's
// home has them take turns, and install, disconnect and uninstall too.
func TestConnectsTakeTurns(t *testing.T) {
	f := newFixture(t)
	f.client("gemini")
	f.client("copilot")
	f.confined()
	ids := []string{"claude-code", "codex", "gemini-cli", "copilot"}
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() {
			env := f.env
			env.Out = new(strings.Builder)
			if _, err := Connect(t.Context(), env, []string{id}, ConnectOptions{Skill: true}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	recorded := map[string]bool{}
	for _, it := range f.items() {
		recorded[it.Client] = true
	}
	delete(recorded, "")
	if got, want := slices.Sorted(maps.Keys(recorded)), slices.Sorted(slices.Values(ids)); !slices.Equal(got, want) || !slices.Equal(f.connected(), want) {
		t.Errorf("after four connects at once install.json has items of %q, and connected are %q; want %q", got, f.connected(), want)
	}
	f.uninstall()
	for _, path := range []string{f.home(".claude.json"), f.home(".gemini", "settings.json"), f.home(".copilot", "mcp-config.json"), f.home(".codex", "config.toml")} {
		if text := f.read(path); strings.Contains(text, "spiffa") {
			t.Errorf("after uninstall %s holds\n%s", path, text)
		}
	}
}

// A kill may leave a copy of the settings beside them, under the name that
// spiffa writes by, beside the file itself where the settings are a link. The
// next edit clears it, a disconnect's too, and no file of another's.
func TestWhatAKillLeftIsCleared(t *testing.T) {
	testenv.SkipOnWindows(t, "a symlink is Unix's")
	f := newFixture(t)
	settings, dotfiles := f.home(".claude", "settings.json"), f.home("dotfiles")
	real := filepath.Join(dotfiles, "claude.json")
	if err := errors.Join(os.Mkdir(dotfiles, 0o755), os.Rename(settings, real), os.Symlink(real, settings)); err != nil {
		t.Fatal(err)
	}
	left := []string{filepath.Join(dotfiles, ".claude.json.spiffa-123"), filepath.Join(f.env.Server.Home, ".install.json.spiffa-789"), f.home(".claude", ".settings.json.spiffa-backup.spiffa-456"), f.home(".codex", ".config.toml.spiffa-789")}
	// and the last three: the backup of a file called .settings.json, what
	// spiffa writes that by, and a file whose end is no number
	others := []string{filepath.Join(dotfiles, ".claude.json.swp"), f.home(".codex", "config.toml.spiffa-mine"), filepath.Join(dotfiles, ".other.json.spiffa-1"),
		f.home(".claude", ".settings.json.spiffa-backup"), f.home(".claude", "..settings.json.spiffa-backup.spiffa-1"), f.home(".claude", ".settings.json.spiffa-1a")}
	leave := func() {
		for _, path := range append(slices.Clone(left), others...) {
			f.write(path, "a copy", 0o600)
		}
	}
	gone := func(when string) {
		t.Helper()
		for _, path := range left {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("after %s %s is still there", when, path)
			}
		}
		for _, path := range others {
			f.wantFile(path, "a copy")
		}
	}
	leave()
	f.connect(ConnectOptions{Skill: true}, "claude-code", "codex")
	gone("a connect")
	leave()
	f.connect(ConnectOptions{Skill: true}, "claude-code", "codex")
	gone("a connect with nothing to change")
	leave()
	if err := Disconnect(t.Context(), f.env, []string{"claude-code", "codex"}); err != nil {
		t.Fatal(err)
	}
	gone("a disconnect")
	f.wantFile(real, settingsBefore)
	f.wantLink(settings, real)
}

// A settings file that is empty, and was not when spiffa last saw it, is one
// that its client lost or is about to write: spiffa leaves it, and says what
// to do. One that is gone, or was empty from the start, is the user's wish.
func TestAnEmptiedFileIsLeftAlone(t *testing.T) {
	f := newFixture(t)
	f.connect(ConnectOptions{Skill: true}, "claude-code", "codex")
	settings, codex, servers := f.home(".claude", "settings.json"), f.home(".codex", "config.toml"), f.home(".claude.json")
	long := time.Now().Add(-time.Hour)
	empty := func(path string) {
		t.Helper()
		f.write(path, "", 0o600)
		if err := os.Chtimes(path, long, long); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{settings, codex, servers} {
		empty(path)
	}
	f.newCalls()
	f.out.Reset()
	reports := f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "claude-code", "codex")
	for _, path := range []string{settings, codex, servers} {
		f.wantFile(path, "")
	}
	f.wantCalls("connect over emptied files")
	if reports[0].Connected() || reports[1].Connected() {
		t.Error("a client whose settings are empty is said to be connected")
	}
	f.said("Claude Code: not connected: ~/.claude.json is empty, and had settings before. Put them back, or delete the file, and run spiffa connect claude-code again.")
	f.said("Codex: not connected: ~/.codex/config.toml is empty, and had settings before. Put them back (~/.codex/config.toml.spiffa-backup has them as they were before Spiffa's first change), or delete the file, and run spiffa connect codex again.")

	// the hook's file alone
	f.write(servers, `{"mcpServers":{"spiffa":`+wantClaudeMCP+`}}`, 0o600)
	f.out.Reset()
	f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "claude-code")
	f.wantFile(settings, "")
	f.said("Left " + settings + " as it is: it is empty, and had settings before. Put them back (" + settings + ".spiffa-backup has them as they were before Spiffa's first change), or delete the file.")

	// a disconnect leaves it too
	if err := Disconnect(t.Context(), f.env, []string{"codex"}); err != nil {
		t.Fatal(err)
	}
	f.wantFile(codex, "")

	// without the file spiffa starts it anew
	if err := os.Remove(codex); err != nil {
		t.Fatal(err)
	}
	f.connect(ConnectOptions{Skill: true}, "codex")
	f.wantFile(codex, wantCodexTable)

	// and one that was empty before spiffa came is settings like any other
	f = newFixture(t)
	codex = f.home(".codex", "config.toml")
	empty(codex)
	f.connect(ConnectOptions{Skill: true}, "codex")
	f.wantFile(codex, wantCodexTable)
}

// A settings file that a group may read is that group's still after an edit.
func TestAnEditKeepsTheGroup(t *testing.T) {
	groups, err := os.Getgroups()
	group := slices.IndexFunc(groups, func(g int) bool { return g != os.Getgid() })
	if err != nil || group < 0 {
		t.Skip("this user is in no second group")
	}
	f := newFixture(t)
	settings, codex := f.home(".claude", "settings.json"), f.home(".codex", "config.toml")
	for _, path := range []string{settings, codex} {
		if err := errors.Join(os.Chown(path, -1, groups[group]), os.Chmod(path, 0o640)); err != nil {
			t.Skipf("giving a file to the group %d: %v", groups[group], err)
		}
	}
	look := func(when string) {
		t.Helper()
		for _, path := range []string{settings, codex} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := groupOf(info); got != groups[group] || info.Mode().Perm() != 0o640 {
				t.Errorf("after %s %s has the group %d and the mode %v, want %d and 0640", when, path, got, info.Mode().Perm(), groups[group])
			}
		}
	}
	f.connect(ConnectOptions{Skill: true}, "claude-code", "codex")
	look("a connect")
	f.uninstall()
	look("an uninstall")
}

// A client that had read its file before spiffa changed it, and writes what
// it read after, undoes the change. Spiffa looks again, and makes it again:
// the hook is there after a connect, and gone after a disconnect.
func TestAStaleWriteIsMadeGood(t *testing.T) {
	f := newFixture(t)
	settings, codex := f.home(".claude", "settings.json"), f.home(".codex", "config.toml")
	stale := func(settingsText, codexText string) {
		times := map[string]int{}
		afterWrite = func(path string) {
			if times[path]++; times[path] > 2 {
				return
			}
			text := map[string]string{settings: settingsText, codex: codexText}[path]
			if err := errors.Join(os.WriteFile(path+".client", []byte(text), 0o600), os.Rename(path+".client", path)); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(func() { afterWrite = nil })
	stale(settingsBefore, codexBefore)
	f.connect(ConnectOptions{Skill: true}, "claude-code", "codex")
	f.wantFile(settings, settingsAfter)
	f.wantFile(codex, codexBefore+"\n"+wantCodexTable)
	f.wantLine("Claude Code: connected (MCP server, skill, session-start hook).")

	stale(settingsAfter, codexBefore+"\n"+wantCodexTable)
	if err := Disconnect(t.Context(), f.env, []string{"claude-code", "codex"}); err != nil {
		t.Fatal(err)
	}
	f.wantFile(settings, settingsBefore)
	f.wantFile(codex, codexBefore)
}
