package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"cinemoire/internal/auth"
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

// authorize runs the shared loopback + PKCE flow from internal/auth.
func authorize(ctx context.Context, cfg *oauth2.Config, timeout time.Duration, onURL func(string)) (*oauth2.Token, error) {
	return auth.Authorize(ctx, cfg, timeout, func(u string) error { onURL(u); return nil })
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
	src := auth.NewPersistSource(cfg.TokenSource(ctx, tok), tok.AccessToken, func(t *oauth2.Token) error { return writeToken(tokenPath, t) })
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
