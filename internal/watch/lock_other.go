//go:build !windows

package watch

import "os"

// canOpenExclusive is the portable fallback: the file must be readable.
func canOpenExclusive(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	f.Close()
	return true
}
