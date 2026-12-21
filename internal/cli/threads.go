package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/service"
)

// codeAnchor is where a thread on a code review is: the item, and for a
// line comment its file (by the page's name, or its path), side, line and
// the line's code as written then. Another medium's anchor, such as a
// passage of a markdown file, has another kind.
type codeAnchor struct {
	Kind string `json:"kind"`
	Item int    `json:"item"`
	File string `json:"file"`
	Path string `json:"path"`
	Side string `json:"side"`
	Line int    `json:"line"`
	Code string `json:"code"`
}

// anchorOf reads a code thread's anchor; a general thread is on item 0.
func anchorOf(th api.Thread) codeAnchor {
	var a codeAnchor
	_ = json.Unmarshal(th.Anchor, &a) // null or another shape: a general thread
	return a
}

// short is a commit id as Spiffa prints it.
func short(sha string) string {
	return sha[:min(7, len(sha))]
}

// id8 is the start of an id that Spiffa prints, and that finds it.
func id8(id string) string {
	return id[:min(8, len(id))]
}

// threads prints the threads of an asset (assetNamed) that are open, or
// with --all every one, with --awaiting those awaiting an agent, and with
// --version N those written on version N: as Markdown, after a video's UI
// zones on its latest version (service.UIZoneWords), each spot in words,
// a note on a model placed on the asset's latest version, or with --json
// as their JSON. --images DIR writes each thread's pictures into DIR
// (writePictures), which the Markdown names under each thread, and the
// JSON gives in each thread's images.
func (c *command) threads(ctx context.Context) error {
	q := url.Values{}
	if v, ok := c.value("version"); ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return errors.New("--version must be a version number")
		}
		q.Set("version", strconv.Itoa(n)) // the server takes 2, not 02 or +2
	}
	if !c.has("all") {
		q.Set("status", "open")
	}
	if c.has("awaiting") {
		q.Set("awaiting", "1")
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	asset, err := c.assetNamed(ctx, c.argOrReview())
	if err != nil {
		return err
	}
	if asset.Kind != "code" && asset.Latest != nil {
		q.Set("on", strconv.Itoa(asset.Latest.Number))
	}
	var list []api.Thread
	if err := c.client.Do(ctx, http.MethodGet, assetPath(ref(asset.AssetSummary))+"/-/threads?"+q.Encode(), nil, &list); err != nil {
		return err
	}
	pictures, paths := map[string][]string{}, map[string][]string{}
	if dir, ok := c.value("images"); ok {
		for _, th := range list {
			if pictures[th.ID], paths[th.ID], err = c.writePictures(ctx, dir, th); err != nil {
				return err
			}
		}
	}
	if c.has("json") {
		out := make([]threadImages, len(list))
		for i, th := range list {
			out[i] = threadImages{Thread: th, Images: paths[th.ID]}
		}
		return c.printJSON(out)
	}
	out := []string{"# " + asset.Name, asset.URL, ""}
	if asset.Kind == "video" && asset.Latest != nil {
		// the UI zones the video viewer's guide draws, which an agent sees in words only
		v, err := c.version(ctx, ref(asset.AssetSummary), asset.Latest.Number)
		if err != nil {
			return err
		}
		if words := service.UIZoneWords(v.Files, v.Number, "", ""); words != "" {
			out = append(out, words, "")
		}
	}
	if len(list) == 0 {
		out = append(out, c.noThreads())
	}
	if asset.Kind == "code" {
		code, err := c.codeThreads(ctx, asset, list, pictures)
		if err != nil {
			return err
		}
		out = append(out, code...)
	} else {
		for _, th := range list {
			out = append(out, c.threadWords(th, pictures[th.ID]), "")
		}
	}
	c.println(out...)
	return nil
}

// threadImages is a thread as spiffa threads --json gives it, with the
// files --images wrote of it.
type threadImages struct {
	api.Thread
	Images []string `json:"images,omitempty"`
}

// writePictures writes a thread's pictures into dir, made when missing:
// each picture attached to its comments, as <thread>-<role>.<ext> (a
// second one of a role -2, and so on), Spiffa's crop of a note on a spot of a
// picture, once made, as <thread>-crop.png, Spiffa's preview of a note on a
// model without a picture of its own, once made, as <thread>-shot.png,
// Spiffa's picture of a note on a video or a sound, once made, by the
// anchor's kind: its frame as <thread>-frame.png, its picture of the sound
// as <thread>-sound.png (service.MediaPictureWords), and the crops around
// its Screenshot's pins, as <thread>-pin-<n>.png (service.CropPins, of the
// screenshots written). It returns a line naming
// each file it wrote, and each picture it could not get, which it goes on
// past, and the paths of the files.
func (c *command) writePictures(ctx context.Context, dir string, th api.Thread) (lines, paths []string, err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, nil, err
	}
	written := map[string]string{} // the file of each blob written
	taken := map[string]int{}      // the files of each role
	wrote := func(path, words string) {
		lines = append(lines, "  image, "+words+": "+path)
		paths = append(paths, path)
	}
	missed := func(words string, err error) {
		lines = append(lines, "  image, "+words+": could not get it: "+err.Error())
	}
	write := func(hash, name, words string) {
		path := filepath.Join(abs, name)
		if err := c.download(ctx, "/api/blobs/"+hash, path); err != nil {
			missed(words, err)
			return
		}
		written[hash] = path
		wrote(path, words)
	}
	for _, comment := range th.Comments {
		for _, a := range comment.Attachments {
			ext, ok := pictureExt[a.MIME]
			if !ok || written[a.Hash] != "" {
				continue
			}
			taken[a.Role]++
			name := id8(th.ID) + "-" + a.Role
			if n := taken[a.Role]; n > 1 {
				name += "-" + strconv.Itoa(n)
			}
			write(a.Hash, name+ext, service.AttachmentWords(a))
		}
	}
	var preview api.Preview
	err = c.client.Do(ctx, http.MethodGet, "/api/threads/"+url.PathEscape(th.ID)+"/preview", nil, &preview)
	file, words, making, drawn := "-shot.png", "preview from the note's camera", "being drawn", ", drawn in Three.js"
	crop, mediaWords := service.CroppedNote(th.Anchor), service.MediaPictureWords(th)
	switch {
	case crop:
		// the preview of a note on a spot of a picture is Spiffa's crop of it
		file, words, making, drawn = "-crop.png", service.CropNoteWords, "being made", ""
		if preview.Px != nil {
			words = service.CropWords(*preview.Px)
		}
	case mediaWords != "":
		// and of a note on a video or a sound Spiffa's frame or picture of the sound
		file, words, making, drawn = "-sound.png", mediaWords, "being made", ""
		if _, err := media.ParseVideoAnchor(th.Anchor); err == nil {
			file = "-frame.png"
		}
	}
	switch {
	case err != nil:
		missed(words, err)
	case preview.State == "done" && written[preview.Hash] == "":
		write(preview.Hash, id8(th.ID)+file, words+drawn)
	case preview.State == "queued" || preview.State == "running":
		lines = append(lines, "  image, "+words+": "+making+"; spiffa threads --images writes it once it is made")
	case preview.State == "failed" && (crop || mediaWords != ""):
		lines = append(lines, "  image, "+words+": "+service.CropFailedWords)
	}
	crops, tooLarge, err := service.CropPins(ctx, th, func(hash string) (io.ReadSeekCloser, error) {
		if written[hash] == "" {
			return nil, errors.New("it is no picture Spiffa shows")
		}
		return os.Open(written[hash])
	})
	if err != nil {
		return nil, nil, err
	}
	for range tooLarge {
		lines = append(lines, "  "+service.TooLargeToCrop)
	}
	for _, crop := range crops {
		path := filepath.Join(abs, fmt.Sprintf("%s-pin-%d.png", id8(th.ID), crop.Pin))
		if err := os.WriteFile(path, crop.PNG, 0o644); err != nil {
			return nil, nil, err
		}
		wrote(path, fmt.Sprintf("crop of the screenshot around pin %d", crop.Pin))
	}
	return lines, paths, nil
}

// pictureExt is the file extension of each type of picture Spiffa stores.
var pictureExt = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif"}

// download writes what a GET of path answers into the file file, once all
// of it came: a GET that fails writes no file.
func (c *command) download(ctx context.Context, path, file string) error {
	var got bytes.Buffer
	if err := c.client.Download(ctx, path, &got); err != nil {
		return err
	}
	return os.WriteFile(file, got.Bytes(), 0o644)
}

// noThreads says that no thread is there to print.
func (c *command) noThreads() string {
	switch {
	case c.has("awaiting"):
		return "No threads await an agent's answer."
	case c.has("all"):
		return "No comments."
	}
	return "No open comments."
}

// codeThreads are the threads of a code review as Spiffa prints them: by item
// of its latest version, each with the code it is on, and whether it was
// written on an older head; a thread on an item the review lacks, as an
// import could leave, gets a heading of its own, so none is left out.
func (c *command) codeThreads(ctx context.Context, review api.AssetDetail, threads []api.Thread, pictures map[string][]string) ([]string, error) {
	if review.Latest == nil {
		return nil, fmt.Errorf("%s has no version", review.Slug)
	}
	latest, err := c.version(ctx, ref(review.AssetSummary), review.Latest.Number)
	if err != nil {
		return nil, err
	}
	byItem := make([][]api.Thread, len(latest.Commits))
	var elsewhere []api.Thread
	for _, th := range threads {
		if i := anchorOf(th).Item; i >= 0 && i < len(byItem) {
			byItem[i] = append(byItem[i], th)
		} else {
			elsewhere = append(elsewhere, th)
		}
	}
	// each version's heads, to tell a thread written on an older one
	versions := map[int]api.VersionDetail{latest.Number: latest}
	var out []string
	section := func(heading string, threads []api.Thread) error {
		if len(threads) == 0 {
			return nil
		}
		out = append(out, heading, "")
		for _, th := range threads {
			written, ok := versions[th.Version]
			if !ok {
				var err error
				if written, err = c.version(ctx, ref(review.AssetSummary), th.Version); err != nil {
					return err
				}
				versions[th.Version] = written
			}
			out = append(out, c.codeThreadText(th, written, latest, pictures[th.ID]), "")
		}
		return nil
	}
	for i, item := range latest.Commits {
		if err := section(fmt.Sprintf("## %d. %s (%s...%s at %s)", i+1, item.Name, item.Base, item.Head, short(item.HeadSHA)), byItem[i]); err != nil {
			return nil, err
		}
	}
	if err := section("## Other threads (on no item of this review)", elsewhere); err != nil {
		return nil, err
	}
	return out, nil
}

// codeThreadText is a thread of a code review as Markdown: where it is, the
// code it is on, its comments and the pictures written of it. A thread
// written on an older head says so; one on another medium's spot, such as
// a passage of a markdown file, has it in words.
func (c *command) codeThreadText(th api.Thread, written, latest api.VersionDetail, pictures []string) string {
	a := anchorOf(th)
	where := "general"
	switch {
	case a.Kind != "" && a.Kind != "code":
		where, _, _ = strings.Cut(service.AnchorWords(th.FileRole, th.Anchor, service.RootData(th)), "\n")
	case a.File+a.Path != "":
		where = fmt.Sprintf("%s:%d (%s line)", a.File+a.Path, a.Line, a.Side)
	}
	outdated := ""
	if a.Item >= 0 && a.Item < len(written.Commits) && a.Item < len(latest.Commits) {
		if then, now := written.Commits[a.Item].HeadSHA, latest.Commits[a.Item].HeadSHA; then != now {
			outdated = fmt.Sprintf(" (written on %s, now %s)", short(then), short(now))
		}
	}
	resolved := ""
	if th.Status == "resolved" {
		resolved = " resolved"
	}
	lines := []string{fmt.Sprintf("### %s [%s]%s%s", where, id8(th.ID), resolved, outdated)}
	if a.Code != "" {
		lines = append(lines, "```", a.Code, "```")
	}
	return strings.Join(append(append(lines, c.commentLines(th)...), pictures...), "\n")
}

// threadWords is a thread of any asset as Markdown: its spot in words
// (service.AnchorWords), its id, the version it was written on, whether it
// is resolved and whether it awaits an agent; a passage's quote in full;
// where it stands on the version it was placed on (a moved passage with
// its source there), and what an Adjust asks to apply; then its comments,
// and the pictures written of it.
func (c *command) threadWords(th api.Thread, pictures []string) string {
	words, more, _ := strings.Cut(service.AnchorWords(th.FileRole, th.Anchor, service.RootData(th)), "\n")
	head := fmt.Sprintf("### %s [%s] · v%d", words, id8(th.ID), th.Version)
	if th.Status == "resolved" {
		head += " · resolved"
		if th.ResolvedIn > 0 {
			head += fmt.Sprintf(", fixed in v%d", th.ResolvedIn)
		}
	}
	if th.AwaitingAgent {
		head += " · awaiting an agent"
	}
	lines := []string{head}
	for _, words := range []string{more, service.QuoteWords(th), service.PlacementWords(th), service.SourceThereWords(th), service.AdjustApply(th.Anchor)} {
		if words != "" {
			lines = append(lines, words)
		}
	}
	return strings.Join(append(append(lines, c.commentLines(th)...), pictures...), "\n")
}

// commentLines are a thread's comments as a Markdown list: the author, the
// text, and each file attached, by its name and role, with its address.
func (c *command) commentLines(th api.Thread) []string {
	var lines []string
	for _, comment := range th.Comments {
		lines = append(lines, fmt.Sprintf("- %s: %s", comment.Author, strings.ReplaceAll(comment.Body, "\n", "\n  ")))
		for _, a := range comment.Attachments {
			lines = append(lines, fmt.Sprintf("  attached: %s, %s, %s/api/blobs/%s", service.AttachmentWords(a), a.MIME, c.cfg.URL(), a.Hash))
		}
	}
	return lines
}

func (c *command) compare(ctx context.Context) error {
	if len(c.opts.args) == 0 {
		return fmt.Errorf("usage: spiffa compare COMMIT [--to COMMIT] [--item N] [--review SLUG]")
	}
	from := c.opts.args[0]
	item, ok := c.value("item")
	if !ok {
		item = "1"
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	review, latest, err := c.latestReview(ctx)
	if err != nil {
		return err
	}
	n, err := itemNumber(item)
	if err != nil || n < 1 || n > len(latest.Commits) {
		return fmt.Errorf("--item must be 1 to %d", len(latest.Commits))
	}
	query := url.Values{"item": {strconv.Itoa(n - 1)}, "from": {from}}
	to, hasTo := c.value("to")
	if hasTo {
		query.Set("to", to)
	}
	// the server names a commit that does not exist, and gives the full id of one that does
	var res api.Comparison
	path := assetPath(ref(review.AssetSummary)) + "/-/versions/" + strconv.Itoa(latest.Number) + "/diff?" + query.Encode()
	if err := c.client.Do(ctx, http.MethodGet, path, nil, &res); err != nil {
		return err
	}
	link := review.URL + "?from=" + res.From
	if hasTo {
		link += "&to=" + res.SHA
	}
	link += "#" + strconv.Itoa(n)
	if !c.has("no-browser") {
		c.openLink(ctx, link)
	}
	commits := "commits"
	if len(res.Commits) == 1 {
		commits = "commit"
	}
	from7 := short(res.From)
	rebased := ""
	if !res.Ancestor {
		rebased = fmt.Sprintf(" (%s is not an ancestor: the branch was rebased)", from7)
	}
	c.println(fmt.Sprintf("%s: %s → %s, %d %s%s", latest.Commits[n-1].Name, from7, res.SHA, len(res.Commits), commits, rebased), link)
	return nil
}

// versions lists an asset's versions (assetNamed), newest first, drafts
// and withdrawn ones too: each with its status, author and time, label and
// the first line of its note. A code review's are the head commits each
// item had (heads). --json prints them as the API answers them.
func (c *command) versions(ctx context.Context) error {
	if err := c.connect(ctx); err != nil {
		return err
	}
	asset, err := c.assetNamed(ctx, c.argOrReview())
	if err != nil {
		return err
	}
	if c.has("json") {
		return c.printJSON(asset.Versions)
	}
	if asset.Kind == "code" {
		return c.heads(ctx, asset)
	}
	out := []string{"# " + asset.Name, asset.URL, ""}
	for _, v := range asset.Versions {
		out = append(out, service.VersionLine(v, stamp(v.Created)))
	}
	c.println(out...)
	return nil
}

var errVersionUsage = errors.New("usage: spiffa version ASSET [N] [--json]")

// showVersion prints version N of an asset, else its newest version that
// is not withdrawn, a draft too, else its newest (as a thread on the latest
// falls back): a line per file, with its role, name, and its hash and size,
// why it is missing or when it was purged, or that it has no files; --json
// prints the version as the API answers it.
func (c *command) showVersion(ctx context.Context) error {
	args := c.opts.args
	if len(args) < 1 || len(args) > 2 {
		return errVersionUsage
	}
	slug, n := args[0], 0
	if len(args) == 2 {
		var err error
		if n, err = strconv.Atoi(args[1]); err != nil || n < 1 {
			return errVersionUsage
		}
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	if n == 0 {
		asset, err := c.assetNamed(ctx, slug)
		if err != nil {
			return err
		}
		if len(asset.Versions) == 0 {
			return fmt.Errorf("%s has no version", slug)
		}
		i := slices.IndexFunc(asset.Versions, func(v api.VersionBrief) bool { return !v.Withdrawn }) // newest first
		if i < 0 {
			i = 0 // every version is withdrawn: the newest
		}
		n = asset.Versions[i].Number
	}
	v, err := c.version(ctx, slug, n)
	if err != nil {
		return err
	}
	if c.has("json") {
		return c.printJSON(v)
	}
	if len(v.Files) == 0 {
		c.println(fmt.Sprintf("v%d has no files", v.Number))
		return nil
	}
	var out []string
	for _, f := range v.Files {
		switch {
		case f.Missing != "":
			out = append(out, fmt.Sprintf("%s · %s · missing: %s", f.Role, f.Name, f.Missing))
		case f.Purged != "":
			out = append(out, fmt.Sprintf("%s · %s · purged: %s", f.Role, f.Name, stamp(f.Purged)))
		default:
			out = append(out, fmt.Sprintf("%s · %s · %s · %d bytes", f.Role, f.Name, f.Hash, f.Size))
		}
	}
	c.println(out...)
	return nil
}

// heads lists the head commits each item of a code review had in its
// versions, newest first, the first of them current. One request reads
// every version's commits.
func (c *command) heads(ctx context.Context, review api.AssetDetail) error {
	if review.Latest == nil {
		return fmt.Errorf("%s has no version", review.Slug)
	}
	latest, err := c.version(ctx, ref(review.AssetSummary), review.Latest.Number)
	if err != nil {
		return err
	}
	var versions []api.CodeVersion // newest first
	if err := c.client.Do(ctx, http.MethodGet, assetPath(ref(review.AssetSummary))+"/-/commits", nil, &versions); err != nil {
		return err
	}
	out := []string{"# " + review.Name, review.URL}
	for i, item := range latest.Commits {
		out = append(out, "", fmt.Sprintf("## %d. %s", i+1, item.Name))
		var last string
		for _, v := range versions {
			if i >= len(v.Commits) || v.Commits[i].HeadSHA == last {
				continue
			}
			head := v.Commits[i]
			current := ""
			if last == "" {
				current = "  (current)"
			}
			last = head.HeadSHA
			out = append(out, fmt.Sprintf("%s  %s%s", short(head.HeadSHA), stamp(head.Seen), current))
		}
	}
	c.println(out...)
	return nil
}

// stamp is an ISO time as local minutes.
func stamp(iso string) string {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return iso
	}
	return t.Local().Format("2006-01-02 15:04")
}
