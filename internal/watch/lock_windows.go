//go:build windows

package watch

import "syscall"

// canOpenExclusive reports whether no other process holds the file open for
// writing. A share mode of 0 fails with a sharing violation while a writer
// still has the file.
func canOpenExclusive(path string) bool {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, 0, nil,
		syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return false
	}
	syscall.CloseHandle(h)
	return true
}
