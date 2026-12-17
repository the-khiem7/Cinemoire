// Package engine runs the core pipeline with no UI: a finished recording is
// titled, queued, uploaded as private, polled until YouTube has processed it,
// and only then moved to the Recycle Bin.
package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"cinemoire/internal/processing"
	"cinemoire/internal/queue"
	"cinemoire/internal/recycle"
	"cinemoire/internal/title"
	"cinemoire/internal/upload"
	"cinemoire/internal/watch"
)

// Config holds everything an Engine needs. Only QueuePath is required; the
// other fields have working defaults.
type Config struct {
	Dir       string // recording folder to watch; empty means no watching
	QueuePath string // queue JSON file

	// Watch tuning (zero values use the watch package defaults).
	Watch watch.Config

	// Client is used for uploads and, when Fetcher is nil, for status polls.
	Client *http.Client
	// BaseURL is the upload API origin (a test server in tests).
	BaseURL string
	// Upload tuning passed through to the uploader.
	ChunkSize int64
	Backoff   upload.Backoff
	Sleep     func(ctx context.Context, d time.Duration) error

	// StateDir holds upload state files. Empty means beside each recording.
	StateDir string

	// Fetcher reads video status. Nil builds the real YouTube fetcher from Client.
	Fetcher processing.Fetcher
	// Processing tunes the processing wait.
	Processing processing.Options

	// Recycle moves a file to the Recycle Bin. Nil uses recycle.Move.
	Recycle func(path string) error
	// Now is the clock. Nil uses time.Now.
	Now func() time.Time
}

// Event reports a change of one job. Sent and Total are set for upload
// progress events and are zero otherwise.
type Event struct {
	Job   queue.Job
	Sent  int64
	Total int64
	At    time.Time
}

// Engine is the pipeline. Create it with New and start it with Run.
type Engine struct {
	cfg Config
	q   *queue.Queue

	wake chan struct{}

	mu     sync.Mutex
	paused bool
	subs   map[int]chan Event
	nextID int
}

// New loads the queue and returns an Engine. Jobs left uploading by an earlier
// run go back to queued, and jobs left processing resume their wait.
func New(cfg Config) (*Engine, error) {
	if cfg.QueuePath == "" {
		return nil, errors.New("engine: QueuePath is required")
	}
	if cfg.Recycle == nil {
		cfg.Recycle = recycle.Move
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	q, err := queue.Load(cfg.QueuePath)
	if err != nil {
		return nil, err
	}
	return &Engine{cfg: cfg, q: q, wake: make(chan struct{}, 1), subs: map[int]chan Event{}}, nil
}

// Jobs returns a copy of every job in the queue.
func (e *Engine) Jobs() []queue.Job { return e.q.List() }

// Pause stops the engine from taking new jobs. A running job finishes.
func (e *Engine) Pause() {
	e.mu.Lock()
	e.paused = true
	e.mu.Unlock()
}

// Resume lets the engine take jobs again.
func (e *Engine) Resume() {
	e.mu.Lock()
	e.paused = false
	e.mu.Unlock()
	e.poke()
}

// Paused reports whether the engine is paused.
func (e *Engine) Paused() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.paused
}

// Retry moves a failed job back to queued.
func (e *Engine) Retry(id string) error {
	if err := e.q.Retry(id); err != nil {
		return err
	}
	e.emitID(id, 0, 0)
	e.poke()
	return nil
}

// Add queues the file at path by hand. A path already in the queue is not
// queued again; added is false then.
func (e *Engine) Add(path string) (job queue.Job, added bool, err error) {
	created := e.cfg.Now()
	if fi, serr := os.Stat(path); serr == nil {
		created = fi.ModTime()
	}
	t, rec := title.Make(path, created)
	job, added, err = e.q.Add(path, t, rec)
	if err != nil {
		return job, false, err
	}
	if added {
		e.emit(job, 0, 0)
		e.poke()
	}
	return job, added, nil
}

// Subscribe returns a channel of job-change events and a function that
// unsubscribes and closes it. A slow reader loses events rather than
// blocking the pipeline.
func (e *Engine) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 64)
	e.mu.Lock()
	id := e.nextID
	e.nextID++
	e.subs[id] = ch
	e.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			e.mu.Lock()
			delete(e.subs, id)
			e.mu.Unlock()
			close(ch)
		})
	}
}

// Run watches the folder and works the queue until ctx ends. It returns nil
// after a clean stop. A job being uploaded when ctx ends goes back to queued
// (its upload state file stays, so it resumes); a job being processed stays
// processing and resumes its wait on the next run.
func (e *Engine) Run(ctx context.Context) error {
	if e.cfg.Fetcher == nil {
		y, err := processing.NewYouTube(ctx, e.client())
		if err != nil {
			return err
		}
		e.cfg.Fetcher = y
	}
	var wg sync.WaitGroup
	if e.cfg.Dir != "" {
		wc := e.cfg.Watch
		wc.Dir = e.cfg.Dir
		files, err := watch.Watch(ctx, wc)
		if err != nil {
			return err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range files {
				_, _, _ = e.Add(p) // a queue write error drops this file until the next run
			}
		}()
	}
	e.work(ctx)
	wg.Wait()
	return nil
}

func (e *Engine) client() *http.Client {
	if e.cfg.Client != nil {
		return e.cfg.Client
	}
	return http.DefaultClient
}

func (e *Engine) poke() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Engine) work(ctx context.Context) {
	for ctx.Err() == nil {
		if !e.Paused() {
			if j, ok := e.nextProcessing(); ok {
				e.process(ctx, j)
				continue
			}
			j, ok, err := e.q.Next()
			if err == nil && ok {
				e.emit(j, 0, 0)
				e.runJob(ctx, j)
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-e.wake:
		}
	}
}

// nextProcessing finds a job left in the processing state by an earlier run.
func (e *Engine) nextProcessing() (queue.Job, bool) {
	for _, j := range e.q.List() {
		if j.State == queue.Processing && j.VideoID != "" {
			return j, true
		}
	}
	return queue.Job{}, false
}

func (e *Engine) runJob(ctx context.Context, j queue.Job) {
	if j.VideoID != "" {
		// The video already exists on YouTube (a retry after a processing
		// timeout or a recycle error): never upload again. Poll, then recycle.
		e.set(j.ID, queue.Processing, "", "")
		e.process(ctx, j)
		return
	}
	statePath := ""
	if e.cfg.StateDir != "" {
		statePath = filepath.Join(e.cfg.StateDir, j.ID+".upload.json")
	}
	u, err := upload.New(upload.Config{
		FilePath:  j.Path,
		StatePath: statePath,
		Metadata:  upload.Metadata{Title: j.Title, RecordingDate: j.RecordingDate},
		Client:    e.client(),
		BaseURL:   e.cfg.BaseURL,
		ChunkSize: e.cfg.ChunkSize,
		Backoff:   e.cfg.Backoff,
		Sleep:     e.cfg.Sleep,
		OnProgress: func(sent, total int64) {
			e.emit(j, sent, total)
		},
	})
	if err != nil {
		e.set(j.ID, queue.Failed, "", err.Error())
		return
	}
	res, err := u.Run(ctx)
	if err != nil {
		if ctx.Err() != nil {
			e.set(j.ID, queue.Queued, "", "") // resumable from the state file
			return
		}
		e.set(j.ID, queue.Failed, "", "upload: "+err.Error())
		return
	}
	e.set(j.ID, queue.Processing, res.VideoID, "")
	j.VideoID = res.VideoID
	e.process(ctx, j)
}

// process waits for YouTube and recycles the file only on a processed video.
func (e *Engine) process(ctx context.Context, j queue.Job) {
	res, err := processing.Wait(ctx, e.cfg.Fetcher, j.VideoID, e.cfg.Processing)
	switch {
	case err != nil && ctx.Err() != nil:
		return // stays processing; the next run resumes the wait
	case err != nil:
		e.set(j.ID, queue.Failed, "", "processing: "+err.Error())
		return
	case res.State != processing.Done:
		e.set(j.ID, queue.Failed, "", "processing: "+res.Reason)
		return
	}
	if err := e.cfg.Recycle(j.Path); err != nil {
		e.set(j.ID, queue.Failed, "", fmt.Sprintf("recycle: the video is processed but the local file was kept: %v", err))
		return
	}
	e.set(j.ID, queue.Done, "", "")
}

// set changes a job's state and announces it. Writes use no context, so a
// cancelled run still records its final state.
func (e *Engine) set(id string, st queue.State, videoID, msg string) {
	if err := e.q.SetState(id, st, videoID, msg); err != nil {
		return
	}
	e.emitID(id, 0, 0)
}

func (e *Engine) emitID(id string, sent, total int64) {
	for _, j := range e.q.List() {
		if j.ID == id {
			e.emit(j, sent, total)
			return
		}
	}
}

func (e *Engine) emit(j queue.Job, sent, total int64) {
	ev := Event{Job: j, Sent: sent, Total: total, At: e.cfg.Now()}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ch := range e.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}
