package projectfile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/scene"
)

// Resolve is the absolute path of p, a path as spiffa.json writes it:
// "~/x" is x in home, an absolute path is cleaned, and any other path is
// joined to main, the main checkout.
func Resolve(main, home, p string) (string, error) {
	switch {
	case p == "":
		return "", errors.New("an empty path")
	case p == "~" || strings.HasPrefix(p, "~/"):
		if home == "" {
			return "", fmt.Errorf("%s: no home folder", p)
		}
		return filepath.Join(home, strings.TrimPrefix(p, "~")), nil
	case filepath.IsAbs(p):
		return filepath.Clean(p), nil
	default:
		return filepath.Join(main, p), nil
	}
}

// mayLook tells whether Spiffa may open path, which a project's spiffa.json
// names (Resolve), before the owner allowed anything: whoever wrote the
// repository wrote the file, and a path on the network (links.OnNetwork)
// would have Windows log this user in to a machine of their choice. One on
// the share the project itself is on (main), or the user's home, may.
func mayLook(path, main, home string) bool {
	return !links.OnNetwork(path) || links.SameVolume(path, main) || links.SameVolume(path, home)
}

// Read reads spiffa.json as committed at the HEAD of main, the main
// checkout, and the files it names: the guide and each scene style, each as
// committed at the HEAD of the repository it is in. It returns them as a
// snapshot, spiffa.json's settings, and the HEAD commit of each repository
// read, keyed by its top folder. A bare main, the git directory a bare
// repository's worktrees share, is read at its HEAD, and a relative path
// spiffa.json names is a file in it. With no spiffa.json the snapshot is
// Snapshot{} and the settings the defaults. A named file in no repository,
// missing at HEAD or over MaxFile, or a scene style that is no style, is an
// error naming it, returned with the heads read until then.
func Read(ctx context.Context, main, home string) (Snapshot, Settings, map[string]string, error) {
	r := reader{ctx: ctx, heads: map[string]string{}}
	top, err := git.Toplevel(ctx, main)
	if err != nil {
		if !git.IsBare(ctx, main) {
			return Snapshot{}, Settings{}, nil, fmt.Errorf("the main checkout %s: %w", main, err)
		}
		top, r.bare = main, main
	}
	head, err := r.head(top)
	if err != nil {
		return Snapshot{}, Settings{}, r.heads, err
	}
	found, err := git.HasFile(ctx, top, head, FileName)
	if err != nil {
		return Snapshot{}, Settings{}, r.heads, fmt.Errorf("%s: %w", FileName, err)
	}
	if !found {
		return Snapshot{}, Settings{Assets: defaultAssets}, r.heads, nil
	}
	file, err := r.cat(top, head, FileName, FileName)
	if err != nil {
		return Snapshot{}, Settings{}, r.heads, err
	}
	settings, err := Parse([]byte(file))
	if err != nil {
		return Snapshot{}, Settings{}, r.heads, err
	}
	snap := Snapshot{File: file, Files: map[string]string{}}
	if settings.Guide != "" {
		if snap.Files[settings.Guide], err = r.named(main, home, settings.Guide); err != nil {
			return Snapshot{}, Settings{}, r.heads, fmt.Errorf("guide %w", err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(settings.SceneStyles)) {
		p := settings.SceneStyles[name]
		text, err := r.named(main, home, p)
		if err != nil {
			return Snapshot{}, Settings{}, r.heads, fmt.Errorf("scene style %s: %w", name, err)
		}
		if _, err := scene.ParseStyle([]byte(text)); err != nil {
			return Snapshot{}, Settings{}, r.heads, fmt.Errorf("scene style %s, %s: %w", name, p, err)
		}
		snap.Files[p] = text
	}
	return snap, settings, r.heads, nil
}

// reader reads files at the HEAD of their repositories, each HEAD looked up
// once.
type reader struct {
	ctx   context.Context
	heads map[string]string
	// bare is the bare main read from, "" for a main with a working tree.
	bare string
}

func (r reader) head(top string) (string, error) {
	if sha, ok := r.heads[top]; ok {
		return sha, nil
	}
	sha, err := git.Verify(r.ctx, top, "HEAD")
	if err != nil {
		return "", err // names top
	}
	r.heads[top] = sha
	return sha, nil
}

// named is the text of the file at p, as spiffa.json writes it, committed
// at the HEAD of the repository it is in.
func (r reader) named(main, home, p string) (string, error) {
	abs, err := Resolve(main, home, p)
	if err != nil {
		return "", err
	}
	if !mayLook(abs, main, home) {
		return "", fmt.Errorf("%s: it is on the network: give a file in the project, or on a drive of this machine", p)
	}
	if rel, err := filepath.Rel(r.bare, abs); r.bare != "" && err == nil && filepath.IsLocal(rel) {
		return r.committed(r.bare, filepath.ToSlash(rel), p)
	}
	dir, err := links.Resolve(filepath.Dir(abs))
	if err != nil {
		return "", fmt.Errorf("%s: no folder %s", p, filepath.Dir(abs))
	}
	top, err := git.Toplevel(r.ctx, dir)
	if git.IsNotRepository(err) {
		return "", fmt.Errorf("%s: %s is outside any git repository", p, abs)
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", p, err)
	}
	in, rel, err := links.Holder(dir, top)
	if err != nil || in == "" {
		return "", fmt.Errorf("%s: not a file inside %s", p, top)
	}
	return r.committed(top, filepath.ToSlash(filepath.Join(rel, filepath.Base(abs))), p)
}

// committed is the text of the file at rel, a slash-separated path, as
// the HEAD of the repository at top has it; p is what errors call it.
func (r reader) committed(top, rel, p string) (string, error) {
	head, err := r.head(top)
	if err != nil {
		return "", err
	}
	found, err := git.HasFile(r.ctx, top, head, rel)
	if err != nil {
		return "", fmt.Errorf("%s: %w", p, err)
	}
	if !found {
		return "", fmt.Errorf("%s: not committed at HEAD of %s", p, top)
	}
	return r.cat(top, head, rel, p)
}

// cat is the text of the file at rel in the commit head of top; name is
// what errors call it.
func (r reader) cat(top, head, rel, name string) (string, error) {
	out, wait, err := git.CatFile(r.ctx, top, head, rel)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	data, readErr := io.ReadAll(io.LimitReader(out, MaxFile+1))
	out.Close()
	waitErr := wait()
	switch {
	case len(data) > MaxFile:
		return "", fmt.Errorf("%s: over %d bytes", name, MaxFile)
	case readErr != nil:
		return "", fmt.Errorf("%s: %w", name, readErr)
	case waitErr != nil:
		return "", fmt.Errorf("%s: %w", name, waitErr)
	}
	return string(data), nil
}

// UI is the presentation config of p: its UI object, or the JSON object in
// the file its UI names inside folder, the profile's folder, read when the
// profile is applied or built. With no UI it is nil.
func UI(p Profile, folder string) (json.RawMessage, error) {
	switch {
	case !given(p.UI):
		return nil, nil
	case isObject(p.UI):
		return p.UI, nil
	}
	var name string
	if err := json.Unmarshal(p.UI, &name); err != nil {
		return nil, fmt.Errorf("ui: %w", err)
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, fmt.Errorf("ui %s: %w", name, err)
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("ui %s: %w", name, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFile+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("ui %s: %w", name, err)
	case len(data) > MaxFile:
		return nil, fmt.Errorf("ui %s: over %d bytes", name, MaxFile)
	case !isObject(data):
		return nil, fmt.Errorf("ui %s: not a JSON object", name)
	}
	return data, nil
}
