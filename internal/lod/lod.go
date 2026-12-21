// Package lod is a model version's LOD levels: whole files, or sets of
// nodes inside one file, which the viewer shows one at a time. It checks
// registered levels against the GLBs' JSON chunks, detects levels when none
// are registered, and says which nodes a shown level hides. It imports
// neither service nor store.
package lod

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/parts"
)

// maxLevels is the most levels a version has.
const maxLevels = 8

// keyPattern is what a level's key looks like: a model file role, model or
// lod:<name>, as store's role pattern spells them.
var keyPattern = regexp.MustCompile(`^(model|lod:[a-z0-9_-]+)$`)

// ValidKey tells whether key is a level's key: model or lod:<name>.
func ValidKey(key string) bool {
	return keyPattern.MatchString(key)
}

// A Level is one LOD level of a version.
type Level struct {
	// Key is model for the first level, lod:<name> for the others.
	Key string `json:"key,omitempty"`
	// Label is the level's name when it is not the key's (Name).
	Label string `json:"label,omitempty"`
	// File is the role of the version's .glb the level draws.
	File string `json:"file,omitempty"`
	// Nodes are patterns on File's node paths: a pattern matches a whole
	// path or its last segment, * a wildcard within a segment, and a match
	// takes the node's subtree. None: the whole file.
	Nodes []string `json:"nodes,omitempty"`
	// From is the distance in metres from which the level is drawn.
	From *float64 `json:"from,omitempty"`
	// Size is the share of the view's height the model fills below which
	// the level is drawn.
	Size *float64 `json:"size,omitempty"`
	// Paths are the node paths Nodes matched, subtrees included, in node
	// order (Check fills them).
	Paths []string `json:"paths,omitempty"`
}

// A Set is a version's levels and where they come from: registered,
// detected in a file's nodes (Detect), or one level per file (files).
type Set struct {
	Levels   []Level  `json:"levels"`
	Source   string   `json:"source"`
	Warnings []string `json:"warnings,omitempty"`
}

// A File is a .glb of the version, by its role, and its JSON chunk
// (parts.ReadGLBJSON).
type File struct {
	Role string
	JSON []byte
}

// Name is a level's display name: its label, else Model, Mid or Far by its
// key, else the name after lod:.
func Name(l Level) string {
	switch {
	case l.Label != "":
		return l.Label
	case l.Key == "model":
		return "Model"
	case l.Key == "lod:mid":
		return "Mid"
	case l.Key == "lod:far":
		return "Far"
	}
	name, _ := strings.CutPrefix(l.Key, "lod:")
	return name
}

// Check refuses levels a version cannot show, naming the first fault: more
// than 8, a first key other than model, a key that is not model or
// lod:<name>, a key twice, a file level (no Nodes) whose key is not its
// file's role, a file that is no .glb
// of files, a pattern that matches no node of its file, a level that shows
// no mesh, a from that does not rise or a size that does not fall level by
// level. It answers the levels with their Paths filled.
func Check(levels []Level, files []File) ([]Level, error) {
	switch {
	case len(levels) > maxLevels:
		return nil, fmt.Errorf("at most %d levels", maxLevels)
	case len(levels) == 0 || levels[0].Key != "model":
		return nil, errors.New("the first level's key is model")
	}
	seen := map[string]bool{}
	for _, l := range levels {
		switch {
		case !ValidKey(l.Key):
			return nil, fmt.Errorf("level %s: keys are model or lod:<name>", l.Key)
		case seen[l.Key]:
			return nil, fmt.Errorf("level keys must be unique: %s", l.Key)
		case len(l.Nodes) == 0 && l.Key != l.File:
			return nil, fmt.Errorf("level %s: a file level's key is its file's role", l.Key)
		}
		seen[l.Key] = true
	}
	glbs := map[string]glb{} // the files read, by role
	out := make([]Level, len(levels))
	var from, size *float64 // the last level's that has one
	for i, l := range levels {
		g, ok := glbs[l.File]
		if !ok {
			at := slices.IndexFunc(files, func(f File) bool { return f.Role == l.File })
			if at < 0 {
				return nil, fmt.Errorf("level %s: %s is no .glb of this version", l.Key, l.File)
			}
			var err error
			if g, err = read(files[at].JSON); err != nil {
				return nil, fmt.Errorf("level %s: %s: %w", l.Key, l.File, err)
			}
			glbs[l.File] = g
		}
		paths, err := g.match(l.Nodes)
		if err != nil {
			return nil, fmt.Errorf("level %s: %w of %s", l.Key, err, l.File)
		}
		switch {
		case !g.showsMesh(l.Nodes, paths):
			return nil, fmt.Errorf("level %s shows no mesh", l.Key)
		case l.From != nil && from != nil && *l.From <= *from:
			return nil, fmt.Errorf("level %s: from must rise level by level", l.Key)
		case l.Size != nil && size != nil && *l.Size >= *size:
			return nil, fmt.Errorf("level %s: size must fall level by level", l.Key)
		}
		if l.From != nil {
			from = l.From
		}
		if l.Size != nil {
			size = l.Size
		}
		l.Paths = paths
		out[i] = l
	}
	return out, nil
}

// Resolve is the version's levels: the registered ones, checked and their
// Paths filled, else the detected ones (Detect). Registered levels Check
// refuses, which their files took when they were registered, are answered
// as detected with Check's refusal among the warnings.
func Resolve(registered []Level, files []File) Set {
	if len(registered) == 0 {
		return Detect(files)
	}
	levels, err := Check(registered, files)
	if err != nil {
		set := Detect(files)
		set.Warnings = append([]string{err.Error()}, set.Warnings...)
		return set
	}
	return Set{Levels: levels, Source: "registered"}
}

// Hidden are the node paths of file, of its node paths paths, that are
// hidden while the level shown draws it: those the other levels of file
// show, less those shown shows. A level of file without nodes shows all of
// paths; a node no level names always shows. None are while shown draws
// another file.
func Hidden(set Set, shown string, file string, paths []string) []string {
	if !slices.ContainsFunc(set.Levels, func(l Level) bool { return l.Key == shown && l.File == file }) {
		return nil
	}
	var showing []string
	others := map[string]bool{}
	for _, l := range set.Levels {
		if l.File != file {
			continue
		}
		levelPaths := l.Paths
		if len(l.Nodes) == 0 {
			levelPaths = paths
		}
		if l.Key == shown {
			showing = levelPaths
			continue
		}
		for _, p := range levelPaths {
			others[p] = true
		}
	}
	var hidden []string
	for _, p := range paths {
		if others[p] && !slices.Contains(showing, p) {
			hidden = append(hidden, p)
		}
	}
	return hidden
}

// glb is what levels are read from of a GLB's JSON: each node's path
// ("" outside the default scene's tree), whether it has a mesh, its
// MSFT_lod levels and its name.
type glb struct {
	paths  []string
	meshes []bool
	lods   [][]int
	names  []string
}

// read reads a GLB's JSON chunk.
func read(raw []byte) (glb, error) {
	paths, err := parts.NodePathsOf(raw)
	if err != nil {
		return glb{}, err
	}
	var doc struct {
		Nodes []struct {
			Name       string `json:"name"`
			Mesh       *int   `json:"mesh"`
			Extensions struct {
				MSFTLod struct {
					IDs []int `json:"ids"`
				} `json:"MSFT_lod"`
			} `json:"extensions"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return glb{}, err
	}
	g := glb{paths: paths}
	for _, n := range doc.Nodes {
		g.meshes = append(g.meshes, n.Mesh != nil)
		g.lods = append(g.lods, n.Extensions.MSFTLod.IDs)
		g.names = append(g.names, n.Name)
	}
	return g, nil
}

// match are the node paths patterns match, subtrees included, in node
// order; a pattern that matches none is refused.
func (g glb) match(patterns []string) ([]string, error) {
	var matched []string
	for _, pattern := range patterns {
		re := compile(pattern)
		found := false
		for _, path := range g.paths {
			if path != "" && (re.MatchString(path) || re.MatchString(lastSegment(path))) {
				matched = append(matched, path)
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("pattern %s matches no node", pattern)
		}
	}
	var paths []string
	for _, path := range g.paths {
		if path != "" && slices.ContainsFunc(matched, func(m string) bool {
			return path == m || strings.HasPrefix(path, m+"/")
		}) {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

// compile is a pattern as a regular expression of a whole path or
// segment: * matches within a segment, all else is literal.
func compile(pattern string) *regexp.Regexp {
	parts := strings.Split(pattern, "*")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile("^" + strings.Join(parts, "[^/]*") + "$")
}

// showsMesh tells whether a level shows a mesh: one of paths, the paths
// its nodes matched, or with no nodes, one of the scene's.
func (g glb) showsMesh(nodes, paths []string) bool {
	for i, path := range g.paths {
		if path != "" && g.meshes[i] && (len(nodes) == 0 || slices.Contains(paths, path)) {
			return true
		}
	}
	return false
}
