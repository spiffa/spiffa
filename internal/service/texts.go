package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	lru "github.com/hashicorp/golang-lru/v2"

	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/store"
)

const (
	// MaxText is the most a text Spiffa reads holds: a larger one is
	// downloaded, never shown.
	MaxText = 2 << 20
	// textsKept is how many texts Text keeps read.
	textsKept = 32
)

// TextFile is a text file of a version as Spiffa shows it: its name, its
// type (text/markdown for markdown, else text/plain), its source, and the
// key that names its bytes for good: its blob's hash, or for a text in git
// <commit>:<path>, whose commit is Commit.
type TextFile struct {
	Name, MIME, Source, Key, Commit string
}

// texts are the sources of the texts read last, by their key (Text). It
// is the process's one cache, not a Service's: a key names its bytes for
// good (a blob's hash, or a commit and a path), so services sharing a key
// share the same text.
var texts = func() *lru.Cache[string, string] {
	c, err := lru.New[string, string](textsKept)
	if err != nil {
		panic(err) // lru.New refuses only a size below 1
	}
	return c
}()

// errTooLargeText refuses a text over MaxText.
var errTooLargeText = OverLimit("over 2 MB: download it", &http.MaxBytesError{Limit: MaxText})

// Text is the text file sel names in version n of an asset, by its role
// ("" for any) and name, read from its blob, or from git for a text in git
// (NoteTextHeads); on a code review an item's file by its path, at the
// item's head for the new side and where it left its base for the old
// (reviewText). It is kept by its key. A file that is not a text is
// refused, and one over MaxText too.
func (s *Service) Text(ctx context.Context, project, slug string, n int, sel TextSel) (TextFile, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return TextFile{}, err
	}
	return s.text(ctx, asset, n, sel)
}

// text is Text of the asset.
func (s *Service) text(ctx context.Context, asset store.Asset, n int, sel TextSel) (TextFile, error) {
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return TextFile{}, err
	}
	if asset.Kind == "code" {
		return s.reviewText(ctx, asset, v, sel)
	}
	if sel.Name == "" {
		return TextFile{}, invalidf("text: name: give the text file's name")
	}
	list, err := s.st.Files(ctx, v.ID)
	if err != nil {
		return TextFile{}, err
	}
	f, err := fileOf(list, v, sel.Role, sel.Name, "text")
	if err != nil {
		return TextFile{}, err
	}
	if !isText(f.MIME) {
		return TextFile{}, invalidf("text: %s is not a text (%s)", f.Name, f.MIME)
	}
	out := TextFile{Name: f.Name, MIME: "text/plain"}
	if f.MIME == "text/markdown" {
		out.MIME = f.MIME
	}
	var open func() (io.ReadCloser, func() error, error)
	// gone tells whether git collected the commit a text in git is read
	// from, as it may once the text was archived
	gone := func() bool { return false }
	switch {
	case f.Hash != "":
		if f.Size > MaxText {
			return TextFile{}, errTooLargeText
		}
		out.Key = f.Hash
		open = func() (io.ReadCloser, func() error, error) {
			file, err := s.fs.Open(f.Hash)
			return file, func() error { return nil }, err
		}
	default:
		meta, ok := gitTextOf(asset)
		var file struct {
			Path string `json:"path"`
		}
		if !ok || json.Unmarshal(f.Meta, &file) != nil || file.Path == "" {
			return TextFile{}, notFoundf("Spiffa has no bytes of %s in v%d", f.Name, n)
		}
		commits, err := s.st.TextCommits(ctx, asset.ID)
		if err != nil {
			return TextFile{}, err
		}
		commit := commits[n]
		if commit == "" {
			return TextFile{}, notFoundf("Spiffa has no bytes of %s in v%d", f.Name, n)
		}
		out.Key, out.Commit = commit+":"+file.Path, commit
		open = func() (io.ReadCloser, func() error, error) { return git.CatFile(ctx, meta.Git.Repo, commit, file.Path) }
		gone = func() bool {
			has, err := git.HasCommit(ctx, meta.Git.Repo, commit)
			return err == nil && !has
		}
	}
	return readKept(out, open, gone, n)
}

// readKept is out with its source: kept by its key, else read through open
// and kept. After a failed read, gone tells whether the commit of version n
// it is read from is gone from the repository.
func readKept(out TextFile, open func() (io.ReadCloser, func() error, error), gone func() bool, n int) (TextFile, error) {
	if source, ok := texts.Get(out.Key); ok {
		out.Source = source
		return out, nil
	}
	var err error
	if out.Source, err = readText(open); err != nil {
		if !errors.Is(err, errTooLargeText) && gone() {
			return TextFile{}, notFoundf("the commit of v%d is gone from the repository", n)
		}
		return TextFile{}, err
	}
	texts.Add(out.Key, out.Source)
	return out, nil
}

// reviewText is the text file sel names by its item, path and side in
// version v of the code review asset: the item's file at its head for the
// new side, and for the old where the head left its base, the old side of
// its diff (CodeDiff). An item v lacks, a path that side lacks, and a file
// that is not a text are refused (store.ErrInvalid); a commit git collected
// is not found.
func (s *Service) reviewText(ctx context.Context, asset store.Asset, v store.Version, sel TextSel) (TextFile, error) {
	switch {
	case sel.Path == "":
		return TextFile{}, invalidf("text: path: give the file's path")
	case sel.Side != "new" && sel.Side != "old":
		return TextFile{}, invalidf(`text: side: give "new" or "old"`)
	}
	meta, err := codeMetaOf(asset)
	if err != nil {
		return TextFile{}, err
	}
	commits, err := s.st.VersionCommits(ctx, v.ID)
	if err != nil {
		return TextFile{}, err
	}
	if sel.Item < 0 || sel.Item >= len(commits) {
		return TextFile{}, invalidf("text: item %d: v%d has no such item", sel.Item, v.Number)
	}
	c := commits[sel.Item]
	dir := gitDirOf(meta)
	commit := c.HeadSHA
	if sel.Side == "old" {
		commit, err = git.MergeBase(ctx, dir, cmp.Or(c.BaseSHA, c.Base), c.HeadSHA)
		if errors.Is(err, git.ErrNoMergeBase) {
			return TextFile{}, kindError{fmt.Sprintf("%s shares no history with %s", c.Head, c.Base), store.ErrConflict}
		}
		if err != nil {
			recorded := []versionHead{{v.Number, c.HeadSHA}}
			if c.BaseSHA != "" {
				recorded = append(recorded, versionHead{v.Number, c.BaseSHA})
			}
			return TextFile{}, goneOr(ctx, dir, recorded, err)
		}
	}
	out := TextFile{Name: sel.Path, MIME: "text/plain", Key: commit + ":" + sel.Path, Commit: commit}
	if mime := files.MIMEFor(sel.Path); mime == "text/markdown" {
		out.MIME = mime
	} else if !isText(mime) {
		return TextFile{}, invalidf("text: %s is not a text Spiffa shows", sel.Path)
	}
	gone := func() bool {
		has, err := git.HasCommit(ctx, dir, commit)
		return err == nil && !has
	}
	if _, ok := texts.Get(out.Key); !ok {
		has, err := git.HasFile(ctx, dir, commit, sel.Path)
		switch {
		case err != nil:
			return TextFile{}, err
		case !has && gone():
			return TextFile{}, notFoundf("the commit of v%d is gone from the repository", v.Number)
		case !has:
			return TextFile{}, invalidf("text: %s is not in item %d's %s side at %s", sel.Path, sel.Item, sel.Side, commit[:min(7, len(commit))])
		}
	}
	open := func() (io.ReadCloser, func() error, error) { return git.CatFile(ctx, dir, commit, sel.Path) }
	return readKept(out, open, gone, v.Number)
}

// readText reads a text through open to its end, refusing one over
// MaxText, and drops a leading byte order mark; wait tells whether the
// whole text was read.
func readText(open func() (io.ReadCloser, func() error, error)) (string, error) {
	r, wait, err := open()
	if err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxText+1))
	// closed before wait, so a git still writing stops
	r.Close()
	werr := wait()
	switch {
	case len(data) > MaxText:
		return "", errTooLargeText
	case err != nil:
		return "", err
	case werr != nil:
		return "", werr
	}
	// without a UTF-8 byte order mark, as a browser reads the text, so
	// that the page's offsets in code points are the source's
	return strings.TrimPrefix(string(data), "\uFEFF"), nil
}
