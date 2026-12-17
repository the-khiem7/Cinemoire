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

	"cinemoire/internal/auth"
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

	// BandwidthLimit is the upload speed cap in bytes per second at start;
	// 0 means none. Change it later with SetBandwidthLimit.
	BandwidthLimit int64
	// QuotaWait is how long uploads wait after the daily quota is reached
	// before trying again. Default 1 hour.
	QuotaWait time.Duration

	// Recycle moves a file to the Recycle Bin. Nil uses recycle.Move.
	Recycle func(path string) error
	// Now is the clock. Nil uses time.Now.
	Now func() time.Time
}

// Event reports a change of one job. Sent, Total and Speed are set for upload
// progress events and are zero otherwise.
type Event struct {
	Job queue.Job
	// Sent is the number of bytes handed to the network for the job: the bytes
	// the server acknowledged plus those of the chunk in flight.
	Sent  int64
	Total int64
	// Speed is the upload speed in bytes per second, averaged over about 5 s.
	Speed int64
	// Condition is "", CondNetwork, CondSignedOut or CondQuota. It is set on
	// the event that reports that condition, once per occurrence.
	Condition string
	At        time.Time
}

// ErrBusy is returned by Remove for a job that is being worked on.
var ErrBusy = errors.New("engine: job is being worked on")

// Engine is the pipeline. Create it with New and start it with Run.
type Engine struct {
	cfg Config
	q   *queue.Queue
	lim *upload.Limiter

	wake chan struct{}

	mu          sync.Mutex
	paused      bool
	pauseEvt    chan struct{} // closed (and replaced) by every Pause
	signedOut   bool
	quotaUntil  time.Time
	quotaNoted  bool // the quota notice for this episode was sent
	netDown     bool // a network outage is in progress
	curID       string
	curSent     int64
	curTotal    int64
	subs        map[int]chan Event
	noticeSubs  map[int]chan Notice
	nextID      int
	nextNoticeI int

	// Set while Run is active, under mu: the watcher of the recording folder.
	running   bool
	runCtx    context.Context
	runWG     *sync.WaitGroup
	watchStop context.CancelFunc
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
	if cfg.QuotaWait <= 0 {
		cfg.QuotaWait = time.Hour
	}
	q, err := queue.Load(cfg.QueuePath)
	if err != nil {
		return nil, err
	}
	return &Engine{
		cfg: cfg, q: q, lim: upload.NewLimiter(cfg.BandwidthLimit),
		wake: make(chan struct{}, 1), pauseEvt: make(chan struct{}), subs: map[int]chan Event{}, noticeSubs: map[int]chan Notice{},
	}, nil
}

// Jobs returns a copy of every job in the queue.
func (e *Engine) Jobs() []queue.Job { return e.q.List() }

// SetBandwidthLimit caps the upload speed in bytes per second; 0 removes the
// cap. It takes effect within about a tenth of a second, also in the middle
// of a chunk.
func (e *Engine) SetBandwidthLimit(bytesPerSecond int64) { e.lim.SetRate(bytesPerSecond) }

// BandwidthLimit returns the current cap in bytes per second, 0 for none.
func (e *Engine) BandwidthLimit() int64 { return e.lim.Rate() }

// Pause stops uploading. A chunk in flight completes and is acknowledged; then
// the upload stops, its job becomes Paused and the upload state file keeps the
// offset. No new job is taken until Resume.
func (e *Engine) Pause() {
	e.mu.Lock()
	e.paused = true
	close(e.pauseEvt)
	e.pauseEvt = make(chan struct{})
	e.mu.Unlock()
}

// maxNetworkBackoff caps the wait between retries while the network is down.
const maxNetworkBackoff = 5 * time.Minute

// sleepUnlessPaused waits d, but returns early when ctx ends or Pause is called,
// so a pause is not held up by a long backoff.
func (e *Engine) sleepUnlessPaused(ctx context.Context, d time.Duration) error {
	e.mu.Lock()
	evt, paused := e.pauseEvt, e.paused
	e.mu.Unlock()
	if paused {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-evt:
		return nil
	case <-t.C:
		return nil
	}
}

// Resume lets the engine take jobs again. Paused jobs go back to queued and
// continue the same upload session from the acknowledged offset. It also ends
// a daily-quota wait early.
func (e *Engine) Resume() {
	e.mu.Lock()
	e.paused = false
	e.quotaUntil = time.Time{}
	e.mu.Unlock()
	e.requeuePaused()
	e.poke()
}

func (e *Engine) requeuePaused() {
	for _, j := range e.q.List() {
		if j.State == queue.Paused && e.q.Retry(j.ID) == nil {
			e.emitID(j.ID, 0, 0, 0, "")
		}
	}
}

// Paused reports whether the user paused the engine.
func (e *Engine) Paused() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.paused
}

// State reports what the engine as a whole is doing. Signed out wins over
// paused, and paused over a quota wait.
func (e *Engine) State() RunState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stateLocked()
}

func (e *Engine) stateLocked() RunState {
	switch {
	case e.signedOut:
		return StateSignedOut
	case e.paused:
		return StatePaused
	case e.cfg.Now().Before(e.quotaUntil):
		return StateQuotaWait
	}
	return StateRunning
}

// SignedIn tells the engine the user signed in again. Work that waited for
// the sign-in continues.
func (e *Engine) SignedIn() {
	e.mu.Lock()
	e.signedOut = false
	e.mu.Unlock()
	e.poke()
}

// Retry moves a failed or paused job back to queued.
func (e *Engine) Retry(id string) error {
	if err := e.q.Retry(id); err != nil {
		return err
	}
	e.emitID(id, 0, 0, 0, "")
	e.poke()
	return nil
}

// Remove deletes a job from the queue. A job that is uploading or processing
// cannot be removed.
func (e *Engine) Remove(id string) error {
	for _, j := range e.q.List() {
		if j.ID == id && (j.State == queue.Uploading || j.State == queue.Processing) {
			return ErrBusy
		}
	}
	return e.q.Remove(id)
}

// Status summarizes the engine for the tray icon: needs attention (a failed
// job, signed out, or the quota used up) wins over uploading, which wins over
// idle.
func (e *Engine) Status() Status {
	s := Status{
		Kind: StatusIdle,
		Counts: map[queue.State]int{queue.Queued: 0, queue.Uploading: 0, queue.Processing: 0,
			queue.Done: 0, queue.Failed: 0, queue.Paused: 0},
	}
	for _, j := range e.q.List() {
		s.Counts[j.State]++
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s.Engine = e.stateLocked()
	uploading := s.Counts[queue.Uploading] > 0
	if uploading && e.curTotal > 0 {
		s.Percent = int(min(100, e.curSent*100/e.curTotal))
	}
	switch {
	case e.signedOut:
		s.Kind, s.Reason = StatusAttention, "signed_out"
	case !e.quotaUntil.IsZero() && e.cfg.Now().Before(e.quotaUntil):
		s.Kind, s.Reason = StatusAttention, "quota"
	case s.Counts[queue.Failed] > 0:
		s.Kind, s.Reason = StatusAttention, "failed"
	case uploading:
		s.Kind = StatusUploading
	}
	return s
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
		e.emit(job, 0, 0, 0, "")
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

// SubscribeNotices returns a channel of Notices, the only source of toasts,
// and a function that unsubscribes and closes it.
func (e *Engine) SubscribeNotices() (<-chan Notice, func()) {
	ch := make(chan Notice, 16)
	e.mu.Lock()
	id := e.nextNoticeI
	e.nextNoticeI++
	e.noticeSubs[id] = ch
	e.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			e.mu.Lock()
			delete(e.noticeSubs, id)
			e.mu.Unlock()
			close(ch)
		})
	}
}

func (e *Engine) notify(kind NoticeKind, jobID, text string) {
	n := Notice{Kind: kind, JobID: jobID, Text: text, At: e.cfg.Now()}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ch := range e.noticeSubs {
		select {
		case ch <- n:
		default:
		}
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
	e.mu.Lock()
	e.runCtx, e.runWG, e.running = ctx, &wg, true
	var werr error
	if e.cfg.Dir != "" {
		werr = e.startWatchLocked(e.cfg.Dir)
	}
	if werr != nil {
		e.running = false
	}
	e.mu.Unlock()
	if werr != nil {
		return werr
	}
	e.work(ctx)
	e.mu.Lock()
	e.running = false
	if e.watchStop != nil {
		e.watchStop()
		e.watchStop = nil
	}
	e.mu.Unlock()
	wg.Wait()
	return nil
}

// startWatchLocked starts watching dir and stops the watcher it replaces. The
// old watcher keeps running when dir cannot be watched. Caller holds e.mu and
// Run is active.
func (e *Engine) startWatchLocked(dir string) error {
	wc := e.cfg.Watch
	wc.Dir = dir
	wctx, cancel := context.WithCancel(e.runCtx)
	files, err := watch.Watch(wctx, wc)
	if err != nil {
		cancel()
		return err
	}
	if e.watchStop != nil {
		e.watchStop()
	}
	e.watchStop = cancel
	e.cfg.Dir = dir
	wg := e.runWG
	wg.Add(1)
	go func() {
		defer wg.Done()
		for p := range files {
			_, _, _ = e.Add(p) // a queue write error drops this file until the next run
		}
	}()
	return nil
}

// SetFolder changes the recording folder. While Run is active the watcher
// restarts on the new folder at once; the queue is kept as it is. A folder
// that does not exist is refused and the old one stays in use.
func (e *Engine) SetFolder(dir string) error {
	if dir == "" {
		return errors.New("engine: folder is empty")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.running {
		fi, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return fmt.Errorf("engine: %s is not a folder", dir)
		}
		e.cfg.Dir = dir
		return nil
	}
	return e.startWatchLocked(dir)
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

// gate says whether the loop may work, and how long uploads must still wait
// for the quota.
func (e *Engine) gate() (blocked bool, quotaWait time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.paused || e.signedOut {
		return true, 0
	}
	if d := e.quotaUntil.Sub(e.cfg.Now()); d > 0 {
		return false, d
	}
	return false, 0
}

func (e *Engine) work(ctx context.Context) {
	for ctx.Err() == nil {
		blocked, quotaWait := e.gate()
		if !blocked {
			if j, ok := e.nextProcessing(); ok {
				e.process(ctx, j)
				continue
			}
			if quotaWait == 0 {
				j, ok, err := e.q.Next()
				if err == nil && ok {
					if j.Error != "" { // a note left by an earlier wait
						_ = e.q.SetState(j.ID, queue.Uploading, "", "")
						j.Error = ""
					}
					e.emit(j, 0, 0, 0, "")
					e.runJob(ctx, j)
					continue
				}
			}
		}
		var timer <-chan time.Time
		var t *time.Timer
		if quotaWait > 0 {
			t = time.NewTimer(quotaWait)
			timer = t.C
		}
		select {
		case <-ctx.Done():
			if t != nil {
				t.Stop()
			}
			return
		case <-e.wake:
		case <-timer:
		}
		if t != nil {
			t.Stop()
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

	// Progress: acked is what the server confirmed, inChunk what the chunk in
	// flight has put on the wire so far.
	var pm sync.Mutex
	var acked, inChunk int64
	var lastEmit time.Time
	m := newMeter(e.cfg.Now())
	emitProgress := func(total int64, force bool) {
		now := e.cfg.Now()
		pm.Lock()
		if !force && now.Sub(lastEmit) < 250*time.Millisecond {
			pm.Unlock()
			return
		}
		lastEmit = now
		sent := min(acked+inChunk, total)
		pm.Unlock()
		e.mu.Lock()
		e.curID, e.curSent, e.curTotal = j.ID, sent, total
		e.mu.Unlock()
		cur := j
		for _, x := range e.q.List() {
			if x.ID == j.ID {
				cur = x
			}
		}
		e.emit(cur, sent, total, m.speed(now), "")
	}
	var total int64
	if fi, err := os.Stat(j.Path); err == nil {
		total = fi.Size()
	}
	defer func() {
		e.mu.Lock()
		e.curID, e.curSent, e.curTotal = "", 0, 0
		e.mu.Unlock()
	}()

	bo := e.cfg.Backoff
	if bo.Max == 0 {
		bo.Max = maxNetworkBackoff
	}
	sleep := e.cfg.Sleep
	if sleep == nil {
		sleep = e.sleepUnlessPaused
	}
	u, err := upload.New(upload.Config{
		FilePath:  j.Path,
		StatePath: statePath,
		Metadata:  upload.Metadata{Title: j.Title, RecordingDate: j.RecordingDate},
		Client:    e.client(),
		BaseURL:   e.cfg.BaseURL,
		ChunkSize: e.cfg.ChunkSize,
		Backoff:   bo,
		Sleep:     sleep,
		Limiter:   e.lim,
		OnWire: func(n int) {
			m.add(e.cfg.Now(), int64(n))
			pm.Lock()
			inChunk += int64(n)
			pm.Unlock()
			emitProgress(total, false)
		},
		OnProgress: func(sent, tot int64) {
			total = tot
			pm.Lock()
			acked, inChunk = sent, 0
			pm.Unlock()
			e.mu.Lock()
			e.netDown, e.quotaNoted = false, false // progress ends an outage and a quota episode
			e.mu.Unlock()
			emitProgress(tot, true)
		},
		ShouldPause:  e.Paused,
		RetryNetwork: true,
		Permanent:    func(err error) bool { return errors.Is(err, auth.ErrSignedOut) },
		OnRetry: func(cause error, network bool) {
			if !network {
				return
			}
			e.mu.Lock()
			first := !e.netDown
			e.netDown = true
			e.mu.Unlock()
			if first {
				e.emitID(j.ID, 0, 0, 0, CondNetwork)
				e.notify(NoticeFailure, j.ID, TextNetworkLost)
			}
		},
	})
	if err != nil {
		e.fail(j.ID, err.Error())
		return
	}
	res, err := u.Run(ctx)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			e.set(j.ID, queue.Queued, "", "") // resumable from the state file
		case errors.Is(err, upload.ErrPaused):
			e.set(j.ID, queue.Paused, "", "")
			if !e.Paused() { // Resume raced with the stop
				e.requeuePaused()
				e.poke()
			}
		case errors.Is(err, auth.ErrSignedOut):
			e.unclaim(j.ID, "signed out")
			e.signOut(j.ID)
		case errors.Is(err, upload.ErrQuota):
			e.unclaim(j.ID, "daily upload quota reached")
			e.quotaReached(j.ID)
		default:
			e.fail(j.ID, "upload: "+err.Error())
		}
		return
	}
	e.mu.Lock()
	e.netDown, e.quotaNoted = false, false
	e.mu.Unlock()
	e.set(j.ID, queue.Processing, res.VideoID, "")
	j.VideoID = res.VideoID
	e.process(ctx, j)
}

// unclaim puts a job back to queued without counting the attempt.
func (e *Engine) unclaim(id, note string) {
	if err := e.q.Unclaim(id, note); err == nil {
		e.emitID(id, 0, 0, 0, "")
	}
}

// signOut puts the engine in the signed-out state, once per sign-out. The
// notice goes out before the state changes, so whoever sees the state finds it.
func (e *Engine) signOut(jobID string) {
	e.mu.Lock()
	first := !e.signedOut
	e.mu.Unlock()
	if first {
		e.notify(NoticeSignedOut, jobID, TextSignedOut)
	}
	e.mu.Lock()
	e.signedOut = true
	e.mu.Unlock()
	e.emitID(jobID, 0, 0, 0, CondSignedOut)
}

// quotaReached starts the wait before the next upload attempt. The notice goes
// out once per episode, not once per retry.
func (e *Engine) quotaReached(jobID string) {
	e.mu.Lock()
	first := !e.quotaNoted
	e.mu.Unlock()
	if first {
		e.notify(NoticeQuota, jobID, TextQuota)
	}
	e.mu.Lock()
	e.quotaUntil = e.cfg.Now().Add(e.cfg.QuotaWait)
	e.quotaNoted = true
	e.mu.Unlock()
	if first {
		e.emitID(jobID, 0, 0, 0, CondQuota)
	}
}

// fail marks a job failed with the reason and raises a failure notice.
func (e *Engine) fail(id, reason string) {
	e.notify(NoticeFailure, id, "Upload failed: "+reason) // before the state, so a reader of the state finds it
	e.set(id, queue.Failed, "", reason)
}

// signedOutFetcher stops a processing wait at the first signed-out answer.
type signedOutFetcher struct {
	processing.Fetcher
	hit    *bool
	cancel context.CancelFunc
}

func (f signedOutFetcher) Status(ctx context.Context, id string) (processing.Status, error) {
	st, err := f.Fetcher.Status(ctx, id)
	if errors.Is(err, auth.ErrSignedOut) {
		*f.hit = true
		f.cancel()
	}
	return st, err
}

// process waits for YouTube and recycles the file only on a processed video.
func (e *Engine) process(ctx context.Context, j queue.Job) {
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	signedOut := false
	res, err := processing.Wait(wctx, signedOutFetcher{e.cfg.Fetcher, &signedOut, cancel}, j.VideoID, e.cfg.Processing)
	switch {
	case signedOut:
		e.signOut(j.ID) // stays processing; resumes after SignedIn
		return
	case err != nil && ctx.Err() != nil:
		return // stays processing; the next run resumes the wait
	case err != nil:
		e.processingFailed(j.ID, "processing: "+err.Error())
		return
	case res.State != processing.Done:
		e.processingFailed(j.ID, "processing: "+res.Reason)
		return
	}
	if err := e.cfg.Recycle(j.Path); err != nil {
		reason := fmt.Sprintf("recycle: the video is processed but the local file was kept: %v", err)
		e.notify(NoticeFailure, j.ID, reason)
		e.set(j.ID, queue.Failed, "", reason)
		return
	}
	e.set(j.ID, queue.Done, "", "")
}

func (e *Engine) processingFailed(id, reason string) {
	e.notify(NoticeProcessingFailed, id, "Processing failed: "+reason+" The local file was kept.")
	e.set(id, queue.Failed, "", reason)
}

// set changes a job's state and announces it. Writes use no context, so a
// cancelled run still records its final state.
func (e *Engine) set(id string, st queue.State, videoID, msg string) {
	if err := e.q.SetState(id, st, videoID, msg); err != nil {
		return
	}
	e.emitID(id, 0, 0, 0, "")
}

func (e *Engine) emitID(id string, sent, total, speed int64, cond string) {
	for _, j := range e.q.List() {
		if j.ID == id {
			e.emit(j, sent, total, speed, cond)
			return
		}
	}
}

func (e *Engine) emit(j queue.Job, sent, total, speed int64, cond string) {
	ev := Event{Job: j, Sent: sent, Total: total, Speed: speed, Condition: cond, At: e.cfg.Now()}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ch := range e.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}
