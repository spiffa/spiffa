package service_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/projectfile"
	"github.com/spiffa/spiffa/internal/service"
)

// A folder named through the network or a device is opened for a request only
// once Spiffa knows it. The test names a checkout on its own drive as a
// device has it, \\?\C:\..., which Windows opens as it would a share's: it is
// refused by its name until spiffa project add, or in SPIFFA_ROOTS. A share
// of a machine is refused without it being asked.
func TestANetworkFolderIsOpenedOnceKnown(t *testing.T) {
	svc := foldersService(t, nil)
	r := gittest.New(t)
	device := `\\?\` + r.Dir
	refused := func(svc *service.Service, folder string) {
		t.Helper()
		const why = " is on the network, and no folder Spiffa knows: the owner runs spiffa project add "
		_, scope := svc.ScopeOf(t.Context(), folder)
		_, list := svc.ListAssets(t.Context(), service.AssetQuery{Project: folder})
		_, repo := svc.ListAssets(t.Context(), service.AssetQuery{Repo: folder})
		_, events := svc.EventScope(t.Context(), folder, "")
		_, inbox := svc.Inbox(t.Context(), agent, folder, "s")
		_, check := svc.CheckSettings(t.Context(), owner, folder)
		_, pending := svc.PendingChanges(t.Context(), folder)
		for what, err := range map[string]error{"ScopeOf": scope, "ListAssets": list, "ListAssets of a checkout": repo, "EventScope": events, "Inbox": inbox,
			"CheckSettings": check, "PendingChanges": pending} {
			if !errors.Is(err, service.ErrForbidden) || !strings.Contains(err.Error(), folder+why) {
				t.Errorf("%s of %s: %v, want it refused", what, folder, err)
			}
		}
	}
	// 192.0.2.0/24 is nobody's: asked, it would keep the test waiting
	for _, folder := range []string{device, filepath.Join(device, "sub"), `\\192.0.2.7\share\repo`, `//192.0.2.7/share/repo`, `\\?\UNC\192.0.2.7\share\repo`} {
		refused(svc, folder)
	}
	if _, err := svc.AddProject(t.Context(), owner, device); err != nil {
		t.Fatalf("adding the project: %v", err)
	}
	for _, folder := range []string{device, filepath.Join(device, ".git")} {
		if _, err := svc.ListAssets(t.Context(), service.AssetQuery{Project: folder}); err != nil {
			t.Errorf("ListAssets of %s once it is known: %v", folder, err)
		}
	}
	refused(svc, device+"-other")
	if _, err := foldersService(t, []string{filepath.Dir(r.Dir)}).ScopeOf(t.Context(), device); err != nil {
		t.Errorf("ScopeOf of %s in SPIFFA_ROOTS: %v", device, err)
	}
}

// watched is a path that Windows opens as it would one of another machine's,
// and how often that happened: a named pipe of the test's own, which knows
// each program that opens it. Asking for its attributes opens it too.
func watched(t *testing.T) (path string, opened func() int32) {
	t.Helper()
	path = fmt.Sprintf(`\\.\pipe\spiffa-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	name := windows.StringToUTF16Ptr(path)
	var n atomic.Int32
	var ended atomic.Bool
	var waiting, ready sync.WaitGroup
	const at = 8 // opens that come at once
	ready.Add(at)
	for range at {
		waiting.Go(func() {
			pipe, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX, windows.PIPE_REJECT_REMOTE_CLIENTS, at, 0, 0, 0, nil)
			ready.Done()
			if err != nil {
				t.Error(err)
				return
			}
			defer windows.CloseHandle(pipe)
			for !ended.Load() {
				// one that opened it and is gone already is told by an error
				_ = windows.ConnectNamedPipe(pipe, nil)
				n.Add(1)
				_ = windows.DisconnectNamedPipe(pipe)
			}
		})
	}
	ready.Wait()
	t.Cleanup(func() {
		ended.Store(true)
		for range at {
			for { // each takes one more
				h, err := windows.CreateFile(name, 0, 0, nil, windows.OPEN_EXISTING, 0, 0)
				if err == nil {
					windows.CloseHandle(h)
				}
				if !errors.Is(err, windows.ERROR_PIPE_BUSY) {
					break
				}
				time.Sleep(time.Millisecond)
			}
		}
		waiting.Wait()
	})
	opened = func() int32 {
		time.Sleep(50 * time.Millisecond) // the pipe hears of it a moment later
		return n.Swap(0)
	}
	for what, open := range map[string]func(){
		"os.Stat":       func() { _, _ = os.Stat(path) },
		"links.Resolve": func() { _, _ = links.Resolve(path) },
	} {
		if open(); opened() == 0 {
			t.Fatalf("the watched path hears nothing of %s: the test would tell nothing", what)
		}
	}
	return path, opened
}

// What a repository's committed spiffa.json names through the network or a
// device is not opened, whoever looks at the project: a guide and a scene
// style are refused by their names, and a root, or a profile's folder, is
// asked for as it is written and opened only once the owner allowed it.
func TestAProjectsFileOpensNoNetworkPath(t *testing.T) {
	svc := foldersService(t, nil)
	path, opened := watched(t)
	slashes := filepath.ToSlash(path)
	look := func(r *gittest.Repo) api.Project {
		t.Helper()
		p, err := svc.AddProject(t.Context(), owner, r.Dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ProjectView(t.Context(), agent, r.Dir); err != nil {
			t.Fatal(err)
		}
		if p, err = svc.CheckSettings(t.Context(), agent, r.Dir); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Projects(t.Context(), service.ProjectQuery{}); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Requests(t.Context(), ""); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for what, text := range map[string]string{
		"guide " + slashes + "/guide.md":       `{"guide": "` + slashes + `/guide.md"}`,
		"scene style sea: " + path + "/s.json": `{"sceneStyles": {"sea": ` + quoted(path+`/s.json`) + `}}`,
	} {
		r := gittest.New(t)
		r.Commit("spiffa.json", text, "settings")
		p := look(r)
		if n := opened(); n > 0 {
			t.Errorf("%s: looking at the project opened it %d times", text, n)
		}
		if want := what + ": it is on the network: "; !strings.HasPrefix(p.SettingsError, want) || p.SettingsRequest != "" {
			t.Errorf("%s: the settings error is %q, with the request %q; want it to begin %q", text, p.SettingsError, p.SettingsRequest, want)
		}
	}

	r := gittest.New(t)
	r.Commit("spiffa.json", `{"roots": ["`+slashes+`"], "profiles": {"look": {"form": "folder", "path": `+quoted(path)+`, "entry": "entry.js"}}}`, "settings")
	p := look(r)
	if n := opened(); n > 0 {
		t.Errorf("looking at a project that asks for a root and a profile there opened it %d times", n)
	}
	if p.SettingsError != "" || p.SettingsRequest == "" {
		t.Fatalf("the project is %+v, want a request for its settings", p)
	}
	list, err := svc.Requests(t.Context(), "")
	if err != nil || len(list) != 1 || list[0].Settings == nil || !slices.ContainsFunc(list[0].Settings.Widens, func(w projectfile.Widening) bool { return w.Root == path }) {
		t.Fatalf("the requests are %+v (%v), want one that asks for the root %s", list, err, path)
	}
	_, err = svc.Allow(t.Context(), owner, p.SettingsRequest) // the profile has no module there
	if n := opened(); err == nil || n == 0 {
		t.Errorf("the owner's allow: %v, and opened it %d times", err, n)
	}
}

// quoted is text in JSON.
func quoted(text string) string {
	data, _ := json.Marshal(text)
	return string(data)
}

// A path that a publish, an answer or a build names through the network or a
// device is refused by its name, unopened, unless it is in an allowed folder.
func TestAPathOnTheNetworkIsRefusedUnopened(t *testing.T) {
	svc := foldersService(t, nil)
	path, opened := watched(t)
	r := gittest.New(t)
	pic := filepath.Join(r.Dir, "a.png")
	if err := os.WriteFile(pic, []byte("\x89PNG\r\n\x1a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Commit("entry.js", "export default 1", "a module")
	r.Commit("spiffa.json", `{"profiles": {"look": {"form": "file", "path": "entry.js", "entry": "entry.js"}}}`, "settings")
	project, err := svc.CheckSettings(t.Context(), owner, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Allow(t.Context(), owner, project.SettingsRequest); err != nil {
		t.Fatal(err)
	}
	publish := func(kind string, files ...service.FileInput) error {
		_, err := svc.Publish(t.Context(), agent, r.Dir, "hero", service.PublishInput{Kind: kind, Project: r.Dir, Files: files})
		return err
	}
	if err := publish("image", service.FileInput{Path: pic, Role: "image"}); err != nil {
		t.Fatal(err)
	}
	opened()
	for _, p := range []string{path, filepath.ToSlash(path), `\\?\` + strings.TrimPrefix(path, `\\.\`)} {
		_, git := svc.Publish(t.Context(), agent, r.Dir, "notes", service.PublishInput{Kind: "text", Project: r.Dir, Git: &service.GitTextInput{Path: p}})
		_, thread := svc.NewThread(t.Context(), agent, r.Dir, "hero", service.NewThreadInput{Body: "x", Attachments: []service.AttachmentInput{{Path: p}}})
		_, build := svc.RecordBuild(t.Context(), owner, r.Dir, service.RecordBuildInput{Profile: "look", Dir: p, Entry: "entry.js"})
		for what, err := range map[string]error{
			"a build's folder": build,
			"files[].path":     publish("image", service.FileInput{Path: p, Role: "image", Name: "b.png"}),
			"a lineup":         publish("image", service.FileInput{Path: p, Role: "lineup", Name: "l.json"}),
			"git.path":         git, "an attachment": thread,
		} {
			if !errors.Is(err, service.ErrForbidden) || !strings.Contains(err.Error(), " is outside the allowed folders; ") {
				t.Errorf("%s %s: %v, want it refused as outside the allowed folders", what, p, err)
			}
		}
		if n := opened(); n > 0 {
			t.Errorf("refusing %s opened it %d times", p, n)
		}
	}
}

// A folder on the network becomes a project by the owner alone: an agent that
// could add one would have Windows log its user in to a machine it names.
func TestOnlyTheOwnerAddsANetworkFolder(t *testing.T) {
	svc := foldersService(t, nil)
	path, opened := watched(t)
	if _, err := svc.AddProject(t.Context(), agent, path); !errors.Is(err, service.ErrForbidden) || !strings.Contains(err.Error(), "only the owner can make a folder on the network a project") {
		t.Errorf("an agent adds %s: %v", path, err)
	}
	if n := opened(); n > 0 {
		t.Errorf("refusing it opened it %d times", n)
	}
	r := gittest.New(t)
	if _, err := svc.AddProject(t.Context(), agent, r.Dir); err != nil {
		t.Errorf("an agent adds a folder on a drive: %v", err)
	}
	if _, err := svc.AddProject(t.Context(), owner, `\\?\`+r.Dir); err != nil {
		t.Errorf("the owner adds %s: %v", `\\?\`+r.Dir, err)
	}
}
