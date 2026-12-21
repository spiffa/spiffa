// Package parts is a model's parts file, which Spiffa's Adjust moves, turns
// and sizes the parts by: its check against the model's node paths, which
// it reads from the GLB's JSON, and the Euler angles an Adjust records. It
// imports neither service nor store.
package parts

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
)

// A GLB's magic, "glTF", and its JSON chunk's type, "JSON".
const (
	glbMagic  = 0x46546C67
	jsonChunk = 0x4E4F534A
)

// maxJSONChunk is the most a GLB's JSON chunk may hold for its node paths
// to be read: a model's nodes, meshes and accessors take a few megabytes,
// and a length past it is read as a file that is no GLB, not into memory.
const maxJSONChunk = 64 << 20

// maxPathBytes is the most a GLB's node paths may add up to: each path
// repeats its parents', so a deep chain of long names in a JSON chunk of a
// few megabytes would take gigabytes; a model's paths take far less.
const maxPathBytes = 64 << 20

// ErrNotGLB is the error of a file whose node paths cannot be read because
// of what it holds (it is not a GLB Spiffa reads), as against one that cannot
// be read at all, whose error is the read's.
var ErrNotGLB = errors.New("not a GLB")

// GLBNodePaths are the node paths of the GLB at path (ReadGLBNodePaths).
func GLBNodePaths(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadGLBNodePaths(f)
}

// ReadGLBNodePaths are the node paths of the GLB r reads, in node order,
// read from its 12-byte header and its JSON chunk only: it never reads the
// binary chunk, so a 256 MB GLB costs its JSON. The rule is derive/stats.mjs's,
// the one source: only the nodes of the default scene's tree have paths (the
// glTF's scene, else scene 0; none when it has no scene), the names from the
// scene's root node down to the node joined by "/"; a segment is the node's
// raw name, or <name>#<node index> when the name is empty or a sibling has
// the same name. The scene's root nodes are siblings of each other; a node
// in no scene, or only in another, has no path and is never a sibling.
//
// A file that is no GLB Spiffa reads, one cut short included, is an
// ErrNotGLB that says why; one whose JSON chunk is over 64 MB
// (maxJSONChunk) is one too. A failed read is the read's own error.
func ReadGLBNodePaths(r io.Reader) ([]string, error) {
	raw, err := ReadGLBJSON(r)
	if err != nil {
		return nil, err
	}
	byNode, err := NodePathsOf(raw)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, path := range byNode {
		if path != "" {
			out = append(out, path)
		}
	}
	return out, nil
}

// NodePathsOf are the node paths of a glTF's JSON, such as a GLB's JSON
// chunk (ReadGLBJSON), by ReadGLBNodePaths' rule, indexed by node: a node
// outside the default scene's tree has "", which no path is. JSON that is
// no glTF Spiffa reads is an ErrNotGLB that says why.
func NodePathsOf(raw []byte) ([]string, error) {
	var doc gltf
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, notGLB(fmt.Sprintf("its JSON: %v", err))
	}
	return doc.nodePaths()
}

// ReadGLBJSON is the JSON chunk of the GLB r reads, read from its 12-byte
// header and that chunk only: it never reads the binary chunk. A file that
// is no GLB Spiffa reads, one cut short or with a JSON chunk over 64 MB
// (maxJSONChunk) included, is an ErrNotGLB that says why; a failed read is
// the read's own error. The chunk is returned as it is, not checked as
// JSON.
func ReadGLBJSON(r io.Reader) ([]byte, error) {
	// the file's length goes unread: the JSON chunk's own length bounds it
	var head struct{ Magic, Version, _, ChunkLength, ChunkType uint32 }
	if err := binary.Read(r, binary.LittleEndian, &head); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, notGLB("it has no GLB header")
		}
		return nil, err
	}
	switch {
	case head.Magic != glbMagic:
		return nil, notGLB("it does not start with glTF")
	case head.Version != 2:
		return nil, notGLB(fmt.Sprintf("version %d; Spiffa reads version 2", head.Version))
	case head.ChunkType != jsonChunk:
		return nil, notGLB("its first chunk is not JSON")
	case head.ChunkLength > maxJSONChunk:
		return nil, notGLB(fmt.Sprintf("its JSON chunk says it holds %d bytes; Spiffa reads at most %d MB", head.ChunkLength, maxJSONChunk>>20))
	}
	// read as it comes, so a length the file does not hold takes no memory
	raw, err := io.ReadAll(io.LimitReader(r, int64(head.ChunkLength)))
	if err != nil {
		return nil, err
	}
	if len(raw) < int(head.ChunkLength) {
		return nil, notGLB("its JSON chunk is cut short")
	}
	return raw, nil
}

// notGLB is the ErrNotGLB of a file that is no GLB Spiffa reads, saying why.
func notGLB(why string) error {
	return fmt.Errorf("%w: %s", ErrNotGLB, why)
}

// gltf is what the node paths are read from of a glTF's JSON.
type gltf struct {
	Scene  *int `json:"scene"`
	Scenes []struct {
		Nodes []int `json:"nodes"`
	} `json:"scenes"`
	Nodes []struct {
		Name     string `json:"name"`
		Children []int  `json:"children"`
	} `json:"nodes"`
}

// nodePaths are the paths of the nodes of the default scene's tree, by
// node index; a node outside it has "".
func (g gltf) nodePaths() ([]string, error) {
	paths := make([]string, len(g.Nodes))
	total := 0
	var visit func(siblings []int, prefix string) error
	visit = func(siblings []int, prefix string) error {
		named := map[string]int{}
		for _, i := range siblings {
			if i < 0 || i >= len(g.Nodes) {
				return notGLB(fmt.Sprintf("its scene lists node %d, which it does not have", i))
			}
			named[g.Nodes[i].Name]++
		}
		for _, i := range siblings {
			if paths[i] != "" {
				return notGLB(fmt.Sprintf("node %d is in its scene twice", i))
			}
			name := g.Nodes[i].Name
			path := prefix + name
			if name == "" || named[name] > 1 {
				path += "#" + strconv.Itoa(i)
			}
			if total += len(path); total > maxPathBytes {
				return notGLB(fmt.Sprintf("its node paths add up to over %d MB", maxPathBytes>>20))
			}
			paths[i] = path
			if err := visit(g.Nodes[i].Children, path+"/"); err != nil {
				return err
			}
		}
		return nil
	}
	scene := 0
	if g.Scene != nil {
		scene = *g.Scene
	}
	switch {
	case g.Scene == nil && len(g.Scenes) == 0:
		return paths, nil
	case scene < 0 || scene >= len(g.Scenes):
		return nil, notGLB(fmt.Sprintf("its scene %d is not in it", scene))
	}
	if err := visit(g.Scenes[scene].Nodes, ""); err != nil {
		return nil, err
	}
	return paths, nil
}
