package service

import (
	"context"
	"time"

	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/store"
)

// RestoreRefs lets the tests call restoreRefs with an asset read before it
// was archived again.
var RestoreRefs = (*Service).restoreRefs

// SetIngestTimeout sets how long a publish reads its files, so a test need
// not wait half an hour for a read over the bound.
func SetIngestTimeout(s *Service, d time.Duration) {
	s.ingestTimeout = d
}

// SetDiffLimits sets the most a file's patch and a whole diff may hold
// before files are left out as too big.
func SetDiffLimits(s *Service, patch, total int) {
	s.maxPatch, s.maxDiff = patch, total
}

// QueueRefusal lets the tests tell what a caller of BuildProfile is told
// of a snapshot not taken, as a full disk is hard to make.
var QueueRefusal = queueRefusal

// SetAfterChecks runs fn once a publish has checked its files and before it
// stores them, as a file changed on disk meanwhile.
func SetAfterChecks(s *Service, fn func()) {
	s.afterChecks = fn
}

// NoteDraftKey lets the tests check a note's draft key against the page's.
var NoteDraftKey = noteDraftKey

// NoteClientID lets the tests check the clientId read from a note's draft key
// against the page's.
var NoteClientID = noteClientID

// UseFor lets the tests check the use a project's rules give a name.
var UseFor = useFor

// SetAssetsPoll sets how often WatchAssetsFiles reads the files, so a test
// need not wait two seconds for each read.
func SetAssetsPoll(s *Service, d time.Duration) {
	s.assets.poll = d
}

// SetSeamHooks has afterThread see each new thread once its write is done,
// and fileExtras each file a version read gives its extras.
func SetSeamHooks(s *Service, afterThread func(store.Thread), fileExtras func(store.File)) {
	s.afterThread, s.onFileExtras = afterThread, fileExtras
}

// NoteKind lets the tests check the kind of note an anchor's draft key
// names.
var NoteKind = noteKind

// MainFile is the project's assets.json in its main checkout as Spiffa sees
// it, with the held changes laid on it.
func MainFile(s *Service, ctx context.Context, project string) ([]byte, *assetsfile.File, error) {
	p, err := s.st.Project(ctx, project)
	if err != nil {
		return nil, nil, err
	}
	return s.mainFile(ctx, p)
}

// SetClock gives the service the clock of the 2 s gate of RefreshSettings.
func SetClock(s *Service, now func() time.Time) {
	s.now = now
}

// HomeOf is Spiffa's home the service s keeps (Config.Home).
func HomeOf(s *Service) string {
	return s.cfg.Home
}
