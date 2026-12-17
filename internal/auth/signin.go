package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"golang.org/x/oauth2"
)

// DefaultScopes are the only scopes the app requests: create the video, and
// read it back to poll processing status.
var DefaultScopes = []string{
	"https://www.googleapis.com/auth/youtube.upload",
	"https://www.googleapis.com/auth/youtube.readonly",
}

// DefaultTimeout is how long SignIn waits for the browser callback.
const DefaultTimeout = 5 * time.Minute

// Options configures SignIn.
type Options struct {
	// Open shows the authorization URL to the user (normally in the browser). Required.
	Open func(url string) error
	// Scopes defaults to DefaultScopes.
	Scopes []string
	// Timeout defaults to DefaultTimeout.
	Timeout time.Duration
}

// SignIn runs the installed-app flow: loopback listener on 127.0.0.1 with a
// random port, PKCE (S256), random state, offline access with a consent
// prompt. Cancel through ctx.
func SignIn(ctx context.Context, c Client, o Options) (*oauth2.Token, error) {
	if o.Open == nil {
		return nil, errors.New("auth: Options.Open is required")
	}
	scopes := o.Scopes
	if len(scopes) == 0 {
		scopes = DefaultScopes
	}
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return Authorize(ctx, c.config(scopes), timeout, func(u string) error {
		if err := o.Open(u); err != nil {
			return fmt.Errorf("open browser: %w", err)
		}
		return nil
	})
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Authorize is the flow behind SignIn for a prepared oauth2 config. onURL
// receives the authorization URL; an error from it aborts the flow. The code,
// the verifier and the secrets are never written anywhere.
func Authorize(ctx context.Context, cfg *oauth2.Config, timeout time.Duration, onURL func(string) error) (*oauth2.Token, error) {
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

	if err := onURL(c.AuthCodeURL(state,
		oauth2.AccessTypeOffline,
		oauth2.SetAuthURLParam("prompt", "consent"),
		oauth2.S256ChallengeOption(verifier))); err != nil {
		return nil, err
	}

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
