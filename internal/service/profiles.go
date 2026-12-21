package service

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/profile"
	"github.com/spiffa/spiffa/internal/projectfile"
	"github.com/spiffa/spiffa/internal/store"
)

// RecordBuildInput records a build Spiffa did not make: every file in the
// folder Dir, with the module Entry among them, and a source note for
// people. The profile is the route's.
type RecordBuildInput struct {
	Profile string          `json:"-"`
	Dir     string          `json:"dir"`
	Entry   string          `json:"entry"`
	Source  json.RawMessage `json:"source"`
}

// ownerHere refuses an action to everyone but the owner, locally: a
// profile's module and build command are code that runs, so the routes are
// on the local listener only, and the service keeps to that too.
func ownerHere(who Who, action string) error {
	if err := ownerOnly(who, action); err != nil {
		return err
	}
	if !who.Local {
		return forbiddenf("only the owner on the local machine can %s", action)
	}
	return nil
}

// ApplyProfiles makes the profiles of after, the settings of the project
// that the owner allows, the project's, as the allow writes them; before
// are its settings allowed until now, and main and home resolve the
// profiles' paths (projectfile.Resolve). Each profile is checked first as
// Spiffa uses it (profileOf). An unclaimed profile of its id, which every
// project saw, is claimed (store.Tx.ClaimProfile): its builds follow it,
// so that the versions pinned to them keep them. A profile of before that
// after lacks is retired (store.Tx.RetireProfile): no longer listed, while
// its builds and pins stay. It returns the ids of the profiles Spiffa
// builds that have no done build, for the allow to queue a first build of
// each once its write is in.
func ApplyProfiles(tx *store.Tx, project string, before, after projectfile.Settings, main, home string) ([]string, error) {
	var queue []string
	for _, id := range slices.Sorted(maps.Keys(after.Profiles)) {
		p, err := profileOf(project, id, after.Profiles[id], main, home)
		if err != nil {
			return nil, fmt.Errorf("profile %s: %w", id, err)
		}
		if _, err := tx.ClaimProfile(project, id); err != nil {
			return nil, err
		}
		if _, err := tx.PutProfile(p); err != nil {
			return nil, err
		}
		if err := tx.SetProfile(project, id, store.ProfileSettings{Names: p.Names, UI: p.UI}); err != nil {
			return nil, err
		}
		if len(p.BuildCommand) == 0 {
			continue
		}
		done, err := tx.HasDoneBuild(project, id)
		if err != nil {
			return nil, err
		}
		if !done {
			queue = append(queue, id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(before.Profiles)) {
		if _, kept := after.Profiles[id]; kept {
			continue
		}
		if err := tx.RetireProfile(project, id); err != nil {
			return nil, err
		}
	}
	return queue, nil
}

// RetireProfile retires the profile id of no project (project ""), one
// registered before projects had profiles, as the owner or an agent asks
// (store.Tx.RetireProfile): no longer listed, while its builds and the
// versions pinned to them stay. One retired already stays as it was. A
// profile only projects have is refused: a project's spiffa.json retires
// its own. An unknown id is a store.ErrNotFound.
func (s *Service) RetireProfile(ctx context.Context, who Who, id string) error {
	if !who.IsOwner() && who.Principal.Kind != "agent" {
		return forbiddenf("only the owner or an agent can retire a profile")
	}
	return s.st.Write(ctx, func(tx *store.Tx) error {
		p, err := tx.Profile("", id)
		switch {
		case err == nil:
			if p.Retired != "" {
				return nil
			}
			return tx.RetireProfile("", id)
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
		claims, err := tx.ProfileClaims(id)
		if err != nil {
			return err
		}
		if len(claims) == 0 {
			return notFoundf("no profile %s", id)
		}
		return kindError{fmt.Sprintf("profile %s is a profile of %s, not of no project: retire it by removing it from the project's %s",
			id, strings.Join(claims, ", "), projectfile.FileName), store.ErrConflict}
	})
}

// profileOf is the profile id of the project as spiffa.json gives it, in,
// as the store takes it, once it has refused what Spiffa could not use
// that only the files tell (what the file alone tells, projectfile refuses
// when it reads it): a build's output folder it may not empty
// (checkBuildOut) and a ui file it cannot read (projectfile.UI). What in
// leaves out is the store's default: the id as its title, 900 seconds, the
// kind model, no default-for, no export names and no presentation config.
func profileOf(project, id string, in projectfile.Profile, main, home string) (store.Profile, error) {
	path, err := projectfile.Resolve(main, home, in.Path)
	if err != nil {
		return store.Profile{}, invalidf("path %s: %v", in.Path, err)
	}
	p := store.Profile{Project: project, ID: id, Title: cmp.Or(strings.TrimSpace(in.Title), id), Form: in.Form, Path: path, Entry: in.Entry,
		Out: in.Out, BuildCommand: in.Build, ArgDefaults: in.Args, TimeoutSec: cmp.Or(in.TimeoutSec, store.DefaultTimeoutSec),
		Kinds: in.Kinds, DefaultFor: in.DefaultFor, Names: objectOr(given(in.Names))}
	if len(p.Kinds) == 0 {
		p.Kinds = store.DefaultKinds()
	}
	if p.DefaultFor == nil {
		p.DefaultFor = []string{}
	}
	if len(p.BuildCommand) > 0 {
		if err := checkBuildOut(path, p.Out); err != nil {
			return store.Profile{}, err
		}
	}
	folder := path
	if p.Form == "file" {
		folder = filepath.Dir(path)
	}
	ui, err := projectfile.UI(in, folder)
	if err != nil {
		return store.Profile{}, invalidf("%v", err)
	}
	p.UI = objectOr(ui)
	return p, nil
}

// objectOr is a JSON object, {} for none.
func objectOr(object json.RawMessage) json.RawMessage {
	if len(object) == 0 {
		return json.RawMessage("{}")
	}
	return object
}

// outRefused refuses an output folder that is not a relative path inside
// the profile's folder.
func outRefused(out string) error {
	return invalidf("out %q: give the folder the build writes, inside the profile's folder", out)
}

// entryRefused refuses an entry module that is not a .js file inside the
// output folder.
func entryRefused(entry string) error {
	return invalidf("entry %q: give the module's file in the output folder, ending .js", entry)
}

// checkRelative refuses, as refused does, a path of the flag name that is
// not a relative path inside its folder, and one that is but is not
// written as its clean form, such as ./entry.js, dist/ or out/../out: a
// build's files are named by their clean paths, so it would name none.
func checkRelative(name, p string, refused func(string) error) error {
	if !filepath.IsLocal(p) {
		return refused(p)
	}
	if clean := path.Clean(p); clean != p {
		return invalidf("%s %q: write it as %q", name, p, clean)
	}
	return nil
}

// checkEntry refuses an entry module that is not a .js file inside the
// output folder, written as its clean path.
func checkEntry(entry string) error {
	if err := checkRelative("entry", entry, entryRefused); err != nil {
		return err
	}
	if filepath.Ext(entry) != ".js" {
		return entryRefused(entry)
	}
	return nil
}

// checkBuildOut refuses the output folder out of a folder dir that Spiffa
// builds, unless it is a folder in dir that the build writes in its copy
// of dir and nothing else: written as its clean path, not dir itself, not
// in a node_modules, which a build's copy links to dir's own, and not
// through a link, which the copy keeps as a link. Spiffa removes and stores
// what is in the output folder, so it must be the copy's own. The output
// folder itself may be a link in dir: the copy leaves it out, and the
// build writes it afresh.
func checkBuildOut(dir, out string) error {
	if err := checkRelative("out", out, outRefused); err != nil {
		return err
	}
	parts := strings.Split(out, "/")
	switch {
	case out == ".":
		return invalidf("out %q: give the folder the build writes, inside the profile's folder, not the folder itself", out)
	case slices.Contains(parts, "node_modules"):
		return invalidf("out %q: a build's copy links node_modules to the profile's own: give a folder outside node_modules", out)
	}
	for i := 1; i < len(parts); i++ {
		part := path.Join(parts[:i]...)
		info, err := os.Lstat(filepath.Join(dir, part))
		if err != nil {
			break // the build makes the rest
		}
		if links.Is(info) {
			return invalidf("out %q: %s is a link: give a folder the build writes that no link leads to", out, part)
		}
	}
	return nil
}

// unreadable refuses a folder that Spiffa cannot list, at rel in the folder
// that where names, for why.
func unreadable(rel, where string, why error) error {
	if rel == "." {
		return invalidf("Spiffa cannot read %s: %v", where, why)
	}
	return invalidf("Spiffa cannot read %s in %s: %v", rel, where, why)
}

// folder is p, an absolute path, cleaned, once it is known to be a folder
// inside the allowed folders, as named and as its symlinks lead.
func (s *Service) folder(p string, allowed folders) (string, error) {
	if !filepath.IsAbs(p) {
		return "", invalidf("%s is not an absolute path", p)
	}
	dir := filepath.Clean(p)
	if err := allowed.spared(dir); err != nil {
		return "", err
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", invalidf("no folder at %s", dir)
	}
	if !files.InRoots(dir, allowed.allowed) {
		return "", allowed.outside(fmt.Errorf("%s is %w", dir, files.ErrOutsideRoots))
	}
	return dir, nil
}

// storeOutput stores the files of a build of a profile that Spiffa did not
// make, read from the allowed folders, and its manifest
// (profile.StoreOutput), for a caller that holds the file store
// (files.Files.Hold) until the write that records them. dir is where they
// are, for the words of a refusal.
func (s *Service) storeOutput(ctx context.Context, profileID, entry, dir string, paths map[string]string, allowed folders) (profile.Output, error) {
	out, err := profile.StoreOutput(ctx, s.fs, profileID, entry, paths, nil, func(p string) (files.Blob, error) {
		if err := allowed.spared(p); err != nil {
			return files.Blob{}, err
		}
		return s.fs.IngestPath(ctx, p, allowed.allowed)
	})
	switch {
	case errors.Is(err, profile.ErrNoEntry):
		return profile.Output{}, invalidf("%v in %s", err, dir)
	case errors.Is(err, files.ErrOutsideRoots), errors.Is(err, files.ErrBadPath):
		return profile.Output{}, allowed.refusal(err)
	}
	return out, err
}

// recordOutput records a stored build that Spiffa did not make, b, with its
// blobs, done and recorded.
func recordOutput(tx *store.Tx, b store.ProfileBuild, out profile.Output) (store.ProfileBuild, error) {
	for _, blob := range out.Blobs {
		if err := tx.AddBlob(blob); err != nil {
			return store.ProfileBuild{}, err
		}
	}
	b.Manifest, b.Output = out.Manifest.Hash, out.Hash
	return tx.RecordBuild(b)
}

// given is JSON a request gave, nil for none: a field left out, or null as
// for the fields that are pointers.
func given(raw json.RawMessage) json.RawMessage {
	if string(raw) == "null" {
		return nil
	}
	return raw
}

// Profiles lists the profiles of the project ref names (readScopeOf, which
// learns no project) and the unclaimed ones that draw kind (every one for
// ""), each with its current build.
func (s *Service) Profiles(ctx context.Context, project, kind string) ([]api.Profile, error) {
	sc, err := s.readScopeOf(ctx, project)
	if err != nil {
		return nil, err
	}
	list, err := s.st.Profiles(ctx, sc.ID, kind)
	if err != nil {
		return nil, err
	}
	out := make([]api.Profile, 0, len(list))
	for _, p := range list {
		ap, err := s.withCurrent(ctx, p)
		if err != nil {
			return nil, err
		}
		out = append(out, ap)
	}
	return out, nil
}

// profileNamed is the registered profile id the project with that id sees
// (store.Profile): its own, else the unclaimed one; an unknown one is a
// store.ErrNotFound that names it.
func (s *Service) profileNamed(ctx context.Context, projectID, id string) (store.Profile, error) {
	p, err := s.st.Profile(ctx, projectID, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Profile{}, notFoundf("no profile %s", id)
	}
	return p, err
}

// apiProfile is the profile id the project with that id sees as the API
// answers it.
func (s *Service) apiProfile(ctx context.Context, projectID, id string) (api.Profile, error) {
	p, err := s.profileNamed(ctx, projectID, id)
	if err != nil {
		return api.Profile{}, err
	}
	return s.withCurrent(ctx, p)
}

// withCurrent is p as the API answers it, with its newest done build of
// the default arguments.
func (s *Service) withCurrent(ctx context.Context, p store.Profile) (api.Profile, error) {
	out := api.Profile{ID: p.ID, Title: p.Title, Form: p.Form, Kinds: p.Kinds, DefaultFor: p.DefaultFor, Names: p.Names, UI: p.UI,
		ArgDefaults: p.ArgDefaults, Buildable: len(p.BuildCommand) > 0}
	current, err := s.st.CurrentBuild(ctx, p.Project, p.ID, nil)
	if err != nil {
		return api.Profile{}, err
	}
	if current != nil {
		b := apiBuild(*current)
		out.Current = &b
	}
	return out, nil
}

// apiBuild is a build as the API answers it, with the addresses of its
// entry module and its log.
func apiBuild(b store.ProfileBuild) api.ProfileBuild {
	out := api.ProfileBuild{ID: b.ID, Profile: b.ProfileID, Build: b.Output, State: b.State, Args: b.Args, Recorded: b.Recorded,
		Entry: b.Entry, Error: b.Error, Started: b.Started, Finished: b.Finished, Source: b.Source, Meta: b.Meta}
	if b.Output != "" && b.Entry != "" {
		out.EntryURL = buildFileURL(b.ProfileID, b.Output, b.Entry)
	}
	if b.Log != "" {
		out.LogURL = "/api/blobs/" + b.Log + "?name=build.log"
	}
	return out
}

// apiBuilds are builds as the API answers them (apiBuild), each queued one
// with how many builds the lane runs before it (Ahead, store.BuildQueue).
func (s *Service) apiBuilds(ctx context.Context, builds ...store.ProfileBuild) ([]api.ProfileBuild, error) {
	out := make([]api.ProfileBuild, len(builds))
	var queue []string
	var read bool
	for i, b := range builds {
		out[i] = apiBuild(b)
		if b.State != "queued" {
			continue
		}
		if !read {
			var err error
			if queue, err = s.st.BuildQueue(ctx); err != nil {
				return nil, err
			}
			read = true
		}
		// a build ended since it was read is no longer in the queue
		out[i].Ahead = max(0, slices.Index(queue, b.ID))
	}
	return out, nil
}

// buildFileURL is where a file of a done build is served: under the
// build's output hash, beside the other files it made, so that a module's
// relative imports load them.
func buildFileURL(profileID, output, file string) string {
	parts := strings.Split(file, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return "/api/profiles/" + url.PathEscape(profileID) + "/builds/" + output + "/files/" + strings.Join(parts, "/")
}

// Build is a build of a profile, by its id or its output hash, or the build
// it is the same as.
func (s *Service) Build(ctx context.Context, profileID, build string) (api.ProfileBuild, error) {
	b, err := s.buildOf(ctx, profileID, build)
	if err != nil {
		return api.ProfileBuild{}, err
	}
	return s.apiBuildOf(ctx, b)
}

// apiBuildOf is one build as the API answers it (apiBuilds).
func (s *Service) apiBuildOf(ctx context.Context, b store.ProfileBuild) (api.ProfileBuild, error) {
	out, err := s.apiBuilds(ctx, b)
	if err != nil {
		return api.ProfileBuild{}, err
	}
	return out[0], nil
}

// buildOf is a build of the profile, by its id or its output hash; one of
// another profile is not there.
func (s *Service) buildOf(ctx context.Context, profileID, build string) (store.ProfileBuild, error) {
	b, err := s.st.Build(ctx, build)
	if errors.Is(err, store.ErrNotFound) || err == nil && b.ProfileID != profileID {
		return store.ProfileBuild{}, notFoundf("no build %s of %s", build, profileID)
	}
	return b, err
}

// Builds lists the builds of the profile the project ref names sees
// (profileNamed), the newest first, at most limit (0 is every one).
func (s *Service) Builds(ctx context.Context, project, profileID string, limit int) ([]api.ProfileBuild, error) {
	sc, err := s.readScopeOf(ctx, project)
	if err != nil {
		return nil, err
	}
	p, err := s.profileNamed(ctx, sc.ID, profileID)
	if err != nil {
		return nil, err
	}
	list, err := s.st.Builds(ctx, p.Project, p.ID, limit)
	if err != nil {
		return nil, err
	}
	return s.apiBuilds(ctx, list...)
}

// RecordBuild stores a build of a profile that Spiffa did not make, the
// owner's, locally only: every file in the folder, read from the allowed
// folders, as it is, done and recorded; the same output recorded again,
// while it is the profile's newest with the same arguments, is the build it
// was (store.RecordBuild).
func (s *Service) RecordBuild(ctx context.Context, who Who, project string, in RecordBuildInput) (api.ProfileBuild, error) {
	if err := ownerHere(who, "record profile builds"); err != nil {
		return api.ProfileBuild{}, err
	}
	sc, err := s.ScopeOf(ctx, project)
	if err != nil {
		return api.ProfileBuild{}, err
	}
	p, err := s.profileNamed(ctx, sc.ID, in.Profile)
	if err != nil {
		return api.ProfileBuild{}, err
	}
	if err := checkEntry(in.Entry); err != nil {
		return api.ProfileBuild{}, err
	}
	in.Source = given(in.Source)
	var object map[string]any
	if in.Source != nil && (json.Unmarshal(in.Source, &object) != nil || object == nil) {
		return api.ProfileBuild{}, invalidf("source: give a JSON object")
	}
	// a build of the profile is read from its project's folders and its
	// own folder
	allowed, err := s.profileFolders(ctx, p)
	if err != nil {
		return api.ProfileBuild{}, err
	}
	dir, err := s.folder(in.Dir, allowed)
	if err != nil {
		return api.ProfileBuild{}, err
	}
	paths, err := profile.Walk(dir)
	if u, ok := errors.AsType[*profile.UnreadableError](err); ok {
		return api.ProfileBuild{}, unreadable(u.Path, dir, u.Err)
	}
	if err != nil {
		return api.ProfileBuild{}, err
	}
	release := s.fs.Hold()
	defer release()
	out, err := s.storeOutput(ctx, in.Profile, in.Entry, dir, paths, allowed)
	if err != nil {
		return api.ProfileBuild{}, err
	}
	var stored store.ProfileBuild
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		stored, err = recordOutput(tx, store.ProfileBuild{Project: p.Project, ProfileID: p.ID, Entry: in.Entry, Source: in.Source}, out)
		return err
	})
	if err != nil {
		return api.ProfileBuild{}, err
	}
	return apiBuild(stored), nil
}

// BuildInput asks for a build of the registered profile Profile with Args,
// each of its build command's {name} arguments, over its defaults.
type BuildInput struct {
	Profile string            `json:"-"`
	Args    map[string]string `json:"args"`
}

// BuildProfile asks for a build of a registered profile that Spiffa builds,
// which anyone may, agents too: the arguments are checked as the command
// takes them (profile.Fill) before anything is copied or run. The build
// lane snapshots the profile's folder now and queues the build; one of the
// same arguments that is still queued is joined instead, and takes this
// snapshot and note unless it has a later request's, while one that is
// running gets a new build queued behind it (derive.Builds.Queue). The build's source note, for people, is
// the arguments and, when the folder is in git, its commit, branch and
// whether the folder has changes. A server whose build lane is off
// (SPIFFA_DERIVE_LANES) refuses before it takes a snapshot, as a build it
// queued would never run; a folder that is gone, and a disk with no room
// for the snapshot, are refused in words (queueRefusal).
func (s *Service) BuildProfile(ctx context.Context, who Who, project string, in BuildInput) (api.ProfileBuild, error) {
	sc, err := s.ScopeOf(ctx, project)
	if err != nil {
		return api.ProfileBuild{}, err
	}
	p, err := s.profileNamed(ctx, sc.ID, in.Profile)
	if err != nil {
		return api.ProfileBuild{}, err
	}
	if len(p.BuildCommand) == 0 {
		return api.ProfileBuild{}, invalidf("%s is a prebuilt module: it has nothing to build", p.ID)
	}
	if _, err := profile.Fill(p.BuildCommand, in.Args, p.ArgDefaults); err != nil {
		return api.ProfileBuild{}, invalidf("%v", err)
	}
	if s.buildsOff() {
		return api.ProfileBuild{}, kindError{BuildLaneOff, store.ErrConflict}
	}
	source, err := s.sourceNote(ctx, p, in.Args)
	if err != nil {
		return api.ProfileBuild{}, err
	}
	b, err := s.builds.Queue(ctx, p, in.Args, source)
	if err != nil {
		return api.ProfileBuild{}, queueRefusal(p, err)
	}
	return s.apiBuildOf(ctx, b)
}

// BuildLaneOff says why a build is refused, or why none will be made: the
// server runs no builds.
const BuildLaneOff = "the build lane is off on this server"

// buildsOff tells whether this server runs no profile builds: it has no
// build lane, or SPIFFA_DERIVE_LANES leaves the lane out.
func (s *Service) buildsOff() bool {
	return s.builds == nil || s.builds.Off()
}

// The end of a build's log that a refusal shows: its last logTailLines
// lines, of at most its last logTailBytes bytes.
const (
	logTailLines = 20
	logTailBytes = 4 << 10
)

// logTail is the end of the build log of the blob hash, its last
// logTailLines lines within its last logTailBytes; "" for none, or for one
// that cannot be read, which is logged.
func (s *Service) logTail(hash string) string {
	if hash == "" {
		return ""
	}
	f, err := s.fs.Open(hash)
	if err != nil {
		log.Printf("the end of build log %s: %v", hash, err)
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	var data []byte
	if err == nil {
		from := max(0, info.Size()-logTailBytes)
		if data, err = io.ReadAll(io.NewSectionReader(f, from, info.Size()-from)); err == nil && from > 0 {
			// the first line may have begun before the end read
			_, data, _ = bytes.Cut(data, []byte("\n"))
		}
	}
	if err != nil {
		log.Printf("the end of build log %s: %v", hash, err)
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-logTailLines):], "\n")
}

// queueRefusal is what the caller of BuildProfile is told when the build
// lane took no snapshot of p's folder, for err: a folder that is gone is a
// conflict, in words that name no path, which a paired device must not
// learn, and so is a disk with no room for the snapshot; any other err is
// the server's own failure.
func queueRefusal(p store.Profile, err error) error {
	switch {
	case errors.Is(err, derive.ErrFolderGone):
		return kindError{p.ID + "'s folder is gone: give its folder in the project's spiffa.json", store.ErrConflict}
	case errors.Is(err, derive.ErrNoRoom):
		log.Printf("a build of %s: %v", p.ID, err)
		return kindError{"no room for a copy of " + p.ID + "'s folder: the disk where Spiffa keeps its files is full; make room, then ask for the build again",
			store.ErrConflict}
	}
	return err
}

// sourceNote is a build's note for people: its arguments over the
// profile's defaults, and when the profile's folder is in git, its commit,
// branch and whether the folder has changes. Git that cannot tell leaves those
// out.
func (s *Service) sourceNote(ctx context.Context, p store.Profile, args map[string]string) (json.RawMessage, error) {
	note := struct {
		Commit string            `json:"commit,omitempty"`
		Branch string            `json:"branch,omitempty"`
		Dirty  *bool             `json:"dirty,omitempty"`
		Args   map[string]string `json:"args"`
	}{Args: store.FilledArgs(p.ArgDefaults, args)}
	commit, branch, err := git.Head(ctx, p.Path)
	var dirty bool
	if err == nil {
		dirty, err = git.Dirty(ctx, p.Path)
	}
	switch {
	case err == nil:
		note.Commit, note.Branch, note.Dirty = commit, branch, &dirty
	case !git.IsNotRepository(err):
		log.Printf("noting the commit of %s: %v", p.Path, err)
	}
	return json.Marshal(note)
}

// ReportBuildSource adds the module's meta.source, as the owner's page that
// loaded a build reports it, to the build's source note, unless a report
// did before. Only the owner reports, locally or on a paired device, so
// that no agent writes the note that stays.
func (s *Service) ReportBuildSource(ctx context.Context, who Who, profileID, build string, metaSource json.RawMessage) error {
	if err := ownerOnly(who, "report a build's source"); err != nil {
		return err
	}
	b, err := s.buildOf(ctx, profileID, build)
	if err != nil {
		return err
	}
	return s.st.Write(ctx, func(tx *store.Tx) error { return tx.SetBuildSource(b.ID, metaSource) })
}

// ServeBuildFile answers a request for a file of a done build of a
// profile, named by its output hash and the file's path in the output, as
// ServeBlob answers a blob: the file never changes, and a JS, CSS or JSON
// file goes as its gzip twin to a request that may get it; but a script,
// and what it loads, goes without the sandbox (files.ServeBuildFile). A build, or a
// path, the manifest does not have is a store.ErrNotFound, returned before
// anything is written.
func (s *Service) ServeBuildFile(w http.ResponseWriter, r *http.Request, profileID, build, file string) error {
	missing := notFoundf("no file %s in build %s of %s", file, build, profileID)
	if !files.ValidHash(build) || !fs.ValidPath(file) || file == "." {
		return missing
	}
	b, err := s.buildOf(r.Context(), profileID, build)
	if errors.Is(err, store.ErrNotFound) {
		return missing
	}
	if err != nil {
		return err
	}
	m, err := s.manifest(b.Manifest)
	if err != nil {
		return err
	}
	f, ok := m.Files[file]
	if !ok {
		return missing
	}
	if files.Gzipped(file) {
		// a cache keeps a client's answer from one that takes gzip
		w.Header().Set("Vary", "Accept-Encoding")
	}
	err = s.fs.ServeBuildFile(w, r, f.Hash, path.Base(file), f.GZ)
	if errors.Is(err, fs.ErrNotExist) {
		return missing
	}
	return err
}

// manifest reads the manifest blob hash.
func (s *Service) manifest(hash string) (profile.Manifest, error) {
	f, err := s.fs.Open(hash)
	if err != nil {
		return profile.Manifest{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return profile.Manifest{}, fmt.Errorf("reading the manifest %s: %w", hash, err)
	}
	return profile.ParseManifest(data)
}
