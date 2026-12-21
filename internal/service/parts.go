package service

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/parts"
	"github.com/spiffa/spiffa/internal/store"
)

// maxPartsFile is the most a parts file holds: its parts by name, nodes and
// pivot take a few kilobytes.
const maxPartsFile = 1 << 20

// checkedParts is what checkParts read: the index among the version's
// files of the model its parts files were checked against, and the
// model's node paths (-1 and none when the version has no parts file), and
// the bytes checked of each parts file, by its index.
type checkedParts struct {
	model int
	nodes []string
	raw   map[int][]byte
}

// checkParts refuses a version's parts files (role parts) unless
// parts.Check takes each against the node paths of the version's model, its
// first .glb of role model, which the viewer shows. in are the files as the
// publish names them, out as checkFiles returns them, with their names. It
// reads the files where they are, by path or by hash, before any is stored,
// and returns what it read: a publish stores the parts files' bytes it
// checked, and checks the model it stored again (sameModel). A model that
// is no GLB Spiffa reads is the caller's 400; one that cannot be read, such
// as a disk that fails, is the read's error.
func (s *Service) checkParts(in []FileInput, out []store.File, allowed folders) (checkedParts, error) {
	checked := checkedParts{model: -1, raw: map[int][]byte{}}
	model := slices.IndexFunc(out, func(f store.File) bool { return f.Role == "model" && derive.IsModel(f) })
	for i, f := range out {
		if f.Role != "parts" {
			continue
		}
		if model < 0 {
			return checkedParts{}, invalidf("file %d: a parts file names nodes of the version's model: publish it with the model, a .glb of role model", i+1)
		}
		if checked.model < 0 {
			nodes, err := s.nodePaths(in[model], model, allowed)
			if err != nil {
				return checkedParts{}, err
			}
			checked.model, checked.nodes = model, nodes
		}
		raw, err := s.readInput(in[i], maxPartsFile, allowed)
		switch {
		case err != nil:
			return checkedParts{}, err
		case len(raw) > maxPartsFile:
			return checkedParts{}, invalidf("file %d: a parts file holds at most %d MB", i+1, maxPartsFile>>20)
		}
		if err := parts.Check(raw, checked.nodes); err != nil {
			return checkedParts{}, invalidf("file %d: %v", i+1, err)
		}
		checked.raw[i] = raw
	}
	return checked, nil
}

// nodePaths are the node paths of the model f, file i of a publish
// (parts.ReadGLBNodePaths), read where it is: by path from the allowed
// folders.
func (s *Service) nodePaths(f FileInput, i int, allowed folders) ([]string, error) {
	glb, err := s.openInput(f, allowed)
	if err != nil {
		return nil, err
	}
	nodes, err := parts.ReadGLBNodePaths(glb)
	glb.Close()
	switch {
	case errors.Is(err, parts.ErrNotGLB):
		return nil, invalidf("file %d: the parts file is checked against this model's nodes: %v", i+1, err)
	case err != nil:
		return nil, fmt.Errorf("reading the node paths of file %d: %w", i+1, err)
	}
	return nodes, nil
}

// sameModel refuses a model read by path whose node paths, read again from
// the file stored, are not those its parts files were checked against: it
// changed between the check and its store. Its blob, recorded nowhere,
// waits for a collection.
func (s *Service) sameModel(checked checkedParts, sources []fileSource) error {
	if checked.model < 0 || sources[checked.model].path == "" {
		return nil
	}
	nodes, err := s.nodePaths(FileInput{Hash: sources[checked.model].hash}, checked.model, folders{})
	if err == nil && !slices.Equal(nodes, checked.nodes) || errors.Is(err, store.ErrInvalid) {
		return invalidf("file %d changed after its parts file was checked against it: publish again", checked.model+1)
	}
	return err
}

// readInput is the bytes of a file a publish names, read where it is
// (openInput), up to one byte past most, so that a caller sees one over
// its bound.
func (s *Service) readInput(f FileInput, most int, allowed folders) ([]byte, error) {
	file, err := s.openInput(f, allowed)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, int64(most)+1))
}

// openInput opens a file a publish names: one stored before, by its hash,
// or a local one by its path, from the allowed folders as ingestPath
// reads it, with its refusals.
func (s *Service) openInput(f FileInput, allowed folders) (*os.File, error) {
	if f.Hash != "" {
		return s.fs.Open(f.Hash)
	}
	if err := allowed.spared(f.Path); err != nil {
		return nil, err
	}
	file, err := s.fs.OpenInRoots(f.Path, allowed.allowed)
	return file, allowed.refusal(err)
}
