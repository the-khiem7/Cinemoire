package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// Scopes requested by auth.
//
//   - youtube.upload: create the video.
//   - youtube.readonly: needed to poll processing status and to list videos;
//     the upload scope alone cannot read a video back.
//   - youtube: needed only so this test tool can delete its own test videos
//     and the app itself will not request it.
var scopes = []string{
	"https://www.googleapis.com/auth/youtube.upload",
	"https://www.googleapis.com/auth/youtube.readonly",
	"https://www.googleapis.com/auth/youtube",
}

const authTimeout = 5 * time.Minute

// loadConfig reads a Google "installed" client secret file.
func loadConfig(secretPath string) (*oauth2.Config, error) {
	b, err := os.ReadFile(secretPath)
	if err != nil {
		return nil, fmt.Errorf("read client secret file: %w", err)
	}
	cfg, err := google.ConfigFromJSON(b, scopes...)
	if err != nil {
		return nil, fmt.Errorf("parse client secret file (expected the \"installed\" format): %w", err)
	}
	return cfg, nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// authorize runs the installed-app flow with a loopback listener, PKCE (S256)
// and a random state. onURL receives the authorization URL. The code, the
// verifier and the secrets are never written anywhere.
func authorize(ctx context.Context, cfg *oauth2.Config, timeout time.Duration, onURL func(string)) (*oauth2.Token, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen on loopback: %w", err)
	}
	defer ln.Close()
	c := *cfg
	c.RedirectURL = fmt.Sprintf("http://%s/", ln.Addr().String())

	state, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	verifier := oauth2.GenerateVerifier()

	type result struct {
		code string
		err  error
	}
	ch := make(chan result, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/" || (q.Get("state") == "" && q.Get("code") == "" && q.Get("error") == "") {
			http.NotFound(w, r)
			return
		}
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			http.Error(w, "state mismatch", http.StatusBadRequest)
			return
		}
		var res result
		switch {
		case q.Get("error") != "":
			res.err = fmt.Errorf("authorization denied: %s", q.Get("error"))
		case q.Get("code") == "":
			res.err = errors.New("callback has no code")
		default:
			res.code = q.Get("code")
		}
		select {
		case ch <- res:
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			if res.err != nil {
				http.Error(w, "Authorization failed. You can close this tab.", http.StatusBadRequest)
				return
			}
			io.WriteString(w, "Authorization received. You can close this tab.\n")
		default:
			http.Error(w, "already handled", http.StatusConflict)
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()

	onURL(c.AuthCodeURL(state,
		oauth2.AccessTypeOffline,
		oauth2.SetAuthURLParam("prompt", "consent"),
		oauth2.S256ChallengeOption(verifier)))

	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}
		tok, err := c.Exchange(ctx, res.code, oauth2.VerifierOption(verifier))
		if err != nil {
			return nil, fmt.Errorf("exchange code: %w", err)
		}
		return tok, nil
	case <-tctx.Done():
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("timed out after %s waiting for the browser callback", timeout)
	}
}

// writeToken saves the token JSON with mode 0600 (best effort on Windows).
func writeToken(path string, tok *oauth2.Token) error {
	b, err := json.MarshalIndent(tok, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o600)
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func readToken(path string) (*oauth2.Token, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read token file (run auth first): %w", err)
	}
	var tok oauth2.Token
	if err := json.Unmarshal(b, &tok); err != nil {
		return nil, fmt.Errorf("parse token file: %w", err)
	}
	return &tok, nil
}

// persistSource saves the token whenever the underlying source refreshes it.
type persistSource struct {
	base oauth2.TokenSource
	path string
	last string
}

func (p *persistSource) Token() (*oauth2.Token, error) {
	t, err := p.base.Token()
	if err != nil {
		return nil, err
	}
	if t.AccessToken != p.last {
		p.last = t.AccessToken
		if err := writeToken(p.path, t); err != nil {
			return nil, fmt.Errorf("save refreshed token: %w", err)
		}
	}
	return t, nil
}

// authClient builds an HTTP client that refreshes the saved token and writes
// the refreshed token back to tokenPath.
func authClient(ctx context.Context, secretPath, tokenPath string) (*http.Client, error) {
	cfg, err := loadConfig(secretPath)
	if err != nil {
		return nil, err
	}
	tok, err := readToken(tokenPath)
	if err != nil {
		return nil, err
	}
	src := &persistSource{base: cfg.TokenSource(ctx, tok), path: tokenPath, last: tok.AccessToken}
	return oauth2.NewClient(ctx, oauth2.ReuseTokenSource(tok, src)), nil
}

// openBrowser opens url with the platform default handler.
func openBrowser(url string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}
