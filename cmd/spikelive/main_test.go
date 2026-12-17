package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cinemoire/internal/upload/fakeyt"
)

const (
	testClientID     = "test-client-id"
	testClientSecret = "test-client-secret-value"
)

func writeSecret(t *testing.T, dir, tokenURI string) string {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"installed": map[string]any{
		"client_id": testClientID, "client_secret": testClientSecret,
		"auth_uri": "http://127.0.0.1/auth", "token_uri": tokenURI,
		"redirect_uris": []string{"http://localhost"},
	}})
	p := filepath.Join(dir, "client_secret.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// fakeToken is a token endpoint that records the PKCE verifier it receives.
type fakeToken struct {
	srv  *httptest.Server
	mu   sync.Mutex
	form url.Values
}

func newFakeToken(t *testing.T) *fakeToken {
	f := &fakeToken{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		f.form = r.PostForm
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"access_token":"fake-access","refresh_token":"fake-refresh","token_type":"Bearer","expires_in":3600}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func get(t *testing.T, u string) (int, string) {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Error(err)
		return 0, ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestAuthPKCEAndState(t *testing.T) {
	dir := t.TempDir()
	tk := newFakeToken(t)
	secret := writeSecret(t, dir, tk.srv.URL)
	tokenPath := filepath.Join(dir, "token.json")

	var out, errb bytes.Buffer
	var authURL string
	var wrongStatus int
	var wg sync.WaitGroup
	e := &env{stdout: &out, stderr: &errb, authTimeout: 10 * time.Second}
	e.onAuthURL = func(s string) {
		authURL = s
		u, _ := url.Parse(s)
		redirect := u.Query().Get("redirect_uri")
		state := u.Query().Get("state")
		wg.Add(1)
		go func() {
			defer wg.Done()
			wrongStatus, _ = get(t, redirect+"?state=wrong&code=stolen")
			if code, _ := get(t, redirect+"?state="+state+"&code=the-code"); code != 200 {
				t.Errorf("good callback status %d", code)
			}
		}()
	}
	if err := run(context.Background(), e, []string{"auth", "-secret", secret, "-token", tokenPath}); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if wrongStatus != http.StatusBadRequest {
		t.Errorf("wrong state status = %d, want 400", wrongStatus)
	}

	u, _ := url.Parse(authURL)
	q := u.Query()
	for k, want := range map[string]string{
		"code_challenge_method": "S256", "access_type": "offline", "prompt": "consent",
		"response_type": "code", "client_id": testClientID,
	} {
		if q.Get(k) != want {
			t.Errorf("auth URL %s = %q, want %q", k, q.Get(k), want)
		}
	}
	if !strings.HasPrefix(q.Get("redirect_uri"), "http://127.0.0.1:") {
		t.Errorf("redirect_uri = %q", q.Get("redirect_uri"))
	}
	for _, s := range []string{"youtube.upload", "youtube.readonly", "auth/youtube"} {
		if !strings.Contains(q.Get("scope"), s) {
			t.Errorf("scope %q lacks %s", q.Get("scope"), s)
		}
	}

	tk.mu.Lock()
	form := tk.form
	tk.mu.Unlock()
	if form.Get("code") != "the-code" {
		t.Errorf("exchanged code = %q (a wrong-state code must never be used)", form.Get("code"))
	}
	sum := sha256.Sum256([]byte(form.Get("code_verifier")))
	if form.Get("code_verifier") == "" || base64.RawURLEncoding.EncodeToString(sum[:]) != q.Get("code_challenge") {
		t.Error("code_verifier does not match the S256 code_challenge")
	}

	b, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "fake-refresh") {
		t.Errorf("token file lacks refresh token: %s", b)
	}
	for _, s := range []string{testClientSecret, "the-code"} {
		if strings.Contains(string(b), s) {
			t.Errorf("token file contains %q", s)
		}
	}
	for _, s := range []string{testClientSecret, "the-code", "fake-access", "fake-refresh"} {
		if strings.Contains(out.String()+errb.String(), s) {
			t.Errorf("output contains %q", s)
		}
	}
	if !strings.Contains(out.String(), authURL) {
		t.Error("authorization URL was not printed")
	}
}

func TestAuthTimeoutAndDenied(t *testing.T) {
	dir := t.TempDir()
	tk := newFakeToken(t)
	secret := writeSecret(t, dir, tk.srv.URL)
	tokenPath := filepath.Join(dir, "token.json")

	e := &env{stdout: io.Discard, stderr: io.Discard, authTimeout: 100 * time.Millisecond}
	if err := run(context.Background(), e, []string{"auth", "-secret", secret, "-token", tokenPath}); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("want timeout, got %v", err)
	}

	e.authTimeout = 10 * time.Second
	e.onAuthURL = func(s string) {
		u, _ := url.Parse(s)
		go get(t, u.Query().Get("redirect_uri")+"?error=access_denied&state="+u.Query().Get("state"))
	}
	if err := run(context.Background(), e, []string{"auth", "-secret", secret, "-token", tokenPath}); err == nil || !strings.Contains(err.Error(), "access_denied") {
		t.Errorf("want denied, got %v", err)
	}
	if _, err := os.Stat(tokenPath); err == nil {
		t.Error("token file written on failure")
	}
}

func TestOpenOnlyWithFlag(t *testing.T) {
	dir := t.TempDir()
	tk := newFakeToken(t)
	secret := writeSecret(t, dir, tk.srv.URL)
	opened := 0
	e := &env{stdout: io.Discard, stderr: io.Discard, authTimeout: 50 * time.Millisecond,
		openURL: func(string) error { opened++; return nil }}
	args := []string{"auth", "-secret", secret, "-token", filepath.Join(dir, "t.json")}
	_ = run(context.Background(), e, args)
	if opened != 0 {
		t.Error("browser opened without -open")
	}
	_ = run(context.Background(), e, append(args, "-open"))
	if opened != 1 {
		t.Errorf("opened = %d with -open", opened)
	}
}

func TestUploadAgainstFake(t *testing.T) {
	dir := t.TempDir()
	fake := fakeyt.New("")
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	fake.SetBase(srv.URL)

	file := filepath.Join(dir, "clip.mp4")
	data := bytes.Repeat([]byte("x"), 1<<20+12345)
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "state.json")
	var out bytes.Buffer
	e := &env{stdout: &out, stderr: io.Discard, uploadBase: srv.URL,
		client: func(context.Context, string, string) (*http.Client, error) { return srv.Client(), nil }}
	err := run(context.Background(), e, []string{"upload", "-secret", "s", "-token", "t",
		"-file", file, "-state", state, "-chunk", "256KiB"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "video id: fake-s1") {
		t.Errorf("no video id in output:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "100%") || !strings.Contains(out.String(), "MB/s") {
		t.Errorf("progress lines missing:\n%s", out.String())
	}
	if n := strings.Count(out.String(), "bytes"); n > 21 {
		t.Errorf("%d progress lines, want at most one per 5 percent", n)
	}
	snap := fake.Snapshot()
	if len(snap) != 1 || !snap[0].Done || snap[0].Offset != int64(len(data)) {
		t.Fatalf("server session: %+v", snap)
	}
	if !strings.Contains(string(snap[0].Metadata), `"privacyStatus":"private"`) || !strings.Contains(string(snap[0].Metadata), "clip") {
		t.Errorf("metadata: %s", snap[0].Metadata)
	}
	if _, err := os.Stat(state); err == nil {
		t.Error("state file left after success")
	}
}

func TestDeleteNeedsYes(t *testing.T) {
	called := false
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(api.Close)
	var out bytes.Buffer
	e := &env{stdout: &out, stderr: io.Discard, apiEndpoint: api.URL,
		client: func(context.Context, string, string) (*http.Client, error) { return api.Client(), nil }}
	args := []string{"delete", "-secret", "s", "-token", "t", "-video", "abc"}
	if err := run(context.Background(), e, args); err == nil || called {
		t.Fatalf("delete without -yes: err=%v called=%v", err, called)
	}
	if err := run(context.Background(), e, append(args, "-yes")); err != nil || !called {
		t.Fatalf("delete with -yes: err=%v called=%v", err, called)
	}
}

func TestListAndWait(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/channels"):
			io.WriteString(w, `{"items":[{"contentDetails":{"relatedPlaylists":{"uploads":"UP"}}}]}`)
		case strings.HasSuffix(r.URL.Path, "/playlistItems"):
			io.WriteString(w, `{"items":[{"contentDetails":{"videoId":"v1"}}]}`)
		case strings.HasSuffix(r.URL.Path, "/videos"):
			io.WriteString(w, `{"items":[{"id":"v1","snippet":{"title":"T1"},"status":{"privacyStatus":"private","uploadStatus":"processed"}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(api.Close)
	var out bytes.Buffer
	e := &env{stdout: &out, stderr: io.Discard, apiEndpoint: api.URL,
		client: func(context.Context, string, string) (*http.Client, error) { return api.Client(), nil }}
	if err := run(context.Background(), e, []string{"list", "-secret", "s", "-token", "t"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "v1\tT1\tprivate\tprocessed") {
		t.Errorf("list output:\n%s", out.String())
	}
	out.Reset()
	if err := run(context.Background(), e, []string{"wait", "-secret", "s", "-token", "t", "-video", "v1", "-interval", "10ms"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "state: done") || !strings.Contains(out.String(), "privacy: private") {
		t.Errorf("wait output:\n%s", out.String())
	}
}

func TestRefreshedTokenPersisted(t *testing.T) {
	dir := t.TempDir()
	tk := newFakeToken(t)
	secret := writeSecret(t, dir, tk.srv.URL)
	tokenPath := filepath.Join(dir, "token.json")
	old := fmt.Sprintf(`{"access_token":"old","refresh_token":"fake-refresh","token_type":"Bearer","expiry":%q}`,
		time.Now().Add(-time.Hour).Format(time.RFC3339))
	if err := os.WriteFile(tokenPath, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := authClient(context.Background(), secret, tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake-access" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
	}))
	t.Cleanup(api.Close)
	if _, err := c.Get(api.URL); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(tokenPath)
	if !strings.Contains(string(b), "fake-access") || strings.Contains(string(b), testClientSecret) {
		t.Errorf("token file after refresh: %s", b)
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"8MiB": 8 << 20, "256KiB": 256 << 10, "1048576": 1 << 20, "1GiB": 1 << 30} {
		if got, err := parseSize(in); err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v", in, got, err)
		}
	}
	if _, err := parseSize("abc"); err == nil {
		t.Error("want error")
	}
}
