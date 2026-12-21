package lod

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// numbered is a node path's last segment X_LOD<n>.
var numbered = regexp.MustCompile(`^(.*)_LOD(\d+)$`)

// Detect is a version's levels when none are registered: a file's nodes
// split into levels by the first of these rules that finds a group, a file
// split at most once, and only the first file that splits does:
//
//   - MSFT_lod: a node of the default scene with the extension is in model,
//     its i-th level's node in lod:<i> (a level node outside the scene is
//     not drawn, and named in a warning);
//   - X_LOD0, X_LOD1 … (a group needs X_LOD0 and X_LOD1): model, lod:1 …;
//   - X, X_mid, X_far (a group needs X and one of the others): model,
//     lod:mid, lod:far.
//
// Groups compare the last segments of all the file's node paths. A split
// one of whose keys is the role of another file is skipped, with a
// warning. The other files are levels of their own, after the split's
// (source detected); with no split, each file is one (source files).
// Detected levels have no from or size. A file whose JSON cannot be read
// does not split.
func Detect(files []File) Set {
	var warnings []string
	for _, f := range files {
		g, err := read(f.JSON)
		if err != nil {
			continue
		}
		levels, warned := g.split(f.Role)
		warnings = append(warnings, warned...)
		if levels == nil {
			continue
		}
		if key := fileKey(levels, files, f.Role); key != "" {
			warnings = append(warnings, fmt.Sprintf("detected levels in %s skipped: %s is a file of this version", f.Role, key))
			continue
		}
		for _, other := range files {
			if other.Role != f.Role {
				levels = append(levels, Level{Key: other.Role, File: other.Role})
			}
		}
		return Set{Levels: levels, Source: "detected", Warnings: warnings}
	}
	levels := []Level{}
	for _, f := range files {
		levels = append(levels, Level{Key: f.Role, File: f.Role})
	}
	return Set{Levels: levels, Source: "files", Warnings: warnings}
}

// fileKey is the first key of levels, split from the file of role, that is
// the role of another of files; "" when none is.
func fileKey(levels []Level, files []File, role string) string {
	for _, l := range levels {
		if l.Key != role && slices.ContainsFunc(files, func(f File) bool { return f.Role == l.Key }) {
			return l.Key
		}
	}
	return ""
}

// split are the levels of the file of role by the first rule that finds a
// group, Paths filled; nil when none does. The warnings name MSFT_lod
// levels outside the scene.
func (g glb) split(role string) ([]Level, []string) {
	groups, warnings := g.msftLod()
	if groups == nil {
		groups = g.numbered()
	}
	if groups == nil {
		groups = g.named()
	}
	var levels []Level
	for _, group := range groups {
		paths, _ := g.match(group.nodes) // the nodes are paths of g
		levels = append(levels, Level{Key: group.key, File: role, Nodes: group.nodes, Paths: paths})
	}
	return levels, warnings
}

// A group is a detected level's key and the node paths it shows.
type group struct {
	key   string
	nodes []string
}

// msftLod are the groups of the MSFT_lod extension on the scene's nodes:
// model, then lod:<i> for each node's i-th level; nil unless a level
// besides model has a node in the scene.
func (g glb) msftLod() ([]group, []string) {
	var groups []group
	var warnings []string
	add := func(level int, path string) {
		for len(groups) <= level {
			key := "model"
			if len(groups) > 0 {
				key = "lod:" + strconv.Itoa(len(groups))
			}
			groups = append(groups, group{key: key})
		}
		groups[level].nodes = append(groups[level].nodes, path)
	}
	for i, path := range g.paths {
		if path == "" || len(g.lods[i]) == 0 {
			continue
		}
		add(0, path)
		for level, id := range g.lods[i] {
			switch {
			case id < 0 || id >= len(g.paths):
			case g.paths[id] == "":
				warnings = append(warnings, "MSFT_lod levels outside the scene are not drawn: "+g.nodeName(id))
			default:
				add(level+1, g.paths[id])
			}
		}
	}
	groups = slices.DeleteFunc(groups, func(gr group) bool { return len(gr.nodes) == 0 })
	if len(groups) < 2 {
		return nil, warnings
	}
	return groups, warnings
}

// nodeName is node i's name, or #<i> when it has none.
func (g glb) nodeName(i int) string {
	if g.names[i] == "" {
		return "#" + strconv.Itoa(i)
	}
	return g.names[i]
}

// numbered are the groups of X_LOD<n> nodes whose X has an X_LOD0 and an
// X_LOD1: model for n 0, lod:<n> for the others; nil when no X has.
func (g glb) numbered() []group {
	type node struct {
		path, base string
		n          int
	}
	var nodes []node
	has := map[string]map[int]bool{} // each X's numbers
	for _, path := range g.paths {
		if path == "" {
			continue
		}
		m := numbered.FindStringSubmatch(lastSegment(path))
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[2])
		if err != nil {
			continue
		}
		nodes = append(nodes, node{path, m[1], n})
		if has[m[1]] == nil {
			has[m[1]] = map[int]bool{}
		}
		has[m[1]][n] = true
	}
	byN := map[int][]string{}
	for _, nd := range nodes {
		if has[nd.base][0] && has[nd.base][1] {
			byN[nd.n] = append(byN[nd.n], nd.path)
		}
	}
	if len(byN) == 0 {
		return nil
	}
	var groups []group
	for _, n := range slices.Sorted(maps.Keys(byN)) {
		key := "lod:" + strconv.Itoa(n)
		if n == 0 {
			key = "model"
		}
		groups = append(groups, group{key, byN[n]})
	}
	return groups
}

// named are the groups of X, X_mid and X_far nodes whose X has an X and
// an X_mid or X_far: model, lod:mid and lod:far; nil when no X has.
func (g glb) named() []group {
	segments := map[string]bool{}
	for _, path := range g.paths {
		if path != "" {
			segments[lastSegment(path)] = true
		}
	}
	paired := func(x string) bool { return segments[x] && (segments[x+"_mid"] || segments[x+"_far"]) }
	groups := []group{{key: "model"}, {key: "lod:mid"}, {key: "lod:far"}}
	for _, path := range g.paths {
		if path == "" {
			continue
		}
		segment := lastSegment(path)
		if paired(segment) {
			groups[0].nodes = append(groups[0].nodes, path)
		}
		for i, suffix := range []string{"_mid", "_far"} {
			if x, ok := strings.CutSuffix(segment, suffix); ok && paired(x) {
				groups[i+1].nodes = append(groups[i+1].nodes, path)
			}
		}
	}
	if len(groups[0].nodes) == 0 {
		return nil
	}
	return slices.DeleteFunc(groups, func(gr group) bool { return len(gr.nodes) == 0 })
}

// lastSegment is a node path's last segment.
func lastSegment(path string) string {
	return path[strings.LastIndex(path, "/")+1:]
}
