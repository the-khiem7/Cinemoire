package fakeyt_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"cinemoire/internal/upload/fakeyt"
)

const fileSize = 200<<20 + 12345 // not a chunk multiple, so the final chunk is short

func makeFile(t *testing.T, dir string) (string, string) {
	t.Helper()
	p := filepath.Join(dir, "video.bin")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	rng := rand.NewChaCha8([32]byte{1, 2, 3})
	buf := make([]byte, 1<<20)
	for left := int64(fileSize); left > 0; {
		n := int64(len(buf))
		if left < n {
			n = left
		}
		rng.Read(buf[:n])
		h.Write(buf[:n])
		if _, err := f.Write(buf[:n]); err != nil {
			t.Fatal(err)
		}
		left -= n
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p, hex.EncodeToString(h.Sum(nil))
}

func spawn(t *testing.T, bin, url, file, state, chunk string) (*exec.Cmd, chan error) {
	t.Helper()
	cmd := exec.Command(bin, "-file", file, "-server", url, "-state", state, "-chunk", chunk, "-throttle", "40ms")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return cmd, done
}

// killAt starts a child and kills it once the server has committed >= target bytes.
func killAt(t *testing.T, bin, url, file, state, chunk string, srv *fakeyt.Server, target int64) {
	cmd, done := spawn(t, bin, url, file, state, chunk)
	deadline := time.After(40 * time.Second)
	for srv.Offset() < target || (srv.ReadDelay > 0 && srv.InFlight() < 512*1024) {
		select {
		case err := <-done:
			t.Fatalf("child exited before kill point: %v", err)
		case <-deadline:
			_ = cmd.Process.Kill()
			t.Fatal("timeout waiting for kill point")
		case <-time.After(2 * time.Millisecond):
		}
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-done
	t.Logf("killed child at server offset %d (%.1f%%)", srv.Offset(), 100*float64(srv.Offset())/fileSize)
}

func finish(t *testing.T, bin, url, file, state, chunk string) {
	_, done := spawn(t, bin, url, file, state, chunk)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("final run failed: %v", err)
		}
	case <-time.After(40 * time.Second):
		t.Fatal("final run timed out")
	}
}

func TestKillAndResume(t *testing.T) {
	if testing.Short() {
		t.Skip("harness")
	}
	dir, err := os.MkdirTemp("", "cnm-harness-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	bin := filepath.Join(dir, "spikeupload.exe")
	out, err := exec.Command("go", "build", "-trimpath", "-o", bin, "cinemoire/cmd/spikeupload").CombinedOutput()
	if err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	file, want := makeFile(t, dir)

	cases := []struct {
		name   string
		kills  []float64
		slow   bool     // server reads slowly and kills land mid-chunk
		chunks []string // chunk size for each child, kills first, final last
	}{
		{"mid-chunk-kill", []float64{0.40}, true, []string{"4194304", "4194304"}},
		{"one-kill", []float64{0.40}, false, []string{"4194304", "4194304"}},
		{"two-kills", []float64{0.30, 0.65}, false, []string{"4194304", "4194304", "4194304"}},
		// A new process with the same state file and a different chunk size.
		{"restart-new-process", []float64{0.40}, false, []string{"4194304", "1048576"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := fakeyt.New("")
			ts := httptest.NewServer(srv)
			defer ts.Close()
			srv.SetBase(ts.URL)
			if c.slow {
				srv.ReadDelay = 8 * time.Millisecond
			}
			state := filepath.Join(dir, c.name+".state.json")
			for i, k := range c.kills {
				killAt(t, bin, ts.URL, file, state, c.chunks[i], srv, int64(k*fileSize)+1)
				if _, err := os.Stat(state); err != nil {
					t.Fatalf("state file missing after kill: %v", err)
				}
			}
			finish(t, bin, ts.URL, file, state, c.chunks[len(c.chunks)-1])

			ss := srv.Snapshot()
			if len(ss) != 1 {
				t.Fatalf("want 1 session (resumed, not restarted), got %d", len(ss))
			}
			s := ss[0]
			if !s.Done || s.Offset != fileSize {
				t.Fatalf("done=%v offset=%d", s.Done, s.Offset)
			}
			if s.SHA256 != want {
				t.Fatalf("hash mismatch: %s != %s", s.SHA256, want)
			}
			var overlap, aborted, committed, requests int64
			var maxOverlap int64
			for _, r := range s.Ranges {
				requests++
				overlap += r.Overlap
				committed += r.Committed
				if r.Aborted {
					aborted += r.Received
				}
				if r.Overlap > maxOverlap {
					maxOverlap = r.Overlap
				}
			}
			if committed != fileSize {
				t.Fatalf("committed %d != size %d", committed, fileSize)
			}
			if overlap > 4<<20 {
				t.Fatalf("overlap %d exceeds one chunk", overlap)
			}
			var m struct {
				Status           struct{ PrivacyStatus string }
				RecordingDetails struct{ RecordingDate string }
			}
			if err := json.Unmarshal(s.Metadata, &m); err != nil {
				t.Fatal(err)
			}
			if m.Status.PrivacyStatus != "private" || m.RecordingDetails.RecordingDate == "" {
				t.Fatalf("metadata: %s", s.Metadata)
			}
			t.Logf("RESULT %s: requests=%d overlap_bytes=%d aborted_partial_bytes=%d offset_queries=%d privacy=%s recordingDate=%s",
				c.name, requests, overlap, aborted, s.Queries, m.Status.PrivacyStatus, m.RecordingDetails.RecordingDate)
			if _, err := os.Stat(state); err == nil {
				t.Fatal("state file should be removed on success")
			}
		})
	}
}

var _ = http.StatusOK
var _ = io.EOF
