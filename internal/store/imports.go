package store

import (
	"cmp"
	"encoding/json"
	"time"
)

// ImportTool is the source.tool of a version Spiffa once imported from
// earlier review tools. Such a latest version awaits no verdict until something new
// happens on its asset (AssetRow.AwaitingOwner).
const ImportTool = "viewer-import"

// ImportedThread is an imported note as ImportThread writes it: the
// owner's, at its own time.
type ImportedThread struct {
	AssetID   string
	VersionID string
	FileRole  string
	// Anchor is the spot, nil for a general comment; Data is the root
	// comment's (Comment.Data), nil for none.
	Anchor json.RawMessage
	Data   json.RawMessage
	Body   string
	// Created is when the owner wrote the note, now when it is not given.
	Created string
	// ResolvedAt, when given, resolves the thread then, by no one: not
	// before Created.
	ResolvedAt string
	// Unread marks a note no agent had read: it awaits an agent.
	Unread bool
	// Attachments are the blobs (AddBlob) attached to the root comment, as
	// NewThread's.
	Attachments []Attachment
}

// ImportThread writes an imported note as the owner's thread and its root
// comment, both at in.Created and both imported, unread as in.Unread says,
// and resolved by no one at in.ResolvedAt when it is given. It emits no
// event, so it wakes no one. A blank body, a time not in the store's form
// (TimeFormat: the store compares times as text) and a resolve before the
// note are ErrInvalid.
func (tx *Tx) ImportThread(in ImportedThread) (Thread, error) {
	created := cmp.Or(in.Created, Now())
	for _, at := range []string{created, in.ResolvedAt} {
		if at == "" {
			continue
		}
		if _, err := time.Parse(TimeFormat, at); err != nil {
			return Thread{}, invalidf("time %q: give a UTC time in the form %s", at, TimeFormat)
		}
	}
	if in.ResolvedAt != "" && in.ResolvedAt < created {
		return Thread{}, invalidf("resolved at %s, before the note was written at %s", in.ResolvedAt, created)
	}
	id, _, err := tx.startThread(NewThread{AssetID: in.AssetID, VersionID: in.VersionID, FileRole: in.FileRole, Anchor: in.Anchor,
		AuthorID: OwnerID, Body: in.Body, Imported: true, Data: in.Data, Attachments: in.Attachments},
		threadStart{created: created, unread: in.Unread, resolvedAt: in.ResolvedAt})
	if err != nil {
		return Thread{}, err
	}
	return tx.Thread(id)
}
