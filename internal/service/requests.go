package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
)

// maxReason is the most characters a request's reason may have.
const maxReason = 1000

// RequestInput is a request an agent files for the owner to allow: kind
// archive, with the asset; purge, with the asset and the version whose
// files to remove; assets, with Folder, the checkout whose first
// assets.json to write (askAssets); rename, with the asset, To and
// EntryOf, as Rename renames it (askRename); or adopt, with Folder, a
// folder of the project whose main checkout's uncommitted assets.json
// changes to hold for a branch (askAdopt). Reason says why; Session is the
// session whose waits hear of the decision ("default" when left out).
type RequestInput struct {
	Kind    string `json:"kind"`
	Asset   string `json:"asset"`
	Version int    `json:"version"`
	// Folder is an assets request's checkout, or a folder of an adopt
	// request's project, and Strip the prefixes an assets request's fill
	// strips from slugs (PlanAssetsInit).
	Folder string   `json:"folder"`
	Strip  []string `json:"strip"`
	// To is a rename request's new slug for the asset, and EntryOf the
	// asset whose assets.json entry it takes ("" for none).
	To      string `json:"to"`
	EntryOf string `json:"entryOf"`
	Reason  string `json:"reason"`
	Session string `json:"session"`
}

// Ask files a request for the owner to allow, in place of the pending one
// of its target, which its answer names (Replaced). Everything is checked
// before it is filed. An asset is the one of its slug in the project ref
// names (ScopeOf). Only agents ask: the owner does it at once.
func (s *Service) Ask(ctx context.Context, who Who, project string, in RequestInput) (api.Request, error) {
	if who.Principal.Kind != "agent" {
		return api.Request{}, invalidf("requests are for agents: the owner does it at once")
	}
	reason, err := requestReason(in.Reason)
	if err != nil {
		return api.Request{}, err
	}
	r := store.Request{Kind: in.Kind, Reason: reason, RequestedBy: who.Principal.ID, Session: cmp.Or(in.Session, defaultSession)}
	switch in.Kind {
	case "archive":
		if in.Asset == "" {
			return api.Request{}, invalidf("an archive request gives the asset")
		}
	case "purge":
		if in.Asset == "" || in.Version < 1 {
			return api.Request{}, invalidf("a purge request gives the asset and the version")
		}
	case "assets":
		return s.askAssets(ctx, r, in.Folder, in.Strip)
	case "rename":
		return s.askRename(ctx, project, r, in)
	case "adopt":
		return s.askAdopt(ctx, r, in.Folder)
	default:
		return api.Request{}, invalidf("kind %q: give archive, purge, assets, rename or adopt", in.Kind)
	}
	asset, err := s.asset(ctx, project, in.Asset)
	if err != nil {
		return api.Request{}, err
	}
	r.Target, r.AssetID = "archive:"+asset.ID, asset.ID
	if in.Kind == "purge" {
		v, err := s.version(ctx, asset, in.Version)
		if err != nil {
			return api.Request{}, err
		}
		r.Target, r.VersionID = "purge:"+v.ID, v.ID
	}
	var out api.Request
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		out, err = s.file(tx, r)
		return err
	})
	return out, err
}

// file files a request (FileRequest) and answers it, with the pending
// request it replaced and what differs from that one (changes).
func (s *Service) file(tx *store.Tx, r store.Request) (api.Request, error) {
	before, err := tx.PendingRequest(r.Target)
	switch {
	case err == nil:
		if r.Changed, err = changes(before, r); err != nil {
			return api.Request{}, err
		}
	case !errors.Is(err, store.ErrNotFound):
		return api.Request{}, err
	}
	filed, err := tx.FileRequest(r)
	if err != nil {
		return api.Request{}, err
	}
	return s.apiRequest(filed), nil
}

// changes names what the request r changes against before, the pending
// request of the same target it replaces: for a rename, what renameChanges
// names; for any other, whose target is all it does, nothing.
func changes(before, r store.Request) ([]string, error) {
	if r.Kind == "rename" {
		return renameChanges(before, r)
	}
	return []string{}, nil
}

// requestReason is a request's reason, trimmed; one of more than
// maxReason characters is a store.ErrInvalid.
func requestReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > maxReason {
		return "", invalidf("reason: at most %d characters", maxReason)
	}
	return reason, nil
}

// Requests lists the pending requests, the newest first (status pending,
// or ""), the decided ones, the one decided last first (decided), or all
// of them, the pending first (all).
func (s *Service) Requests(ctx context.Context, status string) ([]api.Request, error) {
	list, err := s.st.Requests(ctx, cmp.Or(status, "pending"))
	if err != nil {
		return nil, err
	}
	out := make([]api.Request, len(list))
	for i, r := range list {
		out[i] = s.apiRequest(r)
	}
	return out, nil
}

// Allow allows a pending request, and carries it out in the write that
// decides it: an archive archives the asset, and a code review loses its
// refs under refs/spiffa, as the owner's archive does; a purge removes the
// version's files, as Purge does; a settings request makes its snapshot the
// project's settings (allowSettings), with a build of each prebuilt
// profile it gives that has none, its module stored before the write
// (prebuiltModules), and once that is written queues a first build of
// each profile Spiffa builds that has none (queueFirstBuilds);
// an assets request writes the first assets.json (allowAssets); an
// adopt request holds the main checkout's assets.json changes (allowAdopt); a
// rename renames the asset, checked again (renameChange). A request
// that cannot be carried out stays pending, and its refusal is never an
// ErrForbidden (decided): so does an import request, kept as history from
// when Spiffa imported, and a look request, kept from when agents asked
// for profiles, which nothing carries out now (errNoImport, errNoLook).
// Only the owner decides, from any device.
func (s *Service) Allow(ctx context.Context, who Who, id string) (api.Request, error) {
	if err := ownerOnly(who, "decide requests"); err != nil {
		return api.Request{}, err
	}
	r, err := s.st.Request(ctx, id)
	if err != nil {
		return api.Request{}, noRequest(id, err)
	}
	carry := func(tx *store.Tx) error { return carryOut(tx, who, r) }
	var asset store.Asset
	var queue []string
	switch r.Kind {
	case "archive":
		if asset, err = s.st.AssetByID(ctx, r.AssetID); err != nil {
			return api.Request{}, err
		}
		defer s.lockAsset(asset.ID)()
	case "settings":
		release := s.fs.Hold()
		defer release()
		modules := s.prebuiltModules(ctx, r)
		base := checkoutBase{err: fmt.Errorf("no project %s", r.Project)}
		if p, err := s.st.Project(ctx, r.Project); err == nil {
			base = s.baseOf(ctx, p)
		}
		carry = func(tx *store.Tx) error {
			var err error
			queue, err = allowSettings(tx, who, r, modules, s.cfg.Home, base)
			return err
		}
	case "look":
		if r.Status == "pending" {
			return api.Request{}, errNoLook
		}
	case "import":
		if r.Status == "pending" {
			return api.Request{}, errNoImport
		}
	case "assets":
		return s.allowAssets(ctx, who, r)
	case "adopt":
		return s.allowAdopt(ctx, who, r)
	case "rename":
		if carry, err = s.renameChange(ctx, who, r); err != nil {
			return api.Request{}, err
		}
	}
	var allowed store.Request
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		if err := decided(carry(tx)); err != nil {
			return err
		}
		var err error
		allowed, err = tx.DecideRequest(id, "allowed", who.Principal.ID)
		return noRequest(id, err)
	})
	if err != nil {
		return api.Request{}, err
	}
	if keepsRefs(asset) {
		s.dropRefs(ctx, asset)
	}
	s.queueFirstBuilds(ctx, r.Project, queue)
	return s.apiRequest(allowed), nil
}

// errNoImport refuses to allow a pending import request: Spiffa no longer
// imports, so the owner denies it.
var errNoImport = kindError{"Spiffa no longer imports: deny this request", store.ErrConflict}

// errNoLook refuses to allow a pending look request: profiles come from
// the project's spiffa.json now, so the owner denies it.
var errNoLook = kindError{"profiles come from the project's spiffa.json now: deny this request", store.ErrConflict}

// carryOut does, as who, what an archive or a purge request asks for.
func carryOut(tx *store.Tx, who Who, r store.Request) error {
	switch r.Kind {
	case "archive":
		return tx.ArchiveAsset(r.AssetID, who.Principal.ID)
	case "purge":
		return purgeVersion(tx, who.Principal.ID, r.AssetID, r.VersionID)
	}
	return fmt.Errorf("carrying out request %s: Spiffa does not carry out a %s request", r.ID, r.Kind)
}

// Deny denies a pending request, which changes nothing else. Only the
// owner decides, from any device.
func (s *Service) Deny(ctx context.Context, who Who, id string) (api.Request, error) {
	if err := ownerOnly(who, "decide requests"); err != nil {
		return api.Request{}, err
	}
	var denied store.Request
	err := s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		denied, err = tx.DecideRequest(id, "denied", who.Principal.ID)
		return noRequest(id, err)
	})
	if err != nil {
		return api.Request{}, err
	}
	return s.apiRequest(denied), nil
}

// AllowAll allows the requests ids, the ones the owner sees, in their
// order, as Allow does each, and counts them; those it cannot allow are in
// Failed, with why. A request filed since is never decided unseen.
func (s *Service) AllowAll(ctx context.Context, who Who, ids []string) (api.Decisions, error) {
	failed, err := decideEach(ctx, who, ids, s.Allow)
	if err != nil {
		return api.Decisions{}, err
	}
	return api.Decisions{Allowed: len(ids) - len(failed), Failed: failed}, nil
}

// DenyAll denies the requests ids as AllowAll allows them.
func (s *Service) DenyAll(ctx context.Context, who Who, ids []string) (api.Decisions, error) {
	failed, err := decideEach(ctx, who, ids, s.Deny)
	if err != nil {
		return api.Decisions{}, err
	}
	return api.Decisions{Denied: len(ids) - len(failed), Failed: failed}, nil
}

// decideEach decides the requests ids with decide, each in a write of its
// own, in order, and returns those it could not decide, still pending or
// gone, each with the message its caller would get (Failure); a failure of
// the server itself is logged. Only the owner decides, and decides some.
func decideEach(ctx context.Context, who Who, ids []string,
	decide func(context.Context, Who, string) (api.Request, error)) ([]api.RequestFailure, error) {
	if err := ownerOnly(who, "decide requests"); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, invalidf("give the requests' ids")
	}
	failed := []api.RequestFailure{}
	for _, id := range ids {
		if _, err := decide(ctx, who, id); err != nil {
			kind, msg := Failure(err)
			if kind == Failed {
				log.Printf("deciding request %s: %v", id, err)
			}
			failed = append(failed, api.RequestFailure{ID: id, Error: msg})
		}
	}
	return failed, nil
}

// apiRequest is a request as the API answers it, with what allowing it
// does in words (RequestWhat) and its row in the Requests view.
func (s *Service) apiRequest(r store.Request) api.Request {
	out := api.Request{ID: r.ID, Kind: r.Kind, Status: r.Status, Agent: r.RequestedBy, AgentName: r.RequesterName, Session: r.Session,
		Reason: r.Reason, Created: r.Created, DecidedBy: r.DeciderName, Decided: r.Decided, Asset: r.AssetSlug, Version: r.VersionNumber,
		URL: api.RequestURL(s.cfg.URL(), r.ProjectHandle, r.ID), Replaced: r.Replaces, Changed: r.Changed, Project: r.ProjectHandle}
	switch r.Kind {
	case "settings":
		ask, err := settingsAskOf(r)
		if err != nil {
			log.Print(err)
		}
		out.Settings = &ask
	case "look":
		look, err := lookOf(r)
		if err != nil {
			log.Print(err)
		}
		out.Look = &look
	case "import":
		ask, err := importAskOf(r)
		if err != nil {
			log.Print(err)
		}
		out.Import = &ask
	case "assets":
		plan, err := assetsPlanOf(r)
		if err != nil {
			log.Print(err)
		}
		out.Assets = &plan
	case "rename":
		ask, err := renameAskOf(r)
		if err != nil {
			log.Print(err)
		}
		out.Rename = &ask
	case "adopt":
		ask, err := adoptAskOf(r)
		if err != nil {
			log.Print(err)
		}
		out.Adopt = &ask
	}
	out.What = RequestWhat(out)
	return out
}

// lookOf is what the look request r asks for, read from its input; its
// profile is its target's.
func lookOf(r store.Request) (api.LookRequest, error) {
	look := api.LookRequest{Profile: strings.TrimPrefix(r.Target, "look:"), Files: []api.LookFile{}}
	if err := json.Unmarshal(r.Input, &look); err != nil {
		return api.LookRequest{}, fmt.Errorf("reading look request %s: %w", r.ID, err)
	}
	return look, nil
}

// importAskOf is what the import request r asked for, read from its input,
// with the job allowing it started: import requests are kept as history,
// and none is filed now.
func importAskOf(r store.Request) (api.ImportAsk, error) {
	var ask api.ImportAsk
	if err := json.Unmarshal(r.Input, &ask); err != nil {
		return api.ImportAsk{}, fmt.Errorf("reading import request %s: %w", r.ID, err)
	}
	ask.Job = r.Job
	return ask, nil
}

// RequestWhat is what allowing a request does, in words: "archive <slug>",
// "remove the files of <slug> v<n>", "register the look <id>", "replace
// the look <id>" for an add of a profile registered when it was filed,
// "change the look <id>", "import the review history", "write
// assets.json in <folder>", "hold the uncommitted assets.json changes of
// <main> for a branch, and restore its file", "change the settings of
// <handle>", or "rename <old> to <new>", with ", taking
// <other>'s assets.json entry" when it takes one; <old> is the slug when it
// was filed.
func RequestWhat(r api.Request) string {
	switch {
	case r.Kind == "import":
		return "import the review history"
	case r.Kind == "settings":
		return "change the settings of " + r.Project
	case r.Kind == "assets" && r.Assets != nil:
		file, err := filepath.Rel(r.Assets.Folder, r.Assets.Path)
		if err != nil {
			file = r.Assets.Path
		}
		return fmt.Sprintf("write %s in %s", filepath.ToSlash(file), r.Assets.Folder)
	case r.Kind == "adopt" && r.Adopt != nil:
		return fmt.Sprintf("hold the uncommitted assets.json changes of %s for a branch, and restore its file", r.Adopt.Folder)
	case r.Kind == "rename" && r.Rename != nil && r.Rename.EntryOf != "":
		return fmt.Sprintf("rename %s to %s, taking %s's assets.json entry", r.Rename.From, r.Rename.To, r.Rename.EntryOf)
	case r.Kind == "rename" && r.Rename != nil:
		return fmt.Sprintf("rename %s to %s", r.Rename.From, r.Rename.To)
	case r.Kind == "archive":
		return "archive " + r.Asset
	case r.Kind == "purge":
		return fmt.Sprintf("remove the files of %s v%d", r.Asset, r.Version)
	case r.Kind == "look" && r.Look != nil && r.Look.Set != nil:
		return "change the look " + r.Look.Profile
	case r.Kind == "look" && r.Look != nil && r.Look.Registered != nil:
		return "replace the look " + r.Look.Profile
	case r.Kind == "look" && r.Look != nil:
		return "register the look " + r.Look.Profile
	}
	return r.Kind
}

// noRequest names the request id in the store.ErrNotFound of a request
// that is not there, or was replaced.
func noRequest(id string, err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return notFoundf("no request %s", id)
	}
	return err
}

// decided is the refusal of an allowed request that could not be carried
// out: an ErrForbidden, such as a folder that is now outside SPIFFA_ROOTS,
// becomes a store.ErrConflict in the same words, since the page takes any
// 403 for a device that is not paired. The request stays pending.
func decided(err error) error {
	if errors.Is(err, ErrForbidden) {
		return kindError{err.Error(), store.ErrConflict}
	}
	return err
}
