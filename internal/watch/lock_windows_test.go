//go:build windows

package watch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCanOpenExclusiveLocked(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.mkv")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if canOpenExclusive(p) {
		t.Error("file held open for writing reported as free")
	}
	f.Close()
	if !canOpenExclusive(p) {
		t.Error("closed file reported as locked")
	}
}
