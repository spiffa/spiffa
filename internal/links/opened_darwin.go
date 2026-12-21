package links

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// opened asks the kernel for the name of the file it opened (F_GETPATH).
func opened(f *os.File) (string, error) {
	buf := make([]byte, unix.PathMax)
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), unix.F_GETPATH, uintptr(unsafe.Pointer(&buf[0]))); errno != 0 {
		return "", &os.PathError{Op: "fcntl F_GETPATH", Path: f.Name(), Err: errno}
	}
	return string(buf[:bytes.IndexByte(buf, 0)]), nil
}
