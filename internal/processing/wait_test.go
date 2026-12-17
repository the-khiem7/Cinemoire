package processing

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"google.golang.org/api/option"
)

type fake struct {
	seq []Status
	err []error
	n   int
}

func (f *fake) Status(ctx context.Context, id string) (Status, error) {
	i := f.n
	f.n++
	if i < len(f.err) && f.err[i] != nil {
		return Status{}, f.err[i]
	}
	if i >= len(f.seq) {
		return f.seq[len(f.seq)-1], nil
	}
	return f.seq[i], nil
}

func opts(slept *[]time.Duration) Options {
	return Options{Interval: time.Second, Max: time.Minute, Sleep: func(_ context.Context, d time.Duration) error {
		*slept = append(*slept, d)
		return nil
	}}
}

func st(u string) Status { return Status{UploadStatus: u, PrivacyStatus: "private"} }

func TestWaitDone(t *testing.T) {
	var s []time.Duration
	f := &fake{seq: []Status{st("uploaded"), st("uploaded"), st("processed")}}
	r, err := Wait(context.Background(), f, "v", opts(&s))
	if err != nil || r.State != Done {
		t.Fatalf("got %+v %v", r, err)
	}
	if len(s) != 2 {
		t.Fatalf("slept %d times", len(s))
	}
}

func TestWaitFailed(t *testing.T) {
	cases := map[string]struct {
		st   Status
		want string
	}{
		"failed":   {Status{UploadStatus: "failed", FailureReason: "codec", PrivacyStatus: "private"}, "codec"},
		"rejected": {Status{UploadStatus: "rejected", RejectionReason: "duplicate", PrivacyStatus: "private"}, "duplicate"},
		"deleted":  {st("deleted"), "deleted"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var s []time.Duration
			r, err := Wait(context.Background(), &fake{seq: []Status{c.st}}, "v", opts(&s))
			if err != nil || r.State != Failed || r.Reason != c.want {
				t.Fatalf("got %+v %v", r, err)
			}
		})
	}
}

func TestWaitNotPrivate(t *testing.T) {
	var s []time.Duration
	_, err := Wait(context.Background(), &fake{seq: []Status{{UploadStatus: "processed", PrivacyStatus: "public"}}}, "v", opts(&s))
	if !errors.Is(err, ErrNotPrivate) {
		t.Fatalf("got %v", err)
	}
}

func TestWaitBackoff(t *testing.T) {
	var s []time.Duration
	boom := errors.New("boom")
	f := &fake{seq: []Status{st("processed")}, err: []error{boom, boom, boom}}
	r, err := Wait(context.Background(), f, "v", opts(&s))
	if err != nil || r.State != Done {
		t.Fatalf("got %+v %v", r, err)
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}
	for i := range want {
		if s[i] != want[i] {
			t.Fatalf("sleeps %v, want %v", s, want)
		}
	}
}

func TestWaitTimeout(t *testing.T) {
	var s []time.Duration
	o := opts(&s)
	o.Max = 3 * time.Second
	_, err := Wait(context.Background(), &fake{seq: []Status{st("uploaded")}}, "v", o)
	if !errors.Is(err, ErrTimeout) || len(s) != 3 {
		t.Fatalf("got %v after %d sleeps", err, len(s))
	}
}

func TestWaitCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	o := Options{Interval: time.Second, Sleep: func(ctx context.Context, d time.Duration) error {
		cancel()
		return ctx.Err()
	}}
	_, err := Wait(ctx, &fake{seq: []Status{st("uploaded")}}, "v", o)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestYouTubeStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("id") != "abc" || len(q["part"]) != 2 || q["part"][0] != "status" || q["part"][1] != "processingDetails" {
			t.Errorf("unexpected query %v", q)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"items":[{"id":"abc","status":{"uploadStatus":"rejected","rejectionReason":"duplicate","privacyStatus":"private"},"processingDetails":{"processingStatus":"terminated"}}]}`))
	}))
	defer srv.Close()
	y, err := NewYouTube(context.Background(), srv.Client(), option.WithEndpoint(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	got, err := y.Status(context.Background(), "abc")
	if err != nil {
		t.Fatal(err)
	}
	want := Status{UploadStatus: "rejected", RejectionReason: "duplicate", PrivacyStatus: "private", ProcessingStatus: "terminated"}
	if got != want {
		t.Fatalf("got %+v", got)
	}
}

func TestYouTubeNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"items":[]}`))
	}))
	defer srv.Close()
	y, _ := NewYouTube(context.Background(), srv.Client(), option.WithEndpoint(srv.URL))
	if _, err := y.Status(context.Background(), "abc"); err == nil {
		t.Fatal("expected error")
	}
}

func TestWaitNotFoundLimit(t *testing.T) {
	var s []time.Duration
	f := &fake{seq: []Status{{}}, err: []error{ErrNotFound, ErrNotFound, ErrNotFound, ErrNotFound, ErrNotFound}}
	r, err := Wait(context.Background(), f, "v", opts(&s))
	if err != nil || r.State != Failed || r.Reason != "video no longer available on YouTube" {
		t.Fatalf("got %+v %v", r, err)
	}
	if f.n != 5 || len(s) != 4 {
		t.Fatalf("polls %d, sleeps %v", f.n, s)
	}
	for _, d := range s {
		if d != time.Second {
			t.Fatalf("sleep %v, want interval", d)
		}
	}
}

func TestWaitNotFoundThenProcessed(t *testing.T) {
	var s []time.Duration
	f := &fake{seq: []Status{st("processed")}, err: []error{ErrNotFound, ErrNotFound}}
	r, err := Wait(context.Background(), f, "v", opts(&s))
	if err != nil || r.State != Done {
		t.Fatalf("got %+v %v", r, err)
	}
}

func TestWaitNotFoundResetByFound(t *testing.T) {
	var s []time.Duration
	nf := ErrNotFound
	f := &fake{seq: []Status{{}, {}, {}, {}, st("uploaded"), {}, {}, {}, {}, st("processed")},
		err: []error{nf, nf, nf, nf, nil, nf, nf, nf, nf}}
	r, err := Wait(context.Background(), f, "v", opts(&s))
	if err != nil || r.State != Done {
		t.Fatalf("got %+v %v", r, err)
	}
}

func TestWaitNotFoundInterleavedWithTransient(t *testing.T) {
	var s []time.Duration
	tr := errors.New("boom")
	nf := ErrNotFound
	f := &fake{seq: []Status{{}, {}, {}, {}, {}, {}, {}, {}, st("processed")},
		err: []error{nf, nf, tr, nf, nf, tr, nf, nf}}
	r, err := Wait(context.Background(), f, "v", opts(&s))
	if err != nil || r.State != Done {
		t.Fatalf("got %+v %v", r, err)
	}
}
