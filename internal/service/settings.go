package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/profile"
	"github.com/spiffa/spiffa/internal/projectfile"
	"github.com/spiffa/spiffa/internal/store"
)

// settingsGate is how long after a check of a project's settings a call
// that is not forced checks nothing.
const settingsGate = 2 * time.Second

// settingsReadTimeout bounds a read of a project's settings, which the
// callers that share it wait for, whichever of them gives up.
const settingsReadTimeout = 30 * time.Second

// settingsTarget is the target of the settings requests of a project.
func settingsTarget(projectID string) string {
	return "settings:" + projectID
}

// RefreshSettings reads the spiffa.json of a project at the HEAD of its
// main checkout, or of its git directory when that is a bare repository
// (settingsFolder), with the files it names (projectfile.Read), and
// returns the project. Unless forced, it reads only when that HEAD or the
// HEAD of a repository it read from last moved, and checks at most
// once in settingsGate; callers at once share one read. A snapshot whose
// fingerprint is the approved one, one denied before, or that of the
// pending request, files nothing, and the first two withdraw the pending
// request; any other files a settings request in place of the pending
// one. A main checkout that is gone, or a spiffa.json that cannot be
// read, files nothing: the project keeps why
// (SettingsError) and its approved settings.
func (s *Service) RefreshSettings(ctx context.Context, projectID string, force bool) (api.Project, error) {
	if err := s.refreshSettings(ctx, projectID, force); err != nil {
		return api.Project{}, err
	}
	p, err := s.st.Project(ctx, projectID)
	if errors.Is(err, store.ErrNotFound) {
		return api.Project{}, notFoundf("no project %s", projectID)
	}
	if err != nil {
		return api.Project{}, err
	}
	return s.apiProject(ctx, p)
}

// refreshSettings is RefreshSettings without the answer: the read that
// callers of the project at once share.
func (s *Service) refreshSettings(ctx context.Context, projectID string, force bool) error {
	key := projectID
	if force {
		key = "force\x00" + projectID
	}
	_, err, _ := s.settingsReads.Do(key, func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settingsReadTimeout)
		defer cancel()
		return nil, s.readSettings(ctx, projectID, force)
	})
	return err
}

// readSettings is the read of refreshSettings.
func (s *Service) readSettings(ctx context.Context, projectID string, force bool) error {
	now := s.now()
	if last, ok := s.settingsChecked.Load(projectID); ok && !force && now.Sub(last.(time.Time)) < settingsGate {
		return nil
	}
	s.settingsChecked.Store(projectID, now)
	p, err := s.st.Project(ctx, projectID)
	if errors.Is(err, store.ErrNotFound) {
		return notFoundf("no project %s", projectID)
	}
	if err != nil {
		return err
	}
	from := s.settingsFolder(ctx, p)
	if !force && !headsMoved(ctx, p, from) {
		return nil
	}
	if _, err := os.Stat(from); err != nil {
		return s.keepSettingsError(ctx, p, from, nil, fmt.Errorf("the main checkout %s is gone", from))
	}
	home, _ := os.UserHomeDir()
	snap, settings, heads, err := projectfile.Read(ctx, from, home)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case git.IsNotRepository(err): // a folder in no repository has no spiffa.json
		snap, settings, heads = projectfile.Snapshot{}, projectfile.Settings{}, map[string]string{from: ""}
	case err != nil:
		return s.keepSettingsError(ctx, p, from, heads, err)
	}
	base := s.baseOf(ctx, p)
	return s.st.Write(ctx, func(tx *store.Tx) error { return s.fileSettings(tx, projectID, snap, settings, heads, home, base) })
}

// checkoutBase is where the relative roots and profile paths of a project's
// settings resolve (settingsBase): dir, or err, why there is none.
type checkoutBase struct {
	dir string
	err error
}

// baseOf is the checkoutBase of p.
func (s *Service) baseOf(ctx context.Context, p store.Project) checkoutBase {
	dir, err := s.settingsBase(ctx, p)
	return checkoutBase{dir, err}
}

// check refuses settings with relative roots or profile paths when there
// is no checkout they resolve against, naming them and why.
func (b checkoutBase) check(settings projectfile.Settings) error {
	if rel := settings.Relative(); b.err != nil && len(rel) > 0 {
		return fmt.Errorf("%s: %s: %w", projectfile.FileName, strings.Join(rel, ", "), b.err)
	}
	return nil
}

// headsMoved tells whether the HEAD of from, the folder the settings of p
// are read from (settingsFolder), or of a repository its settings were
// read from last, is not the one read then; a HEAD that cannot be read is
// "".
func headsMoved(ctx context.Context, p store.Project, from string) bool {
	if _, ok := p.Heads[from]; !ok {
		return true
	}
	for top, read := range p.Heads {
		if now, _ := git.Verify(ctx, top, "HEAD"); now != read {
			return true
		}
	}
	return false
}

// keepSettingsError keeps why the settings of p cannot be read, with the
// HEAD of each repository read before it failed (read) and of from, the
// folder they are read from, now, so that they are read again once one of
// them moves, as a fix committed in the repository of a guide does.
func (s *Service) keepSettingsError(ctx context.Context, p store.Project, from string, read map[string]string, why error) error {
	heads := maps.Clone(read)
	if heads == nil {
		heads = map[string]string{}
	}
	heads[from], _ = git.Verify(ctx, from, "HEAD")
	return s.st.Write(ctx, func(tx *store.Tx) error {
		if err := tx.SetHeads(p.ID, heads); err != nil {
			return err
		}
		return tx.SetSettingsError(p.ID, why.Error())
	})
}

// fileSettings keeps heads and clears the settings error of the project,
// read as after, whose spiffa.json gives settings, and files its settings
// request unless after is approved, denied or pending already. An after
// that is approved or denied withdraws the pending request, which asks
// for settings HEAD no longer has. Approved settings Spiffa cannot use to
// ask (approvedSnapshot, Widens), and settings with a root that is
// Spiffa's home, holds it or is inside it (CheckRoots), file nothing: the
// project keeps why as its settings error, as for a spiffa.json that
// cannot be read.
func (s *Service) fileSettings(tx *store.Tx, projectID string, after projectfile.Snapshot, settings projectfile.Settings,
	heads map[string]string, home string, base checkoutBase) error {
	p, err := tx.Project(projectID)
	if err != nil {
		return err
	}
	if err := tx.SetHeads(p.ID, heads); err != nil {
		return err
	}
	if err := tx.SetSettingsError(p.ID, ""); err != nil {
		return err
	}
	fingerprint := after.Fingerprint()
	denied := false
	if fingerprint != p.Fingerprint {
		if denied, err = tx.SettingsDenied(p.ID, fingerprint); err != nil {
			return err
		}
	}
	if fingerprint == p.Fingerprint || denied {
		// HEAD is back on settings decided already: a pending request asks
		// for settings HEAD no longer has, and allowing it would apply them
		_, err := tx.WithdrawRequest(settingsTarget(p.ID), store.SpiffaID)
		return err
	}
	if err := base.check(settings); err != nil {
		return tx.SetSettingsError(p.ID, err.Error())
	}
	if err := settings.CheckRoots(base.dir, home, s.cfg.Home, false); err != nil {
		return tx.SetSettingsError(p.ID, err.Error())
	}
	pending, err := tx.PendingRequest(settingsTarget(p.ID))
	switch {
	case err == nil:
		ask, err := settingsAskOf(pending)
		if err != nil || ask.Fingerprint == fingerprint {
			return err
		}
	case !errors.Is(err, store.ErrNotFound):
		return err
	}
	before, widens, err := widensOver(p, base.dir, settings, home)
	if err != nil {
		return tx.SetSettingsError(p.ID, err.Error())
	}
	input, err := json.Marshal(api.SettingsAsk{Handle: p.Handle, Fingerprint: fingerprint, Before: before, After: after,
		Widens: orNone(widens), Heads: heads})
	if err != nil {
		return err
	}
	_, err = s.file(tx, store.Request{Kind: "settings", Target: settingsTarget(p.ID), Project: p.ID, Input: input,
		Reason: p.Handle + ": settings changed", RequestedBy: store.SpiffaID, Session: defaultSession})
	return err
}

// widensOver are the approved snapshot of p and what settings widen over
// it (projectfile.Widens); an error says why Spiffa cannot tell.
func widensOver(p store.Project, main string, settings projectfile.Settings, home string) (projectfile.Snapshot, []projectfile.Widening, error) {
	before, err := approvedSnapshot(p)
	if err != nil {
		return projectfile.Snapshot{}, nil, err
	}
	was, err := before.Settings()
	if err != nil {
		return projectfile.Snapshot{}, nil, fmt.Errorf("the approved settings of %s: %w", p.Handle, err)
	}
	widens, err := projectfile.Widens(was, settings, main, home)
	if err != nil {
		return projectfile.Snapshot{}, nil, fmt.Errorf("what the settings of %s widen: %w", p.Handle, err)
	}
	return before, widens, nil
}

// orNone is list, [] for none.
func orNone[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// approvedSnapshot is the approved snapshot of the settings of p,
// projectfile.Snapshot{} for none.
func approvedSnapshot(p store.Project) (projectfile.Snapshot, error) {
	var snap projectfile.Snapshot
	if p.Settings == nil {
		return snap, nil
	}
	if err := json.Unmarshal(p.Settings, &snap); err != nil {
		return projectfile.Snapshot{}, fmt.Errorf("reading the approved settings of %s: %w", p.ID, err)
	}
	return snap, nil
}

// settingsAskOf is what the settings request r asks, read from its input.
func settingsAskOf(r store.Request) (api.SettingsAsk, error) {
	var ask api.SettingsAsk
	if err := json.Unmarshal(r.Input, &ask); err != nil {
		return api.SettingsAsk{}, fmt.Errorf("reading settings request %s: %w", r.ID, err)
	}
	return ask, nil
}

// allowSettings makes, as who, the snapshot the settings request r asks
// for the settings of its project, once it is checked that the approved
// settings are still those it was filed against (errSettingsChanged): the
// snapshot, its fingerprint and the heads it was read at; the assets path
// and use rules it gives; the handle its name gives (store.HandleFor); and
// its profiles (ApplyProfiles), whose ids to queue a first build of it
// returns. Each prebuilt profile with no done build gets the build of its
// module, stored before the write (prebuiltModules), as the owner's record
// stores one; a module Spiffa could not store refuses the allow. A
// request decided or replaced meanwhile changes nothing, and
// DecideRequest refuses it. Settings with a root that is spiffaHome,
// Spiffa's home, holds it or is inside it (CheckRoots) are refused.
func allowSettings(tx *store.Tx, who Who, r store.Request, modules map[string]module, spiffaHome string, base checkoutBase) ([]string, error) {
	now, err := tx.Request(r.ID)
	if errors.Is(err, store.ErrNotFound) || err == nil && now.Status != "pending" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ask, err := settingsAskOf(r)
	if err != nil {
		return nil, err
	}
	p, err := tx.Project(r.Project)
	if err != nil {
		return nil, err
	}
	if p.Fingerprint != ask.Before.Fingerprint() {
		return nil, errSettingsChanged(p.Handle)
	}
	before, err := ask.Before.Settings()
	if err != nil {
		return nil, err
	}
	after, err := ask.After.Settings()
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	if err := base.check(after); err != nil {
		return nil, invalidf("%v", err)
	}
	if err := after.CheckRoots(base.dir, home, spiffaHome, true); err != nil {
		return nil, invalidf("%v", err)
	}
	queue, err := Approve(tx, p, who.Principal.ID, ask.After, ask.Heads, before, base.dir, home)
	if err != nil {
		return nil, err
	}
	for _, id := range slices.Sorted(maps.Keys(modules)) {
		m := modules[id]
		done, err := tx.HasDoneBuild(p.ID, id)
		switch {
		case err != nil:
			return nil, err
		case done:
			continue
		case m.err != nil:
			return nil, fmt.Errorf("profile %s: %w", id, m.err)
		}
		if _, err := recordOutput(tx, store.ProfileBuild{Project: p.ID, ProfileID: id, Entry: m.entry}, m.out); err != nil {
			return nil, err
		}
	}
	return queue, nil
}

// module is the module of a prebuilt profile, a file or a folder Spiffa
// does not build, as the allow of a settings request stores it before its
// write: its entry and stored output, or err, why Spiffa could not store
// it.
type module struct {
	entry string
	out   profile.Output
	err   error
}

// prebuiltModules stores the module of each prebuilt profile that the
// settings request r asks for, for the allow to record as a build of each
// that has none (allowSettings), by its id: a file's one file, a folder's
// files in its out (the folder itself when it names none) as they are now.
// Each is read from its own folder, which the owner allows with the
// settings. The caller holds the file store (files.Files.Hold) until the
// write. A request whose settings do not read stores none: allowSettings
// refuses it.
func (s *Service) prebuiltModules(ctx context.Context, r store.Request) map[string]module {
	ask, err := settingsAskOf(r)
	if err != nil {
		return nil
	}
	settings, err := ask.After.Settings()
	if err != nil {
		return nil
	}
	p, err := s.st.Project(ctx, r.Project)
	if err != nil {
		return nil
	}
	base := s.baseOf(ctx, p)
	if base.check(settings) != nil {
		return nil // allowSettings refuses it
	}
	home, _ := os.UserHomeDir()
	modules := map[string]module{}
	for id, in := range settings.Profiles {
		if len(in.Build) == 0 {
			out, err := s.storeModule(ctx, id, in, base.dir, home)
			modules[id] = module{entry: in.Entry, out: out, err: err}
		}
	}
	return modules
}

// storeModule stores the module of the prebuilt profile id, in, whose
// path main and home resolve (projectfile.Resolve), read from its folder
// alone, never from Spiffa's home (spared). What it cannot store is an
// ErrInvalid that says why.
func (s *Service) storeModule(ctx context.Context, id string, in projectfile.Profile, main, home string) (profile.Output, error) {
	at, err := projectfile.Resolve(main, home, in.Path)
	if err != nil {
		return profile.Output{}, invalidf("path %s: %v", in.Path, err)
	}
	folder, paths := filepath.Dir(at), map[string]string{in.Entry: at}
	if in.Form == "folder" {
		folder = at
		out := filepath.Join(at, cmp.Or(in.Out, "."))
		paths, err = profile.Walk(out)
		if u, ok := errors.AsType[*profile.UnreadableError](err); ok {
			return profile.Output{}, unreadable(u.Path, out, u.Err)
		}
		if err != nil {
			return profile.Output{}, invalidf("Spiffa cannot read %s: %v", out, err)
		}
	}
	allowed := folders{allowed: []string{folder}, except: s.machineFolders().except} // never Spiffa's home
	stored, err := s.storeOutput(ctx, id, in.Entry, folder, paths, allowed)
	if err != nil && !errors.Is(err, store.ErrInvalid) {
		return profile.Output{}, invalidf("%v", err)
	}
	return stored, err
}

// Approve makes, as the principal by, snap, read at heads, the settings of
// the project p, whose settings allowed until now are before; home
// resolves the paths of its profiles. It writes the snapshot, its
// fingerprint and heads; the assets path and use rules it gives; the
// handle its name gives (store.HandleFor); and its profiles
// (ApplyProfiles), whose ids to queue a first build of it returns.
func Approve(tx *store.Tx, p store.Project, by string, snap projectfile.Snapshot, heads map[string]string, before projectfile.Settings,
	main, home string) ([]string, error) {
	settings, err := snap.Settings()
	if err != nil {
		return nil, err
	}
	var snapshot json.RawMessage
	if snap.File != "" {
		if snapshot, err = json.Marshal(snap); err != nil {
			return nil, err
		}
	}
	rules := make([]store.UseRule, len(settings.UseRules))
	for i, u := range settings.UseRules {
		rules[i] = store.UseRule{Match: u.Match, Use: u.Use}
	}
	err = tx.SetSettings(p.ID, store.Approval{Settings: snapshot, Fingerprint: snap.Fingerprint(), By: by, Heads: heads,
		Name: settings.Name, AssetsPath: settings.Assets, UseRules: rules})
	if err != nil {
		return nil, err
	}
	ensure := tx.EnsureHandle
	if settings.Name != "" {
		ensure = tx.ClaimHandle // the name the owner allowed wins over a project never listed
	}
	if _, err := ensure(p.ID, store.HandleFor(settings.Name, p.Main)); err != nil {
		return nil, err
	}
	return ApplyProfiles(tx, p.ID, before, settings, main, home)
}

// queueFirstBuilds queues, once the allow of the project's settings is
// written, a build of its default arguments of each of its profiles ids,
// as BuildProfile does; on a server that runs no builds it queues none. A
// build that cannot be queued is logged: the allow stands, and the owner
// asks for the build again.
func (s *Service) queueFirstBuilds(ctx context.Context, project string, ids []string) {
	if len(ids) == 0 || s.buildsOff() {
		return
	}
	for _, id := range ids {
		p, err := s.st.Profile(ctx, project, id)
		if err == nil {
			var source json.RawMessage
			if source, err = s.sourceNote(ctx, p, nil); err == nil {
				_, err = s.builds.Queue(ctx, p, nil, source)
			}
		}
		if err != nil {
			log.Printf("queueing the first build of profile %s: %v", id, err)
		}
	}
}

// errSettingsChanged refuses to allow a settings request of the project
// handle whose approved settings are no longer those it was filed against.
func errSettingsChanged(handle string) error {
	return kindError{"the settings of " + handle + " changed since this request was filed: deny it", store.ErrConflict}
}

// projectSettings are the approved settings of p as the API answers them,
// nil for none, with why they cannot all be used: nil and why for an
// approved snapshot Spiffa cannot read, and the roots it cannot resolve,
// and those that are spiffaHome, Spiffa's home, hold it or are inside it,
// left out, each named in why. Neither fails a call: a caller shows why,
// or names it in a refusal.
func projectSettings(p store.Project, base checkoutBase, spiffaHome string) (*api.ProjectSettings, error) {
	snap, err := approvedSnapshot(p)
	if err != nil || snap.File == "" {
		return nil, err
	}
	settings, err := snap.Settings()
	if err != nil {
		return nil, fmt.Errorf("the approved settings of %s: %w", p.Handle, err)
	}
	home, _ := os.UserHomeDir()
	out := &api.ProjectSettings{Fingerprint: p.Fingerprint, Approved: p.Approved, ApprovedBy: p.ApprovedBy, File: snap.File,
		Files: snap.Files, Roots: []string{}, SceneStyles: orNone(slices.Sorted(maps.Keys(settings.SceneStyles))),
		Profiles: orNone(slices.Sorted(maps.Keys(settings.Profiles)))}
	if out.Files == nil {
		out.Files = map[string]string{}
	}
	var why []string
	for _, r := range settings.Roots {
		root, err := projectfile.Resolve(base.dir, home, r)
		if base.err != nil && slices.Contains(settings.Relative(), r) {
			err = base.err
		}
		if err != nil {
			why = append(why, fmt.Sprintf("the approved root %s of %s is left out: %v", r, p.Handle, err))
			continue
		}
		if config.Overlaps(root, spiffaHome) {
			why = append(why, fmt.Sprintf("the approved root %s of %s is left out: it is Spiffa's home %s, holds it or is inside it", r, p.Handle, spiffaHome))
			continue
		}
		out.Roots = append(out.Roots, root)
	}
	if settings.Guide != "" {
		out.Guide = snap.Files[settings.Guide]
	}
	if len(why) > 0 {
		return out, errors.New(strings.Join(why, "; "))
	}
	return out, nil
}

// SceneStyle is the scene style name of the project ref names (ScopeOf),
// as its allowed settings hold it; with no name, the one style the project
// allows, else {}. No project, or one with no allowed settings, is {}; a
// name the project does not allow is a store.ErrNotFound that names its
// styles.
func (s *Service) SceneStyle(ctx context.Context, ref, name string) (json.RawMessage, error) {
	sc, err := s.readScopeOf(ctx, ref)
	if err != nil {
		return nil, err
	}
	styles, snap, err := s.sceneStyles(ctx, sc.ID)
	if err != nil {
		return nil, err
	}
	if snap.File == "" {
		return json.RawMessage("{}"), nil
	}
	if name == "" {
		if len(styles) != 1 {
			return json.RawMessage("{}"), nil
		}
		for _, file := range styles {
			return json.RawMessage(snap.Files[file]), nil
		}
	}
	file, ok := styles[name]
	if !ok {
		return nil, notFoundf("no scene style %s in %s: %s", name, sc.Handle, stylesNamed(styles))
	}
	return json.RawMessage(snap.Files[file]), nil
}

// sceneStyles are the scene styles the allowed settings of the project
// with that id give, each name to its file, with the allowed snapshot;
// none for no project, or one with no allowed settings.
func (s *Service) sceneStyles(ctx context.Context, projectID string) (map[string]string, projectfile.Snapshot, error) {
	if projectID == "" {
		return nil, projectfile.Snapshot{}, nil
	}
	p, err := s.st.Project(ctx, projectID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, projectfile.Snapshot{}, nil
	}
	if err != nil {
		return nil, projectfile.Snapshot{}, err
	}
	snap, err := approvedSnapshot(p)
	if err != nil {
		return nil, projectfile.Snapshot{}, err
	}
	settings, err := snap.Settings()
	if err != nil {
		return nil, projectfile.Snapshot{}, fmt.Errorf("the approved settings of %s: %w", p.ID, err)
	}
	return settings.SceneStyles, snap, nil
}

// stylesNamed names the scene styles, in words: "its scene styles are a,
// b", or "it allows none".
func stylesNamed(styles map[string]string) string {
	if len(styles) == 0 {
		return "it allows none"
	}
	return "its scene styles are " + strings.Join(slices.Sorted(maps.Keys(styles)), ", ")
}
