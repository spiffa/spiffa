package layout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/rename"
)

const (
	// manifest is the file in the tools' folder that lists what Unpack wrote
	// there, a name a line, so that a later release removes what it no
	// longer has.
	manifest = ".spiffa-unpacked"
	// unfinished is the folder in the tools' folder that Unpack writes the
	// changed files into before it renames them into place. It is there from
	// before the first change until after the last, so a tools' folder that
	// has one holds the tools of no one release (Unfinished).
	unfinished = ".spiffa-unpacking"
	// renameWait is how long a tool that a job has open is waited out on
	// Windows.
	renameWait = 5 * time.Second
)

// Unfinished tells whether an Unpack into deriveDir stopped before its end,
// so that its tools may be those of two releases, or not those of the
// binary that tried: no job is to run them. The next Unpack that ends
// mends it.
func Unfinished(deriveDir string) bool {
	_, err := os.Lstat(filepath.Join(deriveDir, unfinished))
	return err == nil
}

// Unpack brings the tools in DeriveDir up to date with tools, the ones this
// binary holds, when that folder is in ToolsHome; it writes nothing into a
// checkout, one that a link in ToolsHome leads into included, nor into a
// folder SPIFFA_DERIVE names elsewhere. It returns the files it changed: the
// missing ones and those that differ. A file that is as it was keeps its
// time, which tells whether the npm packages are older than
// package-lock.json. What an earlier Unpack wrote and tools no longer holds
// is removed; any other file, and the packages in node_modules, stay.
//
// The changed files are all written before the first goes into its place,
// so a disk without room for them leaves the tools as they were. An Unpack
// that fails, then or later, leaves the folder Unfinished. Only one runs at
// a time, a server's and spiffa setup's included: others wait for it until
// ctx ends.
func (l Layout) Unpack(ctx context.Context, tools fs.FS) (written []string, err error) {
	if in, err := filepath.Rel(l.ToolsHome, l.DeriveDir); err != nil || !filepath.IsLocal(in) || inCheckout(l.DeriveDir) {
		return nil, nil
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("unpacking the thumbnail tools into %s: %w", l.DeriveDir, err)
		}
	}()
	files := map[string][]byte{} // by slash-separated path
	err = fs.WalkDir(tools, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files[name], err = fs.ReadFile(tools, name)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(l.ToolsHome, 0o700); err != nil {
		return nil, err
	}
	unlock, err := filelock.Lock(ctx, filepath.Join(l.ToolsHome, ".lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := os.MkdirAll(l.DeriveDir, 0o700); err != nil {
		return nil, err
	}

	before, err := l.unpacked()
	if err != nil {
		return nil, err
	}
	var changed, stale []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !holds(l.tool(name), files[name]) {
			changed = append(changed, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(before)) {
		if _, ok := files[name]; !ok {
			stale = append(stale, name)
		}
	}
	list := listOf(maps.Keys(files))
	if len(changed)+len(stale) == 0 && holds(l.tool(manifest), list) && !Unfinished(l.DeriveDir) {
		return nil, nil
	}

	staged := l.tool(unfinished)
	if err := os.MkdirAll(staged, 0o700); err != nil {
		return nil, err
	}
	// what is written there goes when this ends, and before it starts what a
	// killed Unpack left there; the folder itself stays until all is in place
	if err := empty(staged); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = empty(staged)
		}
	}()
	stage := func(name string, data []byte) error {
		path := filepath.Join(staged, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		return os.WriteFile(path, data, 0o600)
	}
	place := func(name string) error {
		path := l.tool(name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		return rename.Path(filepath.Join(staged, filepath.FromSlash(name)), path, renameWait)
	}
	for _, name := range changed {
		if err := stage(name, files[name]); err != nil {
			return nil, err
		}
	}
	// a file is listed before it is in its place and until it is removed, so
	// that an Unpack cut short leaves none that no list names
	both := maps.Clone(before)
	for name := range files {
		both[name] = true
	}
	if err := stage(manifest, listOf(maps.Keys(both))); err != nil {
		return nil, err
	}
	for _, name := range append([]string{manifest}, changed...) {
		if err := place(name); err != nil {
			return written, err
		}
		if name != manifest {
			written = append(written, name)
		}
	}
	for _, name := range stale {
		if err := os.Remove(l.tool(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return written, err
		}
	}
	if err := stage(manifest, list); err != nil {
		return written, err
	}
	if err := place(manifest); err != nil {
		return written, err
	}
	return written, os.RemoveAll(staged)
}

// inCheckout tells whether deriveDir is a checkout's derive/, by where the
// links in its path lead.
func inCheckout(deriveDir string) bool {
	real, err := links.Resolve(deriveDir)
	if err != nil {
		return false // it is not there yet
	}
	_, err = os.Stat(filepath.Join(filepath.Dir(real), "go.mod"))
	return err == nil
}

// tool is the path of the tool name, slash-separated, in DeriveDir.
func (l Layout) tool(name string) string {
	return filepath.Join(l.DeriveDir, filepath.FromSlash(name))
}

// unpacked is what the manifest lists, without a name that is no file of an
// Unpack: one that leads out of the folder, or into node_modules, or that
// is a folder or a link.
func (l Layout) unpacked() (map[string]bool, error) {
	data, err := os.ReadFile(l.tool(manifest))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	names := map[string]bool{}
	for name := range strings.Lines(string(data)) {
		name = strings.TrimSuffix(name, "\n")
		top, _, _ := strings.Cut(name, "/")
		if !filepath.IsLocal(filepath.FromSlash(name)) || top == "node_modules" {
			continue
		}
		if info, err := os.Lstat(l.tool(name)); err == nil && !info.Mode().IsRegular() {
			continue
		}
		names[name] = true
	}
	return names, nil
}

// listOf is the manifest of names.
func listOf(names iter.Seq[string]) []byte {
	var text strings.Builder
	for _, name := range slices.Sorted(names) {
		text.WriteString(name + "\n")
	}
	return []byte(text.String())
}

// holds tells whether the file at path holds data.
func holds(path string, data []byte) bool {
	old, err := os.ReadFile(path)
	return err == nil && bytes.Equal(old, data)
}

// empty removes what is in the folder dir.
func empty(dir string) error {
	entries, err := os.ReadDir(dir)
	for _, e := range entries {
		err = errors.Join(err, os.RemoveAll(filepath.Join(dir, e.Name())))
	}
	return err
}
