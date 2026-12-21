package proc

import (
	"errors"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

// arguments asks the kernel for the process's command line.
func arguments(pid int) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	// the answer is a string's head, and after it the string it names; as
	// uint64s it lies as the head needs it to
	buf := make([]uint64, 1<<13)
	for {
		size := uint32(len(buf) * 8)
		err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), size, &size)
		if errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) && int(size) > len(buf)*8 {
			buf = make([]uint64, size/8+1)
			continue
		}
		if err != nil {
			return "", err
		}
		line := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0])).String()
		return line, nil
	}
}

// holds tells whether args are in line one after another.
func holds(line string, args []string) bool {
	all, err := windows.DecomposeCommandLine(line)
	if err != nil {
		return false
	}
	for i := range all {
		if i+len(args) <= len(all) && slices.Equal(all[i:i+len(args)], args) {
			return true
		}
	}
	return false
}

func processes() ([]process, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)
	var all []process
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		pid := int(entry.ProcessID)
		if line, err := arguments(pid); err == nil { // else it has ended, or is another user's
			all = append(all, process{pid, line})
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return all, nil
}
