package watch

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func start(t *testing.T, cfg Config) <-chan string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ch, err := Watch(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

func write(t *testing.T, p, data string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func expect(t *testing.T, ch <-chan string, want string) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timeout waiting for %s", want)
	}
}

func expectNone(t *testing.T, ch <-chan string, d time.Duration) {
	t.Helper()
	select {
	case got := <-ch:
		t.Fatalf("unexpected %s", got)
	case <-time.After(d):
	}
}

func cfgFor(dir string) Config {
	return Config{Dir: dir, Interval: 10 * time.Millisecond, StablePolls: 2}
}

func TestExistingFileEmittedOnceOthersIgnored(t *testing.T) {
	dir := t.TempDir()
	rec := filepath.Join(dir, "a.mkv")
	write(t, rec, "data")
	write(t, filepath.Join(dir, "notes.txt"), "x")
	write(t, filepath.Join(dir, "empty.mkv"), "")
	ch := start(t, cfgFor(dir))
	expect(t, ch, rec)
	expectNone(t, ch, 150*time.Millisecond)
}

func TestGrowingFileWaits(t *testing.T) {
	dir := t.TempDir()
	rec := filepath.Join(dir, "b.mp4")
	f, err := os.Create(rec)
	if err != nil {
		t.Fatal(err)
	}
	ch := start(t, cfgFor(dir))
	for i := 0; i < 10; i++ {
		f.WriteString("more")
		f.Sync()
		time.Sleep(15 * time.Millisecond)
	}
	select {
	case got := <-ch:
		t.Fatalf("emitted while growing: %s", got)
	default:
	}
	f.Close()
	expect(t, ch, rec)
}

func TestNewFileAfterStart(t *testing.T) {
	dir := t.TempDir()
	ch := start(t, cfgFor(dir))
	time.Sleep(50 * time.Millisecond)
	rec := filepath.Join(dir, "c.TS")
	write(t, rec, "data")
	expect(t, ch, rec)
}

func TestCustomExts(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.mkv"), "x")
	rec := filepath.Join(dir, "a.webm")
	write(t, rec, "x")
	cfg := cfgFor(dir)
	cfg.Exts = []string{".webm"}
	ch := start(t, cfg)
	expect(t, ch, rec)
	expectNone(t, ch, 100*time.Millisecond)
}

func TestRemux(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "r.mkv")
	dst := filepath.Join(dir, "r.mp4")
	write(t, src, "source")
	cfg := cfgFor(dir)
	cfg.RemuxFrom, cfg.RemuxTo = ".mkv", ".mp4"
	ch := start(t, cfg)
	expectNone(t, ch, 150*time.Millisecond) // source alone is ignored
	write(t, dst, "remuxed")
	expect(t, ch, dst)
	expectNone(t, ch, 100*time.Millisecond)
}

func TestMissingDir(t *testing.T) {
	if _, err := Watch(context.Background(), Config{Dir: filepath.Join(t.TempDir(), "nope")}); err == nil {
		t.Error("want error for missing folder")
	}
}

func TestContextEndClosesChannel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := Watch(ctx, cfgFor(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Error("unexpected value")
		}
	case <-time.After(2 * time.Second):
		t.Error("channel not closed")
	}
}
