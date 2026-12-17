// Package processing waits until YouTube has finished processing an upload.
package processing

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Status is the subset of a video's state this package reads.
type Status struct {
	UploadStatus     string
	FailureReason    string
	RejectionReason  string
	ProcessingStatus string
	PrivacyStatus    string
}

// Fetcher reads the current status of a video.
type Fetcher interface {
	Status(ctx context.Context, videoID string) (Status, error)
}

// State is the final outcome of a wait.
type State int

const (
	// Done means the video is processed.
	Done State = iota + 1
	// Failed means YouTube failed, rejected or deleted the video.
	Failed
)

// Result is what Wait returns when YouTube gives a final answer.
type Result struct {
	State  State
	Reason string // set when State is Failed
}

// Options tunes Wait. Zero values use defaults.
type Options struct {
	// Interval between polls. Default 15s.
	Interval time.Duration
	// Max is the longest total time spent waiting between polls. Default 6h.
	Max time.Duration
	// Sleep waits for d or until ctx ends. Default uses a timer.
	Sleep func(ctx context.Context, d time.Duration) error
	// NotFoundLimit is how many consecutive not-found answers mark the video
	// as gone. Default 5.
	NotFoundLimit int
}

// ErrTimeout is returned when Max passes before a final status.
var ErrTimeout = errors.New("processing: timed out waiting for the video")

// ErrNotFound is returned by a Fetcher when YouTube does not list the video.
var ErrNotFound = errors.New("processing: video not found")

// ErrNotPrivate is returned when the video is not private.
var ErrNotPrivate = errors.New("processing: video is not private")

const maxBackoff = 5 * time.Minute

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Wait polls until the video is processed, failed, or the wait ends.
// Fetch errors are retried with exponential backoff until Max passes.
func Wait(ctx context.Context, f Fetcher, videoID string, o Options) (Result, error) {
	if o.Interval <= 0 {
		o.Interval = 15 * time.Second
	}
	if o.Max <= 0 {
		o.Max = 6 * time.Hour
	}
	if o.NotFoundLimit <= 0 {
		o.NotFoundLimit = 5
	}
	if o.Sleep == nil {
		o.Sleep = sleep
	}
	var waited time.Duration
	backoff := o.Interval
	var lastErr error
	notFound := 0
	for {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		st, err := f.Status(ctx, videoID)
		delay := o.Interval
		switch {
		case errors.Is(err, ErrNotFound):
			if cerr := ctx.Err(); cerr != nil {
				return Result{}, cerr
			}
			notFound++
			if notFound >= o.NotFoundLimit {
				return Result{State: Failed, Reason: "video no longer available on YouTube"}, nil
			}
			lastErr = err
			backoff = o.Interval
		case err != nil:
			notFound = 0
			if cerr := ctx.Err(); cerr != nil {
				return Result{}, cerr
			}
			lastErr = err
			delay = backoff
			backoff = min(backoff*2, maxBackoff)
		default:
			notFound = 0
			lastErr = nil
			backoff = o.Interval
			if st.PrivacyStatus != "private" {
				return Result{}, fmt.Errorf("%w: privacy is %q", ErrNotPrivate, st.PrivacyStatus)
			}
			switch st.UploadStatus {
			case "processed":
				return Result{State: Done}, nil
			case "failed":
				return Result{State: Failed, Reason: reason(st.FailureReason, "failed")}, nil
			case "rejected":
				return Result{State: Failed, Reason: reason(st.RejectionReason, "rejected")}, nil
			case "deleted":
				return Result{State: Failed, Reason: "deleted"}, nil
			}
			// "uploaded" or anything unknown: keep polling.
		}
		if waited+delay > o.Max {
			if lastErr != nil {
				return Result{}, fmt.Errorf("%w: last error: %v", ErrTimeout, lastErr)
			}
			return Result{}, ErrTimeout
		}
		if err := o.Sleep(ctx, delay); err != nil {
			return Result{}, err
		}
		waited += delay
	}
}

func reason(r, fallback string) string {
	if r == "" {
		return fallback
	}
	return r
}
