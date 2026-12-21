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
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/lod"
	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/profile"
	"github.com/spiffa/spiffa/internal/store"
)

const (
	// IngestTimeout is how long a publish, or a comment or a draft with
	// files attached by path, reads its files by path, past the bound of
	// the request that carries it: a big file read from a slow disk, such
	// as Windows' through /mnt/c, takes minutes.
	IngestTimeout = 30 * time.Minute
	// publishWriteTimeout is how long a publish, or a comment or a draft
	// that reads files by path, has for its writes once its files are
	// read.
	publishWriteTimeout = 2 * time.Minute
	// PublishTimeout is the most a publish takes.
	PublishTimeout = IngestTimeout + publishWriteTimeout
)

// MaxUpload is the most a file uploaded in one request may hold. A browser
// sends larger files by resumable upload (/api/uploads).
const MaxUpload = 50 << 20

// GetVersion is version n of an asset with its files, a code version's
// commits, and its verdicts and picks. A model that gets a light copy has
// its view (fileView). Unlike GetAsset it records no moved heads while
// version n is there: version n is what it is. A number not recorded yet
// of a code review or a text in git records them first (noteHeadsOnRead),
// so that a link to the version a new commit makes opens before the asset
// is read.
func (s *Service) GetVersion(ctx context.Context, project, slug string, n int) (api.VersionDetail, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.VersionDetail{}, err
	}
	d, err := s.versionDetail(ctx, asset, n)
	if errors.Is(err, store.ErrNotFound) && (asset.Kind == "code" || isGitText(asset)) {
		return s.versionDetail(ctx, s.noteHeadsOnRead(ctx, asset), n)
	}
	return d, err
}

// versionDetail is version n of an asset in full. A picture whose row has
// no size yet gets its type and size first (withPictures), and each file
// its extras (fileExtras).
func (s *Service) versionDetail(ctx context.Context, asset store.Asset, n int) (api.VersionDetail, error) {
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return api.VersionDetail{}, err
	}
	versions, err := s.st.Versions(ctx, asset.ID)
	if err != nil {
		return api.VersionDetail{}, err
	}
	verdicts, err := s.st.Verdicts(ctx, asset.ID)
	if err != nil {
		return api.VersionDetail{}, err
	}
	names, err := s.principals(ctx)
	if err != nil {
		return api.VersionDetail{}, err
	}
	fileRows, err := s.st.Files(ctx, v.ID)
	if err != nil {
		return api.VersionDetail{}, err
	}
	if fileRows, err = s.withPictures(ctx, v.ID, fileRows); err != nil {
		return api.VersionDetail{}, err
	}
	commits, err := s.st.VersionCommits(ctx, v.ID)
	if err != nil {
		return api.VersionDetail{}, err
	}
	picks, err := s.st.Picks(ctx, v.ID)
	if err != nil {
		return api.VersionDetail{}, err
	}
	d := api.VersionDetail{Files: []api.File{}, Commits: []api.VersionCommit{}, Verdicts: []api.Verdict{}, Picks: []api.Pick{},
		Profile: v.Profile}
	if d.Build, err = s.versionBuild(ctx, v.Profile); err != nil {
		return api.VersionDetail{}, err
	}
	for _, b := range briefs(versions, verdicts, names) {
		if b.Number == n {
			d.VersionBrief = b
		}
	}
	for _, f := range fileRows {
		out := api.File{ID: f.ID, Role: f.Role, Name: f.Name, Hash: f.Hash, Size: f.Size, MIME: f.MIME, Meta: f.Meta,
			Missing: f.Missing, View: s.fileView(ctx, asset.ID, f), Purged: f.Purged}
		s.fileExtras(ctx, asset, v, f, &out)
		d.Files = append(d.Files, out)
	}
	for _, c := range commits {
		d.Commits = append(d.Commits, apiCommit(c))
	}
	for _, r := range verdicts {
		if r.VersionID == v.ID {
			d.Verdicts = append(d.Verdicts, api.Verdict{ID: r.ID, Value: r.Value, Body: r.Body, Reviewer: names[r.ReviewerID].Name, Created: r.Created})
		}
	}
	for _, p := range picks {
		d.Picks = append(d.Picks, api.Pick{ID: p.ID, File: p.FileID, Body: p.Body, Picker: names[p.PickerID].Name, Created: p.Created})
	}
	if asset.Kind == "model" {
		files, err := s.storedLevelFiles(ctx, v.ID)
		if err != nil {
			return api.VersionDetail{}, err
		}
		levels, err := resolveLevels(v.LOD, files)
		if err != nil {
			return api.VersionDetail{}, err
		}
		d.LOD = &levels
	}
	return d, nil
}

// fileExtras adds to out, version file f as the API gives it, what a
// medium's viewer reads of it beside its row: a picture's
// (imageFileExtras), a video's or a sound's (mediaFileExtras).
func (s *Service) fileExtras(ctx context.Context, asset store.Asset, v store.Version, f store.File, out *api.File) {
	if s.onFileExtras != nil {
		s.onFileExtras(f)
	}
	switch {
	case files.IsPictureType(f.MIME):
		s.imageFileExtras(ctx, asset, v, f, out)
	case isMediaType(f.MIME):
		s.mediaFileExtras(ctx, asset, v, f, out)
	}
}

// PublishInput is a version as Publish adds it, and the asset it makes when
// the asset is new.
type PublishInput struct {
	// Kind, Name, Description and Project make a new asset; Kind is
	// needed then, and must be the asset's when given.
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Project     string `json:"project"`
	// Folder is the folder of the checkout the version is published from,
	// which the version records with its branch; Project's when left out.
	Folder string `json:"folder"`

	Files []FileInput `json:"files"`
	// Git, in place of Files, registers a text in git: its versions are
	// the commits that change the file (registerGitText).
	Git   *GitTextInput `json:"git,omitempty"`
	Note  string        `json:"note"`
	Label string        `json:"label"`
	// Draft publishes a test build: never latest, never notifying.
	Draft bool `json:"draft"`
	// Answers are the threads (ids or prefixes) the version answers.
	Answers []string      `json:"answers"`
	Links   []PublishLink `json:"links"`
	// Profile is the render profile the version is reviewed in, and its
	// build: {"id"}, the newest done build with the default arguments;
	// {"id", "args"}, the newest done build with those; or {"id",
	// "build"}, a build by its output hash or its first 12 hex digits.
	// The version records {"id", "build"}, the output hash, for good.
	// None, or {"id": "three"}, is Spiffa's own look, {}. Source is where the
	// version came from: branch, commit, build, tool.
	Profile json.RawMessage `json:"profile"`
	Source  json.RawMessage `json:"source"`
	// LOD are the version's LOD levels, registered with it once lod.Check
	// takes them; none: Spiffa detects them (Levels). Only a model's.
	LOD []lod.Level `json:"lod,omitempty"`
	// Category sets the asset's category, such as environment/trees, and
	// writes it into the asset's entry in the assets.json of Folder's
	// checkout (VersionDetail.CategoryWrite); none leaves it as it is. A
	// part has none of its own.
	Category string `json:"category,omitempty"`
	// SceneStyle sets the scene style the asset is drawn with, as its
	// meta.sceneStyle: the name of one the allowed settings of its project
	// give (sceneStyles); none leaves it as it is.
	SceneStyle string `json:"sceneStyle,omitempty"`
	// Session is the caller's session (default "default"). One that never
	// looked starts its cursor at the version's event, so that its first
	// wait for feedback waits for what came after it published; a cursor
	// that has started stays, as the session has not seen what came since.
	Session string `json:"session"`
}

// FileInput is a file of a version: a local path, or the hash of a
// file uploaded before (POST /api/blobs), with its role and name. A path's
// name is its base name unless one is given. Meta, a JSON object, is what
// the file's row keeps about it, such as the model roles a flow map paints
// ({"models": ["model"]}); null is none.
type FileInput struct {
	Path string          `json:"path"`
	Hash string          `json:"hash"`
	Role string          `json:"role"`
	Name string          `json:"name"`
	Meta json.RawMessage `json:"meta,omitempty"`
}

// PublishLink is a link from the published version's asset to another
// asset, or a version of it (a number above 0).
type PublishLink struct {
	To        string `json:"to"`
	ToVersion int    `json:"toVersion"`
	Type      string `json:"type"`
	Note      string `json:"note"`
}

// Publish adds a version to an asset, made first when it is new; with
// in.Git it registers a text in git instead (registerGitText). Files
// named by path are read only locally and only from the allowed folders
// of the project (AllowedFolders), and are stored before anything is written. The version,
// its files and links, and an "Answered in v<n>" comment on each thread it
// answers are then written at once, or nothing is. A caller's session
// that never looked starts its cursor there (in.Session). A source that
// gives the import's tool (store.ImportTool), which marks a version the
// import brought, as any of its tools (importTool) is refused: only the
// import writes it. The version records the checkout it came from
// (in.Folder, else in.Project) and the branch that was on, and the write
// keeps that checkout's project (learn). The slug, and the slugs the links
// and a lineup name, are those of the project ref names (ScopeOf), else of
// that checkout's project, which a new asset is in. A file whose bytes are a picture
// gets their type, whatever its name, its size in pixels upright,
// meta.pixels, and its EXIF orientation, meta.orientation (sniffPictures,
// SetFilePicture); its blob keeps the type of its name.
//
// A publish is not bound by its request: it reads its files for up to
// IngestTimeout, a read over it is an ErrTimedOut, and then it has
// publishWriteTimeout for the rest. Once written, the version's derived
// files are queued (queueDerived).
func (s *Service) Publish(ctx context.Context, who Who, project, slug string, in PublishInput) (api.VersionDetail, error) {
	if in.Git != nil && len(in.LOD) > 0 {
		return api.VersionDetail{}, errLevelsKind
	}
	if err := store.CheckOwnCategory(in.Kind, slug, in.Category); err != nil {
		return api.VersionDetail{}, err
	}
	if in.Git != nil {
		return s.registerGitText(ctx, who, project, slug, in)
	}
	ctx, cancel := s.pastRequestBound(ctx)
	defer cancel()
	if len(in.Files) == 0 {
		return api.VersionDetail{}, invalidf("give the version's files")
	}
	if in.Draft && len(in.Answers) > 0 {
		return api.VersionDetail{}, invalidf("a draft answers no threads: publish a version, or answer them once it is promoted")
	}
	if importTool(in.Source) {
		return api.VersionDetail{}, invalidf("the source's tool %s marks the versions the import brought in, "+
			"and only the import writes it: give your own tool, or none", store.ImportTool)
	}
	scope, err := s.publishProject(ctx, project, in)
	if err != nil {
		return api.VersionDetail{}, err
	}
	var from checkout
	if folder := cmp.Or(in.Folder, in.Project); folder != "" {
		if from, err = s.checkoutNamed(ctx, folder); err != nil {
			return api.VersionDetail{}, err
		}
		if err := s.refuseHome(from); err != nil {
			return api.VersionDetail{}, err
		}
	}
	// every check a read can make comes before any file is stored; the
	// write checks again what may have changed since
	target, err := s.checkTarget(ctx, scope, slug, in.Kind)
	if err != nil {
		return api.VersionDetail{}, err
	}
	look, err := s.publishedProfile(ctx, scope, in.Profile)
	if err != nil {
		return api.VersionDetail{}, err
	}
	if err := s.checkSceneStyle(ctx, scope, in.SceneStyle); err != nil {
		return api.VersionDetail{}, err
	}
	allowed, err := s.foldersOf(ctx, scope)
	if err != nil {
		return api.VersionDetail{}, err
	}
	var levels json.RawMessage
	if len(in.LOD) > 0 {
		if levels, err = s.publishLevels(ctx, who, cmp.Or(target.Kind, in.Kind), in.LOD, in.Files, allowed); err != nil {
			return api.VersionDetail{}, err
		}
	}
	links := make([]store.Link, len(in.Links))
	for i, l := range in.Links {
		if err := store.CheckLinkType(l.Type); err != nil {
			return api.VersionDetail{}, err
		}
		if links[i].ToAsset, links[i].ToVersion, _, err = s.linkEnd(ctx, scope, l.To, l.ToVersion); err != nil {
			return api.VersionDetail{}, err
		}
		links[i].Type, links[i].Note, links[i].CreatedBy = l.Type, l.Note, who.Principal.ID
	}
	answers := make([]string, len(in.Answers))
	for i, id := range in.Answers {
		th, err := s.st.FindThread(ctx, id)
		if err != nil {
			return api.VersionDetail{}, err
		}
		if th.AssetID != target.ID {
			return api.VersionDetail{}, invalidf("thread %s is on %s, not %s", th.ID[:8], th.AssetSlug, slug)
		}
		answers[i] = th.ID
	}
	// no sweep removes a file from its store until the write records it
	release := s.fs.Hold()
	versionFiles, blobs, err := s.storeFiles(ctx, who, scope, in.Files, allowed)
	if err != nil {
		release()
		return api.VersionDetail{}, err
	}
	pictures := s.sniffPictures(versionFiles)

	var asset store.Asset
	var version store.Version
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		asset, err = ensureAsset(tx, AssetInput{Slug: slug, Kind: in.Kind, Name: in.Name, Description: in.Description, Project: scope},
			who.Principal.ID)
		if err != nil {
			return err
		}
		if asset.Kind == "code" {
			return errPublishCode
		}
		if isGitText(asset) {
			return errPublishGitText
		}
		if in.Category != "" { // main's entry, when it names one, keeps it (mainCategory)
			if _, err := tx.SetCategory(asset.ID, cmp.Or(s.mainCategory(asset, from), in.Category), who.Principal.ID); err != nil {
				return err
			}
		}
		if in.SceneStyle != "" {
			if err := tx.SetAssetSceneStyle(asset.ID, in.SceneStyle); err != nil {
				return err
			}
		}
		// work on an archived asset goes on: it comes back to the list
		if err := tx.UnarchiveAsset(asset.ID, who.Principal.ID); err != nil {
			return err
		}
		if from.Project != "" {
			if err := learn(tx, from); err != nil {
				return err
			}
		}
		v, err := tx.AddVersion(store.Version{AssetID: asset.ID, Label: in.Label, Note: in.Note, AuthorID: who.Principal.ID,
			Source: in.Source, Profile: look, Draft: in.Draft, Folder: from.Folder, Branch: from.Branch, LOD: levels})
		if err != nil {
			return err
		}
		version = v
		for _, b := range blobs {
			if err := tx.AddBlob(b); err != nil {
				return err
			}
		}
		for i, f := range versionFiles {
			f.VersionID, f.Ord = v.ID, i
			added, err := tx.AddFile(f)
			if err != nil {
				return err
			}
			if p := pictures[i]; p.MIME != "" {
				if err := tx.SetFilePicture(added.ID, p.MIME, p.W, p.H, p.Orientation); err != nil {
					return err
				}
			}
		}
		for _, l := range links {
			l.FromAsset = asset.ID
			if _, err := tx.AddLink(l); err != nil {
				return err
			}
		}
		for _, id := range answers {
			if err := answer(tx, who, asset, id, v.Number); err != nil {
				return err
			}
		}
		event := "version.published"
		if v.Draft {
			event = "version.drafted"
		}
		id, err := tx.Emit(store.Event{Type: event, ActorID: who.Principal.ID, AssetID: asset.ID, VersionID: v.ID})
		if err != nil {
			return err
		}
		return tx.StartCursor(who.Principal.ID, cmp.Or(in.Session, defaultSession), id)
	})
	release()
	if err != nil {
		return api.VersionDetail{}, err
	}
	s.queueDerived(ctx, version.ID)
	d, err := s.versionDetail(ctx, asset, version.Number)
	if err == nil && in.Category != "" {
		d.CategoryWrite = s.writeCategory(ctx, who, asset, from, in.Category)
	}
	return d, err
}

// checkSceneStyle refuses a scene style name, unless "", that the allowed
// settings of the project with that id do not give, naming those they do.
func (s *Service) checkSceneStyle(ctx context.Context, projectID, name string) error {
	if name == "" {
		return nil
	}
	styles, _, err := s.sceneStyles(ctx, projectID)
	if err != nil {
		return err
	}
	if _, ok := styles[name]; !ok {
		return invalidf("scene style %q: give one the project's spiffa.json allows; %s", name, stylesNamed(styles))
	}
	return nil
}

// importTool tells whether a tool name at the top of source, a JSON
// object, gives the import's tool (store.ImportTool): any of them, as Go,
// which keeps the last of a name given twice, and SQLite's json_extract,
// which takes the first, read such a source differently; and in any
// letters, as Go reads "TOOL" as its tool. Only a tool's value is decoded:
// the others are read as raw JSON, so a value Go cannot hold, such as a
// number too large for a float64, never ends the scan early. Only a source
// that is not JSON does, and the store refuses that (json_valid).
func importTool(source json.RawMessage) bool {
	dec := json.NewDecoder(bytes.NewReader(source))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return false
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return false
		}
		var tool string
		if strings.EqualFold(name.(string), "tool") && json.Unmarshal(value, &tool) == nil && tool == store.ImportTool {
			return true
		}
	}
	return false
}

// versionProfile is the profile JSON a version records: the profile's id
// and its build's output hash.
type versionProfile struct {
	ID    string `json:"id"`
	Build string `json:"build"`
}

// publishedProfile is the profile JSON a version is published with
// (PublishInput.Profile): the exact build the request names of the profile
// the project with that id sees (store.Profile), as versionProfile; {} for
// Spiffa's own look. A request of another shape, a
// profile that is not registered, and a build of it that is not there are
// refused, and a profile with no done build of the arguments asked for is
// a conflict that says how to build it.
func (s *Service) publishedProfile(ctx context.Context, projectID string, raw json.RawMessage) (json.RawMessage, error) {
	if raw = given(raw); len(raw) == 0 {
		return json.RawMessage("{}"), nil
	}
	var asked struct {
		ID    string            `json:"id"`
		Args  map[string]string `json:"args"`
		Build string            `json:"build"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&asked); err != nil || asked.ID == "" {
		return nil, invalidf(`profile: give {"id"}, {"id", "args"} or {"id", "build"}`)
	}
	if asked.ID == "three" {
		return json.RawMessage("{}"), nil
	}
	if asked.Build != "" && asked.Args != nil {
		return nil, invalidf("profile: give its build or its args, not both")
	}
	if asked.Build != "" {
		output, err := s.outputOf(ctx, projectID, asked.ID, asked.Build)
		if err != nil {
			return nil, err
		}
		return json.Marshal(versionProfile{ID: asked.ID, Build: output})
	}
	p, err := s.st.Profile(ctx, projectID, asked.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, notRegistered(asked.ID)
	}
	if err != nil {
		return nil, err
	}
	output, err := s.newestOutput(ctx, p, asked.Args)
	if err != nil {
		return nil, err
	}
	return json.Marshal(versionProfile{ID: p.ID, Build: output})
}

// notRegistered refuses a profile id no profile has.
func notRegistered(id string) error {
	return invalidf("profile %s: no such profile is registered", id)
}

// shortOutput is how many hex digits of an output hash name a build.
const shortOutput = 12

// outputOf is the output hash of the done build of the profile id that
// build names: its output hash, or the first 12 hex digits of it when no
// other build of id starts so. A pin names its build whatever project asks:
// the build is looked for in every project's profile id, each build with
// its own project and profile, not through the profile projectID
// sees, so an old pin keeps working once a project claims that id.
func (s *Service) outputOf(ctx context.Context, projectID, id, build string) (string, error) {
	if len(build) != shortOutput && !files.ValidHash(build) || strings.Trim(build, "0123456789abcdef") != "" {
		return "", invalidf("build %s: give the build's output hash, or its first %d hex digits", build, shortOutput)
	}
	builds, err := s.st.BuildsWithOutput(ctx, id, build)
	if err != nil {
		return "", err
	}
	var outputs []string
	for _, b := range builds {
		if !slices.Contains(outputs, b.Output) {
			outputs = append(outputs, b.Output)
		}
	}
	switch len(outputs) {
	case 0:
		if _, err := s.st.Profile(ctx, projectID, id); errors.Is(err, store.ErrNotFound) {
			return "", notRegistered(id)
		} else if err != nil {
			return "", err
		}
		return "", invalidf("%s has no build %s", id, build)
	case 1:
		return outputs[0], nil
	}
	return "", invalidf("%s names more than one build of %s: give its whole output hash", build, id)
}

// newestOutput is the output hash of the newest done build of p with args
// over its defaults. None is a conflict that names the state of the newest
// build of those arguments (noBuild).
func (s *Service) newestOutput(ctx context.Context, p store.Profile, args map[string]string) (string, error) {
	if _, err := profile.Fill(p.BuildCommand, args, p.ArgDefaults); err != nil {
		return "", invalidf("%v", err)
	}
	b, err := s.st.CurrentBuild(ctx, p.Project, p.ID, args)
	if err != nil {
		return "", err
	}
	if b != nil {
		return b.Output, nil
	}
	return "", s.noBuild(ctx, p, args)
}

// NoDoneBuild is how the refusal of a publish with profile id begins when
// no done build of the arguments asked for is there (noBuild); no other
// refusal begins so.
func NoDoneBuild(id string) string {
	return id + " has no done build"
}

// noBuild is the conflict of a publish with p's build of args over its
// defaults, of which there is no done build. It names the state of the
// newest build of those arguments: one queued or running to wait for; one
// that failed, with its error and the end of its log; else none, with the
// command that asks for one. A server whose build lane is off says so
// instead.
func (s *Service) noBuild(ctx context.Context, p store.Profile, args map[string]string) error {
	filled := store.FilledArgs(p.ArgDefaults, args)
	var of []string
	for _, name := range slices.Sorted(maps.Keys(filled)) {
		of = append(of, name+" "+filled[name])
	}
	missing := NoDoneBuild(p.ID)
	if len(of) > 0 {
		missing += " of " + strings.Join(of, ", ")
	}
	if s.buildsOff() {
		return kindError{missing + "; " + BuildLaneOff, store.ErrConflict}
	}
	builds, err := s.st.Builds(ctx, p.Project, p.ID, 0) // newest first
	if err != nil {
		return err
	}
	newest := slices.IndexFunc(builds, func(b store.ProfileBuild) bool { return maps.Equal(b.Args, filled) })
	switch {
	case newest < 0:
	case builds[newest].State == "queued" || builds[newest].State == "running":
		return kindError{missing + "; a build of these arguments is running: wait for it", store.ErrConflict}
	case builds[newest].State == "failed":
		words := missing + "; the last build of these arguments failed: " + builds[newest].Error
		if tail := s.logTail(builds[newest].Log); tail != "" {
			words += "\nThe end of its log:\n" + tail
		}
		return kindError{words, store.ErrConflict}
	}
	command := "spiffa profile build " + p.ID
	for _, name := range slices.Sorted(maps.Keys(args)) {
		if name == "copy" {
			command += " --copy " + args[name]
		} else {
			command += " --arg " + name + "=" + args[name]
		}
	}
	return kindError{missing + ": build it first (" + command + ")", store.ErrConflict}
}

// versionBuild is the build a version's profile JSON names, nil for none,
// or one Spiffa no longer has.
func (s *Service) versionBuild(ctx context.Context, raw json.RawMessage) (*api.ProfileBuild, error) {
	var named versionProfile
	if json.Unmarshal(raw, &named) != nil || named.ID == "" || named.Build == "" {
		return nil, nil
	}
	b, err := s.st.Build(ctx, named.Build)
	if errors.Is(err, store.ErrNotFound) || err == nil && b.ProfileID != named.ID {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := apiBuild(b)
	return &out, nil
}

// errPublishCode refuses a publish on a code review, or of a new one: its
// versions are the heads git records (NoteHeads), each with its commits,
// which a published version would lack.
var errPublishCode = invalidf("a code review gets its versions from open_code_review (spiffa open)")

// publishProject is the id of the project a publish is in: the project
// ref names (ScopeOf), else that of the checkout it came from (in.Folder,
// else in.Project). NoProjectRef is store.InNoProject, which finds the
// asset in no project of the slug, and makes a new one in no project
// (ensureAsset, foldersOf); with a folder or project given too, which
// would put it in that folder's project, the two conflict and the publish
// is refused, never put in no project.
func (s *Service) publishProject(ctx context.Context, ref string, in PublishInput) (string, error) {
	sc, err := s.ScopeOf(ctx, ref)
	if err != nil {
		return "", err
	}
	if chosen := cmp.Or(in.Project, in.Folder); sc.None && chosen != "" {
		return "", invalidf("project -, no project, and the project of %s conflict: give one of them", chosen)
	}
	folderProject, err := s.projectNamed(ctx, cmp.Or(in.Project, in.Folder))
	if err != nil {
		return "", err
	}
	return cmp.Or(sc.lookup(), folderProject), nil
}

// checkTarget is the asset a publish adds a version to, empty when it is
// new, once it has refused, as the write would and before any file is
// stored: a code review, a text in git, a slug an asset cannot have, a new asset without a
// kind or of a kind Spiffa does not know, or a kind that is not the asset's;
// the asset of the project with that id ("" for any).
func (s *Service) checkTarget(ctx context.Context, projectID, slug, kind string) (store.Asset, error) {
	if kind == "code" {
		return store.Asset{}, errPublishCode
	}
	asset, err := s.st.AssetBySlug(ctx, projectID, slug)
	switch {
	case errors.Is(err, store.ErrNotFound):
		if err := store.CheckSlug(slug); err != nil {
			return store.Asset{}, err
		}
		if kind == "" {
			return store.Asset{}, invalidf("%s is a new asset: give its kind", slug)
		}
		return store.Asset{}, store.CheckKind(kind)
	case err != nil:
		return store.Asset{}, err
	case asset.Kind == "code":
		return store.Asset{}, errPublishCode
	case isGitText(asset):
		return store.Asset{}, errPublishGitText
	case kind != "" && kind != asset.Kind:
		return store.Asset{}, slugTaken(asset.Kind)
	}
	return asset, nil
}

// storeFiles stores the files named by path in the file store, once every
// file is given as it must be (checkFiles), every file named by hash is one
// uploaded and recorded before, and every parts file names nodes of the
// version's model (checkParts), and every lineup file lists models Spiffa
// has (checkLineups). What is stored is what was checked: a parts or
// lineup file's bytes as they were read, and a model whose node paths are
// still those (sameModel). It returns every file as a version file to add,
// and the blobs of those named by path, to record with them. Only a local
// request names a path, and only one inside the allowed folders of the
// publish's project.
func (s *Service) storeFiles(ctx context.Context, who Who, projectID string, in []FileInput, allowed folders) ([]store.File, []files.Blob, error) {
	out, err := checkFiles(who, in)
	if err != nil {
		return nil, nil, err
	}
	sources := make([]fileSource, len(in))
	for i, f := range in {
		sources[i] = fileSource{hash: f.Hash, path: f.Path}
	}
	if err := s.checkStored(ctx, "file", sources); err != nil {
		return nil, nil, err
	}
	checked, err := s.checkParts(in, out, allowed)
	if err != nil {
		return nil, nil, err
	}
	lineups, err := s.checkLineups(ctx, projectID, in, out, allowed)
	if err != nil {
		return nil, nil, err
	}
	for i, raw := range checked.raw {
		sources[i].read = raw
	}
	for i, raw := range lineups {
		sources[i].read = raw
	}
	if s.afterChecks != nil {
		s.afterChecks()
	}
	blobs, err := s.ingestSources(ctx, sources, "a publish reads its files", allowed)
	if err != nil {
		return nil, nil, err
	}
	if err := s.sameModel(checked, sources); err != nil {
		return nil, nil, err
	}
	for i := range out {
		out[i].Hash = sources[i].hash
	}
	return out, blobs, nil
}

// fileSource is how a write names a file: by the hash of one stored
// before, or by its local path. read is a path's bytes as a check
// read them, which are stored rather than the file read again.
type fileSource struct {
	hash, path string
	read       []byte
}

// checkStored refuses a write that names a file by a hash that is not
// stored (upload it first), as what (file, attachment) and its number.
func (s *Service) checkStored(ctx context.Context, what string, sources []fileSource) error {
	for i, f := range sources {
		if f.hash == "" {
			continue
		}
		if stored, err := s.st.HasBlob(ctx, f.hash); err != nil || !stored {
			return cmp.Or(err, invalidf("%s %d: no file %s is stored; upload it first", what, i+1, f.hash))
		}
	}
	return nil
}

// ingestSources stores the files named by path in the file store, from the
// allowed folders only, reading them for at most IngestTimeout (ingestPath;
// reader says what reads them), or the bytes a check read of one, and gives
// each its hash in sources. It returns their blobs, to record with the
// write, which the caller holds the file store for (files.Files.Hold) from
// before this store. It comes after every check a read can make, so a
// refused write stores no file.
func (s *Service) ingestSources(ctx context.Context, sources []fileSource, reader string, allowed folders) ([]files.Blob, error) {
	reading, cancel := context.WithTimeout(ctx, s.ingestTimeout)
	defer cancel()
	var blobs []files.Blob
	for i, f := range sources {
		if f.path == "" {
			continue
		}
		var b files.Blob
		var err error
		if f.read != nil {
			b, err = s.fs.IngestReader(reading, bytes.NewReader(f.read), f.path, int64(len(f.read)))
		} else {
			b, err = s.ingestPath(reading, f.path, reader, allowed)
		}
		if err != nil {
			return nil, err
		}
		blobs = append(blobs, b)
		sources[i].hash = b.Hash
	}
	return blobs, nil
}

// pastRequestBound is ctx past its request's bound (2 minutes) and its
// client, for a write that reads files by path: it reads them for up to
// IngestTimeout, then has publishWriteTimeout for the rest.
func (s *Service) pastRequestBound(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), s.ingestTimeout+publishWriteTimeout)
}

// ingestPath stores the file at path, which must be inside the allowed
// folders, in the file store, reading it until reading's deadline. reader
// says what reads files for how long, as "a publish reads its files", for
// the error of a read over its bound.
func (s *Service) ingestPath(reading context.Context, path, reader string, allowed folders) (files.Blob, error) {
	if err := allowed.spared(path); err != nil {
		return files.Blob{}, err
	}
	b, err := s.fs.IngestPath(reading, path, allowed.allowed)
	if errors.Is(err, context.DeadlineExceeded) && errors.Is(reading.Err(), context.DeadlineExceeded) {
		return files.Blob{}, kindError{fmt.Sprintf("reading %s took too long: %s for at most %s", path, reader, minutes(IngestTimeout)), ErrTimedOut}
	}
	return b, allowed.refusal(err)
}

// minutes is d in whole minutes, as "30 minutes".
func minutes(d time.Duration) string {
	return fmt.Sprintf("%d minutes", int(d.Minutes()))
}

// maxFileMeta is the most bytes a file's meta given at publish may hold:
// it rides on every answer about its version.
const maxFileMeta = 4096

// checkFiles refuses a version's files unless each is given as the version
// can take it, before any is stored: a path or a hash, a role Spiffa knows, a
// name (a path's base name unless one is given), a role and name no other
// file of the version has, and meta that is a JSON object of at most
// maxFileMeta bytes, if any, whose UI zones, if any, are zones
// (media.UIZones). It returns them as version files, without the hashes of
// those named by path.
func checkFiles(who Who, in []FileInput) ([]store.File, error) {
	out := make([]store.File, len(in))
	type roleName struct{ role, name string }
	seen := map[roleName]bool{}
	for i, f := range in {
		name := f.Name
		if name == "" && f.Path != "" {
			name = filepath.Base(f.Path)
		}
		switch {
		case f.Path != "" && f.Hash != "":
			return nil, invalidf("file %d: give a path or a hash, not both", i+1)
		case f.Path == "" && f.Hash == "":
			return nil, invalidf("file %d: give its path or its hash", i+1)
		case f.Path != "" && !who.Local:
			return nil, forbiddenf("files are published by path only locally; upload them")
		case f.Hash != "" && strings.TrimSpace(name) == "":
			return nil, invalidf("file %d: a file given by its hash needs a name", i+1)
		case strings.TrimSpace(name) == "":
			return nil, invalidf("file %d: a file needs a name", i+1)
		case f.Hash != "" && !files.ValidHash(f.Hash):
			return nil, invalidf("file %d: hash %q: give a SHA-256 in 64 lowercase hex digits", i+1, f.Hash)
		case !store.ValidRole(f.Role):
			return nil, invalidf("file %d: role %q: Spiffa does not know it", i+1, f.Role)
		case seen[roleName{f.Role, name}]:
			return nil, invalidf("file %d: another %s file is named %s", i+1, f.Role, name)
		case given(f.Meta) != nil && !isObject(f.Meta):
			return nil, invalidf("file %d: its meta must be a JSON object", i+1)
		case len(f.Meta) > maxFileMeta:
			return nil, invalidf("file %d: its meta is %d bytes, over %d; put more in a file of its own", i+1, len(f.Meta), maxFileMeta)
		}
		if _, err := media.UIZones(f.Meta); err != nil {
			return nil, invalidf("file %d: %v", i+1, err)
		}
		seen[roleName{f.Role, name}] = true
		out[i] = store.File{Role: f.Role, Name: name, Hash: f.Hash, Meta: given(f.Meta)}
	}
	return out, nil
}

// answer leaves "Answered in v<n>" on a thread of the asset, as who, unless
// the thread is resolved, which a comment would reopen, or who wrote on it
// after the owner last did.
func answer(tx *store.Tx, who Who, asset store.Asset, threadID string, n int) error {
	th, err := tx.Thread(threadID)
	if err != nil {
		return err
	}
	if th.AssetID != asset.ID {
		return invalidf("thread %s is on %s, not %s", th.ID[:8], th.AssetSlug, asset.Slug)
	}
	answered := false
	for _, c := range th.Comments { // oldest first
		switch {
		case c.AuthorKind == "owner":
			answered = false
		case c.AuthorID == who.Principal.ID:
			answered = true
		}
	}
	if th.Status == "resolved" || answered {
		return nil
	}
	_, err = tx.Reply(store.NewReply{ThreadID: th.ID, AuthorID: who.Principal.ID, DeviceID: who.DeviceID, Body: fmt.Sprintf("Answered in v%d", n)})
	return err
}

// Promote makes draft n the asset's newest version; a version that is not a
// draft stays as it is, answered when it is the newest (a promote again),
// else refused as a store.ErrConflict that names the newest. Only the call that promotes it records
// version.published, also when two promotes of the draft overlap; each
// answers the version as it is after its write, read in it, so a call that
// another promoted the draft under answers its new number too. Then the
// version's derived files are queued, a draft's thumbnail among them
// (queueDerived).
func (s *Service) Promote(ctx context.Context, who Who, project, slug string, n int) (api.VersionBrief, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.VersionBrief{}, err
	}
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return api.VersionBrief{}, err
	}
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		if !v.Draft {
			return notNewest(tx, v)
		}
		promoted, changed, err := tx.Promote(v.ID)
		if err != nil {
			return err
		}
		v = promoted
		if !changed {
			return nil
		}
		_, err = tx.Emit(store.Event{Type: "version.published", ActorID: who.Principal.ID, AssetID: asset.ID, VersionID: v.ID})
		return err
	})
	if err != nil {
		return api.VersionBrief{}, err
	}
	// the promote stands, so its files are queued as Publish's are, also
	// when the caller goes away now
	s.queueDerived(context.WithoutCancel(ctx), v.ID)
	d, err := s.versionDetail(ctx, asset, v.Number)
	return d.VersionBrief, err
}

// notNewest refuses, as a store.ErrConflict, a promote of v, a version that
// is not a draft, unless v is its asset's newest version (neither a draft
// nor withdrawn), so no caller answers an older one as the newest.
func notNewest(tx *store.Tx, v store.Version) error {
	versions, err := tx.Versions(v.AssetID)
	if err != nil {
		return err
	}
	for _, o := range versions {
		if o.Draft || o.Withdrawn != "" {
			continue
		}
		if o.ID == v.ID {
			return nil
		}
		return kindError{fmt.Sprintf("v%d is not a draft: promote leaves it as it is, and the newest version is v%d", v.Number, o.Number), store.ErrConflict}
	}
	return kindError{fmt.Sprintf("v%d is not a draft: promote leaves it as it is, and the asset has no newest version", v.Number), store.ErrConflict}
}

// Upload stores a file the owner sends, named name, whose extension decides
// its MIME type when Spiffa knows it. More than MaxUpload is refused as
// OverLimit, and nothing is stored.
func (s *Service) Upload(ctx context.Context, who Who, r io.Reader, name string) (api.Blob, error) {
	if err := ownerOnly(who, "upload files"); err != nil {
		return api.Blob{}, err
	}
	release := s.fs.Hold()
	defer release()
	b, err := s.fs.IngestReader(ctx, r, name, MaxUpload)
	if mbe, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return api.Blob{}, OverLimit(fmt.Sprintf("the file is over %d MB", MaxUpload>>20), mbe)
	}
	if err != nil {
		return api.Blob{}, err
	}
	if err := s.st.Write(ctx, func(tx *store.Tx) error { return tx.AddBlob(b) }); err != nil {
		return api.Blob{}, err
	}
	return api.Blob{Hash: b.Hash, Size: b.Size, MIME: b.MIME}, nil
}

// OpenBlob opens a stored file for reading. A blob that is not stored is a
// store.ErrNotFound.
func (s *Service) OpenBlob(hash string) (*os.File, error) {
	f, err := s.fs.Open(hash)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, notFoundf("no blob %s", hash)
	}
	return f, err
}

// ServeBlob answers a request for a stored file, named name for its type
// and the name a download gets. A JSON, JS or CSS file goes as its gzip
// twin to a request that may get it (gzipTwin), whose use it notes, and
// every answer of such a file varies by Accept-Encoding, also one that is
// not the twin. A blob that is not stored is a store.ErrNotFound, returned
// before anything is written.
func (s *Service) ServeBlob(w http.ResponseWriter, r *http.Request, hash, name string) error {
	if files.Gzipped(name) {
		// a cache keeps a client's answer from one that takes gzip, whether
		// or not this one is the twin, or the twin is made yet
		w.Header().Set("Vary", "Accept-Encoding")
	}
	twin := s.gzipTwin(r, hash, name)
	var gz string
	if twin != nil {
		gz = twin.Output
	}
	err := s.fs.ServeBlob(w, r, hash, name, gz)
	if errors.Is(err, fs.ErrNotExist) {
		return notFoundf("no blob %s", hash)
	}
	if err == nil && twin != nil {
		s.touch(r.Context(), twin.DerivativeKey)
	}
	return err
}
