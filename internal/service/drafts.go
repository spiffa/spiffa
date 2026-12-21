package service

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/modelanchor"
	"github.com/spiffa/spiffa/internal/store"
)

// keepDrafts is what an agent is refused on the owner's drafts.
const keepDrafts = "keep drafts"

// noteDraftKey is the key of a note's draft (ui-spec.md section 12): a pin's,
// a span's, an area's, a rectangle's, a Screenshot's, an Adjust's or a
// passage's (kind pin, span, area, rectangle, screenshot, adjust or text) on
// version n of the asset named <handle>:<slug> (draftName), whose Send goes
// with clientID, as new:<handle>:<slug>/<n>:<kind>:<clientId>. The page
// keeps the note under the key its noteDraftKey (page/src/notes/keys.js)
// makes; both are tested against testdata/drafts/note-keys.json.
func noteDraftKey(name string, n int, kind, clientID string) string {
	return fmt.Sprintf("new:%s/%d:%s:%s", name, n, kind, clientID)
}

// draftName is an asset's name in its drafts' keys: <handle>:<slug>, with
// api.NoProject for an asset in no project (and, as api.AssetURL, for a
// project with no handle), so two projects' assets of the same slug never
// share a draft. The page names an asset so too (project.js absoluteName).
func draftName(a store.Asset) string {
	return cmp.Or(a.Handle, api.NoProject) + ":" + a.Slug
}

// noteKey is a note's draft key (noteDraftKey) as the page's noteDraftOf
// reads it; its group is the clientId.
var noteKey = regexp.MustCompile(`^new:.+/\d+:(?:pin|span|area|rectangle|screenshot|adjust|text):([0-9a-f-]+)$`)

// noteClientID is the clientId a note's draft key names, the one its Send
// goes with; "" for a key that is no note's.
func noteClientID(key string) string {
	if m := noteKey.FindStringSubmatch(key); m != nil {
		return m[1]
	}
	return ""
}

// sceneNoteKinds are the kinds of note a scene anchor's shape is, as their
// draft keys name them.
var sceneNoteKinds = map[string]string{"point": "pin", "span": "span", "area": "area", "adjust": "adjust", "screenshot": "screenshot"}

// noteKind is the kind of note an anchor is, as its draft key names it: a
// model anchor's screenshot, adjust or pin, a scene anchor's by its shape
// (sceneNoteKinds), an image anchor's screenshot, rectangle or pin, a
// video's or a sound's (mediaNoteKind), a passage's text; "" for any other
// anchor, whose draft is not a note's.
func noteKind(anchor json.RawMessage) string {
	var of struct {
		Kind  string `json:"kind"`
		Shape string `json:"shape"`
	}
	if json.Unmarshal(anchor, &of) != nil {
		return ""
	}
	switch of.Kind {
	case "scene":
		return sceneNoteKinds[of.Shape]
	case "image":
		return imageNoteKind(anchor)
	case "text":
		return "text"
	case "video", "audio":
		return mediaNoteKind(anchor)
	}
	var a modelanchor.Anchor
	switch {
	case of.Kind != "model" || json.Unmarshal(anchor, &a) != nil:
		return ""
	case a.Screenshot != nil:
		return "screenshot"
	case a.Adjust != nil:
		return "adjust"
	case a.Pin != nil:
		return "pin"
	}
	return ""
}

// Drafts lists the owner's drafts on an asset, by key; all of them for
// slug "".
func (s *Service) Drafts(ctx context.Context, who Who, project, slug string) ([]api.Draft, error) {
	if err := ownerOnly(who, keepDrafts); err != nil {
		return nil, err
	}
	var assetID string
	if slug != "" {
		asset, err := s.asset(ctx, project, slug)
		if err != nil {
			return nil, err
		}
		assetID = asset.ID
	}
	drafts, err := s.st.Drafts(ctx, who.Principal.ID, assetID)
	if err != nil {
		return nil, err
	}
	out := make([]api.Draft, len(drafts))
	for i, d := range drafts {
		out[i] = api.Draft{Key: d.Key, Asset: d.AssetSlug, Handle: d.AssetHandle, Version: d.VersionNumber, Anchor: d.Anchor, Data: d.Data, Body: d.Body,
			Attachments: apiAttachments(d.Attachments), Updated: d.Updated}
	}
	return out, nil
}

// DraftInput is a draft as PutDraft saves it.
type DraftInput struct {
	Asset   string          `json:"asset"`   // a slug, or "" for none
	Version int             `json:"version"` // a number of the asset's, or 0 for none
	Anchor  json.RawMessage `json:"anchor"`
	// Data is the comment's data to be (NewThreadInput.Data).
	Data json.RawMessage `json:"data"`
	Body string          `json:"body"`
	// Attachments become the draft's files, such as a pin's preview, when
	// they are given; left out, the draft keeps the files it has.
	Attachments []AttachmentInput `json:"attachments"`
}

// PutDraft saves the owner's draft under its key, in place of the one saved
// there before, with the files it had unless in gives files of its own. A
// note's draft whose Send already made its thread (its key's clientId names
// a thread of the owner's) is not saved, and one still under its key goes:
// NewThread removed it in the write that made the thread, and a save that
// lands after that write (the page's unanswered mark on a Send slower than
// its 500 ms, or one sent as the page goes) must not bring it back. It
// returns when it saved the draft (api.Draft.Updated), "" when it did not.
func (s *Service) PutDraft(ctx context.Context, who Who, project, key string, in DraftInput) (updated string, err error) {
	if err := ownerOnly(who, keepDrafts); err != nil {
		return "", err
	}
	ctx, cancel := s.readsPaths(ctx, in.Attachments)
	defer cancel()
	d := store.Draft{Key: key, Anchor: in.Anchor, Data: in.Data, Body: in.Body}
	// files attached by path come from the allowed folders of the draft's
	// asset's project, else of the project ref names
	var projectID string
	if in.Asset != "" {
		asset, err := s.asset(ctx, project, in.Asset)
		if err != nil {
			return "", err
		}
		d.AssetID, projectID = asset.ID, asset.Project
		if in.Version != 0 {
			v, err := s.version(ctx, asset, in.Version)
			if err != nil {
				return "", err
			}
			d.VersionID = v.ID
		}
	}
	if in.Asset == "" && attachesPaths(in.Attachments) {
		// a draft learns no project; a folder's unknown project still has
		// its checkouts' folders (foldersOf)
		sc, err := s.readScopeOf(ctx, project)
		if err != nil {
			return "", err
		}
		projectID = sc.ID
	}
	release := s.fs.Hold()
	defer release()
	attachments, blobs, err := s.storeAttachments(ctx, who, projectID, in.Attachments)
	if err != nil {
		return "", err
	}
	d.Attachments = attachments
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		if err := addBlobs(tx, blobs); err != nil {
			return err
		}
		sent, err := tx.MadeThread(who.Principal.ID, noteClientID(key))
		switch {
		case err != nil:
			return err
		case sent:
			return tx.DeleteDraft(who.Principal.ID, key, "")
		}
		d.Updated = store.Now()
		return tx.PutDraft(who.Principal.ID, d)
	})
	if err != nil {
		return "", err
	}
	return d.Updated, nil
}

// SentDraft names the draft a comment was written in: its key and when it
// was last saved, as the page knows it (api.Draft.Updated). It goes in the
// write that makes the comment, or finds the one its clientId made, so that
// whoever hears of the comment finds it gone. One saved since, on another
// device or as the owner typed on, stays.
type SentDraft struct {
	Key     string `json:"key"`
	Updated string `json:"updated"`
}

// removeSent deletes the draft of who that a comment was written in, if
// any was given.
func removeSent(tx *store.Tx, who Who, d SentDraft) error {
	if d.Key == "" || d.Updated == "" {
		return nil
	}
	return tx.DeleteDraft(who.Principal.ID, d.Key, d.Updated)
}

// DeleteDraft deletes the owner's draft, the one saved at updated only when
// that is given (store.Tx.DeleteDraft); one that is not there is no error,
// so a retried delete does no harm.
func (s *Service) DeleteDraft(ctx context.Context, who Who, key, updated string) error {
	if err := ownerOnly(who, keepDrafts); err != nil {
		return err
	}
	return s.st.Write(ctx, func(tx *store.Tx) error { return tx.DeleteDraft(who.Principal.ID, key, updated) })
}
