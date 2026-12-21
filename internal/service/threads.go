package service

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"path/filepath"
	"slices"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/modelanchor"
	"github.com/spiffa/spiffa/internal/store"
)

// ThreadQuery picks threads. Zero fields match all.
type ThreadQuery struct {
	// Version is the number of the version the threads were written on.
	Version int
	Status  string // open or resolved
	// Since keeps the threads with an event after this event ID.
	Since int64
	// AwaitingAgent keeps the threads whose newest comment is the owner's.
	AwaitingAgent bool
	// Project keeps the threads on the assets of a project (projectOf), ""
	// for any; with an asset named, its threads, wherever the lookup in
	// the project found it.
	Project string
	// On is the number of the version on screen, which each thread is
	// placed on (Thread.Placement and PlacedOn); 0 places none, unless
	// OnLatest.
	On int
	// OnLatest places each thread, when On is 0, on its asset's latest
	// version (versionOnScreen), on every asset.
	OnLatest bool
}

// Threads lists the threads q picks on the asset with that slug in the
// project ref names (ScopeOf), or on every asset for "", when q names no
// version; oldest first.
func (s *Service) Threads(ctx context.Context, project, slug string, q ThreadQuery) ([]api.Thread, error) {
	if q.Status != "" && q.Status != "open" && q.Status != "resolved" {
		return nil, invalidf("status %q: give open or resolved", q.Status)
	}
	if slug == "" && (q.Version != 0 || q.On != 0) {
		return nil, invalidf("a version goes with an asset")
	}
	inProject, err := s.projectNamed(ctx, q.Project)
	if err != nil {
		return nil, err
	}
	var assetID, versionID string
	var place *placer
	if slug != "" {
		asset, err := s.asset(ctx, project, slug)
		if err != nil {
			return nil, err
		}
		// the asset is the one the lookup in the project found, which may
		// be in no project or, named <handle>:<slug>, in another
		assetID, inProject = asset.ID, ""
		if q.Version != 0 {
			v, err := s.version(ctx, asset, q.Version)
			if err != nil {
				return nil, err
			}
			versionID = v.ID
		}
		if q.On != 0 {
			on, err := s.version(ctx, asset, q.On)
			if err != nil {
				return nil, err
			}
			place = s.placer(asset, on)
		}
	}
	threads, err := s.st.Threads(ctx, store.ThreadQuery{AssetID: assetID, VersionID: versionID, Status: q.Status, Since: q.Since,
		AwaitingAgent: q.AwaitingAgent, Project: inProject})
	if err != nil {
		return nil, err
	}
	latest := map[string]*placer{} // by asset id, for OnLatest
	out := make([]api.Thread, len(threads))
	for i, th := range threads {
		out[i] = apiThread(th)
		p := place
		if p == nil && q.OnLatest {
			if p = latest[th.AssetID]; p == nil {
				if p, err = s.placerOn(ctx, th.AssetID, 0); err != nil {
					return nil, err
				}
				latest[th.AssetID] = p
			}
		}
		if p != nil {
			if err := p.place(ctx, th, &out[i]); err != nil {
				return nil, err
			}
		}
	}
	return out, s.addReferences(ctx, out)
}

// ThreadOn is the thread whose id starts with id (Thread), placed on
// version on of its asset, or for 0 on its latest (versionOnScreen).
func (s *Service) ThreadOn(ctx context.Context, id string, on int) (api.Thread, error) {
	th, err := s.st.FindThread(ctx, id)
	if err != nil {
		return api.Thread{}, err
	}
	return s.placed(ctx, th, on)
}

// placed is th as the API gives it, placed on version on of its asset, or
// for 0 on its latest (versionOnScreen).
func (s *Service) placed(ctx context.Context, th store.Thread, on int) (api.Thread, error) {
	p, err := s.placerOn(ctx, th.AssetID, on)
	if err != nil {
		return api.Thread{}, err
	}
	out := []api.Thread{apiThread(th)}
	if err := p.place(ctx, th, &out[0]); err != nil {
		return api.Thread{}, err
	}
	return out[0], s.addReferences(ctx, out)
}

// NewThreads lists the threads q picks that are new to the caller's session
// (default "default"): with an event since it last looked, or with feedback
// it holds; every one for a session that never looked. It moves the
// session's cursor on, as Inbox does (look). It lists at most limit of them
// (0: all), the newest, and total is how many there are: only those it
// lists count as shown, so the session holds the feedback of the others,
// which its next look lists.
func (s *Service) NewThreads(ctx context.Context, who Who, project, session, slug string, q ThreadQuery, limit int) (threads []api.Thread, total int,
	err error) {
	err = s.look(ctx, who, session, func(cursor int64, held []store.Event) (func(store.Event) bool, func(store.Event) bool, error) {
		var err error
		q.Since = cursor
		if threads, err = s.Threads(ctx, project, slug, q); err != nil {
			return nil, nil, err
		}
		heldThreads := map[string]bool{}
		for _, e := range held {
			if onThread(e) {
				heldThreads[e.ThreadID] = true
			}
		}
		if cursor != 0 && len(heldThreads) > 0 {
			// the threads of the held feedback too, in their order
			since := threadIDs(threads)
			q.Since = 0
			if threads, err = s.Threads(ctx, project, slug, q); err != nil {
				return nil, nil, err
			}
			threads = slices.DeleteFunc(threads, func(th api.Thread) bool { return !since[th.ID] && !heldThreads[th.ID] })
		}
		total = len(threads)
		var left func(store.Event) bool
		if limit > 0 && total > limit {
			// the newest limit (threads are oldest first); the others stay new
			cut := threadIDs(threads[:total-limit])
			threads = threads[total-limit:]
			left = func(e store.Event) bool { return onThread(e) && cut[e.ThreadID] }
		}
		listed := threadIDs(threads)
		return func(e store.Event) bool { return onThread(e) && listed[e.ThreadID] }, left, nil
	})
	return threads, total, err
}

// threadIDs is the set of the threads' ids.
func threadIDs(threads []api.Thread) map[string]bool {
	ids := make(map[string]bool, len(threads))
	for _, th := range threads {
		ids[th.ID] = true
	}
	return ids
}

// Thread is the thread whose id starts with id, by Spiffa's prefix rule.
func (s *Service) Thread(ctx context.Context, id string) (api.Thread, error) {
	th, err := s.st.FindThread(ctx, id)
	if err != nil {
		return api.Thread{}, err
	}
	return apiThread(th), nil
}

func apiThread(th store.Thread) api.Thread {
	out := api.Thread{ID: th.ID, Asset: th.AssetSlug, Handle: th.AssetHandle, Version: th.Version, FileRole: th.FileRole, Anchor: th.Anchor, Status: th.Status,
		ResolvedIn: th.ResolvedIn, Imported: th.Imported, AwaitingAgent: th.AwaitingAgent,
		Comments: make([]api.Comment, len(th.Comments)), Created: th.Created, Updated: th.Updated}
	for i, c := range th.Comments {
		out.Comments[i] = apiComment(c)
	}
	out.Words = AnchorWords(out.FileRole, out.Anchor, RootData(out))
	return out
}

func apiComment(c store.Comment) api.Comment {
	return api.Comment{ID: c.ID, Thread: c.ThreadID, Author: c.AuthorName, AuthorKind: c.AuthorKind, Body: c.Body, Data: c.Data,
		Created: c.Created, Edited: c.Edited, Attachments: apiAttachments(c.Attachments)}
}

// apiAttachments are a comment's or a draft's attachments as the API
// answers them, each with the address of its bytes.
func apiAttachments(list []store.Attachment) []api.Attachment {
	out := make([]api.Attachment, len(list))
	for i, a := range list {
		out[i] = api.Attachment{Hash: a.Hash, Role: a.Role, URL: "/api/blobs/" + a.Hash, MIME: a.MIME, Size: a.Size, Meta: a.Meta}
	}
	return out
}

// AttachmentInput is a file to attach to a comment or keep with a draft:
// one uploaded before (POST /api/blobs) by its hash, or a local one by its
// path, which is stored as a publish stores its files; with its role
// (screenshot, the default, preview or attachment) and its meta, a JSON
// object such as {"name": "notes.txt"}.
type AttachmentInput struct {
	Hash string          `json:"hash"`
	Path string          `json:"path"`
	Role string          `json:"role"`
	Meta json.RawMessage `json:"meta"`
}

// PathAttachment is a local file an agent attaches to a comment, by
// its absolute path: with role, attachment when "", and named name, its
// base name when "".
func PathAttachment(path, role, name string) AttachmentInput {
	meta, _ := json.Marshal(map[string]string{"name": cmp.Or(name, filepath.Base(path))}) // a string always marshals
	return AttachmentInput{Path: path, Role: cmp.Or(role, "attachment"), Meta: meta}
}

// storeAttachments are the files to attach to a comment or keep with a
// draft as the store takes them, once each is given as it must be: a hash
// or a path (a path only locally), a role Spiffa knows and meta that is
// an object, and each given by hash is stored. The files named by path are
// then stored in the file store, from the allowed folders only, and their
// blobs are returned to record in the comment's write, which the caller
// holds the file store for (files.Files.Hold) from before this call; a
// caller that names a path reads past its request's bound (readsPaths).
// The allowed folders are those of the project with id projectID, the
// comment's asset's (AllowedFolders). nil stays nil (a draft saved without
// attachments keeps its own).
func (s *Service) storeAttachments(ctx context.Context, who Who, projectID string, in []AttachmentInput) ([]store.Attachment, []files.Blob, error) {
	if in == nil {
		return nil, nil, nil
	}
	out := make([]store.Attachment, len(in))
	sources := make([]fileSource, len(in))
	for i, a := range in {
		switch {
		case a.Hash != "" && a.Path != "":
			return nil, nil, invalidf("attachment %d: give a path or a hash, not both", i+1)
		case a.Hash == "" && a.Path == "":
			return nil, nil, invalidf("attachment %d: give its path or its hash", i+1)
		case a.Path != "" && !who.Local:
			return nil, nil, forbiddenf("files are attached by path only locally; upload them")
		}
		out[i] = store.Attachment{Hash: a.Hash, Role: a.Role, Meta: a.Meta}
		if _, _, err := store.CheckAttachment(out[i]); err != nil {
			return nil, nil, err
		}
		sources[i] = fileSource{hash: a.Hash, path: a.Path}
	}
	if err := s.checkStored(ctx, "attachment", sources); err != nil {
		return nil, nil, err
	}
	var allowed folders
	if attachesPaths(in) {
		var err error
		if allowed, err = s.foldersOf(ctx, projectID); err != nil {
			return nil, nil, err
		}
	}
	blobs, err := s.ingestSources(ctx, sources, "a comment reads its files", allowed)
	if err != nil {
		return nil, nil, err
	}
	for i := range out {
		out[i].Hash = sources[i].hash
	}
	return out, blobs, nil
}

// readsPaths is ctx past its request's bound, as a publish's
// (pastRequestBound), when in attaches a file by path, which a write reads
// for up to IngestTimeout; else ctx as it is.
func (s *Service) readsPaths(ctx context.Context, in []AttachmentInput) (context.Context, context.CancelFunc) {
	if attachesPaths(in) {
		return s.pastRequestBound(ctx)
	}
	return ctx, func() {}
}

// attachesPaths tells whether in attaches a file by its path.
func attachesPaths(in []AttachmentInput) bool {
	return slices.ContainsFunc(in, func(a AttachmentInput) bool { return a.Path != "" })
}

// addBlobs records the blobs of files stored for a write (AddBlob).
func addBlobs(tx *store.Tx, blobs []files.Blob) error {
	for _, b := range blobs {
		if err := tx.AddBlob(b); err != nil {
			return err
		}
	}
	return nil
}

// NewThreadInput is a thread as NewThread starts it.
type NewThreadInput struct {
	// Version is the number of the version on screen; 0 is the latest.
	Version  int    `json:"version"`
	FileRole string `json:"fileRole"`
	// Anchor is the spot, in one shape per kind; none for a general
	// comment.
	Anchor json.RawMessage `json:"anchor"`
	Body   string          `json:"body"`
	// ClientID is the page's id for the thread, so a retried request
	// finds the thread the first one started.
	ClientID string `json:"clientId"`
	// Data is the root comment's, such as a Screenshot's pins and marks.
	Data json.RawMessage `json:"data"`
	// Attachments are files attached to the root comment, such as a
	// screenshot.
	Attachments []AttachmentInput `json:"attachments"`
	// Draft is the draft the comment was written in, which goes with it.
	Draft SentDraft `json:"draft,omitzero"`
}

// NewThread starts a thread on a version of an asset: the one named, else
// the latest (versionOnScreen). On a code review it records moved heads
// first (NoteHeads), so a comment on the newest code is on the head it was
// written on, and its anchor must be on an item of that version
// (checkCodeAnchor), which a passage's goes through checkTextAnchor for. A
// note on a picture of any asset, and any anchor on an image, must be a
// picture's of a picture of the version (checkImageAnchor), which Spiffa
// gives the picture's size; one on a text file of any asset, and any
// anchor on a text, a passage's of a text file of the version
// (checkTextAnchor). The anchor stored is the one the check returns. On a
// scene, an anchor must be none or a scene anchor
// (checkSceneAnchor). On a model, a model anchor must have its shape
// (modelanchor.Check), a Screenshot's data its marks' shape
// (modelanchor.CheckScreenshotData), an Adjust only of parts the version's
// parts file lists (checkAdjustParts), and its pin and the pins of a
// Screenshot's data get their meshes' hashes from Spiffa alone (withMeshHash,
// withDataHashes). A blank text, a file role Spiffa does not know, or an
// attachment that is not given as it must be, is refused before any file
// is read. A note's Send (a pin, a Screenshot or an Adjust, and on a scene
// a span or an area too, with a clientId; noteKind) removes the author's
// draft of that note (noteDraftKey) in the write that
// makes the thread or finds the one its clientId made, so a page that leaves
// before its own delete lands leaves no draft behind; PutDraft drops a save
// of it that lands after that write, so none comes back. Any other comment's
// draft goes so too when in.Draft names it. Once written, the thread gets
// what it asks for (afterNewThread).
func (s *Service) NewThread(ctx context.Context, who Who, project, slug string, in NewThreadInput) (api.Thread, error) {
	if err := store.CheckText(in.Body); err != nil {
		return api.Thread{}, err
	}
	if in.FileRole != "" && !store.ValidRole(in.FileRole) {
		return api.Thread{}, invalidf("file role %q: Spiffa does not know it", in.FileRole)
	}
	ctx, cancel := s.readsPaths(ctx, in.Attachments)
	defer cancel()
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.Thread{}, err
	}
	s.noteHeadsOnRead(ctx, asset)
	v, err := s.versionOnScreen(ctx, asset, in.Version)
	if err != nil {
		return api.Thread{}, err
	}
	// a note on a video, a sound, a picture or a text file of any asset first, then by the asset's kind
	switch kind := anchorKind(in.Anchor); {
	case asset.Kind == "code":
		if in.Anchor, err = s.checkCodeAnchor(ctx, v, in.Anchor); err != nil {
			return api.Thread{}, err
		}
	case kind == "video" || kind == "" && asset.Kind == "video":
		if in.Anchor, err = s.checkVideoAnchor(ctx, v, in.FileRole, in.Anchor); err != nil {
			return api.Thread{}, err
		}
	case kind == "audio" || kind == "" && asset.Kind == "audio":
		if in.Anchor, err = s.checkAudioAnchor(ctx, v, in.FileRole, in.Anchor); err != nil {
			return api.Thread{}, err
		}
	case kind == "image" || kind != "text" && asset.Kind == "image":
		if in.Anchor, err = s.checkImageAnchor(ctx, v, in.FileRole, in.Anchor); err != nil {
			return api.Thread{}, err
		}
	case kind == "text" || asset.Kind == "text":
		var named struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(in.Anchor, &named) // not an object: the check refuses it
		if in.Anchor, err = s.checkTextAnchor(ctx, v, TextSel{Role: in.FileRole, Name: named.Name}, in.Anchor); err != nil {
			return api.Thread{}, err
		}
	case asset.Kind == "scene":
		if err := checkSceneAnchor(in.Anchor); err != nil {
			return api.Thread{}, err
		}
	case asset.Kind == "model":
		if err := modelanchor.Check(in.Anchor, false); err != nil {
			return api.Thread{}, err
		}
		if err := modelanchor.CheckScreenshotData(in.Anchor, in.Data, false); err != nil {
			return api.Thread{}, err
		}
		if err := s.checkAdjustParts(ctx, v, in.Anchor); err != nil {
			return api.Thread{}, err
		}
		if in.Anchor, err = s.withMeshHash(ctx, asset.ID, v, in.FileRole, in.Anchor); err != nil {
			return api.Thread{}, err
		}
		if in.Data, err = s.withDataHashes(ctx, asset, v, in.FileRole, in.Anchor, in.Data); err != nil {
			return api.Thread{}, err
		}
	}
	release := s.fs.Hold()
	defer release()
	attachments, blobs, err := s.storeAttachments(ctx, who, asset.Project, in.Attachments)
	if err != nil {
		return api.Thread{}, err
	}
	// a note's draft, which goes with its thread
	var draft string
	if kind := noteKind(in.Anchor); kind != "" && in.ClientID != "" {
		draft = noteDraftKey(draftName(asset), v.Number, kind, in.ClientID)
	}
	var th store.Thread
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		if err := addBlobs(tx, blobs); err != nil {
			return err
		}
		var err error
		th, err = tx.NewThread(store.NewThread{AssetID: asset.ID, VersionID: v.ID, FileRole: in.FileRole, Anchor: in.Anchor,
			AuthorID: who.Principal.ID, DeviceID: who.DeviceID, Body: in.Body, ClientID: in.ClientID, Data: in.Data, Attachments: attachments})
		if err != nil {
			return err
		}
		if err := removeSent(tx, who, in.Draft); err != nil || draft == "" {
			return err
		}
		return tx.DeleteDraft(who.Principal.ID, draft, "")
	})
	if err != nil {
		return api.Thread{}, err
	}
	s.afterNewThread(ctx, asset, v, th)
	return apiThread(th), nil
}

// afterNewThread does what a new thread th on version v asks for once its
// write is done, by its anchor's kind: a picture's (afterImageThread). A
// failure is logged, and the thread stands.
func (s *Service) afterNewThread(ctx context.Context, asset store.Asset, v store.Version, th store.Thread) {
	if s.afterThread != nil {
		s.afterThread(th)
	}
	if anchorKind(th.Anchor) != "image" {
		return
	}
	if err := s.afterImageThread(ctx, asset, v, th); err != nil {
		log.Printf("after thread %s on %s v%d: %v", th.ID, asset.Slug, v.Number, err)
	}
}

// anchorKind is an anchor's kind, "" for none or one that is not an object
// with a kind.
func anchorKind(anchor json.RawMessage) string {
	var head struct {
		Kind string `json:"kind"`
	}
	_ = json.Unmarshal(anchor, &head) // none, or not an object: no kind
	return head.Kind
}

// codeAnchor is where a thread on a code review is: an item of the review,
// and for a comment on a line its file (by the page's name "file", or
// "path"), side and line, with the line's code as written then and the
// commit it was on.
type codeAnchor struct {
	Kind string  `json:"kind"`
	Item *int    `json:"item"`
	File *string `json:"file"`
	Path *string `json:"path"`
	Side *string `json:"side"`
	Line *int    `json:"line"`
	Code *string `json:"code"`
	SHA  *string `json:"sha"`
}

// errCodeAnchor refuses an anchor that is not an anchor's shape.
var errCodeAnchor = invalidf(`anchor: give {"kind": "code", "item": n}, and for a line also "file" (or "path"), "side" ("old" or "new"), "line" (from 1) and, optionally, its "code" and "sha"; or another medium's anchor, such as {"kind": "text", …}`)

// checkCodeAnchor checks the anchor of a new thread on version v of a code
// review, and returns the anchor to store: none, for a general comment; a
// code anchor on an item v saw, on the item as a whole or on a line of a
// file, as it is; a passage of a markdown file the review shows rendered
// (kind text) as checkTextAnchor returns it, on the file its item, path and
// side name; or the anchor of another medium, as it is, whose shape that
// medium's viewer keeps. Any other is refused.
func (s *Service) checkCodeAnchor(ctx context.Context, v store.Version, anchor json.RawMessage) (json.RawMessage, error) {
	if noAnchor(anchor) {
		return anchor, nil
	}
	var medium struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(anchor, &medium); err != nil || !store.ValidKind(medium.Kind) {
		return nil, errCodeAnchor
	}
	if medium.Kind == "text" {
		var file struct {
			Item       int
			Path, Side string
		}
		_ = json.Unmarshal(anchor, &file) // not of their types: the check refuses them
		return s.checkTextAnchor(ctx, v, TextSel{Item: file.Item, Path: file.Path, Side: file.Side}, anchor)
	}
	if medium.Kind != "code" {
		return anchor, nil
	}
	var a codeAnchor
	dec := json.NewDecoder(bytes.NewReader(anchor))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return nil, errCodeAnchor
	}
	if a.File != nil && a.Path != nil {
		return nil, errCodeAnchor
	}
	file := cmp.Or(a.File, a.Path)
	onLine := file != nil || a.Side != nil || a.Line != nil || a.Code != nil
	if onLine && (file == nil || *file == "" || a.Side == nil || *a.Side != "old" && *a.Side != "new" || a.Line == nil || *a.Line < 1) {
		return nil, errCodeAnchor
	}
	commits, err := s.st.VersionCommits(ctx, v.ID)
	if err != nil {
		return nil, err
	}
	if a.Item == nil || *a.Item < 0 || *a.Item >= len(commits) {
		return nil, invalidf("unknown item")
	}
	return anchor, nil
}

// noAnchor tells whether a thread's anchor is none or null: a general
// comment's.
func noAnchor(anchor json.RawMessage) bool {
	anchor = bytes.TrimSpace(anchor)
	return len(anchor) == 0 || string(anchor) == "null"
}

// versionOnScreen is version n of the asset, or for 0 the latest, the
// newest that counts, else the newest that is not withdrawn, a draft too
// (as spiffa version ASSET picks it), else the newest version.
func (s *Service) versionOnScreen(ctx context.Context, asset store.Asset, n int) (store.Version, error) {
	if n != 0 {
		return s.version(ctx, asset, n)
	}
	versions, err := s.st.Versions(ctx, asset.ID) // newest first
	if err != nil {
		return store.Version{}, err
	}
	if len(versions) == 0 {
		return store.Version{}, invalidf("%s has no version to comment on yet", asset.Slug)
	}
	if i := slices.IndexFunc(versions, counts); i >= 0 {
		return versions[i], nil
	}
	if i := slices.IndexFunc(versions, func(v store.Version) bool { return v.Withdrawn == "" }); i >= 0 {
		return versions[i], nil
	}
	return versions[0], nil
}

// ReplyInput is a reply as Reply adds it.
type ReplyInput struct {
	Body string `json:"body"`
	// ClientID is the page's id for the comment, so a retried request finds
	// the comment the first one added.
	ClientID string `json:"clientId"`
	// Resolve resolves the thread with the reply, fixed in version FixedIn
	// when that is above 0.
	Resolve bool `json:"resolve"`
	FixedIn int  `json:"fixedIn"`
	// Data is the reply's, as a thread's root has it.
	Data json.RawMessage `json:"data"`
	// Attachments are files attached to the reply.
	Attachments []AttachmentInput `json:"attachments"`
	// Draft is the draft the reply was written in, which goes with it.
	Draft SentDraft `json:"draft,omitzero"`
}

// Reply answers a thread, given by its id or a prefix of it, which reopens
// it when it was resolved, unless the reply resolves it. A blank text, or
// an attachment that is not given as it must be, is refused before any
// file is read.
func (s *Service) Reply(ctx context.Context, who Who, threadID string, in ReplyInput) (api.Comment, error) {
	if err := store.CheckText(in.Body); err != nil {
		return api.Comment{}, err
	}
	ctx, cancel := s.readsPaths(ctx, in.Attachments)
	defer cancel()
	th, err := s.st.FindThread(ctx, threadID)
	if err != nil {
		return api.Comment{}, err
	}
	if err := s.checkFixedIn(ctx, th, in.Resolve, in.FixedIn); err != nil {
		return api.Comment{}, err
	}
	// files attached by path come from the allowed folders of the thread's
	// asset's project
	var projectID string
	if attachesPaths(in.Attachments) {
		asset, err := s.assetByID(ctx, th.AssetID)
		if err != nil {
			return api.Comment{}, err
		}
		projectID = asset.Project
	}
	release := s.fs.Hold()
	defer release()
	attachments, blobs, err := s.storeAttachments(ctx, who, projectID, in.Attachments)
	if err != nil {
		return api.Comment{}, err
	}
	var c store.Comment
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		if err := addBlobs(tx, blobs); err != nil {
			return err
		}
		var err error
		c, err = tx.Reply(store.NewReply{ThreadID: th.ID, AuthorID: who.Principal.ID, DeviceID: who.DeviceID, Body: in.Body,
			ClientID: in.ClientID, Data: in.Data, Attachments: attachments})
		if err != nil {
			return err
		}
		if err := removeSent(tx, who, in.Draft); err != nil || !in.Resolve {
			return err
		}
		_, err = tx.SetResolved(th.ID, who.Principal.ID, true, in.FixedIn)
		return err
	})
	return apiComment(c), err
}

// checkFixedIn refuses a version a thread is fixed in that its asset does
// not have, or one named without resolving the thread.
func (s *Service) checkFixedIn(ctx context.Context, th store.Thread, resolve bool, fixedIn int) error {
	if fixedIn == 0 {
		return nil
	}
	if !resolve {
		return invalidf("fixedIn goes with resolving the thread")
	}
	asset, err := s.assetByID(ctx, th.AssetID)
	if err != nil {
		return err
	}
	if _, err := s.version(ctx, asset, fixedIn); errors.Is(err, store.ErrNotFound) {
		return invalidf("no v%d of %s", fixedIn, asset.Slug)
	} else if err != nil {
		return err
	}
	return nil
}

// ResolveInput is the change SetResolved makes to a thread.
type ResolveInput struct {
	// Resolved resolves the thread, or with false reopens it; it must be
	// given.
	Resolved *bool `json:"resolved"`
	// FixedIn is the version that fixed it, when above 0; only with
	// resolving.
	FixedIn int `json:"fixedIn"`
}

// SetResolved resolves a thread, fixed in version in.FixedIn when that is
// above 0, or reopens it.
func (s *Service) SetResolved(ctx context.Context, who Who, threadID string, in ResolveInput) (api.Thread, error) {
	if in.Resolved == nil {
		return api.Thread{}, invalidf("resolved required")
	}
	resolved := *in.Resolved
	th, err := s.st.FindThread(ctx, threadID)
	if err != nil {
		return api.Thread{}, err
	}
	if err := s.checkFixedIn(ctx, th, resolved, in.FixedIn); err != nil {
		return api.Thread{}, err
	}
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		th, err = tx.SetResolved(th.ID, who.Principal.ID, resolved, in.FixedIn)
		return err
	})
	return apiThread(th), err
}

// DeleteThread deletes a thread with its comments. The owner deletes any;
// an agent only one it started whose comments are all its own, so it never
// takes the owner's feedback with it.
func (s *Service) DeleteThread(ctx context.Context, who Who, threadID string) error {
	th, err := s.st.FindThread(ctx, threadID)
	if err != nil {
		return err
	}
	if !who.IsOwner() && th.CreatedBy != who.Principal.ID {
		return forbiddenf("only the owner or the thread's author can delete a thread")
	}
	return s.st.Write(ctx, func(tx *store.Tx) error {
		if err := aloneInThread(tx, who, th.ID, "", true); err != nil {
			return err
		}
		return tx.DeleteThread(th.ID, who.Principal.ID)
	})
}

// aloneInThread refuses a caller other than the owner a delete of thread
// threadID (whole) or of its comment after, when principals other than the
// caller wrote comments in it, after that comment when after is not "".
// The delete's own write reads them, so a reply that lands meanwhile counts.
func aloneInThread(tx *store.Tx, who Who, threadID, after string, whole bool) error {
	if who.IsOwner() {
		return nil
	}
	others, owner, err := tx.OthersInThread(threadID, after, who.Principal.ID)
	if err != nil || !others {
		return err
	}
	whose := "another author's comments"
	if owner {
		whose = "the owner's comments"
	}
	if whole {
		return ownerOnly(who, "delete a thread with "+whose)
	}
	return ownerOnly(who, "delete a comment with "+whose+" after it")
}

// EditCommentInput is a comment's new body, as EditComment sets it.
type EditCommentInput struct {
	Body string `json:"body"`
}

// EditComment changes a comment's body. The owner changes any; an agent
// only its own.
func (s *Service) EditComment(ctx context.Context, who Who, commentID string, in EditCommentInput) (api.Comment, error) {
	c, err := s.ownComment(ctx, who, commentID, "change")
	if err != nil {
		return api.Comment{}, err
	}
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		c, err = tx.EditComment(c.ID, who.Principal.ID, in.Body)
		return err
	})
	return apiComment(c), err
}

// DeleteComment deletes a reply, or the whole thread when the comment is
// its root. The owner deletes any; an agent only its own, while nobody else
// has commented after it in the thread.
func (s *Service) DeleteComment(ctx context.Context, who Who, commentID string) error {
	c, err := s.ownComment(ctx, who, commentID, "delete")
	if err != nil {
		return err
	}
	th, err := s.st.FindThread(ctx, c.ThreadID)
	if err != nil {
		return err
	}
	root := len(th.Comments) > 0 && th.Comments[0].ID == c.ID
	return s.st.Write(ctx, func(tx *store.Tx) error {
		if err := aloneInThread(tx, who, c.ThreadID, c.ID, root); err != nil {
			return err
		}
		return tx.DeleteComment(c.ID, who.Principal.ID)
	})
}

// ownComment is the comment whose id starts with commentID, when who may
// change or delete it (action).
func (s *Service) ownComment(ctx context.Context, who Who, commentID, action string) (store.Comment, error) {
	c, err := s.st.FindComment(ctx, commentID)
	if err != nil {
		return store.Comment{}, err
	}
	if c.AuthorID != who.Principal.ID {
		if err := ownerOnly(who, action+" someone else's comment"); err != nil {
			return store.Comment{}, err
		}
	}
	return c, nil
}
