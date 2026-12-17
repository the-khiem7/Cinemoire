//go:build windows

package recycle

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The recycled item (under 1 KB) stays in the Recycle Bin; the test does not
// touch any other item there.
func TestMove(t *testing.T) {
	p := filepath.Join(t.TempDir(), fmt.Sprintf("cinemoire-recycle-%d.txt", time.Now().UnixNano()))
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Move(p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("file still exists: %v", err)
	}
}

func TestMoveMissing(t *testing.T) {
	if err := Move(filepath.Join(t.TempDir(), "nope.txt")); err == nil {
		t.Fatal("expected error for a missing file")
	}
}
