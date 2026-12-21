package files

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/spiffa/spiffa/internal/rename"
)

// A long absolute path takes the \\?\ form os gives one, a share's the
// \\?\UNC\ form; a short or relative one, or one in that form, stays.
func TestExtendedLiftsMaxPath(t *testing.T) {
	long := strings.Repeat(`\folder`, 40)
	for path, want := range map[string]string{
		`C:\x\out.json`:              `C:\x\out.json`,
		`C:` + long + `\..\out.json`: `\\?\C:` + long[:len(long)-len(`\folder`)] + `\out.json`,
		`C:/x` + long:                `\\?\C:\x` + long,
		`\\server\share` + long:      `\\?\UNC\server\share` + long,
		`\\?\C:` + long:              `\\?\C:` + long,
		`out` + long:                 `out` + long,
	} {
		if got := extended(path); got != want {
			t.Errorf("extended(%q) = %q, want %q", path, got, want)
		}
	}
}

// A blob that another program has open without sharing its removal stays as it
// is when a collection cannot remove it: read-only, so that nothing changes
// its bytes. Once it is let go, it is removed.
func TestRemoveKeepsABlobInUseReadOnly(t *testing.T) {
	f, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	blob, err := f.IngestReader(t.Context(), bytes.NewReader([]byte("a blob")), "a.txt", 100)
	if err != nil {
		t.Fatal(err)
	}
	path := f.Path(blob.Hash)
	readOnly := func() bool {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()&0o200 == 0
	}
	if !readOnly() {
		t.Fatal("a stored blob may be written to")
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = f.Remove(blob.Hash)
	if !rename.InUse(err) {
		t.Errorf("removing a blob in use: %v, want that it is in use", err)
	}
	if !readOnly() {
		t.Error("the blob that could not be removed is no longer read-only")
	}
	if err := windows.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	if err := f.Remove(blob.Hash); err != nil {
		t.Errorf("removing it once it is let go: %v", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("after that it is there: %v", err)
	}
}

// keepCaseApart has the empty folder dir take names that differ in their case
// alone for two, as a folder that WSL made may.
func keepCaseApart(t *testing.T, dir string) {
	t.Helper()
	h, err := createFile(dir, windows.FILE_WRITE_ATTRIBUTES, windows.FILE_FLAG_BACKUP_SEMANTICS)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	const fileCaseSensitiveInfo = 23
	flags := uint32(1) // FILE_CS_FLAG_CASE_SENSITIVE_DIR
	if err := windows.SetFileInformationByHandle(h, fileCaseSensitiveInfo, (*byte)(unsafe.Pointer(&flags)), uint32(unsafe.Sizeof(flags))); err != nil {
		t.Skipf("this Windows makes no case-sensitive folder here: %v", err)
	}
}

// Proj and proj in a folder that keeps case apart are two: with one allowed,
// the other's files are not read, nor the first's in their place. In any
// other folder a name in another case is the same folder, as Windows has it.
func TestRootsKeepCaseApartWhereWindowsDoes(t *testing.T) {
	write := func(path, text string) string {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
		return path
	}
	usual := t.TempDir()
	write(filepath.Join(usual, "Proj", "a.txt"), "usual")
	for _, root := range []string{filepath.Join(usual, "Proj"), filepath.Join(strings.ToUpper(usual), "proj")} {
		path := filepath.Join(usual, "PROJ", "A.TXT")
		file, err := OpenInRoots(path, []string{root})
		if err != nil {
			t.Errorf("%s with %s allowed: %v", path, root, err)
			continue
		}
		file.Close()
		if !InRoots(filepath.Dir(path), []string{root}) {
			t.Errorf("%s is not in %s", filepath.Dir(path), root)
		}
	}

	apart := t.TempDir()
	keepCaseApart(t, apart)
	allowed := write(filepath.Join(apart, "proj", "a.txt"), "allowed")
	other := write(filepath.Join(apart, "Proj", "a.txt"), "not allowed")
	roots := []string{filepath.Dir(allowed)}
	if file, err := OpenInRoots(other, roots); !errors.Is(err, ErrOutsideRoots) {
		var said []byte
		if err == nil {
			said, _ = os.ReadFile(file.Name())
			file.Close()
		}
		t.Errorf("%s with %s allowed: %v, %q; want it refused", other, roots[0], err, said)
	}
	if InRoots(filepath.Dir(other), roots) {
		t.Errorf("%s is in %s", filepath.Dir(other), roots[0])
	}
	file, err := OpenInRoots(allowed, roots)
	if err != nil {
		t.Fatalf("%s: %v", allowed, err)
	}
	file.Close()
}
