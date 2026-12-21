package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"

	lru "github.com/hashicorp/golang-lru/v2"

	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/textmatch"
)

// textPlacesKept is how many placed passages textPlacement keeps.
const textPlacesKept = 1024

// textPlaced is where a passage's thread stands on a text: its state and,
// when it is not where it was written, its anchor there.
type textPlaced struct {
	state  string
	placed json.RawMessage
}

// textPlaces are where passages' threads stood on the texts placed last,
// by thread and text key. It is the process's one cache, not a Service's:
// thread ids are random UUIDs, so services never share a key.
var textPlaces = func() *lru.Cache[string, textPlaced] {
	c, err := lru.New[string, textPlaced](textPlacesKept)
	if err != nil {
		panic(err) // lru.New refuses only a size below 1
	}
	return c
}()

// textPlacement is where a thread on a passage of a text file stands on
// the placer's version, whose file of the same name it reads (Text), or on
// a code review the same item's file at that version (its head, for the
// new side): current on the same text, else where Locate finds the
// passage, with its anchor there (fillTextAnchor, and for a text in git or
// a code review that version's commit) whenever it is not where it was
// written. A version without the file or the item, or whose file is not a
// text, is outdated; one whose text cannot be read for any other reason
// (too large, its commit gone, its repository moved) unknown, so a thread
// is never dropped from the listing. Results are kept by thread and text.
func (p *placer) textPlacement(ctx context.Context, th store.Thread) (string, json.RawMessage, error) {
	var a textAnchor
	if json.Unmarshal(th.Anchor, &a) != nil || a.Quote == nil {
		return placedUnknown, nil, nil
	}
	var sel TextSel
	switch {
	case a.Name != nil:
		sel = TextSel{Role: th.FileRole, Name: *a.Name}
	case a.Item != nil && a.Path != nil && a.Side != nil:
		sel = TextSel{Item: *a.Item, Path: *a.Path, Side: *a.Side}
	default:
		return placedUnknown, nil, nil
	}
	if th.VersionID == p.on.ID {
		return placedCurrent, nil, nil
	}
	now, err := p.s.text(ctx, p.asset, p.on.Number, sel)
	switch {
	case errors.Is(err, store.ErrInvalid):
		return placedOutdated, nil, nil
	case err != nil && ctx.Err() != nil:
		return "", nil, err
	case err != nil:
		log.Printf("the text of %s v%d for placing thread %s: %v", p.asset.Slug, p.on.Number, th.ID, err)
		return placedUnknown, nil, nil
	}
	key := th.ID + "\x00" + now.Key
	if got, ok := textPlaces.Get(key); ok {
		return got.state, got.placed, nil
	}
	got, err := p.placeText(ctx, th, a, sel, now)
	if err != nil {
		return "", nil, err
	}
	textPlaces.Add(key, got)
	return got.state, got.placed, nil
}

// placeText is where the passage a of thread th stands on the text now.
func (p *placer) placeText(ctx context.Context, th store.Thread, a textAnchor, sel TextSel, now TextFile) (textPlaced, error) {
	if written, err := p.s.text(ctx, p.asset, th.Version, sel); err == nil && written.Key == now.Key {
		return textPlaced{state: placedCurrent}, nil
	}
	q := textmatch.Quote{Text: *a.Quote, Start: -1}
	if a.Start != nil {
		q.Start = *a.Start
	}
	if a.Prefix != nil {
		q.Prefix = *a.Prefix
	}
	if a.Suffix != nil {
		q.Suffix = *a.Suffix
	}
	found := textmatch.Locate(now.Source, q)
	state := map[string]string{textmatch.Current: placedCurrent, textmatch.Moved: placedMoved, textmatch.Outdated: placedOutdated}[found.State]
	if found.State == textmatch.Outdated || found.State == textmatch.Current && found.Start == q.Start {
		return textPlaced{state: state}, nil
	}
	placed := fillTextAnchor(now.Source, a, found.Start, found.End)
	placed.SHA = now.Commit
	raw, err := json.Marshal(placed)
	return textPlaced{state: state, placed: raw}, err
}
