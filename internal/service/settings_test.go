package service_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// fakeClock is the clock of the 2 s gate, moved by hand.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// settingsProject is a service on a fake clock and a project whose main
// checkout is a repository in a folder named demo-proj, known to it, with
// its id.
func settingsProject(t *testing.T) (*service.Service, *store.Store, *fakeClock, *gittest.Repo, string) {
	t.Helper()
	svc, st := newService(t)
	clock := &fakeClock{now: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)}
	service.SetClock(svc, clock.Now)
	made := gittest.New(t)
	dir := filepath.Join(filepath.Dir(made.Dir), "demo-proj")
	if err := os.Rename(made.Dir, dir); err != nil {
		t.Fatal(err)
	}
	r := made.Checkout(dir)
	sc, err := svc.ScopeOf(t.Context(), r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return svc, st, clock, r, sc.ID
}

// refresh reads the project's settings again, as project check does.
func refresh(t *testing.T, svc *service.Service, id string) api.Project {
	t.Helper()
	p, err := svc.RefreshSettings(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// pendingSettings are the pending settings requests.
func pendingSettings(t *testing.T, svc *service.Service) []api.Request {
	t.Helper()
	list, err := svc.Requests(t.Context(), "pending")
	if err != nil {
		t.Fatal(err)
	}
	var out []api.Request
	for _, r := range list {
		if r.Kind == "settings" {
			out = append(out, r)
		}
	}
	return out
}

// onePending is the one pending settings request.
func onePending(t *testing.T, svc *service.Service) api.Request {
	t.Helper()
	list := pendingSettings(t, svc)
	if len(list) != 1 {
		t.Fatalf("pending settings requests = %+v, want one", list)
	}
	return list[0]
}

// allowPending allows the one pending settings request as the owner.
func allowPending(t *testing.T, svc *service.Service) {
	t.Helper()
	if _, err := svc.Allow(t.Context(), owner, onePending(t, svc).ID); err != nil {
		t.Fatal(err)
	}
}

// projectNow is the project as the API answers it now, its settings not
// read again.
func projectNow(t *testing.T, svc *service.Service, id string) api.Project {
	t.Helper()
	list, err := svc.Projects(t.Context(), service.ProjectQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("no project %s in %+v", id, list)
	return api.Project{}
}

// A project with no spiffa.json files nothing and has no settings.
func TestNoFileFilesNothing(t *testing.T) {
	svc, _, _, _, id := settingsProject(t)
	p := refresh(t, svc, id)
	if p.Settings != nil || p.SettingsRequest != "" || p.SettingsError != "" || p.Handle != "demo-proj" {
		t.Errorf("the project with no file = %+v", p)
	}
	if list := pendingSettings(t, svc); len(list) != 0 {
		t.Errorf("requests filed: %+v", list)
	}
}

// A committed spiffa.json is one request, by Spiffa, which allowing makes
// the project's settings: its handle, assets path and guide.
func TestACommitFilesOneRequestAndAllowApplies(t *testing.T) {
	svc, _, _, r, id := settingsProject(t)
	r.Commit("G.md", "# Guide\n", "guide")
	r.Commit("spiffa.json", `{"name":"demo","assets":"art/assets.json","guide":"G.md"}`, "settings")
	p := refresh(t, svc, id)
	req := onePending(t, svc)
	if req.Reason != "demo-proj: settings changed" || req.Agent != "spiffa" || req.Session != "default" || req.Project != "demo-proj" ||
		req.What != "change the settings of demo-proj" {
		t.Errorf("the request = %+v", req)
	}
	ask := req.Settings
	if ask == nil || ask.Handle != "demo-proj" || ask.Widens == nil || len(ask.Widens) != 0 || ask.Before.File != "" ||
		ask.After.Files["G.md"] != "# Guide\n" || ask.Fingerprint != ask.After.Fingerprint() || ask.Heads[r.Dir] != r.Git("rev-parse", "HEAD") {
		t.Errorf("the request's settings = %+v", ask)
	}
	if p.SettingsRequest != req.ID || p.Settings != nil {
		t.Errorf("the project with its request pending = %+v", p)
	}
	allowPending(t, svc)
	p = refresh(t, svc, id)
	if p.Handle != "demo" || p.Name != "demo" || p.AssetsPath != "art/assets.json" || p.Settings == nil || p.Settings.Guide != "# Guide\n" ||
		p.Settings.ApprovedBy != "owner" || p.Settings.Fingerprint != ask.Fingerprint || p.SettingsRequest != "" {
		t.Errorf("the project once allowed = %+v, settings %+v", p, p.Settings)
	}
	if list := pendingSettings(t, svc); len(list) != 0 {
		t.Errorf("a refresh after the allow filed %+v", list)
	}
}

// A newer commit replaces the pending request.
func TestANewerCommitReplacesThePending(t *testing.T) {
	svc, _, _, r, id := settingsProject(t)
	r.Commit("spiffa.json", `{"name":"demo"}`, "one")
	refresh(t, svc, id)
	first := onePending(t, svc)
	r.Commit("spiffa.json", `{"name":"demo2"}`, "two")
	refresh(t, svc, id)
	if second := onePending(t, svc); second.Replaced != first.ID || !strings.Contains(second.Settings.After.File, "demo2") {
		t.Errorf("the second request = %+v, want it to replace %s", second, first.ID)
	}
	// reading the same commit again files nothing new
	again := refresh(t, svc, id)
	if second := onePending(t, svc); again.SettingsRequest != second.ID || second.Replaced != first.ID {
		t.Errorf("a second read of the same commit filed %+v", second)
	}
}

// A denied fingerprint is not asked again; a further change is.
func TestDeniedFingerprintIsNotAskedAgain(t *testing.T) {
	svc, _, _, r, id := settingsProject(t)
	r.Commit("spiffa.json", `{"name":"demo"}`, "one")
	refresh(t, svc, id)
	if _, err := svc.Deny(t.Context(), owner, onePending(t, svc).ID); err != nil {
		t.Fatal(err)
	}
	if p := refresh(t, svc, id); p.SettingsRequest != "" || p.Settings != nil {
		t.Errorf("the project after the deny = %+v", p)
	}
	if list := pendingSettings(t, svc); len(list) != 0 {
		t.Errorf("the denied settings were asked again: %+v", list)
	}
	r.Commit("spiffa.json", `{"name":"demo3"}`, "three")
	refresh(t, svc, id)
	if req := onePending(t, svc); !strings.Contains(req.Settings.After.File, "demo3") {
		t.Errorf("the new request = %+v", req)
	}
}

// After an approval, a change of a named file changes nothing until it is
// allowed.
func TestEditsAfterApprovalChangeNothingUntilAllowed(t *testing.T) {
	svc, _, _, r, id := settingsProject(t)
	r.Commit("G.md", "one\n", "guide")
	r.Commit("spiffa.json", `{"guide":"G.md"}`, "settings")
	refresh(t, svc, id)
	allowPending(t, svc)
	r.Commit("G.md", "two\n", "guide two")
	p := refresh(t, svc, id)
	if p.Settings == nil || p.Settings.Guide != "one\n" || p.SettingsRequest == "" {
		t.Errorf("the project with the new guide pending = %+v, settings %+v", p, p.Settings)
	}
	if req := onePending(t, svc); req.Settings.Before.Files["G.md"] != "one\n" || req.Settings.After.Files["G.md"] != "two\n" {
		t.Errorf("the request's guides = %+v", req.Settings)
	}
}

// A spiffa.json that cannot be read files nothing and keeps the approved
// settings; the project says why.
func TestBrokenFileKeepsApprovedAndFilesNothing(t *testing.T) {
	svc, _, _, r, id := settingsProject(t)
	r.Commit("spiffa.json", `{"name":"demo"}`, "settings")
	refresh(t, svc, id)
	allowPending(t, svc)
	approved := projectNow(t, svc, id).Settings.Fingerprint

	r.Commit("spiffa.json", `{"name":`, "broken")
	p := refresh(t, svc, id)
	if !strings.Contains(p.SettingsError, "spiffa.json") || p.Handle != "demo" || p.Settings == nil || p.Settings.Fingerprint != approved {
		t.Errorf("the project with bad JSON = %+v", p)
	}
	writeFile(t, r.Dir, "G.md", "not committed\n")
	r.Commit("spiffa.json", `{"name":"demo","guide":"G.md"}`, "guide not committed")
	p = refresh(t, svc, id)
	if !strings.Contains(p.SettingsError, "G.md") || p.Settings == nil || p.Settings.Fingerprint != approved {
		t.Errorf("the project with a missing guide = %+v", p)
	}
	if list := pendingSettings(t, svc); len(list) != 0 {
		t.Errorf("a broken file filed %+v", list)
	}
	r.Commit("spiffa.json", `{"name":"demo"}`, "back")
	if p := refresh(t, svc, id); p.SettingsError != "" {
		t.Errorf("the project with its approved file back = %+v", p)
	}
}

// A deleted spiffa.json is a change to ask about; a main checkout that is
// gone files nothing and fails no call.
func TestDeletedFileAsksAndMissingCheckoutDoesNot(t *testing.T) {
	svc, _, _, r, id := settingsProject(t)
	r.Commit("spiffa.json", `{"name":"demo"}`, "settings")
	refresh(t, svc, id)
	allowPending(t, svc)
	r.Git("rm", "-q", "spiffa.json")
	r.Git("commit", "-q", "-m", "no settings")
	refresh(t, svc, id)
	deletion := onePending(t, svc)
	if deletion.Settings.After.File != "" || deletion.Settings.Before.File == "" {
		t.Errorf("the deletion's request = %+v", deletion.Settings)
	}
	if err := os.Rename(r.Dir, r.Dir+"-moved"); err != nil {
		t.Fatal(err)
	}
	p, err := svc.RefreshSettings(t.Context(), id, true)
	if err != nil || p.SettingsError == "" || p.Handle != "demo" || p.Settings == nil {
		t.Errorf("the project with its checkout gone = %+v, %v", p, err)
	}
	if req := onePending(t, svc); req.ID != deletion.ID {
		t.Errorf("a missing checkout filed %+v", req)
	}
}

// countReads puts a git on PATH that logs each read of spiffa.json, after
// waiting delay, and returns how many reads it logged so far.
func countReads(t *testing.T, delay string) func() int {
	t.Helper()
	testenv.SkipOnWindows(t, "fakes git with a POSIX shell script")
	gitPath := testenv.Tool(t, "git")
	shim := t.TempDir()
	log := filepath.Join(shim, "reads")
	script := "#!/bin/sh\ncase \"$*\" in *'cat-file blob '*spiffa.json*) sleep " + delay + "; echo read >> '" + log + "' ;; esac\nexec '" +
		gitPath + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(shim, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() int {
		data, _ := os.ReadFile(log)
		return strings.Count(string(data), "read")
	}
}

// Many callers at once after HEAD moved file one request, and read
// spiffa.json about once.
func TestConcurrentRefreshFilesOne(t *testing.T) {
	reads := countReads(t, "0")
	svc, _, clock, r, _ := settingsProject(t)
	r.Commit("spiffa.json", `{"name":"demo"}`, "settings")
	clock.Advance(3 * time.Second)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := svc.ScopeOf(t.Context(), r.Dir); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	onePending(t, svc)
	if n := reads(); n < 1 || n > 2 {
		t.Errorf("spiffa.json was read %d times, want once or twice", n)
	}
}

// Forced refreshes at once, which no gate holds back, share one read
// while it runs.
func TestConcurrentForcedRefreshesShareARead(t *testing.T) {
	reads := countReads(t, "0.5")
	svc, _, _, r, id := settingsProject(t)
	r.Commit("spiffa.json", `{"name":"demo"}`, "settings")
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if _, err := svc.RefreshSettings(t.Context(), id, true); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	onePending(t, svc)
	if n := reads(); n != 1 {
		t.Errorf("spiffa.json was read %d times, want once", n)
	}
}

// Within 2 s of a read, a call reads nothing again, however HEAD moved.
func TestRefreshWaitsTwoSeconds(t *testing.T) {
	svc, _, clock, r, _ := settingsProject(t)
	r.Commit("spiffa.json", `{"name":"demo"}`, "settings")
	if _, err := svc.ScopeOf(t.Context(), r.Dir); err != nil {
		t.Fatal(err)
	}
	if list := pendingSettings(t, svc); len(list) != 0 {
		t.Errorf("a call within 2 s of the last read filed %+v", list)
	}
	clock.Advance(2 * time.Second)
	if _, err := svc.ScopeOf(t.Context(), r.Dir); err != nil {
		t.Fatal(err)
	}
	onePending(t, svc)
}

// A request replaced by a newer one is gone: allowing it writes nothing.
func TestAllowOfAReplacedRequestIsRefused(t *testing.T) {
	svc, _, _, r, id := settingsProject(t)
	r.Commit("spiffa.json", `{"name":"first"}`, "one")
	refresh(t, svc, id)
	first := onePending(t, svc)
	r.Commit("spiffa.json", `{"name":"second"}`, "two")
	refresh(t, svc, id)
	if _, err := svc.Allow(t.Context(), owner, first.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("allowing the replaced request: %v, want ErrNotFound", err)
	}
	if p := projectNow(t, svc, id); p.Settings != nil || p.Handle != "demo-proj" {
		t.Errorf("the project after the refused allow = %+v", p)
	}
	allowPending(t, svc)
	if p := projectNow(t, svc, id); p.Handle != "second" || p.Settings == nil {
		t.Errorf("the project once the newer is allowed = %+v", p)
	}
}

// Allowing checks that the approved settings are still those the request
// was filed against.
func TestAllowRechecksTheApprovedFingerprint(t *testing.T) {
	svc, st, _, r, id := settingsProject(t)
	r.Commit("spiffa.json", `{"name":"demo"}`, "settings")
	refresh(t, svc, id)
	req := onePending(t, svc)
	err := st.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SetSettings(id, store.Approval{Fingerprint: "by-hand", By: store.OwnerID, AssetsPath: "assets.json"})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.Allow(t.Context(), owner, req.ID)
	if !errors.Is(err, store.ErrConflict) || !strings.Contains(err.Error(), "changed since this request was filed") {
		t.Errorf("allowing against other approved settings: %v, want a conflict", err)
	}
	p, err := st.Project(t.Context(), id)
	if err != nil || p.Fingerprint != "by-hand" || p.Handle != "demo-proj" || p.Settings != nil {
		t.Errorf("the project after the refused allow = %+v, %v", p, err)
	}
	if still := onePending(t, svc); still.ID != req.ID {
		t.Errorf("the request after the refused allow = %+v", still)
	}
}

// A HEAD back on the approved settings withdraws the pending request: it
// asked for settings HEAD no longer has, and allowing it is refused.
func TestRevertToApprovedWithdrawsThePending(t *testing.T) {
	svc, _, _, r, id := settingsProject(t)
	r.Commit("spiffa.json", `{"name":"demo"}`, "settings")
	refresh(t, svc, id)
	allowPending(t, svc)
	r.Commit("spiffa.json", `{"name":"other"}`, "other")
	refresh(t, svc, id)
	stale := onePending(t, svc)
	r.Commit("spiffa.json", `{"name":"demo"}`, "revert")
	p := refresh(t, svc, id)
	if list := pendingSettings(t, svc); len(list) != 0 {
		t.Errorf("pending after the revert = %+v, want none", list)
	}
	if p.SettingsRequest != "" || p.Handle != "demo" {
		t.Errorf("the project after the revert = %+v", p)
	}
	if _, err := svc.Allow(t.Context(), owner, stale.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("allowing the withdrawn request: %v, want ErrNotFound", err)
	}
	if p := projectNow(t, svc, id); p.Handle != "demo" {
		t.Errorf("the project after the refused allow = %+v", p)
	}
	// the withdrawn settings are not denied: committed again, they are asked
	r.Commit("spiffa.json", `{"name":"other"}`, "other again")
	refresh(t, svc, id)
	if req := onePending(t, svc); !strings.Contains(req.Settings.After.File, "other") {
		t.Errorf("the request asked again = %+v", req)
	}
}

// A HEAD on settings denied before withdraws the pending request too.
func TestDeniedHeadWithdrawsThePending(t *testing.T) {
	svc, _, _, r, id := settingsProject(t)
	r.Commit("spiffa.json", `{"name":"denied"}`, "one")
	refresh(t, svc, id)
	if _, err := svc.Deny(t.Context(), owner, onePending(t, svc).ID); err != nil {
		t.Fatal(err)
	}
	r.Commit("spiffa.json", `{"name":"two"}`, "two")
	refresh(t, svc, id)
	onePending(t, svc)
	r.Commit("spiffa.json", `{"name":"denied"}`, "back to the denied")
	if p := refresh(t, svc, id); p.SettingsRequest != "" {
		t.Errorf("the project on the denied settings = %+v", p)
	}
	if list := pendingSettings(t, svc); len(list) != 0 {
		t.Errorf("pending on the denied settings = %+v, want none", list)
	}
}

// A guide committed in another repository after the read failed on it is
// read on the next call: the error kept that repository's HEAD too.
func TestAFixInAnotherRepositoryClearsTheError(t *testing.T) {
	svc, _, clock, r, id := settingsProject(t)
	guides := gittest.New(t)
	guide := writeFile(t, guides.Dir, "G.md", "be brief\n")
	r.Commit("spiffa.json", `{"name":"demo","guide":"`+filepath.ToSlash(guide)+`"}`, "a guide elsewhere")
	if p := refresh(t, svc, id); !strings.Contains(p.SettingsError, "G.md") {
		t.Fatalf("the project with its guide not committed = %+v", p)
	}
	guides.Commit("G.md", "be brief\n", "the guide")
	clock.Advance(3 * time.Second)
	if _, err := svc.ScopeOf(t.Context(), r.Dir); err != nil {
		t.Fatal(err)
	}
	if p := projectNow(t, svc, id); p.SettingsError != "" || p.SettingsRequest == "" {
		t.Errorf("the project once its guide is committed = %+v", p)
	}
}

// unusableApproval makes approved settings Spiffa cannot read (as a
// snapshot approved under rules since tightened) those of the project.
func unusableApproval(t *testing.T, st *store.Store, id string) {
	t.Helper()
	err := st.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SetSettings(id, store.Approval{Settings: []byte(`{"file": "{\"name\": 7}", "files": {}}`), Fingerprint: "old",
			By: store.OwnerID, AssetsPath: "assets.json"})
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Approved settings Spiffa cannot read fail no call: the project is
// listed with why, its checkouts are still read from, and a change of its
// spiffa.json keeps why rather than failing.
func TestUnusableApprovalFailsNoCall(t *testing.T) {
	svc, st, _, r, id := settingsProject(t)
	unusableApproval(t, st, id)
	if p := projectNow(t, svc, id); p.Settings != nil || !strings.Contains(p.SettingsError, "approved settings") {
		t.Errorf("the project with unusable approved settings = %+v", p)
	}
	sc, err := svc.ScopeOf(t.Context(), r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if folders, err := svc.AllowedFolders(t.Context(), sc); err != nil || !slices.Contains(folders, r.Dir) {
		t.Errorf("AllowedFolders = %v, %v; want its checkout", folders, err)
	}
	r.Commit("spiffa.json", `{"name":"demo"}`, "settings")
	p, err := svc.RefreshSettings(t.Context(), id, true)
	if err != nil || !strings.Contains(p.SettingsError, "approved settings") {
		t.Errorf("a change against unusable approved settings = %+v, %v; want the error kept", p, err)
	}
	if n := strings.Count(p.SettingsError, "the approved settings of"); n != 1 {
		t.Errorf("the settings error says why %d times, want once: %s", n, p.SettingsError)
	}
}

// An approved root Spiffa cannot resolve is left out: the project is
// listed with why, and its checkouts and other roots are still read from.
func TestUnresolvableRootIsLeftOut(t *testing.T) {
	svc, _, _, r, id := settingsProject(t)
	shared := t.TempDir()
	r.Commit("spiffa.json", `{"name":"demo","roots":["~/shared","`+filepath.ToSlash(shared)+`"]}`, "settings")
	refresh(t, svc, id)
	allowPending(t, svc)
	testenv.SetHome(t, "")
	p := projectNow(t, svc, id)
	if p.Settings == nil || !slices.Equal(p.Settings.Roots, []string{shared}) || !strings.Contains(p.SettingsError, "~/shared") {
		t.Errorf("the project with a root it cannot resolve = %+v", p)
	}
	folders, err := svc.AllowedFolders(t.Context(), service.Scope{ID: id})
	if err != nil || !slices.Contains(folders, r.Dir) || !slices.Contains(folders, shared) {
		t.Errorf("AllowedFolders = %v, %v; want its checkout and %s", folders, err, shared)
	}
	if err := publishPicture(t, svc, r.Dir, "outside", testenv.SystemFile()); !errors.Is(err, service.ErrForbidden) ||
		!strings.Contains(err.Error(), "the approved root ~/shared of demo is left out") {
		t.Errorf("publishing from outside: %v, want a refusal that says why ~/shared is left out", err)
	}
}

// A bare repository's folder can be a project's main: its settings are read
// at its HEAD, and it is no checkout, so nothing in it is publishable.
func TestBareMainHasSettingsAndNoCheckout(t *testing.T) {
	svc, st := newService(t)
	r := gittest.New(t)
	r.Commit("spiffa.json", `{"name":"atlas"}`, "settings")
	bare := filepath.Join(t.TempDir(), "atlas.git")
	r.Git("clone", "-q", "--bare", r.Dir, bare)
	err := st.Write(t.Context(), func(tx *store.Tx) error {
		_, err := tx.EnsureProject(store.Project{ID: bare, Main: bare})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if p := refresh(t, svc, bare); p.SettingsError != "" || p.SettingsRequest == "" {
		t.Errorf("the bare main's settings: error %q, request %q; want a request and no error", p.SettingsError, p.SettingsRequest)
	}
	tree := filepath.Join(testenv.TempDir(t), "tree")
	r.Git("-C", bare, "worktree", "add", "-q", tree)
	p := projectNow(t, svc, bare)
	if len(p.Checkouts) != 1 || p.Checkouts[0].Folder != tree {
		t.Errorf("checkouts = %+v, want the worktree %s alone", p.Checkouts, tree)
	}
	if got, err := svc.AllowedFolders(t.Context(), service.Scope{ID: bare}); err != nil || slices.Contains(got, bare) {
		t.Errorf("AllowedFolders = %v, %v; want no bare folder", got, err)
	}
	r.Git("-C", bare, "worktree", "remove", tree)
	if p := projectNow(t, svc, bare); len(p.Checkouts) != 0 {
		t.Errorf("checkouts with no worktree = %+v, want none", p.Checkouts)
	}
}

// A bare repository's settings follow its default branch, the one HEAD in
// its git directory names, never the branch of the worktree git lists
// first: a change committed on the default branch files a request, one on
// a worktree's other branch does not. Every worktree is still a checkout.
func TestBareRepositorySettingsFollowDefaultBranch(t *testing.T) {
	svc, _ := newService(t)
	r := gittest.New(t)
	r.Commit("spiffa.json", `{"name":"atlas"}`, "settings")
	bare := filepath.Join(t.TempDir(), "atlas.git")
	r.Git("clone", "-q", "--bare", r.Dir, bare)
	trees, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	feature, main := filepath.Join(trees, "a-feature"), filepath.Join(trees, "b-main")
	r.Git("-C", bare, "worktree", "add", "-q", "-b", "feature", feature)
	r.Git("-C", bare, "worktree", "add", "-q", main, "main")
	f, m := r.Checkout(feature), r.Checkout(main)
	f.Commit("spiffa.json", `{"name":"feature"}`, "feature settings")
	added, err := svc.AddProject(t.Context(), agent, feature)
	if err != nil {
		t.Fatal(err)
	}
	if added.Main != main || len(added.Checkouts) != 2 {
		t.Fatalf("project = %+v, want the default branch's worktree %s as main, not the first listed, and both checkouts", added, main)
	}
	if p := refresh(t, svc, added.ID); p.SettingsError != "" || p.SettingsRequest == "" {
		t.Fatalf("settings: error %q, request %q; want a request", p.SettingsError, p.SettingsRequest)
	}
	allowPending(t, svc)
	if p := projectNow(t, svc, added.ID); p.Name != "atlas" {
		t.Errorf("name = %q, want atlas, the default branch's", p.Name)
	}
	f.Commit("spiffa.json", `{"name":"feature2"}`, "feature settings again")
	if p := refresh(t, svc, added.ID); p.SettingsRequest != "" || p.SettingsError != "" {
		t.Errorf("a change on the feature branch: request %q, error %q; want none", p.SettingsRequest, p.SettingsError)
	}
	m.Commit("spiffa.json", `{"name":"atlas2"}`, "default settings")
	if p := refresh(t, svc, added.ID); p.SettingsRequest == "" {
		t.Errorf("a change on the default branch filed no request")
	}
}

// A root that is Spiffa's home, holds it or is inside it makes the settings
// unusable: no request is filed, and the settings error names Spiffa's
// home. A folder beside the home is a root as any other.
func TestRootHoldingSpiffaHomeIsUnusable(t *testing.T) {
	svc, _, _, r, id := settingsProject(t)
	home := service.HomeOf(svc)
	testenv.SetHome(t, filepath.Dir(home))
	for _, root := range []string{"~", home, filepath.Join(home, "agents")} {
		r.Commit("spiffa.json", `{"name":"demo","roots":["`+filepath.ToSlash(root)+`"]}`, "settings")
		p := refresh(t, svc, id)
		if p.SettingsRequest != "" || !strings.Contains(p.SettingsError, "Spiffa's home") {
			t.Errorf("root %s: request %q, error %q; want no request and an error naming Spiffa's home", root, p.SettingsRequest, p.SettingsError)
		}
	}
	r.Commit("spiffa.json", `{"name":"demo","roots":["~/sibling"]}`, "settings")
	if p := refresh(t, svc, id); p.SettingsRequest == "" || p.SettingsError != "" {
		t.Errorf("a root beside Spiffa's home: request %q, error %q; want a request", p.SettingsRequest, p.SettingsError)
	}
}

// A prebuilt profile whose file or folder is inside Spiffa's home is never
// stored: allowing its settings is refused, and nothing of the home is
// served as a build.
func TestPrebuiltProfileInSpiffaHomeIsRefused(t *testing.T) {
	svc, st, _, r, id := settingsProject(t)
	home := service.HomeOf(svc)
	secret := filepath.Join(home, "leak.js")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, profile := range []string{
		`{"form":"file","path":"` + filepath.ToSlash(secret) + `","entry":"leak.js"}`,
		`{"form":"file","path":"` + filepath.ToSlash(filepath.Join(home, "spiffa.db")) + `","entry":"leak.js"}`,
		`{"form":"folder","path":"` + filepath.ToSlash(home) + `","entry":"leak.js"}`,
	} {
		r.Commit("spiffa.json", `{"name":"demo","profiles":{"leak":`+profile+`}}`, "settings")
		if p := refresh(t, svc, id); p.SettingsRequest == "" {
			t.Fatalf("profile %s: no request: %q", profile, p.SettingsError)
		}
		req := onePending(t, svc)
		if _, err := svc.Allow(t.Context(), owner, req.ID); err == nil {
			t.Errorf("profile %s: allowed, want refused", profile)
		}
		if b, err := st.CurrentBuild(t.Context(), id, "leak", nil); b != nil || err != nil && !errors.Is(err, store.ErrNotFound) {
			t.Errorf("profile %s: build %+v, %v; want none", profile, b, err)
		}
		if _, err := svc.Deny(t.Context(), owner, req.ID); err != nil {
			t.Fatal(err)
		}
	}
}

// A bare project whose first listed worktree, its main folder, is gone
// still reads its settings from the bare repository.
func TestBareProjectWithItsMainGoneReadsSettings(t *testing.T) {
	svc, _ := newService(t)
	r := gittest.New(t)
	r.Commit("spiffa.json", `{"name":"atlas"}`, "settings")
	bare := filepath.Join(t.TempDir(), "atlas.git")
	r.Git("clone", "-q", "--bare", r.Dir, bare)
	tree := filepath.Join(t.TempDir(), "tree")
	r.Git("-C", bare, "worktree", "add", "-q", "-b", "feature", tree)
	added, err := svc.AddProject(t.Context(), agent, tree)
	if err != nil {
		t.Fatal(err)
	}
	r.Git("-C", bare, "worktree", "remove", tree)
	if p := refresh(t, svc, added.ID); p.SettingsError != "" || p.SettingsRequest == "" {
		t.Errorf("settings with the main worktree gone: error %q, request %q; want a request", p.SettingsError, p.SettingsRequest)
	}
}

// bareWithTrees is a bare repository whose default branch, main, commits
// spiffa.json as settings (with look.js), and a linked worktree of it for
// each branch of branches ("main" checks out main, any other a new branch),
// named a-<branch>, b-<branch>… in that order; it returns the bare folder,
// the worktrees and the project's id, as an agent in the first adds it.
func bareWithTrees(t *testing.T, svc *service.Service, settings string, branches ...string) (string, []string, string) {
	t.Helper()
	r := gittest.New(t)
	r.Commit("look.js", "export function render() {}\n", "look")
	r.Commit("spiffa.json", settings, "settings")
	bare := filepath.Join(t.TempDir(), "atlas.git")
	r.Git("clone", "-q", "--bare", r.Dir, bare)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var trees []string
	for i, b := range branches {
		tree := filepath.Join(dir, string(rune('a'+i))+"-"+b)
		if b == "main" {
			r.Git("-C", bare, "worktree", "add", "-q", tree, "main")
		} else {
			r.Git("-C", bare, "worktree", "add", "-q", "-b", b, tree)
		}
		trees = append(trees, tree)
	}
	added, err := svc.AddProject(t.Context(), agent, trees[0])
	if err != nil {
		t.Fatal(err)
	}
	return bare, trees, added.ID
}

// In a bare project, relative roots and profile paths resolve against the
// worktree on the default branch, not the first one git lists.
func TestBareRelativePathsFollowTheDefaultBranchCheckout(t *testing.T) {
	svc, st := newService(t)
	_, trees, id := bareWithTrees(t, svc,
		`{"name":"atlas","roots":["out"],"profiles":{"look":{"form":"file","path":"look.js","entry":"look.js"}}}`, "feature", "main")
	if p := refresh(t, svc, id); p.SettingsError != "" || p.SettingsRequest == "" {
		t.Fatalf("settings: error %q, request %q; want a request", p.SettingsError, p.SettingsRequest)
	}
	allowPending(t, svc)
	p := projectNow(t, svc, id)
	if p.Settings == nil || !slices.Equal(p.Settings.Roots, []string{filepath.Join(trees[1], "out")}) {
		t.Errorf("roots = %+v, want the main worktree's out", p.Settings)
	}
	look, err := st.Profile(t.Context(), id, "look")
	if err != nil || look.Path != filepath.Join(trees[1], "look.js") {
		t.Errorf("profile look = %+v, %v; want its path in the main worktree", look, err)
	}
}

// In a bare project no worktree of whose default branch is checked out,
// relative roots or profile paths make the settings unusable; absolute and
// ~ paths still work.
func TestBareRelativePathsNeedADefaultBranchCheckout(t *testing.T) {
	svc, _ := newService(t)
	_, _, id := bareWithTrees(t, svc, `{"name":"atlas","roots":["out"]}`, "feature")
	if p := refresh(t, svc, id); p.SettingsRequest != "" || !strings.Contains(p.SettingsError, "relative paths need a checkout of main") {
		t.Errorf("relative roots with no main checkout: request %q, error %q; want unusable", p.SettingsRequest, p.SettingsError)
	}
	svc2, _ := newService(t)
	_, _, id2 := bareWithTrees(t, svc2, `{"name":"atlas","roots":["~/out","`+filepath.ToSlash(testenv.Abs("/srv/art"))+`"]}`, "feature")
	if p := refresh(t, svc2, id2); p.SettingsRequest == "" || p.SettingsError != "" {
		t.Errorf("~ and absolute roots with no main checkout: request %q, error %q; want a request", p.SettingsRequest, p.SettingsError)
	}
}

// A bare project whose main folder, its first listed worktree, is gone
// still finds the worktree on its default branch for relative paths.
func TestBareRelativePathsWithTheMainWorktreeGone(t *testing.T) {
	svc, _ := newService(t)
	bare, trees, id := bareWithTrees(t, svc, `{"name":"atlas","roots":["out"]}`, "feature", "main")
	gittest.New(t).Git("-C", bare, "worktree", "remove", trees[0])
	if p := refresh(t, svc, id); p.SettingsError != "" || p.SettingsRequest == "" {
		t.Fatalf("settings with the main worktree gone: error %q, request %q; want a request", p.SettingsError, p.SettingsRequest)
	}
	allowPending(t, svc)
	if p := projectNow(t, svc, id); p.Settings == nil || !slices.Equal(p.Settings.Roots, []string{filepath.Join(trees[1], "out")}) {
		t.Errorf("roots = %+v, want the main worktree's out", p.Settings)
	}
}
