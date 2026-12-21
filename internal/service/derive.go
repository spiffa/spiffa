package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/store"
)

// Derived lists the files of a recipe derived from the blob hash, every rev
// and params, the newest rev first.
func (s *Service) Derived(ctx context.Context, hash, recipe string) ([]api.Derivative, error) {
	list, err := s.st.DerivativesOf(ctx, hash, recipe)
	if err != nil {
		return nil, err
	}
	out := make([]api.Derivative, 0, len(list))
	for _, d := range list {
		out = append(out, api.Derivative{Recipe: d.Recipe, Rev: d.Rev, Params: d.Params, State: d.State, Output: d.Output,
			Error: d.Error, Created: d.Created, Finished: d.Finished})
	}
	return out, nil
}

// Making is what Spiffa has to make of thumbnails, previews and the like
// (derive.Queue.Making); nothing on a server that makes none.
func (s *Service) Making(ctx context.Context) (api.Making, error) {
	if s.derive == nil {
		return api.Making{Begun: true}, nil
	}
	return s.derive.Making(ctx)
}

// RetryDerived queues again the files of a recipe derived from the blob
// hash that failed, of the recipe's current rev; those in other states, or
// of a rev Spiffa no longer makes, are left as they are. Owner only: a
// failure is retried once by itself, and the owner decides when a file
// that failed for good is worth another try.
func (s *Service) RetryDerived(ctx context.Context, who Who, hash, recipe string) error {
	if err := ownerOnly(who, "retry thumbnails and previews"); err != nil {
		return err
	}
	if s.derive == nil {
		return errors.New("retrying thumbnails and previews needs the queue (UseDerive)")
	}
	list, err := s.st.DerivativesOf(ctx, hash, recipe)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return notFoundf("no %s of %s", recipe, hash)
	}
	for _, d := range list {
		if d.State != "failed" || !s.derive.Current(d.DerivativeKey) {
			continue
		}
		if err := s.derive.Retry(ctx, d.DerivativeKey); err != nil {
			return err
		}
	}
	return nil
}

// queueDerived queues the derived files of a version just written
// (derive.QueueVersion). The write stands whatever happens: a failure is
// logged. A light copy and stats that were not queued are asked for again
// when they are wanted (fileView, Stats); gzip twins and thumbnails are
// not, and a client goes on without them.
func (s *Service) queueDerived(ctx context.Context, versionID string) {
	if s.derive == nil {
		return
	}
	if err := s.derive.QueueVersion(ctx, versionID); err != nil {
		log.Printf("queueing the thumbnails and previews of version %s: %v", versionID, err)
	}
}

// fileView is the light copy of a version file of the asset assetID, for a
// model that gets one (derive.ViewCopied), else nil (shownView).
func (s *Service) fileView(ctx context.Context, assetID string, f store.File) *api.FileView {
	if s.derive == nil || !s.derive.ViewCopied(f) {
		return nil
	}
	return s.shownView(ctx, derive.FileRequest(derive.ViewCopyRecipe, f, assetID))
}

// shownView is the derived file a viewer loads that r asks for, such as a
// model's light copy or a video's proxy: the one Spiffa shows
// (derive.Queue.Shown), whose use it notes once it is made, asked for now
// when the current one never was or the sweep dropped it. Its state never
// fails a read: one that cannot be asked for or read is logged and
// answered as queued, and the next read asks again.
func (s *Service) shownView(ctx context.Context, r derive.Request) *api.FileView {
	queued := &api.FileView{State: "queued"}
	d, ok := s.shownOf(ctx, r)
	if !ok {
		return queued
	}
	view := &api.FileView{State: d.State, Error: d.Error}
	if d.State == "done" {
		b, err := s.st.Blob(ctx, d.Output)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("the %s of %s: %v", r.Recipe, r.Source, err)
			}
			return queued
		}
		view.Hash, view.Size = b.Hash, b.Size
		s.touch(ctx, d.DerivativeKey)
	}
	return view
}

// touch notes that a derived file was handed out, at most once an hour
// each, so that the sweep keeps what is in use; a failure is logged, and
// the request goes on.
func (s *Service) touch(ctx context.Context, k store.DerivativeKey) {
	key := fmt.Sprintf("%s %d %s %s", k.Recipe, k.Rev, k.ParamsHash, k.Source)
	s.touched.note(ctx, key, time.Now(), func() error {
		return s.st.Write(ctx, func(tx *store.Tx) error { return tx.TouchDerivative(k) })
	})
}

// gzipTwin is the gzip twin made of the blob hash, for a request that may
// get it (files.WantsGzip) of a file named name that has one
// (files.Gzipped); else nil. A failed read is logged, and the blob goes as
// it is.
func (s *Service) gzipTwin(r *http.Request, hash, name string) *store.Derivative {
	if !files.WantsGzip(r) || !files.Gzipped(name) || !files.ValidHash(hash) {
		return nil
	}
	d, err := s.st.NewestDone(r.Context(), hash, derive.GzipRecipe)
	if err != nil && r.Context().Err() == nil {
		log.Printf("looking for the gzip twin of %s: %v", hash, err)
	}
	return d
}
