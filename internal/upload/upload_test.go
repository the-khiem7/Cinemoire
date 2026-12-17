package upload

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeServer is a minimal resumable-upload endpoint.
type fakeServer struct {
	mu        sync.Mutex
	srv       *httptest.Server
	data      []byte
	total     int64
	starts    int
	startBody map[string]any
	chunks    [][2]int64                       // [start,length] of every accepted chunk body
	fail      func(r *http.Request, n int) int // returns status to force, or 0
	reqN      int
	gone      bool // answer 404 on session requests once
}

func newFake(t *testing.T) *fakeServer {
	f := &fakeServer{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqN++
	if f.fail != nil {
		if code := f.fail(r, f.reqN); code != 0 {
			w.WriteHeader(code)
			return
		}
	}
	if r.Method == http.MethodPost {
		f.starts++
		f.startBody = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&f.startBody)
		f.total, _ = strconv.ParseInt(r.Header.Get("X-Upload-Content-Length"), 10, 64)
		f.data = nil
		w.Header().Set("Location", f.srv.URL+"/session/"+strconv.Itoa(f.starts))
		return
	}
	if f.gone {
		f.gone = false
		w.WriteHeader(http.StatusNotFound)
		return
	}
	cr := r.Header.Get("Content-Range")
	body, _ := io.ReadAll(r.Body)
	if strings.HasPrefix(cr, "bytes */") {
		f.respond(w)
		return
	}
	var s, e, tot int64
	fmt.Sscanf(cr, "bytes %d-%d/%d", &s, &e, &tot)
	if s != int64(len(f.data)) || int64(len(body)) != e-s+1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.chunks = append(f.chunks, [2]int64{s, int64(len(body))})
	f.data = append(f.data, body...)
	f.respond(w)
}

func (f *fakeServer) respond(w http.ResponseWriter) {
	if int64(len(f.data)) == f.total {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"vid123"}`))
		return
	}
	if len(f.data) > 0 {
		w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", len(f.data)-1))
	}
	w.WriteHeader(308)
}

func mkFile(t *testing.T, size int) string {
	p := filepath.Join(t.TempDir(), "v.mp4")
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(i * 7)
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func noSleep(context.Context, time.Duration) error { return nil }

func cfg(f *fakeServer, p string) Config {
	return Config{
		FilePath: p, BaseURL: f.srv.URL, Client: f.srv.Client(),
		ChunkSize: ChunkMultiple, Sleep: noSleep,
		Metadata: Metadata{Title: "t", RecordingDate: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)},
	}
}

func run(t *testing.T, c Config) (Result, error) {
	u, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	return u.Run(context.Background())
}

func TestFullUploadAndMetadata(t *testing.T) {
	f := newFake(t)
	p := mkFile(t, 2*ChunkMultiple+100)
	res, err := run(t, cfg(f, p))
	if err != nil || res.VideoID != "vid123" {
		t.Fatalf("res=%v err=%v", res, err)
	}
	if len(f.chunks) != 3 || int64(len(f.data)) != f.total {
		t.Fatalf("chunks=%v", f.chunks)
	}
	st := f.startBody["status"].(map[string]any)
	if st["privacyStatus"] != "private" {
		t.Fatal("not private")
	}
	rd := f.startBody["recordingDetails"].(map[string]any)
	if rd["recordingDate"] != "2026-01-02T03:04:05Z" {
		t.Fatalf("date %v", rd)
	}
	if _, err := os.Stat(p + ".upload.json"); !os.IsNotExist(err) {
		t.Fatal("state file not removed")
	}
}

func TestResumeAfterRestartDoesNotResend(t *testing.T) {
	f := newFake(t)
	p := mkFile(t, 4*ChunkMultiple)
	// First process dies after two chunks: cancel from the progress callback.
	ctx, cancel := context.WithCancel(context.Background())
	c := cfg(f, p)
	c.OnProgress = func(sent, _ int64) {
		if sent >= 2*ChunkMultiple {
			cancel()
		}
	}
	u, _ := New(c)
	if _, err := u.Run(ctx); err == nil {
		t.Fatal("expected cancel error")
	}
	if _, err := os.Stat(p + ".upload.json"); err != nil {
		t.Fatalf("state missing: %v", err)
	}
	res, err := run(t, cfg(f, p))
	if err != nil || res.VideoID != "vid123" {
		t.Fatalf("res=%v err=%v", res, err)
	}
	if f.starts != 1 {
		t.Fatalf("starts=%d", f.starts)
	}
	var next int64
	for _, c := range f.chunks {
		if c[0] != next {
			t.Fatalf("resent or gap: %v", f.chunks)
		}
		next += c[1]
	}
	if next != f.total {
		t.Fatal("incomplete")
	}
}

func TestRetriesOn5xx(t *testing.T) {
	f := newFake(t)
	p := mkFile(t, 3*ChunkMultiple)
	f.fail = func(r *http.Request, n int) int {
		if n == 3 || n == 4 {
			return 503
		}
		return 0
	}
	if _, err := run(t, cfg(f, p)); err != nil {
		t.Fatal(err)
	}
	if int64(len(f.data)) != f.total {
		t.Fatal("incomplete")
	}
}

func TestGivesUpAfterMaxRetries(t *testing.T) {
	f := newFake(t)
	p := mkFile(t, ChunkMultiple)
	f.fail = func(*http.Request, int) int { return 500 }
	c := cfg(f, p)
	c.Backoff.MaxRetries = 2
	if _, err := run(t, c); err == nil {
		t.Fatal("expected error")
	}
}

func TestBackoffDelays(t *testing.T) {
	f := newFake(t)
	p := mkFile(t, ChunkMultiple)
	f.fail = func(*http.Request, int) int { return 500 }
	var ds []time.Duration
	c := cfg(f, p)
	c.Backoff = Backoff{Initial: time.Second, Max: 3 * time.Second, MaxRetries: 4}
	c.Sleep = func(_ context.Context, d time.Duration) error { ds = append(ds, d); return nil }
	_, _ = run(t, c)
	want := []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 3 * time.Second}
	if fmt.Sprint(ds) != fmt.Sprint(want) {
		t.Fatalf("got %v", ds)
	}
}

func TestExpiredSessionRestarts(t *testing.T) {
	f := newFake(t)
	p := mkFile(t, 2*ChunkMultiple)
	ctx, cancel := context.WithCancel(context.Background())
	c := cfg(f, p)
	c.OnProgress = func(sent, _ int64) { cancel() }
	u, _ := New(c)
	_, _ = u.Run(ctx)
	f.gone = true
	res, err := run(t, cfg(f, p))
	if err != nil || res.VideoID == "" {
		t.Fatalf("res=%v err=%v", res, err)
	}
	if f.starts != 2 {
		t.Fatalf("starts=%d", f.starts)
	}
}

func TestChangedFileDiscardsState(t *testing.T) {
	f := newFake(t)
	p := mkFile(t, 2*ChunkMultiple)
	ctx, cancel := context.WithCancel(context.Background())
	c := cfg(f, p)
	c.OnProgress = func(int64, int64) { cancel() }
	u, _ := New(c)
	_, _ = u.Run(ctx)
	if err := os.WriteFile(p, make([]byte, 2*ChunkMultiple+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, cfg(f, p)); err != nil {
		t.Fatal(err)
	}
	if f.starts != 2 {
		t.Fatalf("starts=%d", f.starts)
	}
}

func TestClientErrorIsFatal(t *testing.T) {
	f := newFake(t)
	p := mkFile(t, ChunkMultiple)
	f.fail = func(*http.Request, int) int { return 403 }
	if _, err := run(t, cfg(f, p)); err == nil || f.reqN != 1 {
		t.Fatalf("err=%v reqN=%d", err, f.reqN)
	}
}

func TestInvalidChunkSize(t *testing.T) {
	if _, err := New(Config{FilePath: "x", ChunkSize: 1000}); err == nil {
		t.Fatal("expected error")
	}
}

func TestParseRange(t *testing.T) {
	for in, want := range map[string]int64{"": 0, "bytes=0-524287": 524288, "bytes=0-0": 1} {
		if got, err := parseRange(in); err != nil || got != want {
			t.Fatalf("%q: %d %v", in, got, err)
		}
	}
	if _, err := parseRange("junk"); err == nil {
		t.Fatal("expected error")
	}
}
