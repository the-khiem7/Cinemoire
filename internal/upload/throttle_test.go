package upload

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestLimiterThrottleAccuracy(t *testing.T) {
	const size = 1 << 20
	const rate = 400 * 1024
	f := newFake(t)
	c := cfg(f, mkFile(t, size))
	var wired atomic.Int64
	c.Limiter = NewLimiter(rate)
	c.OnWire = func(n int) { wired.Add(int64(n)) }
	start := time.Now()
	if _, err := run(t, c); err != nil {
		t.Fatal(err)
	}
	got := time.Since(start).Seconds()
	// The first piece (at most 32 KiB) goes out at once; the rest is paced.
	want := float64(size-32*1024) / rate
	if got < want*0.9 || got > want*1.1+0.1 {
		t.Fatalf("took %.2fs, want %.2fs within 10%%", got, want)
	}
	if wired.Load() != size {
		t.Fatalf("OnWire saw %d bytes, want %d", wired.Load(), size)
	}
}

func TestLimiterZeroIsUnlimitedAndRateChanges(t *testing.T) {
	l := NewLimiter(0)
	if d := l.reserve(1 << 20); d != 0 {
		t.Fatalf("unlimited reserve waits %v", d)
	}
	l.SetRate(1000)
	if l.Rate() != 1000 {
		t.Fatal("rate not set")
	}
	l.reserve(500)
	if d := l.reserve(500); d < 400*time.Millisecond || d > 600*time.Millisecond {
		t.Fatalf("second reserve waits %v, want about 0.5s", d)
	}
	l.SetRate(-5)
	if l.Rate() != 0 {
		t.Fatal("negative rate is not no-limit")
	}
}

func TestShouldPauseStopsAtChunkAndResumes(t *testing.T) {
	f := newFake(t)
	c := cfg(f, mkFile(t, 4*ChunkMultiple))
	var pause atomic.Bool
	chunks := 0
	c.ShouldPause = func() bool { return pause.Load() }
	c.OnProgress = func(sent, total int64) {
		chunks++
		if chunks == 2 {
			pause.Store(true) // pause after the second acknowledgement
		}
	}
	_, err := run(t, c)
	if !errors.Is(err, ErrPaused) {
		t.Fatalf("err = %v, want ErrPaused", err)
	}
	f.mu.Lock()
	sent := int64(len(f.data))
	f.mu.Unlock()
	if sent == 0 || sent >= 4*ChunkMultiple {
		t.Fatalf("server has %d bytes after pause", sent)
	}
	pause.Store(false)
	if _, err := run(t, c); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.starts != 1 {
		t.Fatalf("starts = %d, want the same session", f.starts)
	}
	var total int64
	for _, ch := range f.chunks {
		total += ch[1]
	}
	if total != 4*ChunkMultiple {
		t.Fatalf("bytes sent = %d, want each byte once (%d)", total, 4*ChunkMultiple)
	}
}

func TestQuotaIs403WithReason(t *testing.T) {
	for _, reason := range []string{"quotaExceeded", "uploadLimitExceeded"} {
		f := newFake(t)
		f.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"errors":[{"reason":"` + reason + `"}]}}`))
		})
		_, err := run(t, cfg(f, mkFile(t, 1000)))
		var qe *QuotaError
		if !errors.Is(err, ErrQuota) || !errors.As(err, &qe) || qe.Reason != reason {
			t.Fatalf("%s: err = %v", reason, err)
		}
	}
}

func TestOther403IsPlainError(t *testing.T) {
	f := newFake(t)
	f.fail = func(*http.Request, int) int { return http.StatusForbidden }
	_, err := run(t, cfg(f, mkFile(t, 1000)))
	if err == nil || errors.Is(err, ErrQuota) {
		t.Fatalf("err = %v", err)
	}
}

type failTransport struct{ err error }

func (f failTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

func TestPermanentErrorIsNotRetried(t *testing.T) {
	sentinel := errors.New("signed out")
	var calls atomic.Int32
	c := cfg(newFake(t), mkFile(t, 1000))
	c.Client = &http.Client{Transport: failTransport{sentinel}}
	c.Permanent = func(err error) bool { return errors.Is(err, sentinel) }
	c.Sleep = func(context.Context, time.Duration) error { calls.Add(1); return nil }
	_, err := run(t, c)
	if !errors.Is(err, sentinel) || calls.Load() != 0 {
		t.Fatalf("err = %v, sleeps = %d", err, calls.Load())
	}
}

func TestOnRetryReportsNetworkOnly(t *testing.T) {
	f := newFake(t)
	f.fail = func(_ *http.Request, n int) int {
		if n == 1 {
			return http.StatusServiceUnavailable
		}
		return 0
	}
	c := cfg(f, mkFile(t, 1000))
	var net []bool
	c.OnRetry = func(_ error, network bool) { net = append(net, network) }
	if _, err := run(t, c); err != nil {
		t.Fatal(err)
	}
	if len(net) != 1 || net[0] {
		t.Fatalf("retry reports = %v, want one non-network", net)
	}
}

func TestRetryNetworkHasNoLimit(t *testing.T) {
	f := newFake(t)
	var calls atomic.Int32
	f.fail = nil
	c := cfg(f, mkFile(t, 1000))
	inner := c.Client.Transport
	c.Client = &http.Client{Transport: roundFunc(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) <= 30 {
			return nil, errors.New("network is down")
		}
		return inner.RoundTrip(r)
	})}
	c.RetryNetwork = true
	if _, err := run(t, c); err != nil {
		t.Fatalf("err = %v", err)
	}
	// Without the option the same outage gives up.
	calls.Store(0)
	c.RetryNetwork = false
	if _, err := run(t, c); err == nil {
		t.Fatal("expected give-up without RetryNetwork")
	}
}

type roundFunc func(*http.Request) (*http.Response, error)

func (f roundFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFileReadErrorIsNotNetwork(t *testing.T) {
	boom := errors.New("disk gone")
	fr := &fileReader{src: errReader{boom}}
	if _, err := fr.Read(make([]byte, 4)); !errors.Is(err, boom) || !errors.Is(fr.err, boom) {
		t.Fatalf("err = %v, kept = %v", err, fr.err)
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }
