package shell

import (
	"context"
	"errors"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cinemoire/internal/engine"
	"cinemoire/internal/queue"
	"cinemoire/internal/wizard"
)

// Engine is the part of *engine.Engine the shell uses. Tests give it a fake.
type Engine interface {
	Jobs() []queue.Job
	Status() engine.Status
	Pause()
	Resume()
	Paused() bool
	Retry(id string) error
	Remove(id string) error
	SetBandwidthLimit(bytesPerSecond int64)
	SetFolder(dir string) error
	SignedIn()
	Subscribe() (<-chan engine.Event, func())
	SubscribeNotices() (<-chan engine.Notice, func())
	Run(ctx context.Context) error
}

var _ Engine = (*engine.Engine)(nil)

// Options connects the Core to the outside world.
type Options struct {
	// SettingsPath is settings.json; the bandwidth limit is read from and
	// saved to it. Required.
	SettingsPath string
	// OpenURL opens an address in the default browser. Required.
	OpenURL func(url string) error
	// Toast shows one Windows notification; may be nil.
	Toast func(Toast)
	// Debounce is the least time between two change callbacks. Default 150 ms.
	Debounce time.Duration
	// StopWait is how long Stop waits for the engine to finish. Default 8 s.
	StopWait time.Duration
}

// Core holds the state the tray and the queue window share: the running
// engine, the progress of the upload in flight and the bandwidth limit.
type Core struct {
	opt Options

	mu       sync.Mutex
	eng      Engine
	limit    int64
	prog     map[string]progress
	onChange func()
	timer    *time.Timer
	run      *runState
}

type progress struct{ sent, total, speed int64 }

type runState struct {
	cancel context.CancelFunc
	done   chan struct{}
	unsubs []func()
	pumps  sync.WaitGroup
}

// New returns a Core with the limit saved in the settings file.
func New(o Options) (*Core, error) {
	if o.SettingsPath == "" || o.OpenURL == nil {
		return nil, errors.New("shell: SettingsPath and OpenURL are required")
	}
	if o.Debounce <= 0 {
		o.Debounce = 150 * time.Millisecond
	}
	if o.StopWait <= 0 {
		o.StopWait = 8 * time.Second
	}
	return &Core{opt: o, limit: wizard.LoadBandwidthLimit(o.SettingsPath), prog: map[string]progress{}}, nil
}

// OnChange sets the function called, at most once per Debounce, after
// something the tray or the window shows has changed.
func (c *Core) OnChange(f func()) {
	c.mu.Lock()
	c.onChange = f
	c.mu.Unlock()
}

// Start builds the engine with build and runs it until Stop or until parent
// ends. A running engine is stopped first. The saved bandwidth limit is applied.
func (c *Core) Start(parent context.Context, build func() (Engine, error)) error {
	c.Stop()
	e, err := build()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	rs := &runState{cancel: cancel, done: make(chan struct{})}
	evs, unsubE := e.Subscribe()
	notes, unsubN := e.SubscribeNotices()
	rs.unsubs = []func(){unsubE, unsubN}
	e.SetBandwidthLimit(c.Limit())

	c.mu.Lock()
	c.eng, c.run = e, rs
	c.prog = map[string]progress{}
	c.mu.Unlock()

	rs.pumps.Add(2)
	go func() {
		defer rs.pumps.Done()
		for ev := range evs {
			c.Observe(ev)
		}
	}()
	go func() {
		defer rs.pumps.Done()
		for n := range notes {
			if t, ok := ToastFor(n); ok && c.opt.Toast != nil {
				c.opt.Toast(t)
			}
			c.kick()
		}
	}()
	go func() {
		defer close(rs.done)
		_ = e.Run(ctx) // an error leaves the engine idle; the tray still works
	}()
	c.kick()
	return nil
}

// Stop ends the engine and waits for it to finish, up to StopWait. An upload
// in flight goes back to queued with its resume point kept.
func (c *Core) Stop() {
	c.mu.Lock()
	rs := c.run
	c.run = nil
	c.mu.Unlock()
	if rs == nil {
		return
	}
	rs.cancel()
	select {
	case <-rs.done:
	case <-time.After(c.opt.StopWait):
	}
	for _, u := range rs.unsubs {
		u()
	}
	rs.pumps.Wait()
	c.mu.Lock()
	c.eng = nil
	c.prog = map[string]progress{}
	c.mu.Unlock()
	c.kick()
}

// Running reports whether an engine is started.
func (c *Core) Running() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.eng != nil
}

func (c *Core) engine() Engine {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.eng
}

// SignedIn tells the engine the user signed in again.
func (c *Core) SignedIn() {
	if e := c.engine(); e != nil {
		e.SignedIn()
	}
}

// Observe records one job event: the speed and the progress of the upload in
// flight, and then tells the listener something changed.
func (c *Core) Observe(ev engine.Event) {
	c.mu.Lock()
	if ev.Job.State != queue.Uploading {
		delete(c.prog, ev.Job.ID)
	} else if ev.Total > 0 {
		c.prog[ev.Job.ID] = progress{ev.Sent, ev.Total, ev.Speed}
	}
	c.mu.Unlock()
	c.kick()
}

// kick schedules the change callback, merging calls that come close together.
func (c *Core) kick() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.onChange == nil || c.timer != nil {
		return
	}
	c.timer = time.AfterFunc(c.opt.Debounce, func() {
		c.mu.Lock()
		f := c.onChange
		c.timer = nil
		c.mu.Unlock()
		if f != nil {
			f()
		}
	})
}

// Limit returns the bandwidth cap in bytes per second, 0 for none.
func (c *Core) Limit() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.limit
}

// SetLimit applies a bandwidth cap (0 for none) and saves it in settings.json.
func (c *Core) SetLimit(bytesPerSecond int64) error {
	if bytesPerSecond < 0 {
		bytesPerSecond = 0
	}
	c.mu.Lock()
	c.limit = bytesPerSecond
	e := c.eng
	c.mu.Unlock()
	if e != nil {
		e.SetBandwidthLimit(bytesPerSecond)
	}
	c.kick()
	return wizard.SaveBandwidthLimit(c.opt.SettingsPath, bytesPerSecond)
}

// Folder returns the recording folder saved in settings.json.
func (c *Core) Folder() string {
	set, _ := wizard.LoadSettings(c.opt.SettingsPath)
	return set.Folder
}

// SetFolder checks a recording folder, moves the running engine's watcher to
// it and saves it. The queue is kept. A folder that does not exist is refused
// with one line of text and nothing changes.
func (c *Core) SetFolder(path string) Result {
	path, chk := wizard.CheckFolder(path)
	if !chk.OK {
		return Result{Message: chk.Message}
	}
	if e := c.engine(); e != nil {
		if err := e.SetFolder(path); err != nil {
			return Result{Message: "Cinemoire cannot watch this folder."}
		}
	}
	if err := wizard.SaveFolder(c.opt.SettingsPath, path); err != nil {
		return Result{Message: "Could not save the folder."}
	}
	return Result{OK: true}
}

// SetLimitText is SetLimit for what the user typed in the Custom prompt.
func (c *Core) SetLimitText(text string) Result {
	bps, err := ParseMBps(text)
	if err != nil {
		return Result{Message: err.Error()}
	}
	if err := c.SetLimit(bps); err != nil {
		return Result{Message: "Could not save the limit."}
	}
	return Result{OK: true}
}

// Paused reports whether the user paused uploads.
func (c *Core) Paused() bool {
	e := c.engine()
	return e != nil && e.Paused()
}

// TogglePause pauses uploads, or resumes them when paused.
func (c *Core) TogglePause() {
	e := c.engine()
	if e == nil {
		return
	}
	if e.Paused() {
		e.Resume()
	} else {
		e.Pause()
	}
	c.kick()
}

// Uploading reports whether an upload is in flight, which is when Quit asks.
func (c *Core) Uploading() bool {
	e := c.engine()
	return e != nil && e.Status().Counts[queue.Uploading] > 0
}

// Tray returns what the tray shows now.
func (c *Core) Tray() TrayView {
	e := c.engine()
	if e == nil {
		return BuildTray(engine.Status{Kind: engine.StatusIdle}, false, c.Limit())
	}
	return BuildTray(e.Status(), e.Paused(), c.Limit())
}

// Result is the answer of an action the window asked for.
type Result struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// Row is one line of the queue window.
type Row struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	File       string `json:"file"`
	Size       string `json:"size"`
	State      string `json:"state"`
	StateLabel string `json:"stateLabel"`
	// Percent and Speed are set while the job is uploading and progress is known.
	Percent int    `json:"percent"`
	Speed   string `json:"speed"`
	// Detail is the line shown where a finished or waiting row has no bar.
	Detail string `json:"detail"`
	Retry  bool   `json:"retry"`
	Remove bool   `json:"remove"`
	Open   bool   `json:"open"`
}

// Snapshot is the whole queue window.
type Snapshot struct {
	Paused bool `json:"paused"`
	// Limit is "none" or "5 MB/s".
	Limit string `json:"limit"`
	// Notice is set when the engine waits for the user or for Google: "Signed out", "Daily quota reached".
	Notice     string `json:"notice"`
	Rows       []Row  `json:"rows"`
	Footer     string `json:"footer"`
	PauseLabel string `json:"pauseLabel"`
}

// Labels of the states.
var stateLabels = map[queue.State]string{
	queue.Queued: "Queued", queue.Uploading: "Uploading", queue.Processing: "Processing",
	queue.Done: "Done", queue.Failed: "Failed", queue.Paused: "Paused",
}

// Snapshot returns the rows and the header of the queue window, newest first.
func (c *Core) Snapshot() Snapshot {
	s := Snapshot{Limit: LimitText(c.Limit()), Rows: []Row{}, PauseLabel: "Pause all"}
	e := c.engine()
	if e == nil {
		return s
	}
	s.Paused = e.Paused()
	if s.Paused {
		s.PauseLabel = "Resume all"
	}
	st := e.Status()
	switch st.Reason {
	case "signed_out":
		s.Notice = "Signed out"
	case "quota":
		s.Notice = "Daily quota reached"
	}
	jobs := e.Jobs()
	sort.SliceStable(jobs, func(i, j int) bool { return jobs[i].CreatedAt.After(jobs[j].CreatedAt) })
	c.mu.Lock()
	prog := make(map[string]progress, len(c.prog))
	for k, v := range c.prog {
		prog[k] = v
	}
	c.mu.Unlock()
	for _, j := range jobs {
		p, known := prog[j.ID]
		if !known && j.State == queue.Uploading && st.Percent > 0 {
			// The window opened mid-upload: the first event is on its way.
			p, known = progress{sent: int64(st.Percent), total: 100}, true
		}
		s.Rows = append(s.Rows, makeRow(j, p, known))
	}
	s.Footer = footer(st.Counts)
	return s
}

// ytID is what a YouTube video ID looks like; anything else is never opened.
var ytID = regexp.MustCompile(`^[A-Za-z0-9_-]{6,32}$`)

// VideoURL is the address of a video, or "" when the ID looks wrong.
func VideoURL(id string) string {
	if !ytID.MatchString(id) {
		return ""
	}
	return "https://www.youtube.com/watch?v=" + id
}

func makeRow(j queue.Job, p progress, known bool) Row {
	r := Row{
		ID: j.ID, Title: j.Title, File: FileName(j.Path),
		State: string(j.State), StateLabel: stateLabels[j.State],
		Size: HumanSize(sizeOf(j)),
	}
	switch j.State {
	case queue.Uploading:
		if known && p.total > 0 {
			r.Percent = int(min(100, p.sent*100/p.total))
			if p.speed > 0 {
				r.Speed = HumanSpeed(p.speed)
			}
		}
	case queue.Processing:
		r.Detail = "YouTube is processing"
	case queue.Done:
		r.Detail = "Moved to Recycle Bin"
		r.Open = VideoURL(j.VideoID) != ""
	case queue.Failed:
		r.Detail = failureText(j.Error)
		r.Retry, r.Remove = true, true
	case queue.Paused:
		r.Detail = "Paused. Continues where it stopped."
		r.Retry = true
	case queue.Queued:
		r.Detail = queuedText(j.Error)
		r.Remove = true
	}
	return r
}

// sizeOf prefers the file on disk and falls back to the size stored with the
// job when the file is gone (after the move to the Recycle Bin, for one).
func sizeOf(j queue.Job) int64 {
	if j.State != queue.Done {
		if n, ok := fileSize(j.Path); ok {
			return n
		}
	}
	if j.Size > 0 {
		return j.Size
	}
	n, _ := fileSize(j.Path)
	return n
}

func failureText(reason string) string {
	reason = strings.TrimSpace(reason)
	switch {
	case reason == "":
		return "Failed. The local file was kept."
	case strings.HasPrefix(reason, "processing:"):
		return "Processing failed:" + strings.TrimPrefix(reason, "processing:") + " Local file kept."
	case strings.HasPrefix(reason, "upload:"):
		return "Upload failed:" + strings.TrimPrefix(reason, "upload:") + " Local file kept."
	case strings.HasPrefix(reason, "recycle:"):
		return "Could not move the file to the Recycle Bin:" + strings.TrimPrefix(reason, "recycle:")
	}
	return reason + " Local file kept."
}

func queuedText(note string) string {
	switch strings.TrimSpace(note) {
	case "":
		return "Waiting in the queue"
	case "signed out":
		return "Waiting: signed out of Google"
	case "daily upload quota reached":
		return "Waiting: daily upload quota reached"
	}
	return "Waiting: " + note
}

// footer lists the active counts, such as "1 uploading - 1 processing - 1 failed".
func footer(counts map[queue.State]int) string {
	var parts []string
	for _, st := range []queue.State{queue.Uploading, queue.Processing, queue.Queued, queue.Paused, queue.Failed} {
		if n := counts[st]; n > 0 {
			parts = append(parts, strconv.Itoa(n)+" "+strings.ToLower(stateWord(st)))
		}
	}
	if len(parts) == 0 {
		return "Nothing active"
	}
	return strings.Join(parts, " - ")
}

func stateWord(st queue.State) string { return string(st) }

// Retry puts a failed or paused job back in the queue.
func (c *Core) Retry(id string) Result {
	e := c.engine()
	j, ok := c.find(id)
	if e == nil || !ok || (j.State != queue.Failed && j.State != queue.Paused) {
		return Result{Message: "This item cannot be retried."}
	}
	if err := e.Retry(id); err != nil {
		return Result{Message: "Could not retry this item."}
	}
	c.kick()
	return Result{OK: true}
}

// Remove takes a queued or failed job off the list. The file stays on disk.
func (c *Core) Remove(id string) Result {
	e := c.engine()
	j, ok := c.find(id)
	if e == nil || !ok || (j.State != queue.Queued && j.State != queue.Failed) {
		return Result{Message: "This item cannot be removed."}
	}
	if err := e.Remove(id); err != nil {
		if errors.Is(err, engine.ErrBusy) {
			return Result{Message: "This item is being worked on."}
		}
		return Result{Message: "Could not remove this item."}
	}
	c.kick()
	return Result{OK: true}
}

// OpenVideo opens the video of a done job in the default browser. The address
// is built here from the stored video ID; the window never supplies one.
func (c *Core) OpenVideo(id string) Result {
	j, ok := c.find(id)
	if !ok || j.State != queue.Done {
		return Result{Message: "There is no video to open."}
	}
	u := VideoURL(j.VideoID)
	if u == "" {
		return Result{Message: "There is no video to open."}
	}
	if err := c.opt.OpenURL(u); err != nil {
		return Result{Message: "Could not open the browser."}
	}
	return Result{OK: true}
}

func (c *Core) find(id string) (queue.Job, bool) {
	e := c.engine()
	if e == nil {
		return queue.Job{}, false
	}
	for _, j := range e.Jobs() {
		if j.ID == id {
			return j, true
		}
	}
	return queue.Job{}, false
}

// QueueAPI is the service bound to the queue window. It has only what the
// window calls.
type QueueAPI struct{ core *Core }

// NewQueueAPI returns the bound service of the queue window.
func NewQueueAPI(c *Core) *QueueAPI { return &QueueAPI{core: c} }

// Snapshot returns the window content.
func (q *QueueAPI) Snapshot() Snapshot { return q.core.Snapshot() }

// Retry puts a failed or paused job back in the queue.
func (q *QueueAPI) Retry(id string) Result { return q.core.Retry(id) }

// Remove takes a queued or failed job off the list.
func (q *QueueAPI) Remove(id string) Result { return q.core.Remove(id) }

// OpenVideo opens the video of a done job in the browser.
func (q *QueueAPI) OpenVideo(id string) Result { return q.core.OpenVideo(id) }

// TogglePause is the footer button: pause all uploads, or resume them.
func (q *QueueAPI) TogglePause() Snapshot {
	q.core.TogglePause()
	return q.core.Snapshot()
}

// LimitAPI is the service bound to the small bandwidth prompt.
type LimitAPI struct{ core *Core }

// NewLimitAPI returns the bound service of the bandwidth prompt.
func NewLimitAPI(c *Core) *LimitAPI { return &LimitAPI{core: c} }

// Current returns the limit in MB/s as text for the input, "" for none.
func (l *LimitAPI) Current() string {
	if v := l.core.Limit(); v > 0 {
		return mbpsText(v)
	}
	return ""
}

// Apply sets the limit from what the user typed.
func (l *LimitAPI) Apply(text string) Result { return l.core.SetLimitText(text) }

// fileSize returns the size of the file at path and whether it could be read.
func fileSize(path string) (int64, bool) {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return 0, false
	}
	return fi.Size(), true
}
