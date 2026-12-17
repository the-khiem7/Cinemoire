package upload

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"
)

// ErrPaused is returned by Run when Config.ShouldPause asked to stop. The
// session and the committed offset stay in the state file, so a later Run
// continues the same upload.
var ErrPaused = errors.New("upload: paused")

// ErrQuota is matched (errors.Is) by the error returned when YouTube refuses
// the request because the daily quota or the daily upload limit is used up.
var ErrQuota = errors.New("upload: daily quota reached")

// quotaReasons are the HTTP 403 reasons that mean "try again tomorrow".
var quotaReasons = map[string]bool{"quotaExceeded": true, "uploadLimitExceeded": true}

// quotaReason returns the quota reason found in an API error body, or "".
func quotaReason(body []byte) string {
	var v struct {
		Error struct {
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &v) != nil {
		return ""
	}
	for _, e := range v.Error.Errors {
		if quotaReasons[e.Reason] {
			return e.Reason
		}
	}
	return ""
}

// QuotaError is the error behind ErrQuota.
type QuotaError struct {
	Reason string // quotaExceeded or uploadLimitExceeded
	Detail string
}

func (e *QuotaError) Error() string {
	return "upload: daily quota reached (" + e.Reason + "): " + e.Detail
}
func (e *QuotaError) Is(t error) bool { return t == ErrQuota }

// Limiter caps the upload speed in bytes per second. The zero rate means no
// limit. The rate may change at any time, also while a chunk is being sent;
// it is safe for concurrent use and may be shared by several uploads.
type Limiter struct {
	mu   sync.Mutex
	rate int64
	next time.Time // when the bytes handed out so far have "finished"
	now  func() time.Time
}

// NewLimiter returns a limiter with the given rate in bytes per second.
func NewLimiter(bytesPerSecond int64) *Limiter {
	return &Limiter{rate: max(bytesPerSecond, 0), now: time.Now}
}

// SetRate changes the limit; 0 or less removes it.
func (l *Limiter) SetRate(bytesPerSecond int64) {
	l.mu.Lock()
	l.rate = max(bytesPerSecond, 0)
	l.next = time.Time{}
	l.mu.Unlock()
}

// Rate returns the current limit in bytes per second, 0 for none.
func (l *Limiter) Rate() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rate
}

// piece is the most bytes one read may carry, so a rate change takes effect
// within about a tenth of a second.
func (l *Limiter) piece() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rate <= 0 {
		return 1 << 20
	}
	return int(max(l.rate/10, 1024))
}

// reserve books n bytes and returns how long the caller must wait first.
func (l *Limiter) reserve(n int) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rate <= 0 {
		return 0
	}
	now := l.now()
	if l.next.Before(now) {
		l.next = now
	}
	d := l.next.Sub(now)
	l.next = l.next.Add(time.Duration(int64(n) * int64(time.Second) / l.rate))
	return d
}

// pacedReader delivers a request body no faster than the limiter allows and
// reports every delivered piece.
type pacedReader struct {
	ctx    context.Context
	src    io.Reader
	lim    *Limiter
	onWire func(n int)
}

func (p *pacedReader) Read(b []byte) (int, error) {
	if p.lim != nil {
		if m := p.lim.piece(); len(b) > m {
			b = b[:m]
		}
	}
	n, err := p.src.Read(b)
	if n > 0 {
		if p.lim != nil {
			if d := p.lim.reserve(n); d > 0 {
				t := time.NewTimer(d)
				select {
				case <-p.ctx.Done():
					t.Stop()
					return 0, p.ctx.Err()
				case <-t.C:
				}
			}
		}
		if p.onWire != nil {
			p.onWire(n)
		}
	}
	return n, err
}

// fileReader remembers a read error of the local file, so it is not mistaken
// for a network failure when the HTTP client reports it.
type fileReader struct {
	src io.Reader
	err error
}

func (r *fileReader) Read(b []byte) (int, error) {
	n, err := r.src.Read(b)
	if err != nil && err != io.EOF && !errors.Is(err, context.Canceled) {
		r.err = err
	}
	return n, err
}
