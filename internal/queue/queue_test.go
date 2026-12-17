package queue

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

func open(t *testing.T) (*Queue, string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "queue.json")
	q, err := Load(f)
	if err != nil {
		t.Fatal(err)
	}
	return q, f
}

func mustAdd(t *testing.T, q *Queue, p string) Job {
	t.Helper()
	j, _, err := q.Add(p, "t "+p, time.Date(2026, 12, 18, 14, 3, 22, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestAddDedupe(t *testing.T) {
	q, _ := open(t)
	a, added, _ := q.Add(`C:\rec\a.mkv`, "A", time.Time{})
	if !added || a.State != Queued || a.ID == "" {
		t.Fatalf("bad first add: %+v %v", a, added)
	}
	b, added, _ := q.Add(`C:\rec\.\a.mkv`, "other", time.Time{})
	if added || b.ID != a.ID || len(q.List()) != 1 {
		t.Fatalf("duplicate not detected: %+v", b)
	}
}

func TestNextClaimsInOrder(t *testing.T) {
	q, _ := open(t)
	a := mustAdd(t, q, "a")
	b := mustAdd(t, q, "b")
	j, ok, _ := q.Next()
	if !ok || j.ID != a.ID || j.State != Uploading || j.Attempts != 1 {
		t.Fatalf("got %+v", j)
	}
	j, ok, _ = q.Next()
	if !ok || j.ID != b.ID {
		t.Fatalf("got %+v", j)
	}
	if _, ok, _ = q.Next(); ok {
		t.Error("queue should be empty")
	}
}

func TestStatesRetryRemove(t *testing.T) {
	q, _ := open(t)
	a := mustAdd(t, q, "a")
	if err := q.SetState(a.ID, Failed, "", "boom"); err != nil {
		t.Fatal(err)
	}
	if j := q.List()[0]; j.State != Failed || j.Error != "boom" {
		t.Fatalf("got %+v", j)
	}
	if err := q.Retry(a.ID); err != nil {
		t.Fatal(err)
	}
	if j := q.List()[0]; j.State != Queued || j.Error != "" {
		t.Fatalf("got %+v", j)
	}
	q.SetState(a.ID, Processing, "vid1", "")
	if err := q.Retry(a.ID); err != nil || q.List()[0].State != Processing {
		t.Error("retry must only affect failed or paused jobs")
	}
	if q.List()[0].VideoID != "vid1" {
		t.Error("video id lost")
	}
	if err := q.Remove(a.ID); err != nil || len(q.List()) != 0 {
		t.Fatal("remove failed")
	}
	if q.Remove(a.ID) != ErrNotFound || q.SetState("x", Done, "", "") != ErrNotFound || q.Retry("x") != ErrNotFound {
		t.Error("want ErrNotFound")
	}
}

func TestPersistAndUploadingResets(t *testing.T) {
	q, f := open(t)
	a := mustAdd(t, q, "a")
	b := mustAdd(t, q, "b")
	c := mustAdd(t, q, "c")
	q.Next() // a uploading
	q.SetState(b.ID, Done, "vid", "")
	q.SetState(c.ID, Paused, "", "")

	r, err := Load(f)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Job{}
	for _, j := range r.List() {
		got[j.ID] = j
	}
	if got[a.ID].State != Queued || got[a.ID].Attempts != 1 {
		t.Errorf("a: %+v", got[a.ID])
	}
	if got[b.ID].State != Done || got[b.ID].VideoID != "vid" || got[c.ID].State != Paused {
		t.Errorf("b/c: %+v %+v", got[b.ID], got[c.ID])
	}
	if !got[a.ID].RecordingDate.Equal(a.RecordingDate) {
		t.Error("date lost")
	}
	// the reset is persisted too
	r2, _ := Load(f)
	if r2.List()[0].State != Queued {
		t.Error("reset not saved")
	}
}

func TestAtomicNoTempLeft(t *testing.T) {
	q, f := open(t)
	for i := 0; i < 5; i++ {
		mustAdd(t, q, strconv.Itoa(i))
	}
	ents, _ := os.ReadDir(filepath.Dir(f))
	if len(ents) != 1 || ents[0].Name() != "queue.json" {
		t.Errorf("unexpected files: %v", ents)
	}
}

func TestLoadCorrupt(t *testing.T) {
	f := filepath.Join(t.TempDir(), "q.json")
	os.WriteFile(f, []byte("{not json"), 0o644)
	if _, err := Load(f); err == nil {
		t.Error("want error")
	}
}

func TestConcurrent(t *testing.T) {
	q, f := open(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			j := mustAdd(t, q, "p"+strconv.Itoa(i))
			q.SetState(j.ID, Paused, "", "")
			q.List()
		}(i)
	}
	claimed := make(chan string, 40)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := 0; k < 10; k++ {
				if j, ok, _ := q.Next(); ok {
					claimed <- j.ID
				}
			}
		}()
	}
	wg.Wait()
	close(claimed)
	seen := map[string]bool{}
	for id := range claimed {
		if seen[id] {
			t.Errorf("job %s claimed twice", id)
		}
		seen[id] = true
	}
	r, err := Load(f)
	if err != nil || len(r.List()) != 20 {
		t.Fatalf("reload: %v, %d jobs", err, len(r.List()))
	}
}
