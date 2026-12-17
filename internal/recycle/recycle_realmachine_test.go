//go:build windows && realmachine

package recycle

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// This test puts a 1-byte file in the real Recycle Bin. It runs only with
// -tags realmachine, after a per-run yes from the owner (see the pack).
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
