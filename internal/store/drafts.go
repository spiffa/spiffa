package store

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
)

// Draft is a comment someone has started and not sent, kept on the server so
// that no device loses it. Keys are the page's, as in Spiffa: new:…, reply:…,
// edit:… and general:…; those on an asset's version name the asset by its
// project, general:<handle>:<slug>/<n> (ui-spec.md section 12).
type Draft struct {
	Key       string
	AssetID   string
	VersionID string
	Anchor    json.RawMessage // nil when none
	// Data is the comment's data to be (Comment.Data); nil when none.
	Data json.RawMessage
	Body string
	// Attachments are the pictures and files kept with the draft, such as a
	// pin's preview, as a comment's (AddAttachment).
	Attachments []Attachment
	// Updated is when the draft was saved, which names that text of it; now
	// when PutDraft is given none.
	Updated string
	// AssetSlug, AssetHandle (the handle of the asset's project, "" for
	// none) and VersionNumber are read with the draft; PutDraft ignores them.
	AssetSlug     string
	AssetHandle   string
	VersionNumber int
}

// PutDraft saves a principal's draft under its key, in place of the one
// saved there before. The draft's attachments
// become d.Attachments, in their order, when they are given (not nil; empty
// drops them all), and stay as they were when they are not, so saving a
// draft's text keeps the preview its pin was placed with.
func (tx *Tx) PutDraft(principalID string, d Draft) error {
	if d.Key == "" {
		return invalidf("a draft needs a key")
	}
	if len(d.Anchor) > 0 && !json.Valid(d.Anchor) {
		return invalidf("the draft's anchor is not JSON")
	}
	if err := checkData(d.Data); err != nil {
		return err
	}
	// an upsert, not a REPLACE, which would delete the draft's attachments
	err := tx.exec(`INSERT INTO drafts (principal_id, key, asset_id, version_id, anchor, data, body, updated) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (principal_id, key) DO UPDATE SET asset_id = excluded.asset_id, version_id = excluded.version_id, anchor = excluded.anchor,
			data = excluded.data, body = excluded.body, updated = excluded.updated`,
		principalID, d.Key, orNull(d.AssetID), orNull(d.VersionID), jsonOrNull(d.Anchor), jsonOrNull(d.Data), d.Body, cmp.Or(d.Updated, Now()))
	if err == nil && d.Attachments != nil {
		err = tx.exec("DELETE FROM draft_attachments WHERE principal_id = ? AND key = ?", principalID, d.Key)
	}
	if err != nil {
		return fmt.Errorf("saving draft %s: %w", d.Key, err)
	}
	for _, a := range d.Attachments {
		err := tx.addAttachment(`INSERT INTO draft_attachments (principal_id, key, blob_hash, role, meta, ord)
			SELECT ?1, ?2, hash, ?3, ?4, (SELECT coalesce(max(ord) + 1, 0) FROM draft_attachments WHERE principal_id = ?1 AND key = ?2)
			FROM blobs WHERE hash = ?5 ON CONFLICT DO NOTHING`, a, principalID, d.Key)
		if err != nil {
			return err
		}
	}
	return nil
}

// DeleteDraft deletes a principal's draft with its attachments: the one
// saved at updated only, when that is given, so that one another device
// saved since stays. A draft that is not there is no error, so a retried
// delete does no harm.
func (tx *Tx) DeleteDraft(principalID, key, updated string) error {
	if err := tx.exec("DELETE FROM drafts WHERE principal_id = ?1 AND key = ?2 AND (?3 = '' OR updated = ?3)", principalID, key, updated); err != nil {
		return fmt.Errorf("deleting draft %s: %w", key, err)
	}
	return nil
}

// Drafts returns a principal's drafts on an asset, by key; an empty assetID
// returns all of the principal's drafts.
func (s *Store) Drafts(ctx context.Context, principalID, assetID string) ([]Draft, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT d.key, coalesce(d.asset_id, ''), coalesce(d.version_id, ''), coalesce(d.anchor, ''),
			coalesce(d.data, ''), d.body, d.updated, coalesce(a.slug, ''), coalesce(p.handle, ''), coalesce(v.number, 0),
			`+attachmentsOf("draft_attachments", "at.principal_id = d.principal_id AND at.key = d.key")+`
		FROM drafts d LEFT JOIN assets a ON a.id = d.asset_id LEFT JOIN projects p ON p.id = a.project LEFT JOIN versions v ON v.id = d.version_id
		WHERE d.principal_id = ?1 AND (?2 = '' OR d.asset_id = ?2) ORDER BY d.key`, principalID, assetID)
	if err != nil {
		return nil, fmt.Errorf("listing drafts: %w", err)
	}
	defer rows.Close()
	var out []Draft
	for rows.Next() {
		var d Draft
		var anchor, data, attachments string
		if err := rows.Scan(&d.Key, &d.AssetID, &d.VersionID, &anchor, &data, &d.Body, &d.Updated, &d.AssetSlug, &d.AssetHandle, &d.VersionNumber, &attachments); err != nil {
			return nil, fmt.Errorf("listing drafts: %w", err)
		}
		d.Anchor, d.Data = rawJSON(anchor), rawJSON(data)
		if d.Attachments, err = readAttachments(attachments); err != nil {
			return nil, fmt.Errorf("reading the attachments of draft %s: %w", d.Key, err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing drafts: %w", err)
	}
	return out, nil
}
