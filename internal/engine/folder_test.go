package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func hasJobAt(e *Engine, path string) bool {
	for _, j := range e.Jobs() {
		if j.Path == path {
			return true
		}
	}
	return false
}

func TestSetFolderMovesTheWatcherAndKeepsTheQueue(t *testing.T) {
	r := newRig(t)
	r.cfg.Dir = r.dir
	r.cfg.Watch.Interval = 5 * time.Millisecond
	e, _, _ := r.start()

	first := r.file("2026-12-18 10-00-00.mkv")
	waitFor(t, "file of the first folder queued", func() bool { return hasJobAt(e, first) })
	before := len(e.Jobs())

	other := t.TempDir()
	if err := e.SetFolder(other); err != nil {
		t.Fatalf("SetFolder: %v", err)
	}
	if got := len(e.Jobs()); got != before {
		t.Fatalf("queue changed by SetFolder: %d jobs, want %d", got, before)
	}

	// A new file in the old folder is no longer seen; one in the new folder is.
	stale := r.file("2026-12-18 11-00-00.mkv")
	fresh := filepath.Join(other, "2026-12-18 12-00-00.mkv")
	if err := os.WriteFile(fresh, []byte("tiny video bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "file of the new folder queued", func() bool { return hasJobAt(e, fresh) })
	time.Sleep(100 * time.Millisecond)
	if hasJobAt(e, stale) {
		t.Error("the old folder is still watched")
	}
	if !hasJobAt(e, first) {
		t.Error("an earlier job left the queue")
	}
}

func TestSetFolderRefusesMissingFolderAndKeepsWatching(t *testing.T) {
	r := newRig(t)
	r.cfg.Dir = r.dir
	r.cfg.Watch.Interval = 5 * time.Millisecond
	e, _, _ := r.start()

	if err := e.SetFolder(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("a folder that does not exist was accepted")
	}
	if err := e.SetFolder(""); err == nil {
		t.Fatal("an empty folder was accepted")
	}
	file := r.file("2026-12-18 13-00-00.mkv")
	if err := e.SetFolder(file); err == nil {
		t.Fatal("a file was accepted as folder")
	}
	// The first folder is still watched.
	again := r.file("2026-12-18 13-30-00.mkv")
	waitFor(t, "old folder still watched", func() bool { return hasJobAt(e, again) })
}

func TestSetFolderBeforeRun(t *testing.T) {
	r := newRig(t)
	other := t.TempDir()
	e, err := New(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetFolder(other); err != nil {
		t.Fatalf("SetFolder: %v", err)
	}
	if err := e.SetFolder(filepath.Join(other, "nope")); err == nil {
		t.Fatal("a missing folder was accepted before Run")
	}
	e.mu.Lock()
	got := e.cfg.Dir
	e.mu.Unlock()
	if got != other {
		t.Fatalf("folder = %q, want %q", got, other)
	}
}
