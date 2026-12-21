package service

import (
	"context"
	"errors"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
)

// PageInput names a page of Spiffa for Links: an asset by its slug (the
// Assets page of the project for "", api.ProjectURL), a version of it (for 0 the thread's, else the
// asset at its newest), and a thread on it by its id or a unique prefix of
// 4 or more characters.
type PageInput struct {
	Asset   string
	Version int
	Thread  string
}

// Links are the links to a page (api.LinksFor), locally and at the address
// remoteHost tells, or why there is no remote one; it is asked only once the
// page is known to be there. The asset, the version and the thread must be
// there, and the thread on the asset; a thread without an asset names its
// own.
func (s *Service) Links(ctx context.Context, project string, in PageInput, remoteHost RemoteHost) (api.LinkAnswer, error) {
	slug, n := in.Asset, in.Version
	if n < 0 {
		return api.LinkAnswer{}, invalidf("version: give a whole number of at least 1, or leave it out")
	}
	var thread store.Thread
	if in.Thread != "" {
		var err error
		if thread, err = s.st.FindThread(ctx, in.Thread); err != nil {
			return api.LinkAnswer{}, err
		}
	}
	var asset store.Asset
	var err error
	switch {
	case slug != "":
		asset, err = s.asset(ctx, project, slug)
	case thread.ID != "":
		asset, err = s.assetByID(ctx, thread.AssetID)
		slug = asset.Slug
	case n > 0:
		return api.LinkAnswer{}, invalidf("version %d: give its asset too", n)
	default:
		sc, err := s.readScopeOf(ctx, project)
		if err != nil {
			return api.LinkAnswer{}, err
		}
		return s.linkAnswer(ctx, remoteHost, sc.Handle, "", 0, "")
	}
	if err != nil {
		return api.LinkAnswer{}, err
	}
	if thread.ID != "" && thread.AssetID != asset.ID {
		return api.LinkAnswer{}, invalidf("thread %s is on %s, not %s", thread.ID[:8], thread.AssetSlug, slug)
	}
	switch {
	case n > 0:
		if _, err := s.version(ctx, asset, n); err != nil {
			return api.LinkAnswer{}, err
		}
	case thread.ID != "":
		n = thread.Version
	}
	return s.linkAnswer(ctx, remoteHost, asset.Handle, slug, n, thread.ID)
}

// linkAnswer is a page's links (api.LinksFor), with the remote one while
// remote access is up, else why there is none.
func (s *Service) linkAnswer(ctx context.Context, remoteHost RemoteHost, handle, slug string, n int, threadID string) (api.LinkAnswer, error) {
	host, err := remoteHost(ctx)
	down, isDown := errors.AsType[*RemoteDown](err)
	if err != nil && !isDown {
		return api.LinkAnswer{}, err
	}
	if isDown {
		return api.LinkAnswer{Links: api.LinksFor(s.cfg.URL(), "", handle, slug, n, threadID), State: down.State, Why: down.Why}, nil
	}
	return api.LinkAnswer{Links: api.LinksFor(s.cfg.URL(), host, handle, slug, n, threadID), State: "up"}, nil
}
