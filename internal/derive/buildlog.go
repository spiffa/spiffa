package derive

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// The parts of a build command's output its log keeps (outputLog): the
// first logHead bytes and the last logTail.
const (
	logHead = 1 << 20
	logTail = 1 << 20
)

// outputLog writes a build command's output into the build's log as it
// comes, and keeps of it the first logHead bytes and the last logTail,
// with a line between them that says how many it left out: "… N bytes
// left out …". What comes after the head it lets grow to twice logTail,
// then drops all but its last logTail, so that neither the disk nor the
// memory ever holds the whole output, and the log of a build the server
// went away in the middle of ends with what the command said last. Close
// writes the line. Exec calls Write one call at a time.
type outputLog struct {
	f *os.File
	// start is where the output starts in f, end where f ends; left is
	// how many bytes of the output were dropped, err the first write that
	// failed.
	start, end, left int64
	err              error
}

// openOutputLog opens the log at path for the output that follows what it
// holds.
func openOutputLog(path string) (*outputLog, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return &outputLog{f: f, start: info.Size(), end: info.Size()}, nil
}

// headEnd is where the head of the output ends in the log, once it is
// whole.
func (o *outputLog) headEnd() int64 {
	return o.start + logHead
}

func (o *outputLog) Write(p []byte) (int, error) {
	if o.err != nil {
		return 0, o.err
	}
	if _, o.err = o.f.WriteAt(p, o.end); o.err != nil {
		return 0, o.err
	}
	o.end += int64(len(p))
	if o.end-o.headEnd() >= 2*logTail {
		o.err = o.drop()
	}
	return len(p), o.err
}

// drop drops what the log holds after the head but its last logTail
// bytes, moving those to the head's end.
func (o *outputLog) drop() error {
	from := o.end - logTail
	if _, err := io.Copy(io.NewOffsetWriter(o.f, o.headEnd()), io.NewSectionReader(o.f, from, logTail)); err != nil {
		return err
	}
	o.left += from - o.headEnd()
	o.end = o.headEnd() + logTail
	return o.f.Truncate(o.end)
}

// Close ends the output's part of the log: with bytes left out, it keeps
// only the last logTail after the head and writes, between the two, the
// line that says how many it left out. Then it closes the log, and returns
// the first write that failed.
func (o *outputLog) Close() error {
	if o.err == nil {
		o.err = o.finish()
	}
	return errors.Join(o.err, o.f.Close())
}

// finish keeps, when bytes of the output are left out, only the last
// logTail after the head, behind the line that says how many: on a line of
// its own, also when the head ends inside one.
func (o *outputLog) finish() error {
	head, from := o.headEnd(), o.end-logTail
	if from <= head && o.left == 0 {
		return nil
	}
	// the line may cover the tail's start, which a drop moves to the
	// head's end, so the tail is read first
	tail := make([]byte, logTail)
	if _, err := o.f.ReadAt(tail, from); err != nil {
		return err
	}
	o.left += from - head
	line := fmt.Sprintf("… %d bytes left out …\n", o.left)
	var last [1]byte
	if _, err := o.f.ReadAt(last[:], head-1); err != nil {
		return err
	}
	if last[0] != '\n' {
		line = "\n" + line
	}
	if _, err := o.f.WriteAt([]byte(line), head); err != nil {
		return err
	}
	if _, err := o.f.WriteAt(tail, head+int64(len(line))); err != nil {
		return err
	}
	return o.f.Truncate(head + int64(len(line)) + logTail)
}
