package files

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

// upload writes the files of upload id in dir, each with data, last
// changed age ago, and returns their paths.
func upload(t *testing.T, dir, id string, age time.Duration, data map[string]string) []string {
	t.Helper()
	then := time.Now().Add(-age)
	var paths []string
	for suffix, content := range data {
		path := filepath.Join(dir, id+suffix)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, then, then); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return paths
}

// uploadsIn is an uploads folder of a new home, and its file store.
func uploadsIn(t *testing.T) (*Files, string) {
	t.Helper()
	home := t.TempDir()
	f, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	dir := UploadsDir(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return f, dir
}

// names are the names in dir.
func names(t *testing.T, dir string) []string {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range list {
		out = append(out, e.Name())
	}
	return out
}

// deadPid is the process id of a process that has ended.
func deadPid(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$") // this test binary, with no test
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// An upload whose lock a live process holds is kept however old it is,
// and so it is by a dry run; one whose lock a dead process left is taken
// over and removed, and no lock file is left behind.
func TestSweepUploadsByTheirLock(t *testing.T) {
	f, dir := uploadsIn(t)
	day := 25 * time.Hour
	held := upload(t, dir, "held", day, map[string]string{"": "part", ".info": "{}", ".lock": strconv.Itoa(os.Getpid()) + "\n"})
	upload(t, dir, "dead", day, map[string]string{"": "part", ".info": "{}", ".lock": strconv.Itoa(deadPid(t)) + "\n"})

	if n, err := f.SweepUploads(t.Context(), time.Now(), 24*time.Hour, true); err != nil || n != 1 {
		t.Errorf("the dry run counted %d, %v; want 1, the dead process's", n, err)
	}
	if got := names(t, dir); len(got) != 6 {
		t.Errorf("the dry run left %v, want all 6 files", got)
	}
	if n, err := f.SweepUploads(t.Context(), time.Now(), 24*time.Hour, false); err != nil || n != 1 {
		t.Errorf("the sweep removed %d, %v; want 1, the dead process's", n, err)
	}
	got := names(t, dir)
	slices.Sort(got)
	if want := []string{"held", "held.info", "held.lock"}; !slices.Equal(got, want) {
		t.Errorf("the sweep left %v, want %v", got, want)
	}
	for _, path := range held {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
}

// A lock or a stop file alone, and a record of an upload whose bytes are
// gone, are removed once older than the age; the newest file of an upload
// keeps all of it; a name that is not an upload's is left.
func TestSweepUploadsOddGroups(t *testing.T) {
	f, dir := uploadsIn(t)
	day := 25 * time.Hour
	upload(t, dir, "lock", day, map[string]string{".lock": strconv.Itoa(deadPid(t)) + "\n"})
	upload(t, dir, "stop", day, map[string]string{".stop": ""})
	upload(t, dir, "info", day, map[string]string{".info": "{}"})
	upload(t, dir, "fresh", day, map[string]string{"": "part"})
	upload(t, dir, "fresh", time.Hour, map[string]string{".info": "{}"})
	upload(t, dir, "notes", day, map[string]string{".txt": "not an upload"})

	if n, err := f.SweepUploads(t.Context(), time.Now(), 24*time.Hour, false); err != nil || n != 3 {
		t.Errorf("the sweep removed %d, %v; want 3", n, err)
	}
	got := names(t, dir)
	slices.Sort(got)
	if want := []string{"fresh", "fresh.info", "notes.txt"}; !slices.Equal(got, want) {
		t.Errorf("the sweep left %v, want %v", got, want)
	}
}

// A home without an uploads folder has nothing to sweep.
func TestSweepUploadsWithoutTheFolder(t *testing.T) {
	home := t.TempDir()
	f, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := f.SweepUploads(t.Context(), time.Now(), 24*time.Hour, false); err != nil || n != 0 {
		t.Errorf("the sweep removed %d, %v; want 0", n, err)
	}
	if _, err := os.Stat(UploadsDir(home)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the sweep made %s: %v", UploadsDir(home), err)
	}
}
