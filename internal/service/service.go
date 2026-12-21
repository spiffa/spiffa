// Package service is what Spiffa does with assets, versions and threads. The
// HTTP API and MCP call it, and the CLI reaches it through the HTTP API, so
// every rule lives here once.
package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
	"golang.org/x/sync/singleflight"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/hub"
	"github.com/spiffa/spiffa/internal/scene"
	"github.com/spiffa/spiffa/internal/store"
)

// Service runs Spiffa's actions on the store and the file store.
type Service struct {
	cfg config.Config
	st  *store.Store
	fs  *files.Files
	// locks holds a mutex per asset ID (lockAsset).
	locks sync.Map
	// fileLocks holds a mutex per assets.json path (lockAssetsFile).
	fileLocks sync.Map
	// gone holds the heads of code versions that git collected, as
	// goneHead, so that keepRefs looks for each only once.
	gone sync.Map
	// hub passes new events on to those waiting for them (UseHub).
	hub *hub.Hub
	// derive is the queue of derived files (UseDerive).
	derive *derive.Queue
	// builds is the lane of profile builds (UseBuilds).
	builds *derive.Builds
	// noted writes the last use of devices and tokens, once a minute each.
	noted noter
	// touched writes the last use of derived files, once an hour each, so
	// that the sweep keeps those in use.
	touched noter
	// ingestTimeout bounds the reads of a publish's files (IngestTimeout).
	ingestTimeout time.Duration
	// maxPatch and maxDiff are the most a file's patch and a whole diff
	// hold before files are left out as too big (MaxPatch, MaxDiff).
	maxPatch, maxDiff int
	// drawLists are the draw lists parsed last, by their blob's hash
	// (drawList).
	drawLists *lru.Cache[string, *scene.DrawList]
	// glbJSONs are the GLBs' JSON chunks read last, by their blob's hash
	// (storedLevelFiles); nil for a file that is no GLB.
	glbJSONs *lru.Cache[string, []byte]
	// trees are the checkouts git listed last for each project's main
	// folder (projectTrees).
	trees sync.Map
	// afterChecks, a test's, runs once a publish has checked its files and
	// before it stores them; nil otherwise.
	afterChecks func()
	// devicesRevoked hears of the devices a collection revoked
	// (OnDevicesRevoked).
	devicesRevoked func(ids []string)
	// afterThread and onFileExtras, a test's, see each new thread once its
	// write is done (afterNewThread) and each file a version read gives
	// its extras (fileExtras); nil otherwise.
	afterThread  func(store.Thread)
	onFileExtras func(store.File)
	// undecodable holds the ids of the version files pictureOf could not
	// read as pictures, so each is logged once.
	undecodable sync.Map
	// assets is what each project's checkouts' assets.json hold
	// (WatchAssetsFiles).
	assets assetsFiles
	// settingsReads lets the callers of a project at once share one read
	// of its settings, and settingsChecked holds when each project's were
	// checked last (RefreshSettings), by now, the clock.
	settingsReads   singleflight.Group
	settingsChecked sync.Map
	now             func() time.Time
}

// New is a service on st and fs.
func New(cfg config.Config, st *store.Store, fs *files.Files) *Service {
	return &Service{cfg: cfg, st: st, fs: fs, noted: noter{every: time.Minute}, touched: noter{every: time.Hour},
		ingestTimeout: IngestTimeout, maxPatch: MaxPatch, maxDiff: MaxDiff, drawLists: newDrawLists(), glbJSONs: newGLBJSONs(),
		assets: newAssetsFiles(), now: time.Now}
}

// UseHub gives the service the hub on its store, for actions that wait for
// new events.
func (s *Service) UseHub(h *hub.Hub) {
	s.hub = h
}

// UseDerive gives the service the queue of derived files on its store.
func (s *Service) UseDerive(q *derive.Queue) {
	s.derive = q
}

// UseBuilds gives the service the lane of profile builds on its store.
func (s *Service) UseBuilds(b *derive.Builds) {
	s.builds = b
}

// lockAsset locks an asset and returns its unlock. A code asset's lock is
// held while refs/spiffa refs are written or deleted, together with the check
// that the asset is not archived, so that a read keeping its refs never
// undoes an archive that deletes them. Other assets go on meanwhile.
func (s *Service) lockAsset(assetID string) (unlock func()) {
	m, _ := s.locks.LoadOrStore(assetID, new(sync.Mutex))
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// Who is the caller of an action: a principal, and where the request came
// from.
type Who struct {
	Principal store.Principal
	// DeviceID is the paired device a remote request came from.
	DeviceID string
	// Local is true for a request on the local listener.
	Local bool
}

// IsOwner tells whether the caller is the owner, who may do everything.
func (w Who) IsOwner() bool {
	return w.Principal.Kind == "owner"
}

var (
	// ErrForbidden is the error for an action the caller may not do, such
	// as an agent archiving an asset. The API answers it with 403.
	ErrForbidden = errors.New("forbidden")
	// ErrUnauthorized is the error for a caller who is no one Spiffa knows,
	// such as one with an unknown token. The API answers it with 401.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrTimedOut is the error for work over its own time limit, such as
	// the reads of a publish's files (IngestTimeout). The API answers it
	// with 504.
	ErrTimedOut = errors.New("timed out")
)

// LocalCaller is who a request on the local listener comes from: the agent
// whose token it carries, whose use it notes at most once a minute, or the
// owner when it carries none (token ""), which needs no read of the
// database.
func (s *Service) LocalCaller(ctx context.Context, token string) (Who, error) {
	if token == "" {
		return Who{Principal: store.Owner(), Local: true}, nil
	}
	p, err := s.st.TokenPrincipal(ctx, token)
	if errors.Is(err, store.ErrNotFound) {
		return Who{}, kindError{"unknown token", ErrUnauthorized}
	}
	if err != nil {
		return Who{}, err
	}
	// keyed by the token's hash, so that no token stays in memory
	sum := sha256.Sum256([]byte(token))
	s.noted.note(ctx, "token "+string(sum[:]), time.Now(), func() error { return s.st.TokenUsed(ctx, token) })
	return Who{Principal: p, Local: true}, nil
}

// kindError is an error with a message of its own, for the caller, that
// errors.Is matches to its kind (Failure): store.ErrInvalid,
// store.ErrNotFound, store.ErrConflict, ErrForbidden or ErrUnauthorized, or
// the *http.MaxBytesError of a body or a file over its limit.
type kindError struct {
	msg  string
	kind error
}

func (e kindError) Error() string { return e.msg }
func (e kindError) Unwrap() error { return e.kind }

// invalidf is a store.ErrInvalid: the request is wrong as it is given.
func invalidf(format string, args ...any) error {
	return kindError{fmt.Sprintf(format, args...), store.ErrInvalid}
}

// notFoundf is a store.ErrNotFound.
func notFoundf(format string, args ...any) error {
	return kindError{fmt.Sprintf(format, args...), store.ErrNotFound}
}

// forbiddenf is an ErrForbidden.
func forbiddenf(format string, args ...any) error {
	return kindError{fmt.Sprintf(format, args...), ErrForbidden}
}

// ownerOnly refuses an action to everyone but the owner, with the
// ErrForbidden "only the owner can <action>".
func ownerOnly(who Who, action string) error {
	if who.IsOwner() {
		return nil
	}
	return forbiddenf("only the owner can %s", action)
}

// asset is the asset with that slug (or <handle>:<slug>, qualified) in
// the project ref names (ScopeOf),
// the one in no project alone for NoProjectRef, archived or not; an unknown one is a store.ErrNotFound that names it, and
// one that more than one project has, with no project named, a
// *store.AmbiguousError.
func (s *Service) asset(ctx context.Context, project, slug string) (store.Asset, error) {
	project, slug = qualified(project, slug)
	sc, err := s.readScopeOf(ctx, project)
	if err != nil {
		return store.Asset{}, err
	}
	return s.assetIn(ctx, sc.lookup(), slug)
}

// qualified is the project ref and slug a lookup of slug in the project
// ref names takes: for a slug named with its project, <handle>:<slug>
// (NoProjectRef for no project), that handle and the slug, whatever ref
// was; else ref and slug. A page names another asset than its own so, as
// a link to another project's asset of the same slug is; a slug never has
// ':' (store.CheckSlug).
func qualified(ref, slug string) (string, string) {
	if handle, rest, ok := strings.Cut(slug, ":"); ok {
		return handle, rest
	}
	return ref, slug
}

// assetIn is asset in the project with that id ("" for any); for
// store.InNoProject, the asset in no project of the slug alone, for reads
// and writes alike (a page asks for another asset in its own project).
func (s *Service) assetIn(ctx context.Context, projectID, slug string) (store.Asset, error) {
	a, err := s.st.AssetBySlug(ctx, projectID, slug)
	if errors.Is(err, store.ErrNotFound) {
		return store.Asset{}, notFoundf("no asset %s", slug)
	}
	return a, err
}

// assetByID is the asset with that ID, archived or not, as a thread, an
// event or a mark names it.
func (s *Service) assetByID(ctx context.Context, id string) (store.Asset, error) {
	return s.st.AssetByID(ctx, id)
}

// version is version n of an asset; an unknown one is a store.ErrNotFound
// that names it.
func (s *Service) version(ctx context.Context, asset store.Asset, n int) (store.Version, error) {
	v, err := s.st.VersionByNumber(ctx, asset.ID, n)
	if errors.Is(err, store.ErrNotFound) {
		return store.Version{}, notFoundf("no v%d of %s", n, asset.Slug)
	}
	return v, err
}

// principals maps every principal's ID to it, for the names of authors.
func (s *Service) principals(ctx context.Context) (map[string]store.Principal, error) {
	list, err := s.st.Principals(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]store.Principal, len(list))
	for _, p := range list {
		out[p.ID] = p
	}
	return out, nil
}
