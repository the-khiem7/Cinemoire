// Package fakeyt is a local, in-memory fake of a resumable video upload
// endpoint. It records every byte range it receives so tests can measure
// how much data a client sent twice. It never touches the network beyond the
// listener the caller provides.
package fakeyt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Range is one request body as the server saw it.
type Range struct {
	Start     int64 `json:"start"`
	Received  int64 `json:"received"`  // body bytes actually read
	Declared  int64 `json:"declared"`  // bytes the Content-Range announced
	Committed int64 `json:"committed"` // new bytes accepted from this request
	Overlap   int64 `json:"overlap"`   // bytes already committed earlier
	Aborted   bool  `json:"aborted"`   // body was cut short; nothing committed
}

// Session is the server-side record of one upload.
type Session struct {
	ID       string          `json:"id"`
	Size     int64           `json:"size"`
	Offset   int64           `json:"offset"`
	Done     bool            `json:"done"`
	Metadata json.RawMessage `json:"metadata"`
	Ranges   []Range         `json:"ranges"`
	SHA256   string          `json:"sha256,omitempty"`
	Queries  int             `json:"queries"`
	hash     hash.Hash
}

// Server implements http.Handler.
type Server struct {
	mu       sync.Mutex
	base     string
	sessions map[string]*Session
	order    []string
	// ReadDelay slows body reads (per 256 KiB piece) so a kill can land mid-chunk.
	ReadDelay time.Duration
	inflight  atomic.Int64
}

// New returns a server. base is the externally visible origin (for Location).
func New(base string) *Server {
	return &Server{base: strings.TrimRight(base, "/"), sessions: map[string]*Session{}}
}

// SetBase sets the origin once the listener address is known.
func (s *Server) SetBase(base string) {
	s.mu.Lock()
	s.base = strings.TrimRight(base, "/")
	s.mu.Unlock()
}

// Snapshot returns a copy of all sessions in creation order.
func (s *Server) Snapshot() []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Session, 0, len(s.order))
	for _, id := range s.order {
		c := *s.sessions[id]
		c.Ranges = append([]Range(nil), c.Ranges...)
		c.hash = nil
		out = append(out, c)
	}
	return out
}

// Offset returns the committed byte count of the newest session (0 if none).
func (s *Server) Offset() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.order) == 0 {
		return 0
	}
	return s.sessions[s.order[len(s.order)-1]].Offset
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/debug/sessions":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.Snapshot())
	case r.Method == http.MethodPost && r.URL.Path == "/upload/youtube/v3/videos":
		s.start(w, r)
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/session/"):
		s.put(w, r, strings.TrimPrefix(r.URL.Path, "/session/"))
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("uploadType") != "resumable" {
		http.Error(w, "resumable only", http.StatusBadRequest)
		return
	}
	size, err := strconv.ParseInt(r.Header.Get("X-Upload-Content-Length"), 10, 64)
	if err != nil || size <= 0 {
		http.Error(w, "missing X-Upload-Content-Length", http.StatusBadRequest)
		return
	}
	meta, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if !json.Valid(meta) {
		http.Error(w, "bad metadata", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	id := fmt.Sprintf("s%d", len(s.order)+1)
	s.sessions[id] = &Session{ID: id, Size: size, Metadata: meta, hash: sha256.New()}
	s.order = append(s.order, id)
	loc := s.base + "/session/" + id
	s.mu.Unlock()
	w.Header().Set("Location", loc)
	w.WriteHeader(http.StatusOK)
}

func parseContentRange(h string) (start, end, total int64, query bool, err error) {
	h = strings.TrimPrefix(h, "bytes ")
	rng, tot, ok := strings.Cut(h, "/")
	if !ok {
		return 0, 0, 0, false, fmt.Errorf("bad Content-Range")
	}
	if total, err = strconv.ParseInt(tot, 10, 64); err != nil {
		return
	}
	if rng == "*" {
		return 0, 0, total, true, nil
	}
	a, b, ok := strings.Cut(rng, "-")
	if !ok {
		return 0, 0, 0, false, fmt.Errorf("bad Content-Range")
	}
	if start, err = strconv.ParseInt(a, 10, 64); err != nil {
		return
	}
	end, err = strconv.ParseInt(b, 10, 64)
	return
}

func (s *Server) put(w http.ResponseWriter, r *http.Request, id string) {
	start, end, total, query, err := parseContentRange(r.Header.Get("Content-Range"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	sess := s.sessions[id]
	s.mu.Unlock()
	if sess == nil {
		http.NotFound(w, r)
		return
	}
	if total != sess.Size {
		http.Error(w, "size mismatch", http.StatusBadRequest)
		return
	}
	if query {
		s.mu.Lock()
		sess.Queries++
		s.mu.Unlock()
		s.reply(w, sess)
		return
	}
	declared := end - start + 1
	if declared <= 0 || end >= sess.Size || r.ContentLength != declared {
		http.Error(w, "bad range", http.StatusBadRequest)
		return
	}
	if end+1 < sess.Size && declared%(256*1024) != 0 {
		http.Error(w, "chunk not a multiple of 256 KiB", http.StatusBadRequest)
		return
	}
	buf := make([]byte, declared)
	n, rerr := s.readBody(r.Body, buf)
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := Range{Start: start, Received: int64(n), Declared: declared}
	if rerr != nil {
		// A cut body commits nothing: the client must ask for the offset again.
		rec.Aborted = true
		sess.Ranges = append(sess.Ranges, rec)
		return
	}
	if start > sess.Offset {
		rec.Aborted = true
		sess.Ranges = append(sess.Ranges, rec)
		http.Error(w, "gap before range", http.StatusBadRequest)
		return
	}
	skip := sess.Offset - start
	if skip > declared {
		skip = declared
	}
	rec.Overlap = skip
	rec.Committed = declared - skip
	sess.hash.Write(buf[skip:])
	sess.Offset += rec.Committed
	sess.Ranges = append(sess.Ranges, rec)
	s.replyLocked(w, sess)
}

func (s *Server) reply(w http.ResponseWriter, sess *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replyLocked(w, sess)
}

func (s *Server) replyLocked(w http.ResponseWriter, sess *Session) {
	if sess.Offset == sess.Size {
		sess.Done = true
		sess.SHA256 = hex.EncodeToString(sess.hash.Sum(nil))
		var m struct {
			Snippet          json.RawMessage `json:"snippet"`
			Status           json.RawMessage `json:"status"`
			RecordingDetails json.RawMessage `json:"recordingDetails"`
		}
		_ = json.Unmarshal(sess.Metadata, &m)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"kind": "fake#video", "id": "fake-" + sess.ID,
			"snippet": m.Snippet, "status": m.Status, "recordingDetails": m.RecordingDetails,
		})
		return
	}
	if sess.Offset > 0 {
		w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", sess.Offset-1))
	}
	w.WriteHeader(308)
}

// InFlight is how many body bytes the request currently being read has delivered.
func (s *Server) InFlight() int64 { return s.inflight.Load() }

func (s *Server) readBody(body io.Reader, buf []byte) (int, error) {
	defer s.inflight.Store(0)
	const piece = 256 * 1024
	n := 0
	for n < len(buf) {
		end := n + piece
		if end > len(buf) {
			end = len(buf)
		}
		m, err := io.ReadFull(body, buf[n:end])
		n += m
		s.inflight.Store(int64(n))
		if err != nil {
			return n, err
		}
		if s.ReadDelay > 0 {
			time.Sleep(s.ReadDelay)
		}
	}
	return n, nil
}
