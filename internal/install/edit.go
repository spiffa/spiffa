package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"time"

	"github.com/spiffa/spiffa/internal/rename"
)

// A settings file belongs to the user and the client, who may write it at any
// moment. Spiffa reads it whole, changes its own part, and puts the result
// in place only where the file is still the one it read (settings.replace),
// so that what another program writes meanwhile is kept. Nothing can lock the
// file against such a program, so two cases are left. It reads the file in
// the microseconds in which Spiffa's stands in for one that changed, and
// writes that back. Or it keeps the file open, and writes into it more than
// openFor after Spiffa took it out of its place: no client is known to.

// writeWait is how long a settings file that looks half-written is waited
// for, and how long Spiffa tries to change one that another program keeps
// changing. A test shortens it.
var writeWait = 2 * time.Second

// staleWait is how long after a change Spiffa looks at a settings file again
// that another program is writing: one that had read the file before the
// change has written it back by then. A test shortens it.
var staleWait = 100 * time.Millisecond

const (
	// writePoll is how often such a file is read again.
	writePoll = 5 * time.Millisecond
	// busyFor is how long after a write a file counts as being written by a
	// program that may write it again.
	busyFor = time.Second
	// steadyFor is how long a file of which a part reads as a whole, as in
	// TOML, has to be as it is before it is taken for whole.
	steadyFor = 50 * time.Millisecond
	// openFor is how long a file that was taken out of its place is watched,
	// every openPoll, for what a client writes there that had just opened it:
	// opening a file to write it anew may wait for the disk.
	openFor  = 50 * time.Millisecond
	openPoll = 200 * time.Microsecond
	// syncedTries is how many times a file is on the disk before it goes in
	// place. One that another program keeps changing meanwhile goes in
	// place first after that, as it is sooner there.
	syncedTries = 3
)

// leave is why spiffa leaves a file as it is. It is said after the file's
// name.
type leave struct{ why string }

func (l leave) Error() string { return l.why }

// emptied is the leave of a settings file that is empty and had settings
// before: its client lost them, or is about to write them. Settings that
// spiffa writes into it now would be all there is. backup is the file that
// has them as they were before spiffa's first change, "" for none.
type emptied struct{ backup string }

func (e emptied) Error() string { return "it " + e.says() }
func (e emptied) Unwrap() error { return leave{e.Error()} }

func (e emptied) says() string {
	back := ""
	if e.backup != "" {
		back = " (" + e.backup + " has them as they were before Spiffa's first change)"
	}
	return "is empty, and had settings before. Put them back" + back + ", or delete the file"
}

// format is what tells a settings file that is whole from a half-written one.
type format struct {
	// whole tells whether data reads as a file of this format.
	whole func(data []byte) bool
	// parts tells that the start of a file may read as a whole one, so that
	// only time tells.
	parts bool
}

// settings is a settings file as spiffa read it.
type settings struct {
	// path is the file itself, where a link leads to it.
	path string
	data []byte
	// info is nil when there is no file.
	info fs.FileInfo
}

func (s settings) exists() bool { return s.info != nil }

// readSettings reads the settings file at path. One that is empty, or does
// not read as a whole file of its format, and was written a moment ago, is
// being written: it is read again until it is whole, for writeWait at most. A
// link that leads nowhere is a leave.
func readSettings(ctx context.Context, path string, f format) (settings, error) {
	if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		real, err := filepath.EvalSymlinks(path)
		if errors.Is(err, fs.ErrNotExist) {
			return settings{}, leave{"it is a link that leads nowhere"}
		}
		if err != nil {
			return settings{}, err
		}
		path = real
	}
	for start := time.Now(); ; {
		s, err := readOnce(path)
		if err != nil || !s.exists() {
			return s, err
		}
		age := time.Since(s.info.ModTime())
		halfWritten := (len(s.data) == 0 || !f.whole(s.data)) && age < writeWait || f.parts && age < steadyFor
		if !halfWritten || time.Since(start) >= writeWait {
			return s, nil
		}
		select {
		case <-ctx.Done():
			return settings{}, ctx.Err()
		case <-time.After(writePoll):
		}
	}
}

// settingsAt is readSettings of a file that spiffa may change: one that is
// empty and had settings before is a leave (emptied).
func (in *installer) settingsAt(path string, f format) (settings, error) {
	s, err := readSettings(in.ctx, path, f)
	if err != nil || !s.exists() || !blank(s.data) {
		return s, err
	}
	backup := path + ".spiffa-backup"
	if data, err := os.ReadFile(backup); err == nil && !blank(data) {
		return s, emptied{backup}
	}
	if slices.ContainsFunc(in.rec.Items, func(it Item) bool { return it.Path == path && it.Content != "" }) {
		return s, emptied{} // what spiffa wrote was in it
	}
	return s, nil
}

func readOnce(path string) (settings, error) {
	s := settings{path: path}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return s, err
	}
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(f); err != nil {
		return s, err
	}
	s.data, s.info = buf.Bytes(), info
	return s, nil
}

// replace puts data in the file's place at once, with its mode, or perm for a
// new file; nil removes it. It is false, and the file as another program
// left it, when that changed it since s was read. The file is compared just
// before, and again as it is taken out of its place: one that changed in
// between goes back at once. So does one that a client writes into out there
// (writtenInto), having opened it before. Where the system cannot swap two
// files in one step (rename.Exchange), the first comparison alone tells.
// synced has data on the disk before it is in place, rather than right after.
func (s settings) replace(data []byte, perm fs.FileMode, synced bool) (bool, error) {
	if s.exists() {
		perm = s.info.Mode().Perm()
	}
	if data == nil {
		return s.remove()
	}
	next, err := tempFile(s.path, data, perm, synced)
	if err != nil {
		return false, err
	}
	defer os.Remove(next)
	if s.exists() {
		keepGroup(next, s.info)
	}
	if !s.exists() {
		// a link fails where another program made the file meanwhile
		err := os.Link(next, s.path)
		if err == nil || errors.Is(err, fs.ErrExist) {
			return err == nil, nil
		}
		if now, err := readOnce(s.path); err != nil || now.exists() {
			return false, err
		}
		return true, rename.Path(next, s.path, writeWait)
	}
	if same, err := s.still(s.path); err != nil || !same {
		return false, err
	}
	meanwhile(looked)
	err = rename.Exchange(next, s.path)
	switch {
	case errors.Is(err, errors.ErrUnsupported), errors.Is(err, syscall.EINVAL):
		return true, rename.Path(next, s.path, writeWait)
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	}
	meanwhile(swapped)
	// next is what was in the file's place now
	same, err := s.still(next)
	out, place := s.data, data // what is in next, and in the file's place
	if err != nil || !same {
		if back := rename.Exchange(next, s.path); err != nil || back != nil {
			return false, errors.Join(err, back)
		}
		now, err := readOnce(s.path)
		if err != nil {
			return false, err
		}
		out, place = data, now.data
	}
	meanwhile(compared)
	late, err := writtenInto(next, out)
	if err != nil {
		return false, err
	}
	if late {
		// What the client wrote last stays. The files' times do not tell which
		// that is: one that is opened to be written anew has the time at which
		// the opening began.
		now, err := readOnce(s.path)
		if err != nil || !bytes.Equal(now.data, place) {
			return false, err
		}
		return false, rename.Exchange(next, s.path)
	}
	if !same {
		return false, nil
	}
	if !synced {
		if f, err := os.Open(s.path); err == nil {
			_ = f.Sync() // it is in place, and whole, either way
			f.Close()
		}
	}
	return true, nil
}

// step is a moment of replace and remove at which another program may write.
type step int

const (
	looked   step = iota // the file is the one that was read
	swapped              // it is out of its place, not compared yet
	compared             // it is compared, and back if it had changed
)

// otherProgram and afterWrite are a test's other program: it comes at a step,
// and right after edit put its own in place.
var (
	otherProgram func(step)
	afterWrite   func(path string)
)

func meanwhile(at step) {
	if otherProgram != nil {
		otherProgram(at)
	}
}

// remove removes the file, unless another program changed it since s was
// read.
func (s settings) remove() (bool, error) {
	if !s.exists() {
		return true, nil
	}
	if same, err := s.still(s.path); err != nil || !same {
		return false, err
	}
	aside, err := tempFile(s.path, nil, 0o600, false)
	if err != nil {
		return false, err
	}
	defer os.Remove(aside)
	meanwhile(looked)
	if err := rename.Path(s.path, aside, writeWait); err != nil {
		return false, err
	}
	meanwhile(swapped)
	same, err := s.still(aside)
	meanwhile(compared)
	if err == nil && same {
		var late bool
		if late, err = writtenInto(aside, s.data); err == nil && !late {
			return true, nil
		}
	}
	// back, unless another program made the file anew
	if back := os.Link(aside, s.path); back != nil && !errors.Is(back, fs.ErrExist) {
		err = errors.Join(err, back)
	}
	return false, err
}

// writtenInto tells whether a client writes into the file at path, which held
// was and is out of its place now: one that had opened it there goes on
// writing into it, and nobody would find that.
func writtenInto(path string, was []byte) (bool, error) {
	var seen fs.FileInfo
	for start := time.Now(); ; time.Sleep(openPoll) {
		over := time.Since(start) >= openFor
		info, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		if over || seen == nil || info.Size() != seen.Size() || !info.ModTime().Equal(seen.ModTime()) {
			now, err := readOnce(path)
			if err != nil || !bytes.Equal(now.data, was) {
				return err == nil, err
			}
			seen = info
		}
		if over {
			return false, nil
		}
	}
}

// still tells whether the file at path is the one s was read from, and holds
// the same. Another file, or another size or time, tells at once.
func (s settings) still(path string) (bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !os.SameFile(info, s.info) || info.Size() != s.info.Size() || !info.ModTime().Equal(s.info.ModTime()) {
		return false, nil
	}
	now, err := readOnce(path)
	return now.exists() && bytes.Equal(now.data, s.data), err
}

// edit changes the settings file at path, of which item is a part. change
// gets the file as it is and gives what it is to be, nil to remove it, and
// whether there is anything to write; it is asked again when another program
// changed the file meanwhile. done tells whether a file, nil for none, is as
// change is to leave it: a client that had read the file before, and wrote it
// back after, undoes the change, which is then made again. A read-only file,
// and a link that leads nowhere, are a leave. Before the first write the file
// as it was goes to a backup, once ever, and item is recorded as about to be
// written (begin) when it is being added. wrote tells that edit wrote at all.
func (in *installer) edit(item *Item, f format, perm fs.FileMode, add bool, change func(s settings) (data []byte, write bool), done func(data []byte) bool) (wrote bool, err error) {
	backup := item.Path + ".spiffa-backup"
	_, kept := os.Lstat(backup)
	for start, began, try := time.Now(), false, 1; ; try++ {
		s, err := in.settingsAt(item.Path, f)
		if err != nil {
			return wrote, err
		}
		if try == 1 {
			clearLeftovers(item.Path)
			clearLeftovers(s.path)
			clearLeftovers(in.path)
		}
		busy := wrote || s.exists() && time.Since(s.info.ModTime()) < busyFor
		data, write := change(s)
		if !write {
			return wrote, nil
		}
		if s.exists() && s.info.Mode().Perm()&0o200 == 0 {
			return wrote, leave{"it is read-only"}
		}
		if add {
			if kept == nil || s.exists() {
				item.Backup = backup
			}
			if !began {
				if err := in.begin(*item); err != nil {
					return wrote, err
				}
				began = true
			}
			if kept != nil && s.exists() && !wrote {
				if err := writeAtomic(backup, s.data, s.info.Mode().Perm()); err != nil {
					return wrote, err
				}
			}
			if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
				return wrote, err
			}
		}
		replaced, err := s.replace(data, perm, try <= syncedTries)
		if err != nil {
			return wrote, err
		}
		if replaced {
			wrote = true
			if afterWrite != nil {
				afterWrite(item.Path)
			}
			stays, err := in.stays(item.Path, f, done, busy || try > 1)
			if stays || err != nil {
				return wrote, err
			}
		}
		if err := in.ctx.Err(); err != nil {
			return wrote, err
		}
		if time.Since(start) > 5*writeWait {
			return wrote, fmt.Errorf("another program keeps changing %s", item.Path)
		}
	}
}

// stays tells whether the settings file at path is as done wants it, right
// after a write and, where another program writes it too, once more when that
// has had the time to write back what it had read before.
func (in *installer) stays(path string, f format, done func(data []byte) bool, busy bool) (bool, error) {
	look := func() (bool, error) {
		s, err := readSettings(in.ctx, path, f)
		return err == nil && done(s.data), err
	}
	if now, err := look(); !now || !busy {
		return now, err
	}
	select {
	case <-in.ctx.Done():
		return false, in.ctx.Err()
	case <-time.After(staleWait):
	}
	return look()
}

// leftover is in the names of the files that spiffa writes by, between the
// name of the file they are for, after a dot, and what makes them unique.
const leftover = ".spiffa-"

// clearLeftovers removes the files that spiffa was writing path or its
// backup by when it was killed: each is a whole copy, of the user's settings
// or of install.json. The lock that every install holds has none of them in
// use. Another file's, whose name may begin so too, stay: a number is the
// end of what tempFile makes.
func clearLeftovers(path string) {
	dir := filepath.Dir(path)
	ours := regexp.MustCompile(`^\.` + regexp.QuoteMeta(filepath.Base(path)) + `(\.spiffa-backup)?` + regexp.QuoteMeta(leftover) + `[0-9]+$`)
	entries, _ := os.ReadDir(dir) // a folder that is not there has none
	for _, e := range entries {
		if e.Type().IsRegular() && ours.MatchString(e.Name()) {
			_ = os.Remove(filepath.Join(dir, e.Name())) // the next edit tries again
		}
	}
}

// tempFile writes data to a new file beside path, with perm, and to the disk
// when synced, and is its name.
func tempFile(path string, data []byte, perm fs.FileMode, synced bool) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+leftover+"*")
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(perm)
	}
	if err == nil && synced {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("writing %s: %w", path, err)
	}
	return f.Name(), nil
}
