// Package profile holds what Spiffa's service and its build lane both need of
// a render profile: the build command as an argument list with its checked
// {name} placeholders, and a build's output as Spiffa keeps it, the files,
// the manifest that lists them, and the output hash that names the build.
package profile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kballard/go-shellquote"

	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/links"
)

// ArgPattern is what every value of a build argument matches: a lowercase
// letter or digit, then at most 39 lowercase letters, digits and '-'. So no
// value starts an option, names a path or holds a shell's syntax.
var ArgPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// placeholder is a {name} in an argument of a build command. A brace that
// holds no such name, such as {} or {0}, is the argument's own text.
var placeholder = regexp.MustCompile(`\{([a-z][a-z0-9_-]{0,39})\}`)

// SplitCommand splits a build command into its argument list by the shell's
// rules for words: quotes and backslashes group them, and nothing else is
// the shell's, so ; or && is an argument like any other. No shell ever runs
// the list.
func SplitCommand(cmd string) ([]string, error) {
	argv, err := shellquote.Split(cmd)
	if err != nil {
		return nil, err
	}
	if len(argv) == 0 {
		return nil, errors.New("the build command is empty")
	}
	return argv, nil
}

// JoinCommand is the build command SplitCommand splits into argv: its
// words joined by spaces, quoted as a shell splits them (shellquote.Join)
// only when a word is empty or holds a space, a quote or a backslash, the
// only characters SplitCommand gives a meaning.
func JoinCommand(argv []string) string {
	for _, word := range argv {
		if word == "" || strings.ContainsAny(word, " \t\n'\"\\") {
			return shellquote.Join(argv...)
		}
	}
	return strings.Join(argv, " ")
}

// Placeholders are the names of the {name} placeholders in argv, each once,
// in the order they first come.
func Placeholders(argv []string) []string {
	var names []string
	for _, arg := range argv {
		for _, m := range placeholder.FindAllStringSubmatch(arg, -1) {
			if !slices.Contains(names, m[1]) {
				names = append(names, m[1])
			}
		}
	}
	return names
}

// Fill is argv with each {name} replaced by its value in args, else in
// defaults. An argument argv has no placeholder of, a value that does not
// match ArgPattern, and a placeholder without a value are refused with an
// error that names it. argv itself is left as it is.
func Fill(argv []string, args, defaults map[string]string) ([]string, error) {
	names := Placeholders(argv)
	for _, name := range slices.Sorted(maps.Keys(args)) {
		if !slices.Contains(names, name) {
			return nil, fmt.Errorf("the build command has no {%s}", name)
		}
	}
	values := map[string]string{}
	for _, name := range names {
		value, given := args[name]
		if !given {
			value, given = defaults[name]
		}
		if !given {
			return nil, fmt.Errorf("the build command's {%s} has no value: give --arg %s=VALUE", name, name)
		}
		if !ArgPattern.MatchString(value) {
			return nil, fmt.Errorf("%s=%q: give a value of 1 to 40 lowercase letters, digits and '-', starting with a letter or digit", name, value)
		}
		values[name] = value
	}
	out := make([]string, len(argv))
	for i, arg := range argv {
		out[i] = placeholder.ReplaceAllStringFunc(arg, func(p string) string { return values[p[1:len(p)-1]] })
	}
	return out, nil
}

// Manifest is a build's output in Spiffa's own format: the profile, its entry
// module, and every file the build made by its path in the output folder,
// slash-separated. The build's output hash is OutputHash of it, so two
// builds of a profile that made the same bytes with the same entry are one
// build.
type Manifest struct {
	Version int                     `json:"spiffaProfileBuild"`
	Profile string                  `json:"profile"`
	Entry   string                  `json:"entry"`
	Files   map[string]ManifestFile `json:"files"`
}

// manifestVersion is the format of the manifests Spiffa writes.
const manifestVersion = 1

// ManifestFile is a file of a build: its blob, its size, and the blob of its
// gzip twin, GZ, for a file Spiffa keeps one of (files.Gzipped).
type ManifestFile struct {
	Hash string `json:"hash"`
	Size int64  `json:"size"`
	GZ   string `json:"gz,omitempty"`
}

// Output is a build's output as StoreOutput stored it: the manifest's blob,
// the build's output hash (OutputHash), and every blob stored (the files,
// their twins and the manifest), for the database to record.
type Output struct {
	Manifest files.Blob
	Hash     string
	Blobs    []files.Blob
}

// outputID is what a build's output hash covers (OutputHash): its fields
// are in the order of their keys, as canonical JSON writes them.
type outputID struct {
	Entry   string                `json:"entry"`
	Files   map[string]outputFile `json:"files"`
	Profile string                `json:"profile"`
}

// outputFile is a file of a build as its output hash covers it: its blob
// and its size, without the gzip twin.
type outputFile struct {
	Hash string `json:"hash"`
	Size int64  `json:"size"`
}

// OutputHash is the output hash of the build m lists, which names the
// build for good: the SHA-256, in lowercase hex, of its profile, entry and
// files as canonical JSON, keys sorted and no spaces, nothing escaped for
// HTML:
//
//	{"entry":"<entry>","files":{"<path>":{"hash":"<sha256>","size":<n>}},"profile":"<id>"}
//
// The gzip twins and the manifest's format are left out: a twin is Spiffa's
// own copy of a file, which another Go release may compress to other
// bytes, and a new format writes the same build differently. So the same
// bytes of the same profile and entry stay the same build across Go and
// Spiffa releases, and two profiles that build the same bytes, or one module
// registered under two ids, each have a build of their own.
//
// The hash took this form before any persistent home had a build row, so
// no row was ever hashed another way, and none needed migrating.
func OutputHash(m Manifest) (string, error) {
	id := outputID{Entry: m.Entry, Profile: m.Profile, Files: make(map[string]outputFile, len(m.Files))}
	for name, f := range m.Files {
		id.Files[name] = outputFile{Hash: f.Hash, Size: f.Size}
	}
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(id); err != nil {
		return "", fmt.Errorf("hashing the build's output: %w", err)
	}
	// Encode ends the JSON with a newline, which is not part of it
	sum := sha256.Sum256(bytes.TrimSuffix(data.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:]), nil
}

// ErrNoEntry is StoreOutput's refusal of an entry module that is not one of
// the build's files.
var ErrNoEntry = errors.New("not among the build's files")

// UnreadableError is Walk's error for a folder it cannot list: Path is the
// folder's path in the folder Walk lists, slash-separated ("." for that
// folder itself), and Err why, as the system says it.
type UnreadableError struct {
	Path string
	Err  error
}

func (e *UnreadableError) Error() string { return fmt.Sprintf("cannot read %s: %v", e.Path, e.Err) }
func (e *UnreadableError) Unwrap() error { return e.Err }

// Walk lists the files in the folder dir and the folders in it, as
// StoreOutput takes them: each one's path in dir, slash-separated, to its
// path on disk under dir. dir itself may be a symlink to a folder, as a copy
// swapped by renaming a link is. In it, a symlink to a file is listed; one
// to a folder is not walked, and neither is anything that is not a file. A
// folder in it that cannot be listed is an *UnreadableError.
func Walk(dir string) (map[string]string, error) {
	// WalkDir does not follow a root that is a symlink, so the walk is of
	// where dir leads. The files keep their names under dir, by which the
	// allowed folders take them when a root is itself a symlink.
	root, err := links.Resolve(dir)
	if err != nil {
		return nil, fmt.Errorf("listing the files in %s: %w", dir, err)
	}
	paths := map[string]string{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return err
			}
			why := err
			if pe, ok := errors.AsType[*fs.PathError](err); ok {
				why = pe.Err
			}
			return &UnreadableError{Path: filepath.ToSlash(rel), Err: why}
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			info, err := os.Stat(path)
			if err != nil || !info.Mode().IsRegular() {
				return nil
			}
		} else if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		paths[filepath.ToSlash(rel)] = filepath.Join(dir, rel)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("listing the files in %s: %w", dir, err)
	}
	return paths, nil
}

// StoreOutput stores a build of a profile whose entry module is entry: the
// files paths names, each path in the output to its file on disk (Walk),
// each stored by ingest (such as the file store's IngestPath or
// IngestOwned), and the files extra holds, each path in the output to its
// bytes, beside them; a gzip twin of each one Spiffa keeps a twin of; and the
// manifest that lists them. It returns them with the build's output hash
// (OutputHash), which covers the extra files too, as the manifest lists
// them. The entry must be one of the files, else it is an ErrNoEntry; an
// extra file must not be one of paths'.
func StoreOutput(ctx context.Context, fsys *files.Files, profile, entry string, paths map[string]string, extra map[string][]byte,
	ingest func(path string) (files.Blob, error)) (Output, error) {
	for name := range extra {
		if _, ok := paths[name]; ok || !fs.ValidPath(name) || name == "." {
			return Output{}, fmt.Errorf("the extra file %q: give a path in the output that is not one of the build's files", name)
		}
	}
	if _, ok := paths[entry]; !ok && extra[entry] == nil {
		return Output{}, fmt.Errorf("the entry %s is %w", entry, ErrNoEntry)
	}
	names := slices.Concat(slices.Collect(maps.Keys(paths)), slices.Collect(maps.Keys(extra)))
	m := Manifest{Version: manifestVersion, Profile: profile, Entry: entry, Files: make(map[string]ManifestFile, len(names))}
	var out Output
	for _, name := range slices.Sorted(slices.Values(names)) {
		var b files.Blob
		var err error
		if data, ok := extra[name]; ok {
			b, err = fsys.IngestReader(ctx, bytes.NewReader(data), path.Base(name), int64(len(data)))
		} else {
			b, err = ingest(paths[name])
		}
		if err != nil {
			return Output{}, fmt.Errorf("storing %s: %w", name, err)
		}
		f := ManifestFile{Hash: b.Hash, Size: b.Size}
		out.Blobs = append(out.Blobs, b)
		if files.Gzipped(name) {
			twin, err := fsys.Gzip(ctx, b.Hash)
			if err != nil {
				return Output{}, fmt.Errorf("storing the gzip twin of %s: %w", name, err)
			}
			f.GZ = twin.Hash
			out.Blobs = append(out.Blobs, twin)
		}
		m.Files[name] = f
	}
	// a map's keys are written sorted, so the same files give the same bytes
	data, err := json.Marshal(m)
	if err != nil {
		return Output{}, err
	}
	if out.Hash, err = OutputHash(m); err != nil {
		return Output{}, err
	}
	out.Manifest, err = fsys.IngestReader(ctx, bytes.NewReader(data), "manifest.json", int64(len(data)))
	if err != nil {
		return Output{}, fmt.Errorf("storing the manifest: %w", err)
	}
	out.Blobs = append(out.Blobs, out.Manifest)
	return out, nil
}

// ParseManifest reads a manifest Spiffa wrote.
func ParseManifest(data []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("reading a build's manifest: %w", err)
	}
	if m.Version != manifestVersion {
		return Manifest{}, fmt.Errorf("a build's manifest of format %d, which Spiffa does not read", m.Version)
	}
	return m, nil
}
