//go:build windows

package recycle

import (
	"path/filepath"
	"testing"
)

func TestMoveMissing(t *testing.T) {
	if err := Move(filepath.Join(t.TempDir(), "nope.txt")); err == nil {
		t.Fatal("expected error for a missing file")
	}
}
