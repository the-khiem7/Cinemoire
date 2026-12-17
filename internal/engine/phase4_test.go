package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cinemoire/internal/auth"
	"cinemoire/internal/processing"
	"cinemoire/internal/queue"
)

const kb = 1024

// bigFile writes a file of n bytes.
func (r *rig) bigFile(name string, n int) string {
	r.t.Helper()
	p := filepath.Join(r.dir, name)
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i * 13)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		r.t.Fatal(err)
	}
	return p
}

// noticeLog collects notices and checks that only the four allowed kinds occur.
type noticeLog struct {
	t  *testing.T
	ch <-chan Notice
}

func watchNotices(t *testing.T, e *Engine) *noticeLog {
	ch, unsub := e.SubscribeNotices()
	t.Cleanup(unsub)
	return &noticeLog{t: t, ch: ch}
}

func (n *noticeLog) drain() []Notice {
	var out []Notice
	for {
		select {
		case x := <-n.ch:
			switch x.Kind {
			case NoticeFailure, NoticeProcessingFailed, NoticeSignedOut, NoticeQuota:
			default:
				n.t.Errorf("notice kind %q is not one of the four allowed", x.Kind)
			}
			if x.Text == "" {
				n.t.Errorf("notice %q has no text", x.Kind)
			}
			out = append(out, x)
		default:
			return out
		}
	}
}

func count(ns []Notice, k NoticeKind) int {
	c := 0
	for _, n := range ns {
		if n.Kind == k {
			c++
		}
	}
	return c
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestPauseAtNextChunkThenResumeSameSession(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("processed", "")
	r.cfg.ChunkSize = 256 * kb
	r.cfg.StateDir = t.TempDir()
	r.cfg.BandwidthLimit = 512 * kb // one chunk takes about half a second
	p := r.bigFile("a.mkv", 1024*kb)
	e, _, _ := r.start()
	evs, unsub := e.Subscribe()
	defer unsub()
	job, _, _ := e.Add(p)

	waitFor(t, "first progress", func() bool {
		for {
			select {
			case ev := <-evs:
				if ev.Job.ID == job.ID && ev.Sent > 0 {
					return true
				}
			default:
				return false
			}
		}
	})
	e.Pause()
	j := waitState(t, e, job.ID, queue.Paused)
	if e.State() != StatePaused {
		t.Fatalf("engine state %s", e.State())
	}
	off := r.srv.Offset()
	if off <= 0 || off >= 1024*kb || off%(256*kb) != 0 {
		t.Fatalf("server offset after pause = %d, want a chunk boundary inside the file", off)
	}
	// The state file keeps the acknowledged offset.
	b, err := os.ReadFile(filepath.Join(r.cfg.StateDir, j.ID+".upload.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st struct{ Offset int64 }
	if err := json.Unmarshal(b, &st); err != nil || st.Offset != off {
		t.Fatalf("state offset = %d (%v), server = %d", st.Offset, err, off)
	}
	time.Sleep(150 * time.Millisecond)
	if got := r.srv.Offset(); got != off {
		t.Fatalf("upload went on while paused: %d -> %d", off, got)
	}

	e.SetBandwidthLimit(0)
	e.Resume()
	waitState(t, e, job.ID, queue.Done)

	ss := r.srv.Snapshot()
	if len(ss) != 1 {
		t.Fatalf("sessions = %d, want the same session", len(ss))
	}
	var committed int64
	for _, rg := range ss[0].Ranges {
		if rg.Overlap != 0 || rg.Aborted {
			t.Fatalf("bytes sent twice or cut: %+v", rg)
		}
		committed += rg.Committed
	}
	if committed != 1024*kb || !ss[0].Done {
		t.Fatalf("committed %d, done %v", committed, ss[0].Done)
	}
}

func TestProgressEventsCarrySpeed(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("processed", "")
	r.cfg.ChunkSize = 256 * kb
	r.cfg.BandwidthLimit = 512 * kb
	p := r.bigFile("a.mkv", 1024*kb)
	e, _, _ := r.start()
	evs, unsub := e.Subscribe()
	defer unsub()
	job, _, _ := e.Add(p)
	var maxSpeed, lastSent, total int64
	deadline := time.After(10 * time.Second)
loop:
	for {
		select {
		case ev := <-evs:
			if ev.Job.ID != job.ID {
				continue
			}
			if ev.Sent < lastSent && ev.Sent != 0 {
				t.Fatalf("sent went back: %d -> %d", lastSent, ev.Sent)
			}
			if ev.Sent != 0 {
				lastSent = ev.Sent
			}
			total = max(total, ev.Total)
			maxSpeed = max(maxSpeed, ev.Speed)
			if ev.Job.State == queue.Processing || ev.Job.State == queue.Done {
				break loop
			}
		case <-deadline:
			t.Fatal("no end of upload")
		}
	}
	if total != 1024*kb {
		t.Errorf("total = %d", total)
	}
	// Limit 512 KiB/s: the smoothed speed must be near it, never far above.
	if maxSpeed < 200*kb || maxSpeed > 700*kb {
		t.Errorf("speed = %d B/s, want about %d", maxSpeed, 512*kb)
	}
}

func TestMeterWindow(t *testing.T) {
	t0 := time.Unix(1000, 0)
	m := newMeter(t0)
	for i := 1; i <= 10; i++ { // 100 KB every second
		m.add(t0.Add(time.Duration(i)*time.Second), 100*1000)
	}
	now := t0.Add(10 * time.Second)
	if s := m.speed(now); s < 95_000 || s > 105_000 {
		t.Fatalf("steady speed = %d", s)
	}
	// A stall: after 5 more silent seconds the average is zero.
	if s := m.speed(now.Add(6 * time.Second)); s != 0 {
		t.Fatalf("speed after a stall = %d", s)
	}
}

func TestBandwidthLimitChangesWhileRunning(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("processed", "")
	r.cfg.ChunkSize = 256 * kb
	p := r.bigFile("a.mkv", 1024*kb)
	e, _, _ := r.start()
	if e.BandwidthLimit() != 0 {
		t.Fatal("default is not unlimited")
	}
	e.SetBandwidthLimit(256 * kb)
	if e.BandwidthLimit() != 256*kb {
		t.Fatal("limit not stored")
	}
	start := time.Now()
	job, _, _ := e.Add(p)
	time.Sleep(600 * time.Millisecond)
	e.SetBandwidthLimit(0) // lifted in the middle of the upload
	waitState(t, e, job.ID, queue.Done)
	// At 256 KiB/s the file would need 4 s; lifting the limit after 0.6 s ends it much sooner.
	if d := time.Since(start); d > 2500*time.Millisecond {
		t.Fatalf("took %v, the lifted limit did not apply", d)
	}
}

// switchTransport answers with ErrSignedOut while out is set.
type switchTransport struct {
	out  atomic.Bool
	next http.RoundTripper
}

func (s *switchTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if s.out.Load() {
		return nil, auth.ErrSignedOut
	}
	return s.next.RoundTrip(r)
}

func TestSignedOutKeepsJobQueuedAndWaits(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("processed", "")
	tr := &switchTransport{next: r.cfg.Client.Transport}
	tr.out.Store(true)
	r.cfg.Client = &http.Client{Transport: tr}
	p := r.file("a.mkv")
	e, _, _ := r.start()
	notices := watchNotices(t, e)
	evs, unsub := e.Subscribe()
	defer unsub()
	job, _, _ := e.Add(p)

	waitFor(t, "signed-out state", func() bool { return e.State() == StateSignedOut })
	j := e.Jobs()[0]
	if j.State != queue.Queued || j.Error != "signed out" {
		t.Fatalf("job = %s %q", j.State, j.Error)
	}
	sawCond := false
	for len(evs) > 0 {
		if ev := <-evs; ev.Condition == CondSignedOut {
			sawCond = true
		}
	}
	if !sawCond {
		t.Error("no signed_out event")
	}
	st := e.Status()
	if st.Kind != StatusAttention || st.Reason != "signed_out" || st.Engine != StateSignedOut {
		t.Fatalf("status = %+v", st)
	}
	time.Sleep(100 * time.Millisecond) // it must not retry by itself
	if j := e.Jobs()[0]; j.State != queue.Queued || j.Attempts != 0 {
		t.Fatalf("job retried while signed out: %s attempts %d", j.State, j.Attempts)
	}
	ns := notices.drain()
	if len(ns) != 1 || ns[0].Kind != NoticeSignedOut || ns[0].JobID != job.ID {
		t.Fatalf("notices = %+v", ns)
	}

	tr.out.Store(false)
	e.SignedIn()
	waitState(t, e, job.ID, queue.Done)
	if e.State() != StateRunning {
		t.Fatalf("state after sign-in = %s", e.State())
	}
	if ns := notices.drain(); len(ns) != 0 {
		t.Fatalf("notices after sign-in: %+v", ns)
	}
}

// signedOutFetch is a status fetcher whose sign-in is gone.
type signedOutFetch struct{ out atomic.Bool }

func (f *signedOutFetch) Status(ctx context.Context, id string) (processing.Status, error) {
	if f.out.Load() {
		return processing.Status{}, errors.Join(errors.New("poll"), auth.ErrSignedOut)
	}
	return processing.Status{UploadStatus: "processed", PrivacyStatus: "private"}, nil
}

func TestSignedOutWhileProcessingKeepsProcessing(t *testing.T) {
	r := newRig(t)
	f := &signedOutFetch{}
	f.out.Store(true)
	r.cfg.Fetcher = f
	p := r.file("a.mkv")
	e, _, _ := r.start()
	notices := watchNotices(t, e)
	job, _, _ := e.Add(p)
	waitFor(t, "signed-out state", func() bool { return e.State() == StateSignedOut })
	if j := e.Jobs()[0]; j.State != queue.Processing || j.VideoID == "" {
		t.Fatalf("job = %+v", j)
	}
	if !exists(p) {
		t.Fatal("file moved while signed out")
	}
	if ns := notices.drain(); len(ns) != 1 || ns[0].Kind != NoticeSignedOut {
		t.Fatalf("notices = %+v", ns)
	}
	f.out.Store(false)
	e.SignedIn()
	waitState(t, e, job.ID, queue.Done)
}

func quotaWrap(reason *atomic.Value, hits *atomic.Int32) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if rs, _ := reason.Load().(string); rs != "" && req.Method == http.MethodPost {
				hits.Add(1)
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":403,"errors":[{"reason":"` + rs + `"}]}}`))
				return
			}
			next.ServeHTTP(w, req)
		})
	}
}

func TestQuotaKeepsJobQueuedRetriesLater(t *testing.T) {
	for _, why := range []string{"quotaExceeded", "uploadLimitExceeded"} {
		t.Run(why, func(t *testing.T) {
			var reason atomic.Value
			var hits atomic.Int32
			reason.Store(why)
			r := newRigWrap(t, quotaWrap(&reason, &hits))
			r.fetcher.set("processed", "")
			r.cfg.QuotaWait = 60 * time.Millisecond
			p := r.file("a.mkv")
			e, _, _ := r.start()
			notices := watchNotices(t, e)
			evs, unsub := e.Subscribe()
			defer unsub()
			job, _, _ := e.Add(p)

			waitFor(t, "two quota hits", func() bool { return hits.Load() >= 2 })
			if j := e.Jobs()[0]; j.State == queue.Failed {
				t.Fatalf("quota failed the job: %+v", j)
			}
			st := e.Status()
			if st.Kind != StatusAttention || st.Reason != "quota" {
				t.Fatalf("status = %+v", st)
			}
			conds := 0
			for len(evs) > 0 {
				if ev := <-evs; ev.Condition == CondQuota {
					conds++
				}
			}
			if conds != 1 {
				t.Errorf("quota events = %d, want 1 per episode", conds)
			}
			ns := notices.drain()
			if len(ns) != 1 || ns[0].Kind != NoticeQuota {
				t.Fatalf("notices = %+v", ns)
			}

			reason.Store("")
			waitState(t, e, job.ID, queue.Done)
			if ns := notices.drain(); len(ns) != 0 {
				t.Fatalf("notices after recovery: %+v", ns)
			}
		})
	}
}

func TestQuotaWaitStaysQuietBetweenRetries(t *testing.T) {
	var reason atomic.Value
	var hits atomic.Int32
	reason.Store("quotaExceeded")
	r := newRigWrap(t, quotaWrap(&reason, &hits))
	r.cfg.QuotaWait = time.Hour
	e, _, _ := r.start()
	e.Add(r.file("a.mkv"))
	waitFor(t, "quota wait", func() bool { return e.State() == StateQuotaWait })
	time.Sleep(150 * time.Millisecond)
	if hits.Load() != 1 {
		t.Fatalf("requests during the wait: %d", hits.Load())
	}
	// Resume ends the wait early.
	reason.Store("")
	r.fetcher.set("processed", "")
	e.Resume()
	waitFor(t, "done", func() bool { return e.Jobs()[0].State == queue.Done })
}

func TestNetworkLostEventOncePerOutage(t *testing.T) {
	var drops atomic.Int32
	wrap := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if drops.Add(1) <= 3 {
				panic(http.ErrAbortHandler) // cut the connection
			}
			next.ServeHTTP(w, req)
		})
	}
	r := newRigWrap(t, wrap)
	r.fetcher.set("processed", "")
	e, _, _ := r.start()
	notices := watchNotices(t, e)
	evs, unsub := e.Subscribe()
	defer unsub()
	job, _, _ := e.Add(r.file("a.mkv"))
	waitState(t, e, job.ID, queue.Done)

	conds := 0
	for len(evs) > 0 {
		if ev := <-evs; ev.Condition == CondNetwork {
			conds++
		}
	}
	if conds != 1 {
		t.Errorf("network events = %d, want 1", conds)
	}
	ns := notices.drain()
	if len(ns) != 1 || ns[0].Kind != NoticeFailure || ns[0].Text != "Upload failed: network lost. Will retry automatically." {
		t.Fatalf("notices = %+v", ns)
	}
}

func TestUploadErrorFailsJobWithReason(t *testing.T) {
	wrap := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			http.Error(w, "bad request body", http.StatusBadRequest)
		})
	}
	r := newRigWrap(t, wrap)
	e, _, _ := r.start()
	notices := watchNotices(t, e)
	job, _, _ := e.Add(r.file("a.mkv"))
	j := waitState(t, e, job.ID, queue.Failed)
	if !strings.Contains(j.Error, "HTTP 400") {
		t.Fatalf("reason = %q", j.Error)
	}
	ns := notices.drain()
	if len(ns) != 1 || ns[0].Kind != NoticeFailure || ns[0].JobID != job.ID || !strings.Contains(ns[0].Text, "HTTP 400") {
		t.Fatalf("notices = %+v", ns)
	}
	if st := e.Status(); st.Kind != StatusAttention || st.Reason != "failed" || st.Counts[queue.Failed] != 1 {
		t.Fatalf("status = %+v", st)
	}
}

func TestProcessingFailedNoticeKeepsFile(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("failed", "bad codec")
	p := r.file("a.mkv")
	e, _, _ := r.start()
	notices := watchNotices(t, e)
	job, _, _ := e.Add(p)
	waitState(t, e, job.ID, queue.Failed)
	ns := notices.drain()
	if len(ns) != 1 || ns[0].Kind != NoticeProcessingFailed || !strings.Contains(ns[0].Text, "bad codec") {
		t.Fatalf("notices = %+v", ns)
	}
	if !exists(p) {
		t.Fatal("file not kept")
	}
}

func TestRecycleErrorNoticeIsFailure(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("processed", "")
	r.cfg.Recycle = func(string) error { return errors.New("locked") }
	e, _, _ := r.start()
	notices := watchNotices(t, e)
	job, _, _ := e.Add(r.file("a.mkv"))
	waitState(t, e, job.ID, queue.Failed)
	if ns := notices.drain(); len(ns) != 1 || ns[0].Kind != NoticeFailure {
		t.Fatalf("notices = %+v", ns)
	}
}

func TestSuccessAndPauseGiveNoNotice(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("processed", "")
	r.cfg.ChunkSize = 256 * kb
	r.cfg.BandwidthLimit = 1024 * kb
	e, _, _ := r.start()
	notices := watchNotices(t, e)
	job, _, _ := e.Add(r.bigFile("a.mkv", 768*kb))
	time.Sleep(100 * time.Millisecond)
	e.Pause()
	waitState(t, e, job.ID, queue.Paused)
	e.SetBandwidthLimit(0)
	e.Resume()
	waitState(t, e, job.ID, queue.Done)
	if ns := notices.drain(); len(ns) != 0 {
		t.Fatalf("toasts for pause, resume or success: %+v", ns)
	}
}

func TestStatusSummary(t *testing.T) {
	r := newRig(t)
	r.fetcher.set("processed", "")
	r.cfg.ChunkSize = 256 * kb
	r.cfg.BandwidthLimit = 512 * kb
	e, _, _ := r.start()
	st := e.Status()
	if st.Kind != StatusIdle || st.Engine != StateRunning || len(st.Counts) != 6 {
		t.Fatalf("idle status = %+v", st)
	}
	job, _, _ := e.Add(r.bigFile("a.mkv", 1024*kb))
	waitState(t, e, job.ID, queue.Uploading)
	waitFor(t, "percent", func() bool { return e.Status().Percent > 0 })
	st = e.Status()
	if st.Kind != StatusUploading || st.Counts[queue.Uploading] != 1 || st.Percent <= 0 || st.Percent > 100 {
		t.Fatalf("uploading status = %+v", st)
	}
	e.SetBandwidthLimit(0)
	waitState(t, e, job.ID, queue.Done)
	waitFor(t, "idle", func() bool { return e.Status().Kind == StatusIdle })
	if c := e.Status().Counts; c[queue.Done] != 1 {
		t.Fatalf("counts = %+v", c)
	}
	if err := e.Remove("nope"); !errors.Is(err, queue.ErrNotFound) {
		t.Fatalf("Remove unknown = %v", err)
	}
}

func dropper(n int32, drops *atomic.Int32) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if drops.Add(1) <= n {
				panic(http.ErrAbortHandler) // cut the connection
			}
			next.ServeHTTP(w, req)
		})
	}
}

func TestLongOutageNeverFailsJob(t *testing.T) {
	var drops atomic.Int32
	r := newRigWrap(t, dropper(40, &drops)) // far more than the 8 retries of a normal backoff
	r.fetcher.set("processed", "")
	r.cfg.ChunkSize = 256 * kb
	p := r.bigFile("a.mkv", 512*kb)
	e, _, _ := r.start()
	notices := watchNotices(t, e)
	evs, unsub := e.Subscribe()
	defer unsub()
	job, _, _ := e.Add(p)
	waitState(t, e, job.ID, queue.Done)
	if drops.Load() <= 40 {
		t.Fatalf("outage ended early: %d requests", drops.Load())
	}
	conds := 0
	for len(evs) > 0 {
		ev := <-evs
		if ev.Job.State == queue.Failed {
			t.Fatalf("job failed during an outage: %+v", ev.Job)
		}
		if ev.Condition == CondNetwork {
			conds++
		}
	}
	if conds != 1 {
		t.Errorf("network events = %d, want 1", conds)
	}
	if ns := notices.drain(); len(ns) != 1 || ns[0].Text != TextNetworkLost {
		t.Fatalf("notices = %+v", ns)
	}
	if ss := r.srv.Snapshot(); len(ss) != 1 || !ss[0].Done {
		t.Fatalf("sessions = %+v", ss)
	}
}

func TestPauseDuringOutageIsNotHeldByBackoff(t *testing.T) {
	var drops atomic.Int32
	r := newRigWrap(t, dropper(1<<30, &drops)) // the network never returns
	r.cfg.Sleep = nil
	r.cfg.Backoff.Initial = time.Hour // a real, very long wait
	r.cfg.Backoff.Max = time.Hour
	e, _, _ := r.start()
	job, _, _ := e.Add(r.file("a.mkv"))
	waitFor(t, "first drop", func() bool { return drops.Load() >= 1 })
	time.Sleep(50 * time.Millisecond)
	if j := e.Jobs()[0]; j.State != queue.Uploading {
		t.Fatalf("job = %s during outage", j.State)
	}
	e.Pause()
	waitState(t, e, job.ID, queue.Paused)
}

func TestQuotaAndSignedOutDoNotCountAttempts(t *testing.T) {
	var reason atomic.Value
	var hits atomic.Int32
	reason.Store("quotaExceeded")
	r := newRigWrap(t, quotaWrap(&reason, &hits))
	r.fetcher.set("processed", "")
	r.cfg.QuotaWait = 30 * time.Millisecond
	e, _, _ := r.start()
	job, _, _ := e.Add(r.file("a.mkv"))
	waitFor(t, "four quota hits", func() bool { return hits.Load() >= 4 })
	if j := e.Jobs()[0]; j.Attempts > 1 {
		t.Fatalf("attempts grew on quota retries: %d", j.Attempts)
	}
	reason.Store("")
	j := waitState(t, e, job.ID, queue.Done)
	if j.Attempts != 1 {
		t.Fatalf("attempts after success = %d, want 1", j.Attempts)
	}
}
