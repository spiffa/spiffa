package assetsfile

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
)

// ErrChangedUnderUs is a file that changed between each of Write's reads
// and its rename.
var ErrChangedUnderUs = errors.New("assets.json kept changing while Spiffa wrote it: nothing written")

// writeAttempts is how many times Write reads, edits and writes before it
// gives up.
const writeAttempts = 3

// testHookBeforeRename, when set, runs between Write's temporary file and
// its rename.
var testHookBeforeRename func()

// Write edits the file at path. It reads the file, gives it to edit, writes
// the result to a temporary file beside it, and renames that over the file
// only if the file still holds the bytes it read. Otherwise it starts again
// on the new bytes, and after writeAttempts gives ErrChangedUnderUs. A
// missing file or folder is an error. It gives the bytes written.
func Write(path string, edit func(current []byte) ([]byte, error)) ([]byte, error) {
	for range writeAttempts {
		current, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		next, err := edit(current)
		if err != nil {
			return nil, err
		}
		tmp, err := writeTemp(path, next, info.Mode().Perm())
		if err != nil {
			return nil, err
		}
		if testHookBeforeRename != nil {
			testHookBeforeRename()
		}
		now, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(now, current) {
			os.Remove(tmp)
			if err != nil {
				return nil, err
			}
			continue
		}
		if err := os.Rename(tmp, path); err != nil {
			os.Remove(tmp)
			return nil, err
		}
		return next, nil
	}
	return nil, ErrChangedUnderUs
}

// writeTemp writes data to a new .<name>.spiffa-<random> beside path.
func writeTemp(path string, data []byte, perm os.FileMode) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".spiffa-*")
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(perm)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// WriteNew creates the file at path with data. It refuses a file that
// exists.
func WriteNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}
