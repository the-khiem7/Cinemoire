package engine

import (
	"sync"
	"time"

	"cinemoire/internal/queue"
)

// RunState is what the engine as a whole is doing.
type RunState string

const (
	// StateRunning: the engine takes jobs.
	StateRunning RunState = "running"
	// StatePaused: the user paused; no new upload starts and the one in flight
	// stops at its next chunk.
	StatePaused RunState = "paused"
	// StateSignedOut: Google sign-in is gone. The engine waits until SignedIn.
	StateSignedOut RunState = "signed_out"
	// StateQuotaWait: the daily upload quota is used up. The engine retries
	// uploads after Config.QuotaWait.
	StateQuotaWait RunState = "quota_wait"
)

// Conditions that Event.Condition can carry.
const (
	CondNetwork   = "network"    // the network dropped; the upload retries by itself
	CondSignedOut = "signed_out" // sign-in is needed
	CondQuota     = "quota"      // the daily quota is used up
)

// NoticeKind is the reason for a toast. These four are the only toasts.
type NoticeKind string

const (
	NoticeFailure          NoticeKind = "failure"
	NoticeProcessingFailed NoticeKind = "processing_failed"
	NoticeSignedOut        NoticeKind = "signed_out"
	NoticeQuota            NoticeKind = "quota"
)

// Notice is one thing worth telling the user. It is the only source for
// toasts: a UI shows a toast for a Notice and for nothing else.
type Notice struct {
	Kind  NoticeKind
	JobID string // empty when the notice is not about one job
	Text  string
	At    time.Time
}

// Texts of the toasts the engine can ask for.
const (
	TextNetworkLost = "Upload failed: network lost. Will retry automatically."
	TextSignedOut   = "Signed out of Google. Sign in again to continue uploading."
	TextQuota       = "Daily upload quota reached. Uploads will retry later."
)

// StatusKind is the summary the tray icon shows.
type StatusKind string

const (
	StatusIdle      StatusKind = "idle"      // no dot
	StatusUploading StatusKind = "uploading" // animated ring
	StatusAttention StatusKind = "attention" // red dot
)

// Status is a summary for the tray.
type Status struct {
	Kind StatusKind
	// Percent is the progress of the upload in flight, 0..100; set when Kind is
	// StatusUploading, or when an upload is in flight under StatusAttention.
	Percent int
	// Counts holds the number of jobs in every state, zero states included.
	Counts map[queue.State]int
	// Engine is the engine state.
	Engine RunState
	// Reason says why attention is needed: "signed_out", "quota", "failed", or "".
	Reason string
}

// speedWindow is how far back the speed average looks.
const speedWindow = 5 * time.Second

// meter averages bytes per second over the last speedWindow.
type meter struct {
	mu      sync.Mutex
	samples []sample
	total   int64
}

type sample struct {
	at  time.Time
	cum int64
}

func newMeter(now time.Time) *meter {
	return &meter{samples: []sample{{at: now}}}
}

func (m *meter) add(now time.Time, n int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.total += n
	m.samples = append(m.samples, sample{at: now, cum: m.total})
	m.trim(now)
}

// trim drops samples that are fully outside the window, keeping one anchor
// at or before the window start.
func (m *meter) trim(now time.Time) {
	for len(m.samples) >= 2 && !m.samples[1].at.After(now.Add(-speedWindow)) {
		m.samples = m.samples[1:]
	}
}

// speed returns bytes per second over the window ending at now.
func (m *meter) speed(now time.Time) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.trim(now)
	first := m.samples[0]
	dt := now.Sub(first.at)
	if dt < 50*time.Millisecond {
		return 0
	}
	return int64(float64(m.total-first.cum) / dt.Seconds())
}
