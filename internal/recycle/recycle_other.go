//go:build !windows

package recycle

import "errors"

// Move is only supported on Windows.
func Move(path string) error {
	return errors.New("recycle: moving to the Recycle Bin is only supported on Windows")
}
