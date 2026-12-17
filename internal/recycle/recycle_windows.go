//go:build windows

package recycle

import (
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	foDelete          = 0x0003
	fofSilent         = 0x0004
	fofNoConfirmation = 0x0010
	fofAllowUndo      = 0x0040
	fofNoErrorUI      = 0x0400
)

// fileOp mirrors SHFILEOPSTRUCTW on 64-bit Windows.
type fileOp struct {
	hwnd                 windows.Handle
	op                   uint32
	from                 *uint16
	to                   *uint16
	flags                uint16
	anyOperationsAborted int32
	nameMappings         uintptr
	progressTitle        *uint16
}

var procFileOp = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")

// Move sends the file at path to the Recycle Bin.
func Move(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("recycle: resolve %q: %w", path, err)
	}
	if _, err := os.Lstat(abs); err != nil {
		return fmt.Errorf("recycle: %w", err)
	}
	from, err := windows.UTF16FromString(abs)
	if err != nil {
		return fmt.Errorf("recycle: invalid path %q: %w", path, err)
	}
	from = append(from, 0) // the list ends with a second NUL
	op := fileOp{
		op:    foDelete,
		from:  &from[0],
		flags: fofAllowUndo | fofNoConfirmation | fofNoErrorUI | fofSilent,
	}
	r, _, _ := procFileOp.Call(uintptr(unsafe.Pointer(&op)))
	if r != 0 {
		return fmt.Errorf("recycle: %q failed with code 0x%X", path, r)
	}
	if op.anyOperationsAborted != 0 {
		return fmt.Errorf("recycle: %q: operation aborted", path)
	}
	if _, err := os.Lstat(abs); err == nil {
		return fmt.Errorf("recycle: %q still exists after the operation", path)
	}
	return nil
}
