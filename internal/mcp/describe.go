package mcp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// plural is "1 <noun>" or "<n> <noun>s".
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// assetLines are assets as compact lines: slug, kind, the category when it
// has one, the latest version and its status, threads open and awaiting an
// agent, and the name.
func assetLines(list []api.AssetSummary) string {
	if len(list) == 0 {
		return "No assets."
	}
	lines := make([]string, len(list))
	for i, a := range list {
		latest := "no version yet"
		if a.Latest != nil {
			latest = fmt.Sprintf("v%d %s", a.Latest.Number, a.Status)
		}
		kind := a.Kind
		if a.Category != "" {
			kind += " · " + a.Category
		}
		lines[i] = fmt.Sprintf("%s · %s · %s · %d open · %d awaiting · %s", a.Slug, kind, latest, a.Open, a.Awaiting, a.Name)
	}
	return strings.Join(lines, "\n")
}

// assetText is an asset in full: what it is (and the slug it was read by,
// when it had that one before a rename), its category (a part's its
// root's, named), its threads, the approved
// version, its versions in brief, each with the owner's verdicts and picks
// (reviews, by version number) and their text, a model's LOD levels
// (levels, by version number) and a video's UI zones (zones, in words by
// version number, service.UIZoneWords), and its links.
func assetText(a api.AssetDetail, reviews map[int]service.VersionReviews, levels map[int]api.Levels, zones map[int]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s · %s · %s", a.Slug, a.Kind, a.Name)
	if a.RenamedFrom != "" {
		fmt.Fprintf(&b, " (renamed from %s)", a.RenamedFrom)
	}
	fmt.Fprintf(&b, "\n%s\n", a.URL)
	category := a.Category
	if category != "" && a.Kind != "code" && strings.Contains(a.Slug, "/") {
		category += " (" + store.RootOf(a.Slug) + "'s)"
	}
	for _, field := range []struct{ name, value string }{
		{"Project", a.Project}, {"Checkout", a.Repo}, {"Category", category}, {"Description", a.Description},
	} {
		if field.value != "" {
			fmt.Fprintf(&b, "%s: %s\n", field.name, field.value)
		}
	}
	fmt.Fprintf(&b, "Threads: %s, %d awaiting an agent\n", plural(a.Open, "open thread"), a.Awaiting)
	if a.Pending != nil {
		fmt.Fprintf(&b, "assets.json: a change waiting for a branch, which Spiffa never writes into the main checkout (pick it into your worktree with list_assets pick): %s\n",
			service.PendingLine(*a.Pending))
	}
	if a.Approved != nil {
		fmt.Fprintf(&b, "Approved: v%d\n", *a.Approved)
	} else {
		b.WriteString("Approved: none\n")
	}
	b.WriteString("Versions, newest first:")
	for _, v := range a.Versions {
		b.WriteString("\n- " + service.VersionLine(v, v.Created))
		if set, ok := levels[v.Number]; ok && len(set.Levels) > 0 {
			b.WriteString("\n" + levelLines(set, "  Level ", "  LOD warning: "))
		}
		if words := zones[v.Number]; words != "" {
			b.WriteString("\n  " + strings.ReplaceAll(words, "\n", "\n  "))
		}
		for _, r := range reviews[v.Number].Verdicts {
			b.WriteString("\n  Verdict " + r.Value + " by the owner, " + r.Created + said(r.Body))
		}
		for _, p := range reviews[v.Number].Picks {
			file := "a file gone since"
			if p.Role != "" {
				file = p.Role + " (" + p.Name + ")"
			}
			b.WriteString("\n  Pick " + file + " by the owner, " + p.Created + said(p.Body))
		}
	}
	if len(a.Links) > 0 {
		b.WriteString("\nLinks:")
		for _, l := range a.Links {
			line := linkEnd(l.From, l.FromVersion) + " " + l.Type + " " + linkEnd(l.To, l.ToVersion)
			if l.Note != "" {
				line += ": " + l.Note
			}
			b.WriteString("\n- " + line)
		}
	}
	return b.String()
}

// said is a verdict's or a pick's text after its line, each line of it
// indented under the version's; "" when it has none.
func said(body string) string {
	if strings.TrimSpace(body) == "" {
		return ""
	}
	return ": " + strings.ReplaceAll(body, "\n", "\n    ")
}

// linkEnd is an asset, or a version of it, at one end of a link.
func linkEnd(slug string, n int) string {
	if n > 0 {
		return fmt.Sprintf("%s v%d", slug, n)
	}
	return slug
}

// threadContent is a thread as a tool answers with it: the thread in words,
// a passage's quote in full, where it stands on the version it was placed
// on (a passage moved with its source there) and, for an Adjust, what to
// apply; then its pictures, each scaled to at most maxSide pixels on its
// long side: Spiffa's crop of a note on a spot of a picture, the crops
// around its Screenshot's pins, and, for a note on a model or a scene
// without a picture of its own, Spiffa's preview from its camera.
// Other attachments, and pictures too large to decode here, are named in
// the text with their addresses.
func (t *tools) threadContent(ctx context.Context, th api.Thread) []mcp.Content {
	return t.threadWith(ctx, th, true)
}

// pictured tells whether a thread has pictures to send: a picture
// attached to a comment, or a crop, a preview or a frame or a picture of a
// sound to ask Spiffa for (wantsCrop, wantsPreview, wantsMediaPicture).
func pictured(th api.Thread) bool {
	for _, c := range th.Comments {
		for _, a := range c.Attachments {
			if strings.HasPrefix(a.MIME, "image/") {
				return true
			}
		}
	}
	return wantsCrop(th) || wantsPreview(th) || wantsMediaPicture(th)
}

// wantsCrop tells whether a thread is a note on a point or a rectangle of
// a picture, which Spiffa crops the picture around (service.Preview).
func wantsCrop(th api.Thread) bool {
	return service.CroppedNote(th.Anchor)
}

// wantsPreview tells whether a thread is a note on a model or a scene with
// a camera whose first comment has no picture of the note (a screenshot or
// a preview): Spiffa draws one from its camera (service.Preview).
func wantsPreview(th api.Thread) bool {
	var a struct {
		Kind   string          `json:"kind"`
		Camera json.RawMessage `json:"camera"`
	}
	if json.Unmarshal(th.Anchor, &a) != nil || (a.Kind != "model" && a.Kind != "scene") || a.Camera == nil || len(th.Comments) == 0 {
		return false
	}
	return !slices.ContainsFunc(th.Comments[0].Attachments, func(at api.Attachment) bool { return at.Role == "screenshot" || at.Role == "preview" })
}

// wantsMediaPicture tells whether a thread is a note on a video or a
// sound without a Screenshot (service.MediaPictureWords) whose first
// comment has no screenshot attached: Spiffa cuts its frame of the playable
// copy, or draws its picture of the sound (service.Preview).
func wantsMediaPicture(th api.Thread) bool {
	if service.MediaPictureWords(th) == "" {
		return false
	}
	return len(th.Comments) == 0 || !slices.ContainsFunc(th.Comments[0].Attachments, func(at api.Attachment) bool { return at.Role == "screenshot" })
}

// threadWith is threadContent, which with send false sends none of the
// thread's pictures, and names each with its address in the text instead,
// and neither crops nor asks for a preview.
func (t *tools) threadWith(ctx context.Context, th api.Thread, send bool) []mcp.Content {
	var b strings.Builder
	status := th.Status
	if th.Status == "resolved" {
		status = resolution(th.ResolvedIn)
	}
	fmt.Fprintf(&b, "Thread %s on %s v%d · %s", th.ID, th.Asset, th.Version, status)
	if th.AwaitingAgent {
		b.WriteString(" · awaiting an agent")
	}
	fmt.Fprintf(&b, "\n%s\nAt: %s", api.ThreadURL(t.base, th.Handle, th.Asset, th.Version, th.ID), spot(th))
	for _, words := range []string{service.QuoteWords(th), service.PlacementWords(th), service.SourceThereWords(th), service.AdjustApply(th.Anchor), t.loudness(ctx, th), t.uiZones(ctx, th)} {
		if words != "" {
			b.WriteString("\n" + words)
		}
	}
	var pictures []mcp.Content
	for _, c := range th.Comments {
		fmt.Fprintf(&b, "\n%s, %s: %s", author(c), c.Created, strings.ReplaceAll(c.Body, "\n", "\n  "))
		for _, a := range c.Attachments {
			name := service.AttachmentWords(a)
			if !send && strings.HasPrefix(a.MIME, "image/") {
				fmt.Fprintf(&b, "\n  Attached: %s, a picture not sent here, %s, %s: %s/api/blobs/%s", name, a.MIME, size(a.Size), t.base, a.Hash)
				continue
			}
			picture, err := t.picture(a)
			switch {
			case err == nil:
				pictures = append(pictures, picture)
				fmt.Fprintf(&b, "\n  Attached: %s, a picture (%s, %s), shown below", name, a.MIME, size(a.Size))
				continue
			case errors.Is(err, errTooBig):
				fmt.Fprintf(&b, "\n  Attached: %s, a picture too large to show here, %s, %s: %s/api/blobs/%s", name, a.MIME, size(a.Size), t.base, a.Hash)
				continue
			case !errors.Is(err, errNotPicture):
				log.Printf("showing picture %s of thread %s: %v", a.Hash, th.ID, err)
			}
			fmt.Fprintf(&b, "\n  Attached: %s, %s, %s: %s/api/blobs/%s", name, a.MIME, size(a.Size), t.base, a.Hash)
		}
	}
	if send {
		pictures = append(pictures, t.pictureCrop(ctx, th, &b)...)
		pictures = append(pictures, t.crops(ctx, th, &b)...)
		pictures = append(pictures, t.preview(ctx, th, &b)...)
		pictures = append(pictures, t.mediaPicture(ctx, th, &b)...)
	}
	return append([]mcp.Content{&mcp.TextContent{Text: b.String()}}, pictures...)
}

// pictureCrop is Spiffa's crop of a note on a spot of a picture
// (wantsCrop), the preview of its thread (service.Preview), once it is
// made, and its state named in b; none for any other thread, and none
// where Spiffa makes no crop, such as of a picture it cannot read.
func (t *tools) pictureCrop(ctx context.Context, th api.Thread, b *strings.Builder) []mcp.Content {
	if !wantsCrop(th) {
		return nil
	}
	p, err := t.svc.Preview(ctx, th.ID)
	if err != nil {
		log.Printf("the crop of thread %s: %v", th.ID, err)
		b.WriteString("\nThe " + service.CropNoteWords + ": could not get it")
		return nil
	}
	if p.Px == nil {
		return nil
	}
	return t.made(th, p, "The "+service.CropWords(*p.Px), b)
}

// mediaPicture is Spiffa's picture of a note on a video or a sound
// (wantsMediaPicture), the preview of its thread (service.Preview): its
// frame of the playable copy, or its picture of the sound around the
// note's range, once it is made, and its state named in b
// (service.MediaPictureWords); none for any other thread.
func (t *tools) mediaPicture(ctx context.Context, th api.Thread, b *strings.Builder) []mcp.Content {
	if !wantsMediaPicture(th) {
		return nil
	}
	words := service.MediaPictureWords(th)
	p, err := t.svc.Preview(ctx, th.ID)
	if err != nil {
		log.Printf("the picture of thread %s: %v", th.ID, err)
		b.WriteString("\n" + words + ": could not get it")
		return nil
	}
	return t.made(th, p, words, b)
}

// made is Spiffa's picture p of a thread, named words, once it is made, and
// its state named in b: being made, or failed (service.CropFailedWords).
func (t *tools) made(th api.Thread, p api.Preview, words string, b *strings.Builder) []mcp.Content {
	switch p.State {
	case "done":
		picture, err := t.picture(api.Attachment{Hash: p.Hash, MIME: "image/png"})
		if err != nil {
			log.Printf("showing the picture of thread %s: %v", th.ID, err)
			return nil
		}
		b.WriteString("\n" + words + ", shown below")
		return []mcp.Content{picture}
	case "queued", "running":
		b.WriteString("\n" + words + ": being made; get_thread shows it once it is made")
	case "failed":
		b.WriteString("\n" + words + ": " + service.CropFailedWords)
	}
	return nil
}

// loudness is the loudness of the sound a note on a sound is on
// (service.LoudnessWords), on the version it is placed on, else the one
// it was written on, by the file's role and the anchor's name; "" for
// any other note, and when Spiffa cannot tell it, which is logged.
func (t *tools) loudness(ctx context.Context, th api.Thread) string {
	a, err := media.ParseAudioAnchor(th.Anchor)
	if err != nil {
		return ""
	}
	n := cmp.Or(th.PlacedOn, th.Version)
	stats, err := t.svc.MediaStats(ctx, th.Handle, th.Asset, n, th.FileRole, a.Name)
	if err != nil {
		log.Printf("the loudness of thread %s on v%d: %v", th.ID, n, err)
		return ""
	}
	return service.LoudnessWords(stats, n)
}

// uiZones are the UI zones of the video a note is on, or of every video
// of the version for a general note (service.UIZoneWords), on the version
// it is placed on, else the one it was written on; "" for a note on
// anything else, and when Spiffa cannot tell them, which is logged.
func (t *tools) uiZones(ctx context.Context, th api.Thread) string {
	name := ""
	if a, err := media.ParseVideoAnchor(th.Anchor); err == nil {
		name = a.Name
	} else if len(th.Anchor) > 0 && string(th.Anchor) != "null" {
		return ""
	}
	n := cmp.Or(th.PlacedOn, th.Version)
	files, err := t.svc.VideoFiles(ctx, th.Handle, th.Asset, n)
	if err != nil {
		log.Printf("the UI zones of thread %s on v%d: %v", th.ID, n, err)
		return ""
	}
	return service.UIZoneWords(files, n, th.FileRole, name)
}

// crops are the crops around the pins of a thread's Screenshots
// (service.PinCrops), each through the scaler pictures go through, and
// each named in b; a Screenshot too large to crop is named in b too.
func (t *tools) crops(ctx context.Context, th api.Thread, b *strings.Builder) []mcp.Content {
	crops, tooLarge, err := t.svc.PinCrops(ctx, th)
	if err != nil {
		log.Printf("cropping the pins of thread %s: %v", th.ID, err)
		return nil
	}
	for range tooLarge {
		b.WriteString("\n" + service.TooLargeToCrop)
	}
	var out []mcp.Content
	for _, c := range crops {
		data, mime, err := scaled(bytes.NewReader(c.PNG))
		if err != nil {
			log.Printf("showing the crop around pin %d of thread %s: %v", c.Pin, th.ID, err)
			continue
		}
		out = append(out, &mcp.ImageContent{Data: data, MIMEType: mime})
		fmt.Fprintf(b, "\nCrop of the screenshot around pin %d, shown below", c.Pin)
	}
	return out
}

// preview is Spiffa's preview of a note on a model or a scene without a
// picture of its own (wantsPreview), drawn from its camera in Three.js once it is made,
// and its state named in b; none for any other thread.
func (t *tools) preview(ctx context.Context, th api.Thread, b *strings.Builder) []mcp.Content {
	if !wantsPreview(th) {
		return nil
	}
	p, err := t.svc.Preview(ctx, th.ID)
	if err != nil {
		log.Printf("the preview of thread %s: %v", th.ID, err)
		return nil
	}
	switch p.State {
	case "done":
		picture, err := t.picture(api.Attachment{Hash: p.Hash, MIME: "image/png"})
		if err != nil {
			log.Printf("showing the preview of thread %s: %v", th.ID, err)
			return nil
		}
		b.WriteString("\nPreview from the note's camera, drawn in Three.js, shown below")
		return []mcp.Content{picture}
	case "queued", "running":
		b.WriteString("\nPreview from the note's camera: being drawn; get_thread shows it once it is made")
	case "failed":
		b.WriteString("\nPreview from the note's camera: Spiffa could not draw it")
	}
	return nil
}

// author is who wrote a comment: the owner, or an agent by its name.
func author(c api.Comment) string {
	switch c.AuthorKind {
	case "owner":
		return "Owner"
	case "agent":
		return c.Author + " (agent)"
	}
	return c.Author
}

// size is a file's size in words.
func size(n int64) string {
	switch {
	case n < 1<<10:
		return plural(int(n), "byte")
	case n < 1<<20:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// spot is where a thread is, in words (service.AnchorWords).
func spot(th api.Thread) string {
	return service.AnchorWords(th.FileRole, th.Anchor, service.RootData(th))
}
