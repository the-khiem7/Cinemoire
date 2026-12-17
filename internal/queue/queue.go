// Package queue is a durable upload job queue stored in one JSON file.
package queue

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// State is where a job is in its life.
type State string

const (
	Queued     State = "queued"
	Uploading  State = "uploading"
	Processing State = "processing"
	Done       State = "done"
	Failed     State = "failed"
	Paused     State = "paused"
)

// ErrNotFound is returned when a job ID is unknown.
var ErrNotFound = errors.New("queue: job not found")

// Job is one recording to upload.
type Job struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	// Size is the file size in bytes when the job was added; 0 when unknown.
	Size          int64     `json:"size,omitempty"`
	Title         string    `json:"title"`
	RecordingDate time.Time `json:"recordingDate"`
	State         State     `json:"state"`
	VideoID       string    `json:"videoId,omitempty"`
	Error         string    `json:"error,omitempty"`
	Attempts      int       `json:"attempts"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// Queue is safe for concurrent use.
type Queue struct {
	mu   sync.Mutex
	file string
	jobs []*Job
}

type fileFormat struct {
	Version int    `json:"version"`
	Jobs    []*Job `json:"jobs"`
}

// Load opens the queue stored at file; a missing file gives an empty queue.
// Jobs left uploading return to queued, since the uploader resumes from its
// own state file.
func Load(file string) (*Queue, error) {
	q := &Queue{file: file}
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return q, nil
	}
	if err != nil {
		return nil, err
	}
	var ff fileFormat
	if err := json.Unmarshal(b, &ff); err != nil {
		return nil, fmt.Errorf("queue: read %s: %w", file, err)
	}
	q.jobs = ff.Jobs
	changed := false
	for _, j := range q.jobs {
		if j.State == Uploading {
			j.State = Queued
			j.UpdatedAt = time.Now()
			changed = true
		}
	}
	if changed {
		if err := q.save(); err != nil {
			return nil, err
		}
	}
	return q, nil
}

// Add appends a queued job. If a job with the same path exists, that job is
// returned with added false.
func (q *Queue) Add(path, title string, recorded time.Time) (job Job, added bool, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	key := normPath(path)
	for _, j := range q.jobs {
		if normPath(j.Path) == key {
			return *j, false, nil
		}
	}
	now := time.Now()
	var size int64
	if fi, err := os.Stat(path); err == nil {
		size = fi.Size()
	}
	j := &Job{ID: newID(), Path: path, Size: size, Title: title, RecordingDate: recorded,
		State: Queued, CreatedAt: now, UpdatedAt: now}
	q.jobs = append(q.jobs, j)
	if err := q.save(); err != nil {
		q.jobs = q.jobs[:len(q.jobs)-1]
		return Job{}, false, err
	}
	return *j, true, nil
}

// Next claims the oldest queued job: it becomes uploading and its attempt
// count rises by one. ok is false when nothing is queued.
func (q *Queue) Next() (job Job, ok bool, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		if j.State != Queued {
			continue
		}
		old := *j
		j.State, j.Attempts, j.UpdatedAt = Uploading, j.Attempts+1, time.Now()
		if err := q.save(); err != nil {
			*j = old
			return Job{}, false, err
		}
		return *j, true, nil
	}
	return Job{}, false, nil
}

// SetState changes a job's state. A non-empty videoID is stored; errMsg
// replaces the error text (it is cleared by an empty value).
func (q *Queue) SetState(id string, st State, videoID, errMsg string) error {
	return q.update(id, func(j *Job) {
		j.State, j.Error = st, errMsg
		if videoID != "" {
			j.VideoID = videoID
		}
	})
}

// Retry puts a failed or paused job back to queued and clears its error.
func (q *Queue) Retry(id string) error {
	return q.update(id, func(j *Job) {
		if j.State == Failed || j.State == Paused {
			j.State, j.Error = Queued, ""
		}
	})
}

// Remove deletes a job from the queue.
func (q *Queue) Remove(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, j := range q.jobs {
		if j.ID == id {
			old := q.jobs
			q.jobs = append(append([]*Job{}, old[:i]...), old[i+1:]...)
			if err := q.save(); err != nil {
				q.jobs = old
				return err
			}
			return nil
		}
	}
	return ErrNotFound
}

// List returns a copy of all jobs in insertion order.
func (q *Queue) List() []Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]Job, len(q.jobs))
	for i, j := range q.jobs {
		out[i] = *j
	}
	return out
}

func (q *Queue) update(id string, f func(*Job)) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		if j.ID == id {
			old := *j
			f(j)
			j.UpdatedAt = time.Now()
			if err := q.save(); err != nil {
				*j = old
				return err
			}
			return nil
		}
	}
	return ErrNotFound
}

// save writes the queue to a temp file and renames it over the real one.
// The caller holds q.mu.
func (q *Queue) save() error {
	b, err := json.MarshalIndent(fileFormat{Version: 1, Jobs: q.jobs}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(q.file), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(q.file), filepath.Base(q.file)+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(b)
	if werr == nil {
		werr = tmp.Sync()
	}
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	if err := os.Rename(tmp.Name(), q.file); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

func normPath(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}

func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// Unclaim puts a job taken by Next back to queued without counting the
// attempt, and sets the note shown on the row. Use it when the attempt never
// really started (signed out, daily quota).
func (q *Queue) Unclaim(id, note string) error {
	return q.update(id, func(j *Job) {
		j.State, j.Error = Queued, note
		if j.Attempts > 0 {
			j.Attempts--
		}
	})
}
