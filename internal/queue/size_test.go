package queue

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAddStoresFileSize(t *testing.T) {
	q, dir := open(t)
	p := filepath.Join(filepath.Dir(dir), "rec.mkv")
	if err := os.WriteFile(p, make([]byte, 1234), 0o600); err != nil {
		t.Fatal(err)
	}
	j, _, err := q.Add(p, "t", time.Time{})
	if err != nil || j.Size != 1234 {
		t.Fatalf("size = %d, err %v", j.Size, err)
	}
	g, _, _ := q.Add(filepath.Join(filepath.Dir(dir), "missing.mkv"), "t", time.Time{})
	if g.Size != 0 {
		t.Fatalf("missing file size = %d", g.Size)
	}
}
