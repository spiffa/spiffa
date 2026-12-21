package oserr_test

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"runtime"
	"syscall"
	"testing"

	"github.com/spiffa/spiffa/internal/oserr"
)

// A write the system refused for want of room is a full disk, as errors.Is
// finds it in what wraps it; a missing file, another errno and a tool's
// words are not.
func TestNoSpace(t *testing.T) {
	full := []error{
		syscall.ENOSPC,
		syscall.EDQUOT,
		&fs.PathError{Op: "write", Path: "build.log", Err: syscall.ENOSPC},
		fmt.Errorf("storing: %w", &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.EDQUOT}),
	}
	if runtime.GOOS == "windows" {
		// ERROR_DISK_FULL, ERROR_HANDLE_DISK_FULL and
		// ERROR_DISK_QUOTA_EXCEEDED, as Windows itself says them
		full = append(full, syscall.Errno(112), &fs.PathError{Op: "write", Path: "f", Err: syscall.Errno(39)},
			fmt.Errorf("x: %w", syscall.Errno(1295)))
	}
	for _, err := range full {
		if !oserr.NoSpace(err) {
			t.Errorf("NoSpace(%v) = false, want true", err)
		}
	}
	for _, err := range []error{
		nil,
		fs.ErrNotExist,
		&fs.PathError{Op: "open", Path: "f", Err: syscall.ENOENT},
		syscall.EACCES,
		errors.New("ENOSPC: no space left on device"),
	} {
		if oserr.NoSpace(err) {
			t.Errorf("NoSpace(%v) = true, want false", err)
		}
	}
}

// A second listen on the address a listener holds is refused as in use,
// as errors.Is finds it in what wraps it, on every OS (Windows says it as
// WSAEADDRINUSE, which Go's syscall.EADDRINUSE does not match); a refused
// connection, a missing file and a tool's words are not.
func TestAddrInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	second, err := net.Listen("tcp", ln.Addr().String())
	if err == nil {
		second.Close()
		t.Fatalf("a second listen on %s was let through", ln.Addr())
	}
	held := []error{err, fmt.Errorf("listening on %s: %w", ln.Addr(), err), syscall.EADDRINUSE}
	if runtime.GOOS == "windows" {
		// WSAEADDRINUSE, as Windows itself says it
		held = append(held, syscall.Errno(10048))
	}
	for _, err := range held {
		if !oserr.AddrInUse(err) {
			t.Errorf("AddrInUse(%v) = false, want true", err)
		}
	}
	for _, err := range []error{
		nil,
		syscall.ECONNREFUSED,
		&net.OpError{Op: "dial", Net: "tcp", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}},
		fs.ErrNotExist,
		errors.New("listen tcp 127.0.0.1:1: bind: address already in use"),
	} {
		if oserr.AddrInUse(err) {
			t.Errorf("AddrInUse(%v) = true, want false", err)
		}
	}
}
