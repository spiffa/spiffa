package parts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// file is a parts file (role parts), which the publisher writes:
// {"spiffaParts": 1, "mirrorX": true, "parts": [{"name": "shoe_L", "nodes":
// ["shoe_L"], "pivot": [x, y, z], "axes": "pca", "mirror": "shoe_R"}]}.
type file struct {
	SpiffaParts int  `json:"spiffaParts"`
	MirrorX     bool `json:"mirrorX"`
	Parts       []struct {
		Name string `json:"name"`
		// Nodes are the model's nodes the part moves: node paths, or names.
		Nodes []string `json:"nodes"`
		// Pivot is the point the part turns and sizes about, in glTF's axes.
		Pivot []float64 `json:"pivot"`
		// Axes are the axes it turns about: its own principal axes (pca) or
		// the body's.
		Axes string `json:"axes"`
		// Mirror is the part that mirrors its changes, if any.
		Mirror string `json:"mirror"`
	} `json:"parts"`
}

// Check refuses a parts file unless it is one Adjust reads: version 1
// (spiffaParts), no field it does not know, and at least one part, each with
// a name no other part has, its nodes, a pivot of 3 numbers, axes pca or
// body, and a mirror, when it has one, naming another part whose mirror it
// is in turn; and each node is one of nodePaths, the model's
// (GLBNodePaths), or a name (no "/") that is the last segment of exactly
// one of them (Resolve), listed once and by one part only. The error names
// the part, and the node a part names that the model lacks.
func Check(raw []byte, nodePaths []string) error {
	f, err := decode(raw)
	if err != nil {
		return err
	}
	switch {
	case f.SpiffaParts != 1:
		return errors.New("spiffaParts: give 1, the parts file's version")
	case len(f.Parts) == 0:
		return errors.New("parts: give at least one part")
	}
	mirrors := map[string]string{} // each part's mirror, by the part's name
	for i, p := range f.Parts {
		switch {
		case p.Name == "":
			return fmt.Errorf("part %d: give its name", i+1)
		case hasKey(mirrors, p.Name):
			return fmt.Errorf("part %s: another part has that name", p.Name)
		}
		mirrors[p.Name] = p.Mirror
	}
	owners := map[string]string{} // the part each node is in, by its path
	for _, p := range f.Parts {
		switch {
		case len(p.Nodes) == 0:
			return fmt.Errorf("part %s: give its nodes", p.Name)
		case slices.Contains(p.Nodes, ""):
			return fmt.Errorf("part %s: nodes: give each node's path or name", p.Name)
		case len(p.Pivot) != 3:
			return fmt.Errorf("part %s: pivot: give 3 numbers", p.Name)
		case p.Axes != "pca" && p.Axes != "body":
			return fmt.Errorf("part %s: axes: give pca or body", p.Name)
		case p.Mirror == p.Name:
			return fmt.Errorf("part %s: mirror: give another part", p.Name)
		case p.Mirror != "" && !hasKey(mirrors, p.Mirror):
			return fmt.Errorf("part %s: mirror: no part is named %s", p.Name, p.Mirror)
		case p.Mirror != "" && mirrors[p.Mirror] != p.Name:
			return fmt.Errorf("part %s: mirror: part %s's mirror is not %s; a pair names each other", p.Name, p.Mirror, p.Name)
		}
		for _, node := range p.Nodes {
			path, err := Resolve(node, nodePaths)
			if err != nil {
				return fmt.Errorf("part %s, node %s: %w", p.Name, node, err)
			}
			switch owner, owned := owners[path]; {
			case owned && owner == p.Name:
				return fmt.Errorf("part %s, node %s: the part lists that node twice", p.Name, node)
			case owned:
				return fmt.Errorf("part %s, node %s: part %s has that node; a node is in one part", p.Name, node, owner)
			}
			owners[path] = p.Name
		}
	}
	return nil
}

// Nodes are the nodes of each part of a parts file Check took, by the
// part's name, as the file lists them: node paths, or names Resolve finds
// among the model's node paths.
func Nodes(raw []byte) (map[string][]string, error) {
	f, err := decode(raw)
	if err != nil {
		return nil, err
	}
	nodes := make(map[string][]string, len(f.Parts))
	for _, p := range f.Parts {
		nodes[p.Name] = p.Nodes
	}
	return nodes, nil
}

// decode reads a parts file, refusing one that is not a JSON object or has
// a field the parts file does not know.
func decode(raw []byte) (file, error) {
	var object map[string]json.RawMessage
	switch {
	case !json.Valid(raw):
		return file{}, errors.New("the parts file is not JSON")
	case json.Unmarshal(raw, &object) != nil || object == nil:
		return file{}, errors.New("the parts file is not an object")
	}
	var f file
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		if te, ok := errors.AsType[*json.UnmarshalTypeError](err); ok && te.Field != "" {
			return file{}, fmt.Errorf("%s is the wrong type of value", te.Field)
		}
		return file{}, errors.New(strings.TrimPrefix(err.Error(), "json: "))
	}
	return f, nil
}

// hasKey tells whether m has key.
func hasKey(m map[string]string, key string) bool {
	_, ok := m[key]
	return ok
}

// Resolve is the node path node names among paths, a model's node paths
// (GLBNodePaths) or some of them: node itself when it is one of paths, else
// the one path whose last segment is node, a name (no "/"). A name that is
// the last segment of several, or that siblings share (<name>#<index>), is
// refused with their paths; one that is none's, as a node the model lacks.
func Resolve(node string, paths []string) (string, error) {
	if slices.Contains(paths, node) {
		return node, nil
	}
	var named, shared []string
	if !strings.Contains(node, "/") {
		for _, path := range paths {
			last := path[strings.LastIndex(path, "/")+1:]
			index, found := strings.CutPrefix(last, node+"#")
			switch {
			case last == node:
				named = append(named, path)
			case found && index != "" && strings.Trim(index, "0123456789") == "":
				shared = append(shared, path)
			}
		}
	}
	switch {
	case len(named) == 1:
		return named[0], nil
	case len(named) == 0:
		named = shared
	}
	if len(named) > 1 {
		return "", fmt.Errorf("%d nodes of the model have that name; give its path: %s", len(named), strings.Join(named, ", "))
	}
	return "", errors.New("the model has no node of that path or name")
}
