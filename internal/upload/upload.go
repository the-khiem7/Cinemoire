// Package upload implements a restart-safe resumable video upload over plain
// net/http. The session URI is persisted to a small JSON state file so a new
// process can ask the server for the committed offset and continue from there.
package upload

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// ChunkMultiple is the granularity every non-final chunk must respect.
	ChunkMultiple = 256 * 1024
	// DefaultChunkSize is used when Config.ChunkSize is zero.
	DefaultChunkSize = 8 * 1024 * 1024
	// DefaultBaseURL is the API origin used when Config.BaseURL is empty.
	DefaultBaseURL = "https://www.googleapis.com"

	stateVersion = 1
	maxRestarts  = 3
)

// Metadata describes the video being created. Privacy is always private.
type Metadata struct {
	Title         string
	Description   string
	Tags          []string
	CategoryID    string
	RecordingDate time.Time
}

// Backoff controls retry timing for transient failures (5xx, 429, network).
type Backoff struct {
	Initial    time.Duration // default 1s
	Max        time.Duration // default 60s
	MaxRetries int           // consecutive failures without progress; default 8
}

// Config configures an Uploader.
type Config struct {
	FilePath  string
	StatePath string // default FilePath + ".upload.json"
	Metadata  Metadata
	// Client is used for every request. It may be an OAuth-authorized client
	// (for example one produced by golang.org/x/oauth2). Default http.DefaultClient.
	Client  *http.Client
	BaseURL string
	// ChunkSize must be a multiple of ChunkMultiple. Default DefaultChunkSize.
	ChunkSize int64
	Backoff   Backoff
	// OnProgress, if set, is called with the server-acknowledged byte count.
	OnProgress func(sent, total int64)
	// Sleep replaces the wait between retries (for tests). It must honor ctx.
	Sleep func(ctx context.Context, d time.Duration) error

	// Limiter caps the speed of chunk bodies. Nil means no limit.
	Limiter *Limiter
	// OnWire, if set, is called with the size of every body piece handed to the
	// network (not yet acknowledged by the server). Use it for live speed.
	OnWire func(n int)
	// ShouldPause, if set, is asked before every request. When it returns true
	// Run stops with ErrPaused; the offset acknowledged so far is already in
	// the state file.
	ShouldPause func() bool
	// Permanent, if set, marks a request error that must not be retried, such
	// as a signed-out error from the HTTP client. Run returns it unchanged.
	Permanent func(error) bool
	// RetryNetwork, if true, retries network-level failures (no HTTP response)
	// without limit, using the backoff capped at Backoff.Max, until the
	// network returns or ctx ends. Other transient failures still stop after
	// Backoff.MaxRetries.
	RetryNetwork bool
	// OnRetry, if set, is called before each wait caused by a transient
	// failure. network is true when no HTTP response arrived at all.
	OnRetry func(cause error, network bool)
}

// Result is returned when the upload completes.
type Result struct {
	VideoID string
}

// State is the persisted session record.
type State struct {
	Version    int       `json:"version"`
	SessionURI string    `json:"sessionUri"`
	FilePath   string    `json:"filePath"`
	Size       int64     `json:"size"`
	ModTime    int64     `json:"modTimeUnixNano"`
	Offset     int64     `json:"offset"`
	Created    time.Time `json:"created"`
}

// Uploader uploads one file.
type Uploader struct {
	cfg Config
}

// New validates cfg and returns an Uploader.
func New(cfg Config) (*Uploader, error) {
	if cfg.FilePath == "" {
		return nil, errors.New("upload: FilePath is required")
	}
	if cfg.StatePath == "" {
		cfg.StatePath = cfg.FilePath + ".upload.json"
	}
	if cfg.Client == nil {
		cfg.Client = http.DefaultClient
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.ChunkSize == 0 {
		cfg.ChunkSize = DefaultChunkSize
	}
	if cfg.ChunkSize < 0 || cfg.ChunkSize%ChunkMultiple != 0 {
		return nil, fmt.Errorf("upload: ChunkSize must be a positive multiple of %d", ChunkMultiple)
	}
	if cfg.Backoff.Initial == 0 {
		cfg.Backoff.Initial = time.Second
	}
	if cfg.Backoff.Max == 0 {
		cfg.Backoff.Max = time.Minute
	}
	if cfg.Backoff.MaxRetries == 0 {
		cfg.Backoff.MaxRetries = 8
	}
	if cfg.Sleep == nil {
		cfg.Sleep = sleepCtx
	}
	return &Uploader{cfg: cfg}, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// transientError marks a failure worth retrying.
type transientError struct {
	err     error
	network bool // no HTTP response arrived
}

func (e transientError) Error() string { return e.err.Error() }
func (e transientError) Unwrap() error { return e.err }

// errSessionGone means the server no longer knows the session (404/410).
var errSessionGone = errors.New("upload: session expired")

// Run uploads the file, resuming a persisted session when one matches the file.
// On success the state file is removed.
func (u *Uploader) Run(ctx context.Context) (Result, error) {
	f, err := os.Open(u.cfg.FilePath)
	if err != nil {
		return Result{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return Result{}, err
	}
	size := fi.Size()
	if size == 0 {
		return Result{}, errors.New("upload: file is empty")
	}
	mod := fi.ModTime().UnixNano()
	abs, err := filepath.Abs(u.cfg.FilePath)
	if err != nil {
		return Result{}, err
	}

	for restart := 0; restart <= maxRestarts; restart++ {
		st, err := u.loadState(abs, size, mod)
		if err != nil {
			return Result{}, err
		}
		if st == nil {
			uri, err := u.startWithRetry(ctx, size)
			if err != nil {
				return Result{}, err
			}
			st = &State{Version: stateVersion, SessionURI: uri, FilePath: abs, Size: size, ModTime: mod, Created: time.Now().UTC()}
			if err := u.saveState(st); err != nil {
				return Result{}, err
			}
		}
		id, err := u.transfer(ctx, f, st)
		if errors.Is(err, errSessionGone) {
			_ = os.Remove(u.cfg.StatePath)
			continue
		}
		if err != nil {
			return Result{}, err
		}
		_ = os.Remove(u.cfg.StatePath)
		return Result{VideoID: id}, nil
	}
	return Result{}, errors.New("upload: session kept expiring; giving up")
}

// loadState returns the saved state if it matches the file, else nil.
func (u *Uploader) loadState(abs string, size, mod int64) (*State, error) {
	b, err := os.ReadFile(u.cfg.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var st State
	if json.Unmarshal(b, &st) != nil || st.Version != stateVersion || st.SessionURI == "" ||
		st.FilePath != abs || st.Size != size || st.ModTime != mod {
		_ = os.Remove(u.cfg.StatePath)
		return nil, nil
	}
	return &st, nil
}

func (u *Uploader) saveState(st *State) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := u.cfg.StatePath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, u.cfg.StatePath)
}

// wait counts a consecutive failure and sleeps with exponential backoff.
func (u *Uploader) wait(ctx context.Context, fails *int, cause error) error {
	*fails++
	var te transientError
	network := errors.As(cause, &te) && te.network
	if *fails > u.cfg.Backoff.MaxRetries && !(network && u.cfg.RetryNetwork) {
		return fmt.Errorf("upload: giving up after %d retries: %w", *fails-1, cause)
	}
	if u.cfg.OnRetry != nil {
		u.cfg.OnRetry(cause, network)
	}
	d := u.cfg.Backoff.Initial << (*fails - 1)
	if d <= 0 || d > u.cfg.Backoff.Max {
		d = u.cfg.Backoff.Max
	}
	return u.cfg.Sleep(ctx, d)
}

func (u *Uploader) startWithRetry(ctx context.Context, size int64) (string, error) {
	fails := 0
	for {
		if u.cfg.ShouldPause != nil && u.cfg.ShouldPause() {
			return "", ErrPaused
		}
		uri, err := u.start(ctx, size)
		if err == nil {
			return uri, nil
		}
		var te transientError
		if !errors.As(err, &te) {
			return "", err
		}
		if werr := u.wait(ctx, &fails, err); werr != nil {
			return "", werr
		}
	}
}

type snippet struct {
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	CategoryID  string   `json:"categoryId,omitempty"`
}

type videoBody struct {
	Snippet snippet `json:"snippet"`
	Status  struct {
		PrivacyStatus string `json:"privacyStatus"`
	} `json:"status"`
	RecordingDetails struct {
		RecordingDate string `json:"recordingDate,omitempty"`
	} `json:"recordingDetails"`
}

func (u *Uploader) metadataJSON() ([]byte, error) {
	m := u.cfg.Metadata
	var v videoBody
	v.Snippet = snippet{Title: m.Title, Description: m.Description, Tags: m.Tags, CategoryID: m.CategoryID}
	v.Status.PrivacyStatus = "private"
	if !m.RecordingDate.IsZero() {
		v.RecordingDetails.RecordingDate = m.RecordingDate.UTC().Format(time.RFC3339)
	}
	return json.Marshal(v)
}

func (u *Uploader) start(ctx context.Context, size int64) (string, error) {
	body, err := u.metadataJSON()
	if err != nil {
		return "", err
	}
	url := u.cfg.BaseURL + "/upload/youtube/v3/videos?uploadType=resumable&part=snippet,status,recordingDetails"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(size, 10))
	req.Header.Set("X-Upload-Content-Type", "video/*")
	resp, err := u.cfg.Client.Do(req)
	if err != nil {
		return "", u.netErr(ctx, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusOK {
		loc := resp.Header.Get("Location")
		if loc == "" {
			return "", errors.New("upload: start response has no Location header")
		}
		return loc, nil
	}
	return "", statusErr("start", resp.StatusCode, data)
}

func (u *Uploader) netErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if u.cfg.Permanent != nil && u.cfg.Permanent(err) {
		return err
	}
	return transientError{err: err, network: true}
}

func statusErr(op string, code int, body []byte) error {
	e := fmt.Errorf("upload: %s: HTTP %d: %s", op, code, strings.TrimSpace(string(truncate(body, 300))))
	if code == http.StatusForbidden {
		if r := quotaReason(body); r != "" {
			return &QuotaError{Reason: r, Detail: strings.TrimSpace(string(truncate(body, 300)))}
		}
	}
	if code >= 500 || code == http.StatusTooManyRequests || code == http.StatusRequestTimeout {
		return transientError{err: e}
	}
	return e
}

func truncate(b []byte, n int) []byte {
	if len(b) > n {
		return b[:n]
	}
	return b
}

// reply is the parsed outcome of a chunk or status request.
type reply struct {
	done    bool
	videoID string
	offset  int64 // committed bytes when !done
}

func (u *Uploader) do(ctx context.Context, op string, req *http.Request, size int64) (reply, error) {
	resp, err := u.cfg.Client.Do(req)
	if err != nil {
		return reply{}, u.netErr(ctx, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated:
		var v struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(data, &v)
		return reply{done: true, videoID: v.ID}, nil
	case 308:
		off, err := parseRange(resp.Header.Get("Range"))
		if err != nil {
			return reply{}, err
		}
		if off > size {
			return reply{}, fmt.Errorf("upload: server offset %d beyond size %d", off, size)
		}
		return reply{offset: off}, nil
	case http.StatusNotFound, http.StatusGone:
		return reply{}, errSessionGone
	}
	return reply{}, statusErr(op, resp.StatusCode, data)
}

// parseRange converts "bytes=0-N" to N+1; an empty header means nothing committed.
func parseRange(h string) (int64, error) {
	if h == "" {
		return 0, nil
	}
	s := strings.TrimPrefix(h, "bytes=")
	i := strings.LastIndexByte(s, '-')
	if i < 0 {
		return 0, fmt.Errorf("upload: bad Range header %q", h)
	}
	n, err := strconv.ParseInt(s[i+1:], 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("upload: bad Range header %q", h)
	}
	return n + 1, nil
}

func (u *Uploader) queryOffset(ctx context.Context, st *State) (reply, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, st.SessionURI, nil)
	if err != nil {
		return reply{}, err
	}
	req.Header.Set("Content-Range", "bytes */"+strconv.FormatInt(st.Size, 10))
	req.ContentLength = 0
	return u.do(ctx, "status", req, st.Size)
}

func (u *Uploader) sendChunk(ctx context.Context, f *os.File, st *State, off int64) (reply, error) {
	n := u.cfg.ChunkSize
	if rem := st.Size - off; rem < n {
		n = rem
	}
	var body io.Reader = io.NewSectionReader(f, off, n)
	if u.cfg.Limiter != nil || u.cfg.OnWire != nil {
		body = &pacedReader{ctx: ctx, src: body, lim: u.cfg.Limiter, onWire: u.cfg.OnWire}
	}
	fr := &fileReader{src: body}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, st.SessionURI, fr)
	if err != nil {
		return reply{}, err
	}
	req.ContentLength = n
	req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, off+n-1, st.Size))
	r, err := u.do(ctx, "chunk", req, st.Size)
	if err != nil && fr.err != nil && ctx.Err() == nil {
		// The failure came from reading the local file, not from the network.
		return reply{}, fmt.Errorf("upload: reading %s: %w", u.cfg.FilePath, fr.err)
	}
	return r, err
}

// transfer drives the session to completion and returns the video ID.
func (u *Uploader) transfer(ctx context.Context, f *os.File, st *State) (string, error) {
	fails := 0
	// Always ask the server where we are first; the saved offset is only a hint.
	needQuery := true
	var off int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if u.cfg.ShouldPause != nil && u.cfg.ShouldPause() {
			return "", ErrPaused
		}
		var r reply
		var err error
		if needQuery {
			r, err = u.queryOffset(ctx, st)
		} else {
			r, err = u.sendChunk(ctx, f, st, off)
		}
		if err != nil {
			var te transientError
			if errors.As(err, &te) {
				if werr := u.wait(ctx, &fails, err); werr != nil {
					return "", werr
				}
				needQuery = true
				continue
			}
			return "", err
		}
		if r.done {
			if u.cfg.OnProgress != nil {
				u.cfg.OnProgress(st.Size, st.Size)
			}
			return r.videoID, nil
		}
		if !needQuery {
			if r.offset <= off {
				// The server committed nothing from this chunk; back off and re-sync.
				if werr := u.wait(ctx, &fails, errors.New("no progress from server")); werr != nil {
					return "", werr
				}
				needQuery = true
				continue
			}
			fails = 0
		}
		needQuery = false
		off = r.offset
		if off != st.Offset {
			st.Offset = off
			if err := u.saveState(st); err != nil {
				return "", err
			}
		}
		if u.cfg.OnProgress != nil {
			u.cfg.OnProgress(off, st.Size)
		}
	}
}
