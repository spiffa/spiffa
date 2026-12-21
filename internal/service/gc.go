package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/rename"
	"github.com/spiffa/spiffa/internal/store"
)

// Spiffa's garbage collection: what any reference holds is kept, and what
// none does goes a day after it was last stored; derived files are a cache;
// a version is never deleted, but the owner may purge its files; and a
// scrub hashes the stored blobs again.

// cheapRecipes are the derived files a collection drops once unused for 30
// days, as they are made again when asked for: a light copy, a picture's
// zoom tiles, a video's proxy and a sound's proxy are, the next time their
// version is read, and a proxy's filmstrip once the proxy is made again; a
// picture's regions, a video's frames, a spectrogram's tiles and a
// sound's pictures the next time a page or a note's preview asks, and a
// comparison of two sounds the next time a note's placement asks. A
// model's stats, a picture's placement grid, a video's or a sound's stats
// and waveform, and a video's frame hashes stay while their source does.
// A video's thumbnail is made from the original, so a dropped proxy never
// takes it along.
var cheapRecipes = []string{derive.ThumbRecipe, derive.TilesRecipe, derive.RegionRecipe, derive.ModelThumbRecipe, derive.ModelShotRecipe, derive.SceneMapRecipe, derive.SceneShotRecipe,
	derive.ViewCopyRecipe, derive.GzipRecipe, derive.ProxyRecipe, derive.FilmstripRecipe, derive.VideoThumbRecipe, derive.FrameRecipe,
	derive.SpectrogramRecipe, derive.AudioShotRecipe, derive.AudioProxyRecipe, derive.AudioCompareRecipe}

// scratch are the scratch entries in tmp/ the disk walk removes once stale:
// unfinished ingests, and the folders of derived files' jobs and of builds,
// which the server clears as it starts too.
var scratch = []string{"ingest-*", "derive-*", "build-*"}

// uploadsIdle is how long a partial upload waits unchanged for its
// request to resume it before a collection removes it.
const uploadsIdle = 24 * time.Hour

// errDryRun rolls a dry run's write back.
var errDryRun = errors.New("a dry run changes nothing")

// Purge purges the files of version n of an asset, which only the owner
// may: they lose their blobs and are marked purged, and the next
// collection a day on removes the blobs nothing else references, with what
// was derived from them. The version, its files' roles and names, its
// threads and its verdicts stay. A purge emits version.purged; purging
// again changes nothing.
func (s *Service) Purge(ctx context.Context, who Who, project, slug string, n int) error {
	if err := ownerOnly(who, "purge a version's files"); err != nil {
		return err
	}
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return err
	}
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return err
	}
	return s.st.Write(ctx, func(tx *store.Tx) error { return purgeVersion(tx, who.Principal.ID, asset.ID, v.ID) })
}

// purgeVersion purges the files of a version of an asset, with a
// version.purged event by principal by, unless they were purged already.
func purgeVersion(tx *store.Tx, by, assetID, versionID string) error {
	purged, err := tx.PurgeVersion(versionID)
	if err != nil || purged == 0 {
		return err
	}
	_, err = tx.Emit(store.Event{Type: "version.purged", ActorID: by, AssetID: assetID, VersionID: versionID})
	return err
}

// GCInput is a garbage collection asked for: a dry run only counts what it
// would remove.
type GCInput struct {
	DryRun bool `json:"dryRun"`
}

// GC collects garbage now, as the owner asks for it (spiffa gc); a dry run
// only counts what it would remove (CollectGarbage), and changing nothing,
// anyone may ask for it.
func (s *Service) GC(ctx context.Context, who Who, dryRun bool) (api.GCReport, error) {
	if !dryRun {
		if err := ownerOnly(who, "collect garbage"); err != nil {
			return api.GCReport{}, err
		}
	}
	return s.CollectGarbage(ctx, time.Now(), dryRun)
}

// CollectGarbage collects, as of now, what nothing keeps any more. In one
// write it drops the profile builds, derived files, pairing codes and held
// feedback of idle sessions it no longer keeps, and the rows of the blobs
// nothing references that were last stored over a day before now (the
// store's DropBuilds … SweepBlobs), and revokes the devices unseen for long;
// once that write commits, it removes the blobs' files, and tells which
// devices it revoked (OnDevicesRevoked). Then the disk walk removes the blob files that have no row,
// as a refused publish leaves them, and the scratch in tmp/ (scratch),
// last changed over a day before now, but the folder of a build still
// queued or running; last, the partial uploads unchanged for uploadsIdle
// whose lock no request holds (files.Files.SweepUploads). It holds the
// file store alone throughout (files.Files.Exclusive), so no file it could
// remove is being stored meanwhile. A build's manifest that cannot be read stops it: the files the
// manifest lists would be swept. A dry run rolls the write back, removes
// nothing, and reports what it would remove.
func (s *Service) CollectGarbage(ctx context.Context, now time.Time, dryRun bool) (api.GCReport, error) {
	release := s.fs.Exclusive()
	defer release()
	var report api.GCReport
	var swept []files.Blob
	var unseen []string
	err := s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		if report.Builds, err = tx.DropBuilds(now); err != nil {
			return err
		}
		c := store.Collection{Now: now, Revs: s.currentRevs(), Cheap: cheapRecipes}
		if c.Listed, err = s.listed(tx); err != nil {
			return err
		}
		if report.Derivatives, err = tx.DropDerivatives(c); err != nil {
			return err
		}
		if report.PairingCodes, err = tx.DropPairingCodes(now); err != nil {
			return err
		}
		if unseen, err = tx.RevokeUnseenDevices(now); err != nil {
			return err
		}
		if report.Held, err = tx.DropIdleHeld(now); err != nil {
			return err
		}
		if swept, err = tx.SweepBlobs(c); err != nil {
			return err
		}
		if dryRun {
			return errDryRun
		}
		return nil
	})
	if err != nil && !errors.Is(err, errDryRun) {
		return api.GCReport{}, err
	}
	report.Devices = len(unseen)
	if !dryRun && len(unseen) > 0 && s.devicesRevoked != nil {
		s.devicesRevoked(unseen)
	}
	report.Blobs = len(swept)
	for _, b := range swept {
		report.Bytes += b.Size
		if dryRun {
			continue
		}
		// a file left behind has no row now: the next disk walk removes it
		if err := s.fs.Remove(b.Hash); err != nil {
			log.Printf("garbage collection: %v", err)
		}
	}
	if err := s.walk(ctx, now.Add(-store.BlobGrace), dryRun, &report); err != nil {
		return api.GCReport{}, err
	}
	if report.Uploads, err = s.fs.SweepUploads(ctx, now, uploadsIdle, dryRun); err != nil {
		return api.GCReport{}, err
	}
	return report, nil
}

// currentRevs are the current rev of each recipe of the queue of derived
// files, none without it.
func (s *Service) currentRevs() map[string]int {
	if s.derive == nil {
		return nil
	}
	return derive.CurrentRevs(s.derive.Recipes())
}

// listed are the blobs the manifests of the builds there are list: their
// files and their gzip twins, which those builds keep.
func (s *Service) listed(tx *store.Tx) ([]string, error) {
	manifests, err := tx.BuildManifests()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, hash := range manifests {
		m, err := s.manifest(hash)
		if err != nil {
			return nil, fmt.Errorf("reading the manifest %s, whose files the collection keeps: %w", hash, err)
		}
		for _, f := range m.Files {
			out = append(out, f.Hash)
			if f.GZ != "" {
				out = append(out, f.GZ)
			}
		}
	}
	return out, nil
}

// walk is a collection's disk walk, which holds the file store alone: it
// removes the blob files that have no row and the scratch in tmp/ last
// changed before cutoff, and counts them, and the blob files' bytes, in
// report; a dry run only counts them.
func (s *Service) walk(ctx context.Context, cutoff time.Time, dryRun bool, report *api.GCReport) error {
	recorded, err := s.st.BlobHashes(ctx)
	if err != nil {
		return err
	}
	err = s.fs.Walk(func(hash string, info fs.FileInfo) error {
		if recorded[hash] || !info.ModTime().Before(cutoff) {
			return nil
		}
		if !dryRun {
			err := s.fs.Remove(hash)
			if rename.InUse(err) {
				// on Windows a tool may have it open: the next one removes it
				log.Printf("garbage collection: %v", err)
				return nil
			}
			if err != nil {
				return err
			}
		}
		report.Files++
		report.Bytes += info.Size()
		return nil
	})
	if err != nil {
		return fmt.Errorf("walking the file store: %w", err)
	}
	stale, err := s.staleScratch(ctx, cutoff)
	if err != nil {
		return err
	}
	for _, path := range stale {
		if !dryRun {
			if err := derive.RemoveAll(path); err != nil {
				log.Printf("garbage collection: removing %s: %v", path, err)
				continue
			}
		}
		report.Files++
	}
	return nil
}

// staleScratch are the scratch entries in tmp/ (scratch) last changed
// before cutoff, but the folder of a build that is queued or running, which
// holds the build's snapshot.
func (s *Service) staleScratch(ctx context.Context, cutoff time.Time) ([]string, error) {
	var out []string
	for _, pattern := range scratch {
		matches, err := filepath.Glob(filepath.Join(files.TmpDir(s.cfg.Home), pattern))
		if err != nil {
			return nil, err
		}
		for _, path := range matches {
			info, err := os.Lstat(path)
			if errors.Is(err, fs.ErrNotExist) || err == nil && !info.ModTime().Before(cutoff) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if id, ok := strings.CutPrefix(filepath.Base(path), "build-"); ok {
				b, err := s.st.Build(ctx, id)
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					return nil, err
				}
				if err == nil && (b.State == "queued" || b.State == "running") {
					continue
				}
			}
			out = append(out, path)
		}
	}
	return out, nil
}

// Scrub hashes the stored blobs again, up to budget bytes
// (store.BlobsToScrub): those never checked first, then the one checked
// longest ago. A blob whose bytes no longer have its hash, or whose file is
// gone, is marked corrupt, logged and announced once (blob.corrupt), and
// never deleted. A blob that cannot be read for another reason is logged,
// and checked on a later run.
func (s *Service) Scrub(ctx context.Context, budget int64) (api.ScrubReport, error) {
	list, err := s.st.BlobsToScrub(ctx, budget)
	if err != nil {
		return api.ScrubReport{}, err
	}
	var report api.ScrubReport
	for _, b := range list {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		corrupt, err := s.scrub(ctx, b)
		if err != nil {
			log.Printf("scrubbing blob %s: %v", b.Hash, err)
			continue
		}
		report.Blobs++
		report.Bytes += b.Size
		if corrupt {
			report.Corrupt++
		}
	}
	return report, nil
}

// scrub hashes the blob b again, holding the file store so that no sweep
// removes it meanwhile, and records what it found; it tells whether it
// marked b corrupt.
func (s *Service) scrub(ctx context.Context, b files.Blob) (bool, error) {
	release := s.fs.Hold()
	defer release()
	sound, err := s.fs.Verify(ctx, b.Hash)
	why := "its bytes no longer have its hash"
	switch {
	case errors.Is(err, fs.ErrNotExist):
		why = "its file is gone"
	case err != nil:
		return false, err
	}
	var marked bool
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		if sound {
			return tx.Verified(b.Hash)
		}
		var err error
		marked, err = tx.MarkCorrupt(b.Hash, why)
		return err
	})
	if marked {
		log.Printf("blob %s is corrupt: %s; Spiffa keeps it as it is", b.Hash, why)
	}
	return marked, err
}
