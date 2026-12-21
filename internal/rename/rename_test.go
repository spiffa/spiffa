package rename

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// A file another program has open for a moment is waited out on Windows,
// which replaces none that is open; one held on is not waited for for good.
// Elsewhere both renames go at once.
func TestPathWaitsForAFileInUse(t *testing.T) {
	dir := t.TempDir()
	old, new := filepath.Join(dir, "old"), filepath.Join(dir, "new")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(old, "1")
	write(new, "0")
	held, err := os.Open(new)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(150*time.Millisecond, func() { held.Close() })
	if err := Path(old, new, 10*time.Second); err != nil {
		t.Errorf("over a file in use for a moment: %v", err)
	}
	if data, _ := os.ReadFile(new); string(data) != "1" {
		t.Errorf("the file holds %q after the rename", data)
	}

	write(old, "2")
	heldOn, err := os.Open(new)
	if err != nil {
		t.Fatal(err)
	}
	defer heldOn.Close()
	started := time.Now()
	err = Path(old, new, 200*time.Millisecond)
	if runtime.GOOS != "windows" {
		if err != nil {
			t.Errorf("over an open file: %v", err)
		}
		return
	}
	if took := time.Since(started); !InUse(err) || took < 200*time.Millisecond || took > 5*time.Second {
		t.Errorf("over a file held on: %v after %s, want Windows to say it is in use after 200 ms", err, took)
	}
}

func TestPathTellsOtherErrorsAtOnce(t *testing.T) {
	started := time.Now()
	err := Path(filepath.Join(t.TempDir(), "gone"), filepath.Join(t.TempDir(), "x"), time.Minute)
	if !os.IsNotExist(err) || InUse(err) || time.Since(started) > 10*time.Second {
		t.Errorf("renaming what is not there: %v after %s", err, time.Since(started))
	}
}
