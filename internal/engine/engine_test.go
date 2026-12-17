package engine

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cinemoire/internal/processing"
	"cinemoire/internal/queue"
	"cinemoire/internal/upload/fakeyt"
)

// fakeFetcher answers status polls from a settable upload status.
type fakeFetcher struct {
	mu        sync.Mutex
	status    string // upload status, "" means "uploaded" (still processing)
	reason    string
	processed atomic.Bool // set once a "processed" answer was given
}

func (f *fakeFetcher) set(status, reason string) {
	f.mu.Lock()
	f.status, f.reason = status, reason
	f.mu.Unlock()
}

func (f *fakeFetcher) Status(ctx context.Context, id string) (processing.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.status
	if st == "" {
		st = "uploaded"
	}
	if st == "processed" {
		f.processed.Store(true)
	}
	return processing.Status{UploadStatus: st, FailureReason: f.reason, RejectionReason: f.reason, PrivacyStatus: "private"}, nil
}

type rig struct {
	srv      *fakeyt.Server
	t        *testing.T
	dir      string
	cfg      Config
	fetcher  *fakeFetcher
	recycled []string
	mu       sync.Mutex
	// recycleSawProcessed records whether the fetcher had said "processed"
	// when recycle ran.
	recycleSawProcessed atomic.Bool
}

func newRig(t *testing.T) *rig { return newRigWrap(t, nil) }

// newRigWrap is newRig with a handler placed in front of the fake server.
func newRigWrap(t *testing.T, wrap func(http.Handler) http.Handler) *rig {
	t.Helper()
	dir := t.TempDir()
	srv := fakeyt.New("")
	var h http.Handler = srv
	if wrap != nil {
		h = wrap(srv)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	srv.SetBase(ts.URL)
	r := &rig{t: t, dir: dir, fetcher: &fakeFetcher{}, srv: srv}
	r.cfg = Config{
		QueuePath:  filepath.Join(dir, "queue.json"),
		BaseURL:    ts.URL,
		Client:     ts.Client(),
		Fetcher:    r.fetcher,
		Processing: processing.Options{Interval: time.Millisecond},
		Sleep:      func(context.Context, time.Duration) error { return nil },
		Recycle: func(p string) error {
			r.recycleSawProcessed.Store(r.fetcher.processed.Load())
			r.mu.Lock()
			r.recycled = append(r.recycled, p)
			r.mu.Unlock()
			return os.Remove(p)
		},
	}
	return r
}

func (r *rig) recycledPaths() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.recycled...)
}

func (r *rig) file(name string) string {
	r.t.Helper()
	p := filepath.Join(r.dir, name)
	if err := os.WriteFile(p, []byte("tiny video bytes"), 0o644); err != nil {
		r.t.Fatal(err)
	}
	return p
}

func (r *rig) start() (*Engine, context.CancelFunc, <-chan error) {
	r.t.Helper()
	e, err := New(r.cfg)
	if err != nil {
		r.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()
	r.t.Cleanup(cancel)
	return e, cancel, done
}

func waitState(t *testing.T, e *Engine, id string, want queue.State) queue.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, j := range e.Jobs() {
			if j.ID == id && j.State == want {
				return j
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("job %s never reached %s; jobs: %+v", id, want, e.Jobs())
	return queue.Job{}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestHappyPathRecyclesAfterProcessed(t *testing.T) {
	r := newRig(t)
	p := r.file("2026-12-18 14-03-00.mkv")
	e, cancel, done := r.start()
	events, unsub := e.Subscribe()
	defer unsub()
	job, added, err := e.Add(p)
	if err != nil || !added {
		t.Fatalf("Add: added=%v err=%v", added, err)
	}

	// While YouTube still processes, the file must stay.
	waitState(t, e, job.ID, queue.Processing)
	time.Sleep(30 * time.Millisecond)
	if len(r.recycledPaths()) != 0 || !exists(p) {
		t.Fatal("file recycled before processing finished")
	}
	r.fetcher.set("processed", "")
	j := waitState(t, e, job.ID, queue.Done)
	if j.VideoID == "" {
		t.Error("done job has no video ID")
	}
	if got := r.recycledPaths(); len(got) != 1 || got[0] != p {
		t.Fatalf("recycled = %v", got)
	}
	if !r.recycleSawProcessed.Load() {
		t.Error("recycle ran before the fetcher reported processed")
	}
	if exists(p) {
		t.Error("local file still present")
	}
	if exists(p + ".upload.json") {
		t.Error("upload state file left behind")
	}

	seen := map[queue.State]bool{}
drain:
	for {
		select {
		case ev := <-events:
			seen[ev.Job.State] = true
		default:
			break drain
		}
	}
	for _, s := range []queue.State{queue.Queued, queue.Uploading, queue.Processing, queue.Done} {
		if !seen[s] {
			t.Errorf("no event for state %s", s)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestProcessingFailedKeepsFile(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("rejected", "duplicate")
	p := r.file("a.mkv")
	e, _, _ := r.start()
	job, _, _ := e.Add(p)
	j := waitState(t, e, job.ID, queue.Failed)
	if j.Error == "" {
		t.Error("failed job has no reason")
	}
	if len(r.recycledPaths()) != 0 || !exists(p) {
		t.Fatal("file recycled or removed after failed processing")
	}
}

func TestRecycleErrorKeepsJobFailed(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("processed", "")
	r.cfg.Recycle = func(string) error { return errors.New("bin busy") }
	p := r.file("a.mkv")
	e, _, _ := r.start()
	job, _, _ := e.Add(p)
	j := waitState(t, e, job.ID, queue.Failed)
	if j.Error == "" || !exists(p) {
		t.Fatalf("want failed with reason and file kept, got %+v", j)
	}
}

func TestRestartResumesUploadingJob(t *testing.T) {
	r := newRig(t)
	p := r.file("a.mkv")
	r.fetcher.set("processed", "")
	// An earlier run claimed the job and died while uploading.
	q, err := queue.Load(r.cfg.QueuePath)
	if err != nil {
		t.Fatal(err)
	}
	job, _, err := q.Add(p, "t", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := q.Next(); err != nil || !ok {
		t.Fatal("claim failed")
	}
	e, _, _ := r.start()
	waitState(t, e, job.ID, queue.Done)
	if got := r.recycledPaths(); len(got) != 1 {
		t.Fatalf("recycled = %v", got)
	}
}

func TestRestartResumesProcessingWithoutReupload(t *testing.T) {
	r := newRig(t)
	p := r.file("a.mkv")
	r.fetcher.set("processed", "")
	q, _ := queue.Load(r.cfg.QueuePath)
	job, _, _ := q.Add(p, "t", time.Now())
	q.Next()
	if err := q.SetState(job.ID, queue.Processing, "vid-1", ""); err != nil {
		t.Fatal(err)
	}
	r.cfg.BaseURL = "http://127.0.0.1:1" // any upload attempt would fail
	e, _, _ := r.start()
	j := waitState(t, e, job.ID, queue.Done)
	if j.VideoID != "vid-1" {
		t.Errorf("video ID = %q", j.VideoID)
	}
}

func TestCancelDuringProcessingKeepsFileAndResumes(t *testing.T) {
	r := newRig(t)
	p := r.file("a.mkv")
	e, cancel, done := r.start()
	job, _, _ := e.Add(p)
	waitState(t, e, job.ID, queue.Processing)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !exists(p) || len(r.recycledPaths()) != 0 {
		t.Fatal("file touched on cancel")
	}
	r.fetcher.set("processed", "")
	e2, _, _ := r.start()
	waitState(t, e2, job.ID, queue.Done)
}

func TestCancelDuringUploadLeavesJobQueued(t *testing.T) {
	r := newRig(t)
	p := r.file("a.mkv")
	ctx, cancel := context.WithCancel(context.Background())
	r.cfg.Sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	r.cfg.BaseURL = "http://127.0.0.1:1" // refused: the uploader keeps retrying
	r.cfg.Backoff.MaxRetries = 1000
	e, err := New(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()
	job, _, _ := e.Add(p)
	waitState(t, e, job.ID, queue.Uploading)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	j := waitState(t, e, job.ID, queue.Queued)
	if j.Error != "" || !exists(p) {
		t.Fatalf("job = %+v", j)
	}
}

func TestPauseStopsTakingJobs(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("processed", "")
	e, _, _ := r.start()
	e.Pause()
	job, _, _ := e.Add(r.file("a.mkv"))
	time.Sleep(100 * time.Millisecond)
	if st := e.Jobs()[0].State; st != queue.Queued {
		t.Fatalf("paused engine took the job: %s", st)
	}
	e.Resume()
	waitState(t, e, job.ID, queue.Done)
}

func TestRetryMovesFailedBackToQueued(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("failed", "bad codec")
	p := r.file("a.mkv")
	e, _, _ := r.start()
	job, _, _ := e.Add(p)
	waitState(t, e, job.ID, queue.Failed)
	e.Pause() // watch the queued state before the worker takes it again
	if err := e.Retry(job.ID); err != nil {
		t.Fatal(err)
	}
	if st := e.Jobs()[0].State; st != queue.Queued {
		t.Fatalf("after retry: %s", st)
	}
	if e.Jobs()[0].Error != "" {
		t.Error("retry kept the old error")
	}
	r.fetcher.set("processed", "")
	e.Resume()
	waitState(t, e, job.ID, queue.Done)
	if err := e.Retry("nope"); !errors.Is(err, queue.ErrNotFound) {
		t.Errorf("Retry unknown = %v", err)
	}
}

func TestDuplicatePathQueuedOnce(t *testing.T) {
	r := newRig(t)
	p := r.file("a.mkv")
	e, err := New(r.cfg) // not running: only queueing is under test
	if err != nil {
		t.Fatal(err)
	}
	j1, added1, _ := e.Add(p)
	j2, added2, _ := e.Add(p)
	if !added1 || added2 || j1.ID != j2.ID {
		t.Fatalf("added1=%v added2=%v ids %s %s", added1, added2, j1.ID, j2.ID)
	}
	if n := len(e.Jobs()); n != 1 {
		t.Fatalf("%d jobs", n)
	}
}

func TestWatchFeedsQueue(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("processed", "")
	r.cfg.Dir = r.dir
	r.cfg.Watch.Interval = 5 * time.Millisecond
	r.cfg.Watch.StablePolls = 2
	p := r.file("rec.mkv")
	e, _, _ := r.start()
	deadline := time.Now().Add(5 * time.Second)
	for len(e.Jobs()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(e.Jobs()) == 0 {
		t.Fatal("watched file never queued")
	}
	waitState(t, e, e.Jobs()[0].ID, queue.Done)
	if exists(p) {
		t.Error("file not recycled")
	}
	if n := len(e.Jobs()); n != 1 {
		t.Errorf("%d jobs", n)
	}
}

func TestRetryWithVideoIDDoesNotUploadAgain(t *testing.T) {
	r := newRig(t)
	r.cfg.Processing = processing.Options{Interval: time.Millisecond, Max: 3 * time.Millisecond}
	p := r.file("a.mkv")
	e, _, _ := r.start()
	job, _, _ := e.Add(p)
	j := waitState(t, e, job.ID, queue.Failed) // still "uploaded": the wait times out
	if j.VideoID == "" || !exists(p) {
		t.Fatalf("job = %+v", j)
	}
	r.fetcher.set("processed", "")
	if err := e.Retry(job.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, e, job.ID, queue.Done)
	if n := len(r.srv.Snapshot()); n != 1 {
		t.Fatalf("%d upload sessions, want 1", n)
	}
	if got := r.recycledPaths(); len(got) != 1 {
		t.Fatalf("recycled = %v", got)
	}
}

func TestRecycleErrorRetryRedoesOnlyRecycle(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("processed", "")
	var calls atomic.Int32
	r.cfg.Recycle = func(p string) error {
		if calls.Add(1) == 1 {
			return errors.New("bin busy")
		}
		return os.Remove(p)
	}
	p := r.file("a.mkv")
	e, _, _ := r.start()
	job, _, _ := e.Add(p)
	j := waitState(t, e, job.ID, queue.Failed)
	if !strings.Contains(j.Error, "recycle") || !strings.Contains(j.Error, "bin busy") || !exists(p) || j.VideoID == "" {
		t.Fatalf("job = %+v", j)
	}
	if err := e.Retry(job.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, e, job.ID, queue.Done)
	if n := len(r.srv.Snapshot()); n != 1 {
		t.Fatalf("%d upload sessions, want 1", n)
	}
	if calls.Load() != 2 || exists(p) {
		t.Fatalf("recycle calls = %d, file exists = %v", calls.Load(), exists(p))
	}
}
