// Package projectfile reads a project's settings file, spiffa.json, as
// committed at the main checkout's HEAD, together with the files it names,
// checks it, fingerprints what the owner approves, and tells what a change
// widens.
package projectfile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/profile"
	"github.com/spiffa/spiffa/internal/store"
)

// FileName is the settings file, at the repository's root.
const FileName = "spiffa.json"

// MaxFile is the most bytes read of each file: spiffa.json and each file it
// names.
const MaxFile = 1 << 20

// defaultAssets is the assets file of a project that names none.
const defaultAssets = "assets.json"

// maxTimeoutSec is the longest a profile's build may run.
const maxTimeoutSec = 1800

// UseRule gives the assets whose slugs match the glob Match the use Use.
type UseRule struct {
	Match string `json:"match"`
	Use   string `json:"use"`
}

// Profile is a render profile as spiffa.json gives it: the fields of the
// profiles table. Path is resolved as Resolve does. UI is an object, or a
// string: a path to a JSON file inside the profile's folder, read by UI.
type Profile struct {
	Title      string            `json:"title"`
	Form       string            `json:"form"`
	Path       string            `json:"path"`
	Entry      string            `json:"entry"`
	Out        string            `json:"out"`
	Build      []string          `json:"build"`
	Args       map[string]string `json:"args"`
	TimeoutSec int               `json:"timeoutSec"`
	Names      json.RawMessage   `json:"names"`
	UI         json.RawMessage   `json:"ui"`
	Kinds      []string          `json:"kinds"`
	DefaultFor []string          `json:"defaultFor"`
}

// Settings are spiffa.json's fields. Every field is optional; a missing
// Assets is assets.json.
type Settings struct {
	Name        string             `json:"name"`
	Assets      string             `json:"assets"`
	UseRules    []UseRule          `json:"useRules"`
	Roots       []string           `json:"roots"`
	SceneStyles map[string]string  `json:"sceneStyles"`
	Profiles    map[string]Profile `json:"profiles"`
	Guide       string             `json:"guide"`
}

// Snapshot is what approval covers: spiffa.json's text ("" for no file) and
// the text of each file it names, keyed by the path as written in it.
type Snapshot struct {
	File  string            `json:"file"`
	Files map[string]string `json:"files"`
}

var (
	namePattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
	stylePattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
)

// Parse reads spiffa.json's text, a JSON object. It refuses unknown fields
// and any field Spiffa could not use, with an error naming the field: the
// first by name of the scene styles and of the profiles.
func Parse(data []byte) (Settings, error) {
	var s Settings
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Settings{}, fmt.Errorf("%s: %w", FileName, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Settings{}, fmt.Errorf("%s: more than one JSON value", FileName)
	}
	if !isObject(data) { // null, which decodes as no fields
		return Settings{}, fmt.Errorf("%s: give a JSON object", FileName)
	}
	if s.Assets == "" {
		s.Assets = defaultAssets
	}
	if err := s.check(); err != nil {
		return Settings{}, fmt.Errorf("%s: %w", FileName, err)
	}
	return s, nil
}

func (s Settings) check() error {
	if s.Name != "" && !namePattern.MatchString(s.Name) {
		return fmt.Errorf("name %q: give a lowercase letter, then up to 39 lowercase letters, digits and '-'", s.Name)
	}
	if !filepath.IsLocal(s.Assets) {
		return fmt.Errorf("assets %q: give a path inside the checkout, such as assets.json", s.Assets)
	}
	for _, r := range s.UseRules {
		if _, err := path.Match(r.Match, ""); err != nil || r.Match == "" {
			return fmt.Errorf("useRules match %q: give a glob such as char-*", r.Match)
		}
		if !slices.Contains(assetsfile.Uses, r.Use) {
			return fmt.Errorf("useRules use %q: give game, marketing, store or reference", r.Use)
		}
	}
	for _, root := range s.Roots {
		if root == "" {
			return errors.New("roots: a root is empty")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.SceneStyles)) {
		file := s.SceneStyles[name]
		if !stylePattern.MatchString(name) {
			return fmt.Errorf("sceneStyles name %q: give a lowercase letter, then lowercase letters, digits and '-'", name)
		}
		if file == "" {
			return fmt.Errorf("sceneStyles %s: give the style file's path", name)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(s.Profiles)) {
		p := s.Profiles[id]
		if err := store.CheckProfileID(id); err != nil {
			return fmt.Errorf("profiles: %w", err)
		}
		if err := p.check(); err != nil {
			return fmt.Errorf("profile %s: %w", id, err)
		}
	}
	return nil
}

func (p Profile) check() error {
	switch {
	case p.Form != "file" && p.Form != "folder":
		return fmt.Errorf("form %q: give file or folder", p.Form)
	case p.Path == "":
		return errors.New("path: give the profile's file or folder")
	case p.Entry == "":
		return errors.New("entry: give the module the page loads")
	case p.TimeoutSec != 0 && (p.TimeoutSec < 1 || p.TimeoutSec > maxTimeoutSec):
		return fmt.Errorf("timeoutSec %d: give 1 to %d seconds, or leave it out for the default", p.TimeoutSec, maxTimeoutSec)
	}
	for _, kind := range p.Kinds {
		if !slices.Contains(assetsfile.Kinds, kind) {
			return fmt.Errorf("kinds %q: give some of %v", kind, assetsfile.Kinds)
		}
	}
	if given(p.Names) && !isObject(p.Names) {
		return errors.New("names: give a JSON object")
	}
	if given(p.UI) && !isObject(p.UI) {
		var file string
		if err := json.Unmarshal(p.UI, &file); err != nil || !filepath.IsLocal(file) {
			return errors.New("ui: give a JSON object, or the path of a JSON file inside the profile's folder")
		}
	}
	return p.checkModule()
}

// exportName is a name a module exports a hook by, or a hook's own name: a
// JavaScript identifier.
var exportName = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// checkModule refuses what Spiffa could not use of the profile's module
// and its build, as far as the file tells: an entry that is no .js file
// written as a clean relative path; an out that is no clean relative path,
// and, for a folder Spiffa builds, none, the folder itself or one in a
// node_modules; arguments its build command lacks or has no value of
// (profile.Fill); a defaultFor that is no glob; and export names that are
// no JavaScript identifiers. What only the files can tell, an out reached
// through a link and a ui file Spiffa cannot read, is checked when the
// owner allows the settings.
func (p Profile) checkModule() error {
	if !clean(p.Entry) || path.Ext(p.Entry) != ".js" {
		return fmt.Errorf("entry %q: give the module's file in the output folder, ending .js, as a clean relative path such as entry.js", p.Entry)
	}
	switch {
	case p.Out != "" && !clean(p.Out):
		return fmt.Errorf("out %q: give a folder inside the profile's folder, as a clean relative path such as dist", p.Out)
	case len(p.Build) > 0 && (p.Out == "" || p.Out == "."):
		return fmt.Errorf("out %q: give the folder the build writes, inside the profile's folder, not the folder itself", p.Out)
	case len(p.Build) > 0 && slices.Contains(strings.Split(p.Out, "/"), "node_modules"):
		return fmt.Errorf("out %q: a build's copy links node_modules to the profile's own: give a folder outside node_modules", p.Out)
	}
	if _, err := profile.Fill(p.Build, p.Args, nil); err != nil {
		return fmt.Errorf("build: %w", err)
	}
	for _, g := range p.DefaultFor {
		if _, err := path.Match(g, ""); err != nil {
			return fmt.Errorf("defaultFor %q: %v", g, err)
		}
	}
	if given(p.Names) {
		var names map[string]string
		if err := json.Unmarshal(p.Names, &names); err != nil {
			return errors.New("names: give a JSON object of each hook's export name")
		}
		for _, hook := range slices.Sorted(maps.Keys(names)) {
			for _, n := range []string{hook, names[hook]} {
				if !exportName.MatchString(n) {
					return fmt.Errorf("names: %q is not an export name", n)
				}
			}
		}
	}
	return nil
}

// clean tells whether p is a relative path inside its folder written as
// its clean form: a build's files are named by their clean paths, so
// ./entry.js, dist/ or out/../out would name none.
func clean(p string) bool {
	return filepath.IsLocal(p) && path.Clean(p) == p
}

// given tells whether a JSON value is there and not null.
func given(v json.RawMessage) bool {
	return len(v) > 0 && string(v) != "null"
}

func isObject(v json.RawMessage) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(v, &object) == nil && object != nil
}

// Fingerprint identifies the snapshot: the lowercase hex SHA-256 of
// spiffa.json's text and each named file's path and text, in path order.
// Snapshot{} (no file) is "".
func (s Snapshot) Fingerprint() string {
	if s.File == "" {
		return ""
	}
	h := sha256.New()
	io.WriteString(h, FileName+"\x00"+s.File+"\x00")
	keys := make([]string, 0, len(s.Files))
	for k := range s.Files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		io.WriteString(h, k+"\x00"+s.Files[k]+"\x00")
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Settings are the snapshot's spiffa.json parsed; with no file, the
// defaults.
func (s Snapshot) Settings() (Settings, error) {
	if s.File == "" {
		return Settings{Assets: defaultAssets}, nil
	}
	return Parse([]byte(s.File))
}
