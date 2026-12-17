// Package auth handles the Google OAuth sign-in for the desktop app: parsing
// the user's OAuth client file, the loopback + PKCE browser flow, storing the
// client and token in the Windows Credential Manager, and an HTTP client that
// refreshes and persists the token.
package auth

import (
	"bytes"
	"encoding/json"
	"errors"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// Errors the UI maps to messages.
var (
	// ErrWebClient: the client file is of type "web"; a Desktop app client is needed.
	ErrWebClient = errors.New("auth: client file is a web client, a Desktop app client is required")
	// ErrBadClient: the client file is not valid JSON or has no usable "installed" section.
	ErrBadClient = errors.New("auth: client file is not a valid Desktop app client")
	// ErrMissingField: client_id or client_secret is empty.
	ErrMissingField = errors.New("auth: client file has no client_id or client_secret")
	// ErrSignedOut: no token, or the refresh token was rejected (expired or revoked).
	ErrSignedOut = errors.New("auth: signed out")
	// ErrNotFound: the requested item is not in the store.
	ErrNotFound = errors.New("auth: not found")
)

// Client is an OAuth client of type Desktop app. The secret is never logged
// or placed in an error string.
type Client struct {
	ID       string `json:"id"`
	Secret   string `json:"secret"`
	AuthURI  string `json:"auth_uri,omitempty"`
	TokenURI string `json:"token_uri,omitempty"`
}

// String hides the secret.
func (c Client) String() string { return "auth.Client{id: " + c.ID + ", secret: hidden}" }

// GoString hides the secret for %#v.
func (c Client) GoString() string { return c.String() }

func (c Client) endpoint() oauth2.Endpoint {
	e := google.Endpoint
	if c.AuthURI != "" {
		e.AuthURL = c.AuthURI
	}
	if c.TokenURI != "" {
		e.TokenURL = c.TokenURI
	}
	return e
}

func (c Client) config(scopes []string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     c.ID,
		ClientSecret: c.Secret,
		Endpoint:     c.endpoint(),
		Scopes:       scopes,
	}
}

type clientSection struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	AuthURI      string `json:"auth_uri"`
	TokenURI     string `json:"token_uri"`
}

// ParseClient reads the JSON downloaded from the Google Cloud console for a
// Desktop app client ({"installed": {...}}).
func ParseClient(b []byte) (Client, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &top); err != nil {
		return Client{}, ErrBadClient
	}
	raw, ok := top["installed"]
	if !ok {
		if _, web := top["web"]; web {
			return Client{}, ErrWebClient
		}
		return Client{}, ErrBadClient
	}
	var s clientSection
	if err := json.Unmarshal(raw, &s); err != nil {
		return Client{}, ErrBadClient
	}
	if s.ClientID == "" || s.ClientSecret == "" {
		return Client{}, ErrMissingField
	}
	return Client{ID: s.ClientID, Secret: s.ClientSecret, AuthURI: s.AuthURI, TokenURI: s.TokenURI}, nil
}
