package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cinemoire/internal/engine"
	"cinemoire/internal/queue"
	"cinemoire/internal/wizard"
)

// fakeEngine stands in for the real engine: no network, no sign-in.
type fakeEngine struct {
	mu       sync.Mutex
	jobs     []queue.Job
	status   engine.Status
	paused   bool
	limit    int64
	signedIn int
	removed  []string
	retried  []string
	removeEr error
	evs      chan engine.Event
	notes    chan engine.Notice
	ran      chan struct{}
	folder   string
	folderEr error
	stopped  chan struct{}
}

func newFake(jobs ...queue.Job) *fakeEngine {
	return &fakeEngine{
		jobs:    jobs,
		status:  engine.Status{Kind: engine.StatusIdle, Counts: map[queue.State]int{}},
		evs:     make(chan engine.Event, 16),
		notes:   make(chan engine.Notice, 16),
		ran:     make(chan struct{}),
		stopped: make(chan struct{}),
	}
}

func (f *fakeEngine) Jobs() []queue.Job {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]queue.Job(nil), f.jobs...)
}
func (f *fakeEngine) Status() engine.Status { f.mu.Lock(); defer f.mu.Unlock(); return f.status }
func (f *fakeEngine) Pause()                { f.mu.Lock(); f.paused = true; f.mu.Unlock() }
func (f *fakeEngine) Resume()               { f.mu.Lock(); f.paused = false; f.mu.Unlock() }
func (f *fakeEngine) Paused() bool          { f.mu.Lock(); defer f.mu.Unlock(); return f.paused }
func (f *fakeEngine) Retry(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retried = append(f.retried, id)
	return nil
}
func (f *fakeEngine) Remove(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.removeEr != nil {
		return f.removeEr
	}
	f.removed = append(f.removed, id)
	return nil
}
func (f *fakeEngine) SetBandwidthLimit(n int64) { f.mu.Lock(); f.limit = n; f.mu.Unlock() }
func (f *fakeEngine) SetFolder(dir string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.folderEr != nil {
		return f.folderEr
	}
	f.folder = dir
	return nil
}
func (f *fakeEngine) SignedIn() { f.mu.Lock(); f.signedIn++; f.mu.Unlock() }
func (f *fakeEngine) Subscribe() (<-chan engine.Event, func()) {
	var once sync.Once
	return f.evs, func() { once.Do(func() { close(f.evs) }) }
}
func (f *fakeEngine) SubscribeNotices() (<-chan engine.Notice, func()) {
	var once sync.Once
	return f.notes, func() { once.Do(func() { close(f.notes) }) }
}
func (f *fakeEngine) Run(ctx context.Context) error {
	close(f.ran)
	<-ctx.Done()
	close(f.stopped)
	return nil
}

func newCore(t *testing.T, toast func(Toast)) (*Core, string, *[]string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	var opened []string
	var mu sync.Mutex
	c, err := New(Options{
		SettingsPath: path,
		OpenURL:      func(u string) error { mu.Lock(); opened = append(opened, u); mu.Unlock(); return nil },
		Toast:        toast,
		Debounce:     5 * time.Millisecond,
		StopWait:     time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, path, &opened
}

func start(t *testing.T, c *Core, f *fakeEngine) {
	t.Helper()
	if err := c.Start(context.Background(), func() (Engine, error) { return f, nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	<-f.ran
}

func TestHumanSize(t *testing.T) {
	cases := map[int64]string{
		0: "0 B", 1023: "1023 B", 1024: "1.0 KB", 12 * 1024: "12 KB",
		540 << 20: "540 MB", 860 << 20: "860 MB", 3<<30 + 400<<20: "3.4 GB", 2 << 30: "2.0 GB",
		1<<30 + 100<<20: "1.1 GB", 18 << 20: "18 MB", -5: "0 B",
	}
	for in, want := range cases {
		if got := HumanSize(in); got != want {
			t.Errorf("HumanSize(%d) = %q, want %q", in, got, want)
		}
	}
	if got := HumanSpeed(18 << 20); got != "18 MB/s" {
		t.Errorf("HumanSpeed = %q", got)
	}
}

func TestFileName(t *testing.T) {
	for in, want := range map[string]string{
		`D:\Rec\2026-12-18 14-03-11.mkv`: "2026-12-18 14-03-11.mkv",
		`/a/b/c.mp4`:                     "c.mp4",
		`plain.mkv`:                      "plain.mkv",
	} {
		if got := FileName(in); got != want {
			t.Errorf("FileName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLimitText(t *testing.T) {
	for in, want := range map[int64]string{0: "none", -1: "none", 2 << 20: "2 MB/s", 10 << 20: "10 MB/s", 3<<20 + 1<<19: "3.5 MB/s"} {
		if got := LimitText(in); got != want {
			t.Errorf("LimitText(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestParseMBps(t *testing.T) {
	ok := map[string]int64{
		"5": 5 << 20, " 2 ": 2 << 20, "3,5": 3<<20 + 1<<19, "1.5 MB/s": 1<<20 + 1<<19, "10mb": 10 << 20, "0": 0, "0.1": 104857,
	}
	for in, want := range ok {
		got, err := ParseMBps(in)
		if err != nil || got != want {
			t.Errorf("ParseMBps(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "  ", "abc", "-3", "0.05", "1001", "NaN", "Inf", "1e9", "5 5"} {
		if _, err := ParseMBps(in); !errors.Is(err, ErrLimitText) {
			t.Errorf("ParseMBps(%q) error = %v, want ErrLimitText", in, err)
		}
	}
}

func TestCustomLabel(t *testing.T) {
	if IsCustom(0) || IsCustom(5<<20) || !IsCustom(3<<20) {
		t.Error("IsCustom wrong")
	}
	if got := CustomLabel(0); got != "Custom..." {
		t.Errorf("CustomLabel(0) = %q", got)
	}
	if got := CustomLabel(3 << 20); got != "Custom... (3 MB/s)" {
		t.Errorf("CustomLabel(3MB) = %q", got)
	}
}

func counts(m map[queue.State]int) map[queue.State]int { return m }

func TestBuildTray(t *testing.T) {
	cases := []struct {
		name    string
		st      engine.Status
		paused  bool
		tooltip string
		icon    IconKind
		pause   string
	}{
		{"idle", engine.Status{Kind: engine.StatusIdle}, false, "Cinémoire - idle", IconIdle, "Pause uploads"},
		{"paused", engine.Status{Kind: engine.StatusIdle}, true, "Cinémoire - paused", IconIdle, "Resume uploads"},
		{"uploading", engine.Status{Kind: engine.StatusUploading, Percent: 62, Counts: counts(map[queue.State]int{queue.Uploading: 1})},
			false, "Cinémoire - 1 uploading (62%)", IconUploading, "Pause uploads"},
		{"uploading clamp", engine.Status{Kind: engine.StatusUploading, Percent: 140, Counts: counts(map[queue.State]int{queue.Uploading: 1})},
			false, "Cinémoire - 1 uploading (100%)", IconUploading, "Pause uploads"},
		{"signed out", engine.Status{Kind: engine.StatusAttention, Reason: "signed_out"}, false, "Cinémoire - signed out", IconAttention, "Pause uploads"},
		{"quota", engine.Status{Kind: engine.StatusAttention, Reason: "quota"}, false, "Cinémoire - daily quota reached", IconAttention, "Pause uploads"},
		{"failed", engine.Status{Kind: engine.StatusAttention, Reason: "failed", Counts: counts(map[queue.State]int{queue.Failed: 2})},
			false, "Cinémoire - 2 failed", IconAttention, "Pause uploads"},
		{"signed out and paused", engine.Status{Kind: engine.StatusAttention, Reason: "signed_out"}, true, "Cinémoire - signed out", IconAttention, "Resume uploads"},
	}
	for _, tc := range cases {
		v := BuildTray(tc.st, tc.paused, 5<<20)
		if v.Tooltip != tc.tooltip || v.Icon != tc.icon || v.PauseLabel != tc.pause || v.Limit != 5<<20 {
			t.Errorf("%s: got %+v", tc.name, v)
		}
	}
}

func TestTrayIcon(t *testing.T) {
	decode := func(b []byte) (w, h int, alphaAt func(x, y int) uint32) {
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		r := img.Bounds()
		return r.Dx(), r.Dy(), func(x, y int) uint32 { _, _, _, a := img.At(x, y).RGBA(); return a >> 8 }
	}
	idle := TrayIcon(IconIdle, 0, false)
	attn := TrayIcon(IconAttention, 0, false)
	w, h, alphaIdle := decode(idle)
	if w != 64 || h != 64 {
		t.Fatalf("size %dx%d", w, h)
	}
	_, _, alphaAttn := decode(attn)
	if alphaIdle(53, 53) < 250 {
		t.Error("idle icon has a hole at the badge position")
	}
	if alphaAttn(53, 53) < 250 {
		t.Error("attention icon has no red dot")
	}
	if alphaAttn(38, 38) != 0 {
		t.Error("attention dot has no transparent halo")
	}
	if alphaIdle(32, 32) < 250 {
		t.Error("idle icon has no centre mark")
	}
	if alphaIdle(0, 0) != 0 || alphaIdle(63, 0) != 0 {
		t.Error("idle icon corner is not transparent")
	}
	pix := func(b []byte, x, y int) color.NRGBA {
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
	}
	if c := pix(idle, 32, 32); c != (color.NRGBA{R: 0x8a, G: 0x1f, B: 0x2d, A: 0xff}) {
		t.Errorf("idle centre is %+v, want the brand red", c)
	}
	if c := pix(attn, 53, 53); c.R <= 0xa0 {
		t.Errorf("attention dot %+v is not brighter than the ring", c)
	}
	if up := pix(TrayIcon(IconUploading, 0, false), 32, 32); up != pix(idle, 32, 32) {
		t.Errorf("uploading icon changes the dot: %+v", up)
	}
	if bytes.Equal(idle, attn) {
		t.Error("idle and attention look the same")
	}
	seen := map[string]bool{}
	for f := 0; f < Frames; f++ {
		b := TrayIcon(IconUploading, f, false)
		decode(b)
		seen[string(b)] = true
	}
	if len(seen) != Frames {
		t.Errorf("uploading ring has %d different frames, want %d", len(seen), Frames)
	}
	if !bytes.Equal(TrayIcon(IconUploading, Frames, false), TrayIcon(IconUploading, 0, false)) ||
		!bytes.Equal(TrayIcon(IconUploading, -1, false), TrayIcon(IconUploading, Frames-1, false)) {
		t.Error("frame number does not wrap")
	}
	if !bytes.Equal(TrayIcon(IconIdle, 5, false), idle) {
		t.Error("idle icon depends on the frame")
	}
	if bytes.Equal(TrayIcon(IconIdle, 0, true), idle) {
		t.Error("dark taskbar icon equals the light one")
	}
}

func TestToastFor(t *testing.T) {
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for _, k := range []engine.NoticeKind{engine.NoticeFailure, engine.NoticeProcessingFailed, engine.NoticeSignedOut, engine.NoticeQuota} {
		tt, ok := ToastFor(engine.Notice{Kind: k, JobID: "j1", Text: engine.TextQuota, At: at})
		if !ok || tt.Title != "Cinémoire" || tt.Body != engine.TextQuota || tt.ID == "" {
			t.Errorf("kind %s: %+v %v", k, tt, ok)
		}
	}
	if _, ok := ToastFor(engine.Notice{Kind: "progress", Text: "x"}); ok {
		t.Error("an unknown kind made a toast")
	}
	if _, ok := ToastFor(engine.Notice{Kind: engine.NoticeFailure, Text: "  \n "}); ok {
		t.Error("an empty text made a toast")
	}
	long := strings.Repeat("é", 500)
	tt, _ := ToastFor(engine.Notice{Kind: engine.NoticeFailure, Text: long})
	if n := len([]rune(tt.Body)); n != maxToastBody {
		t.Errorf("long body has %d runes, want %d", n, maxToastBody)
	}
	a, _ := ToastFor(engine.Notice{Kind: engine.NoticeFailure, JobID: "j1", Text: "x", At: at})
	b, _ := ToastFor(engine.Notice{Kind: engine.NoticeFailure, JobID: "j1", Text: "x", At: at.Add(time.Nanosecond)})
	if a.ID == b.ID {
		t.Error("two notices share one toast ID")
	}
}

func job(id, title, path string, st queue.State, age int) queue.Job {
	return queue.Job{ID: id, Title: title, Path: path, State: st, CreatedAt: time.Date(2026, 12, 18, 10, age, 0, 0, time.UTC)}
}

func TestSnapshotRows(t *testing.T) {
	dir := t.TempDir()
	onDisk := filepath.Join(dir, "a.mkv")
	if err := os.WriteFile(onDisk, make([]byte, 3000), 0o600); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(dir, "gone.mkv")
	jobs := []queue.Job{
		job("q", "Queued one", onDisk, queue.Queued, 1),
		job("u", "Uploading one", onDisk, queue.Uploading, 2),
		job("p", "Processing one", gone, queue.Processing, 3),
		{ID: "d", Title: "Done one", Path: gone, State: queue.Done, VideoID: "abc123XYZ_-", Size: 860 << 20, CreatedAt: time.Date(2026, 12, 18, 10, 4, 0, 0, time.UTC)},
		{ID: "f", Title: "Failed one", Path: onDisk, State: queue.Failed, Error: "processing: YouTube rejected the video", CreatedAt: time.Date(2026, 12, 18, 10, 5, 0, 0, time.UTC)},
		job("z", "Paused one", onDisk, queue.Paused, 6),
	}
	f := newFake(jobs...)
	f.status.Counts = map[queue.State]int{queue.Uploading: 1, queue.Processing: 1, queue.Failed: 1, queue.Queued: 1, queue.Paused: 1, queue.Done: 1}
	c, _, _ := newCore(t, nil)
	if got := c.Snapshot(); len(got.Rows) != 0 || got.Limit != "none" || got.Paused {
		t.Fatalf("no engine: %+v", got)
	}
	start(t, c, f)
	c.Observe(engine.Event{Job: jobs[1], Sent: 620, Total: 1000, Speed: 18 << 20})

	s := c.Snapshot()
	if len(s.Rows) != 6 {
		t.Fatalf("rows = %d", len(s.Rows))
	}
	order := []string{"z", "f", "d", "p", "u", "q"} // newest first
	for i, id := range order {
		if s.Rows[i].ID != id {
			t.Fatalf("row %d is %s, want %s", i, s.Rows[i].ID, id)
		}
	}
	by := map[string]Row{}
	for _, r := range s.Rows {
		by[r.ID] = r
	}
	u := by["u"]
	if u.State != "uploading" || u.StateLabel != "Uploading" || u.Percent != 62 || u.Speed != "18 MB/s" || u.File != "a.mkv" || u.Size != "2.9 KB" || u.Title != "Uploading one" {
		t.Errorf("uploading row: %+v", u)
	}
	if r := by["q"]; r.StateLabel != "Queued" || !r.Remove || r.Retry || r.Detail != "Waiting in the queue" {
		t.Errorf("queued row: %+v", r)
	}
	if r := by["p"]; r.StateLabel != "Processing" || r.Detail != "YouTube is processing" || r.Remove || r.Retry || r.Size != "0 B" {
		t.Errorf("processing row: %+v", r)
	}
	if r := by["d"]; r.StateLabel != "Done" || r.Detail != "Moved to Recycle Bin" || !r.Open || r.Size != "860 MB" || r.Remove {
		t.Errorf("done row: %+v", r)
	}
	if r := by["f"]; r.StateLabel != "Failed" || !r.Retry || !r.Remove || r.Detail != "Processing failed: YouTube rejected the video Local file kept." {
		t.Errorf("failed row: %+v", r)
	}
	if r := by["z"]; r.StateLabel != "Paused" || !r.Retry || r.Remove {
		t.Errorf("paused row: %+v", r)
	}
	if want := "1 uploading - 1 processing - 1 queued - 1 paused - 1 failed"; s.Footer != want {
		t.Errorf("footer = %q, want %q", s.Footer, want)
	}
	if s.PauseLabel != "Pause all" || s.Paused {
		t.Errorf("pause: %+v", s)
	}
}

func TestSnapshotHeaderAndEmpty(t *testing.T) {
	f := newFake()
	f.status.Counts = map[queue.State]int{}
	f.status.Reason = "quota"
	c, _, _ := newCore(t, nil)
	start(t, c, f)
	if err := c.SetLimit(5 << 20); err != nil {
		t.Fatal(err)
	}
	c.TogglePause()
	s := c.Snapshot()
	if !s.Paused || s.Limit != "5 MB/s" || s.PauseLabel != "Resume all" || s.Notice != "Daily quota reached" ||
		s.Footer != "Nothing active" || s.Rows == nil || len(s.Rows) != 0 {
		t.Errorf("%+v", s)
	}
	b, _ := json.Marshal(s)
	if !strings.Contains(string(b), `"rows":[]`) {
		t.Errorf("empty rows must encode as [], got %s", b)
	}
}

func TestProgressFallbackAndClear(t *testing.T) {
	j := job("u", "T", "x.mkv", queue.Uploading, 1)
	f := newFake(j)
	f.status.Counts = map[queue.State]int{queue.Uploading: 1}
	f.status.Percent = 40
	c, _, _ := newCore(t, nil)
	start(t, c, f)
	if r := c.Snapshot().Rows[0]; r.Percent != 40 || r.Speed != "" {
		t.Errorf("fallback: %+v", r)
	}
	c.Observe(engine.Event{Job: j, Sent: 1, Total: 4, Speed: 1 << 20})
	if r := c.Snapshot().Rows[0]; r.Percent != 25 || r.Speed != "1.0 MB/s" {
		t.Errorf("event: %+v", r)
	}
	j.State = queue.Processing
	c.Observe(engine.Event{Job: j})
	f.mu.Lock()
	f.jobs[0].State = queue.Processing
	f.mu.Unlock()
	if r := c.Snapshot().Rows[0]; r.Percent != 0 || r.Speed != "" {
		t.Errorf("after upload: %+v", r)
	}
}

func TestActionsAreGuarded(t *testing.T) {
	jobs := []queue.Job{
		job("q", "Q", "q.mkv", queue.Queued, 1), job("f", "F", "f.mkv", queue.Failed, 2),
		job("u", "U", "u.mkv", queue.Uploading, 3), job("z", "Z", "z.mkv", queue.Paused, 4),
		{ID: "d", Title: "D", Path: "d.mkv", State: queue.Done, VideoID: "vid12345"},
		{ID: "bad", Title: "B", Path: "b.mkv", State: queue.Done, VideoID: "x\"; calc"},
	}
	f := newFake(jobs...)
	c, _, opened := newCore(t, nil)
	api := NewQueueAPI(c)
	if r := api.Retry("f"); r.OK {
		t.Error("retry works with no engine")
	}
	start(t, c, f)

	if !api.Retry("f").OK || !api.Retry("z").OK {
		t.Error("retry failed or paused row refused")
	}
	for _, id := range []string{"q", "u", "d", "nope"} {
		if api.Retry(id).OK {
			t.Errorf("retry %s allowed", id)
		}
	}
	if !api.Remove("q").OK || !api.Remove("f").OK {
		t.Error("remove queued or failed refused")
	}
	for _, id := range []string{"u", "d", "z", "nope"} {
		if api.Remove(id).OK {
			t.Errorf("remove %s allowed", id)
		}
	}
	f.mu.Lock()
	r, d := f.retried, f.removed
	f.mu.Unlock()
	if strings.Join(r, ",") != "f,z" || strings.Join(d, ",") != "q,f" {
		t.Errorf("engine calls: retried %v removed %v", r, d)
	}
	f.removeEr = engine.ErrBusy
	if got := api.Remove("q"); got.OK || got.Message != "This item is being worked on." {
		t.Errorf("busy: %+v", got)
	}

	if !api.OpenVideo("d").OK || len(*opened) != 1 || (*opened)[0] != "https://www.youtube.com/watch?v=vid12345" {
		t.Errorf("open: %v", *opened)
	}
	for _, id := range []string{"bad", "q", "nope"} {
		if api.OpenVideo(id).OK {
			t.Errorf("open %s allowed", id)
		}
	}
	if len(*opened) != 1 {
		t.Errorf("opened %v", *opened)
	}
}

func TestVideoURL(t *testing.T) {
	if VideoURL("dQw4w9WgXcQ") != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" {
		t.Error("good ID refused")
	}
	for _, bad := range []string{"", "short", "a b c d e f g", "id&x=1", "id/../x", "id?x", "https://evil.example/x", strings.Repeat("a", 40)} {
		if VideoURL(bad) != "" {
			t.Errorf("VideoURL(%q) allowed", bad)
		}
	}
}

func TestPauseToggleAndTray(t *testing.T) {
	f := newFake()
	c, _, _ := newCore(t, nil)
	if v := c.Tray(); v.Tooltip != "Cinémoire - idle" || v.PauseLabel != "Pause uploads" {
		t.Errorf("no engine: %+v", v)
	}
	c.TogglePause() // no engine: nothing happens
	start(t, c, f)
	c.TogglePause()
	if !f.Paused() || c.Tray().PauseLabel != "Resume uploads" {
		t.Error("pause did not take")
	}
	c.TogglePause()
	if f.Paused() || c.Tray().PauseLabel != "Pause uploads" {
		t.Error("resume did not take")
	}
	if c.Uploading() {
		t.Error("uploading with no upload")
	}
	f.mu.Lock()
	f.status.Counts = map[queue.State]int{queue.Uploading: 1}
	f.mu.Unlock()
	if !c.Uploading() {
		t.Error("not uploading with an upload")
	}
}

func TestBandwidthLimitPersists(t *testing.T) {
	f := newFake()
	c, path, _ := newCore(t, nil)
	if err := wizard.SaveSettings(path, wizard.Settings{Folder: "x", WizardDone: true}); err != nil {
		t.Fatal(err)
	}
	if got := c.Limit(); got != 0 {
		t.Fatalf("default limit %d", got)
	}
	start(t, c, f)
	if r := c.SetLimitText("3,5"); !r.OK {
		t.Fatalf("%+v", r)
	}
	if f.limit != 3<<20+1<<19 || wizard.LoadBandwidthLimit(path) != f.limit {
		t.Errorf("engine %d, file %d", f.limit, wizard.LoadBandwidthLimit(path))
	}
	if r := c.SetLimitText("lots"); r.OK || r.Message == "" || f.limit != 3<<20+1<<19 {
		t.Errorf("bad text accepted: %+v", r)
	}
	if err := c.SetLimit(0); err != nil || f.limit != 0 || wizard.LoadBandwidthLimit(path) != 0 {
		t.Error("no limit not applied")
	}
	// Other keys stay, and the file holds nothing but plain settings.
	set, _ := wizard.LoadSettings(path)
	if set.Folder != "x" || !set.WizardDone {
		t.Errorf("wizard keys lost: %+v", set)
	}
	raw, _ := os.ReadFile(path)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["bandwidth_limit"]; !ok {
		t.Errorf("key bandwidth_limit missing: %s", raw)
	}

	// A new start applies the saved limit.
	_ = c.SetLimit(5 << 20)
	f2 := newFake()
	if err := c.Start(context.Background(), func() (Engine, error) { return f2, nil }); err != nil {
		t.Fatal(err)
	}
	<-f2.ran
	if f2.limit != 5<<20 {
		t.Errorf("new engine limit %d", f2.limit)
	}
	<-f.stopped // the first engine was stopped by the second Start
	c2, _ := New(Options{SettingsPath: path, OpenURL: func(string) error { return nil }})
	if c2.Limit() != 5<<20 {
		t.Errorf("limit after restart %d", c2.Limit())
	}
}

func TestNoticesBecomeOneToastEach(t *testing.T) {
	var mu sync.Mutex
	var got []Toast
	c, _, _ := newCore(t, func(tt Toast) { mu.Lock(); got = append(got, tt); mu.Unlock() })
	f := newFake()
	start(t, c, f)
	at := time.Now()
	f.notes <- engine.Notice{Kind: engine.NoticeFailure, JobID: "a", Text: engine.TextNetworkLost, At: at}
	f.notes <- engine.Notice{Kind: "other", Text: "ignored"}
	f.notes <- engine.Notice{Kind: engine.NoticeSignedOut, Text: engine.TextSignedOut, At: at}
	f.notes <- engine.Notice{Kind: engine.NoticeQuota, Text: engine.TextQuota, At: at}
	f.notes <- engine.Notice{Kind: engine.NoticeProcessingFailed, JobID: "b", Text: "Processing failed: x The local file was kept.", At: at}
	c.Stop() // waits for the pumps, so every notice is handled
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 4 {
		t.Fatalf("%d toasts, want 4: %+v", len(got), got)
	}
	ids := map[string]bool{}
	for _, tt := range got {
		ids[tt.ID] = true
	}
	if len(ids) != 4 {
		t.Error("toast IDs repeat")
	}
}

func TestChangesAreMerged(t *testing.T) {
	c, _, _ := newCore(t, nil)
	var mu sync.Mutex
	n := 0
	c.OnChange(func() { mu.Lock(); n++; mu.Unlock() })
	j := job("u", "T", "x", queue.Uploading, 1)
	for i := 0; i < 50; i++ {
		c.Observe(engine.Event{Job: j, Sent: int64(i), Total: 100})
	}
	time.Sleep(60 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if n < 1 || n > 3 {
		t.Errorf("50 events made %d callbacks", n)
	}
}

func TestStartErrorAndStop(t *testing.T) {
	c, _, _ := newCore(t, nil)
	if err := c.Start(context.Background(), func() (Engine, error) { return nil, errors.New("no") }); err == nil || c.Running() {
		t.Error("a failed build left an engine")
	}
	f := newFake()
	start(t, c, f)
	if !c.Running() {
		t.Error("not running")
	}
	c.SignedIn()
	f.mu.Lock()
	si := f.signedIn
	f.mu.Unlock()
	if si != 1 {
		t.Errorf("SignedIn calls %d", si)
	}
	c.Stop()
	select {
	case <-f.stopped:
	default:
		t.Error("engine run not stopped")
	}
	if c.Running() {
		t.Error("running after Stop")
	}
	c.Stop() // twice is fine
}

func TestLimitAPI(t *testing.T) {
	c, _, _ := newCore(t, nil)
	api := NewLimitAPI(c)
	if api.Current() != "" {
		t.Error("current not empty")
	}
	if !api.Apply("2.5").OK || api.Current() != "2.5" {
		t.Errorf("current %q", api.Current())
	}
	if api.Apply("x").OK {
		t.Error("bad text accepted")
	}
}
