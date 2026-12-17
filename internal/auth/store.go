package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"golang.org/x/oauth2"
)

// Store keeps the OAuth client and the token. Load methods return
// ErrNotFound when the item is absent.
type Store interface {
	SaveClient(Client) error
	LoadClient() (Client, error)
	SaveToken(*oauth2.Token) error
	LoadToken() (*oauth2.Token, error)
	// Delete removes both items; absent items are not an error.
	Delete() error
}

// MemoryStore is a Store for tests.
type MemoryStore struct {
	mu     sync.Mutex
	client *Client
	token  *oauth2.Token
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore { return &MemoryStore{} }

func (m *MemoryStore) SaveClient(c Client) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.client = &c
	return nil
}

func (m *MemoryStore) LoadClient() (Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.client == nil {
		return Client{}, ErrNotFound
	}
	return *m.client, nil
}

func (m *MemoryStore) SaveToken(t *oauth2.Token) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := *t
	m.token = &c
	return nil
}

func (m *MemoryStore) LoadToken() (*oauth2.Token, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.token == nil {
		return nil, ErrNotFound
	}
	c := *m.token
	return &c, nil
}

func (m *MemoryStore) Delete() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.client, m.token = nil, nil
	return nil
}

// compactToken is the stored token shape: only what is needed.
type compactToken struct {
	Access  string `json:"a,omitempty"`
	Type    string `json:"t,omitempty"`
	Refresh string `json:"r,omitempty"`
	Expiry  int64  `json:"e,omitempty"` // unix seconds
}

func encodeClient(c Client) ([]byte, error) { return json.Marshal(c) }

func decodeClient(b []byte) (Client, error) {
	var c Client
	if err := json.Unmarshal(b, &c); err != nil || c.ID == "" || c.Secret == "" {
		return Client{}, errors.New("auth: stored client is damaged")
	}
	return c, nil
}

func encodeToken(t *oauth2.Token) ([]byte, error) {
	c := compactToken{Access: t.AccessToken, Type: t.TokenType, Refresh: t.RefreshToken}
	if !t.Expiry.IsZero() {
		c.Expiry = t.Expiry.Unix()
	}
	return json.Marshal(c)
}

func decodeToken(b []byte) (*oauth2.Token, error) {
	var c compactToken
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, errors.New("auth: stored token is damaged")
	}
	t := &oauth2.Token{AccessToken: c.Access, TokenType: c.Type, RefreshToken: c.Refresh}
	if c.Expiry != 0 {
		t.Expiry = unixTime(c.Expiry)
	}
	return t, nil
}

// persistSource saves the token whenever the underlying source refreshes it
// and maps a rejected refresh token to ErrSignedOut.
type persistSource struct {
	base oauth2.TokenSource
	save func(*oauth2.Token) error
	mu   sync.Mutex
	last string
}

// NewPersistSource wraps base: when it returns a token with a new access
// token, save is called. A rejected refresh (invalid_grant) becomes ErrSignedOut.
func NewPersistSource(base oauth2.TokenSource, lastAccess string, save func(*oauth2.Token) error) oauth2.TokenSource {
	return &persistSource{base: base, save: save, last: lastAccess}
}

func (p *persistSource) Token() (*oauth2.Token, error) {
	t, err := p.base.Token()
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.ErrorCode == "invalid_grant" {
			return nil, ErrSignedOut
		}
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if t.AccessToken != p.last {
		p.last = t.AccessToken
		if err := p.save(t); err != nil {
			return nil, fmt.Errorf("save refreshed token: %w", err)
		}
	}
	return t, nil
}

// HTTPClient builds an HTTP client from the stored client and token. It
// refreshes the token as needed and writes the refreshed token back to the
// store. When the token is missing or was rejected (expired or revoked), the
// requests fail with an error for which errors.Is(err, ErrSignedOut) is true.
func HTTPClient(ctx context.Context, s Store) (*http.Client, error) {
	c, err := s.LoadClient()
	if err != nil {
		return nil, fmt.Errorf("load client: %w", err)
	}
	tok, err := s.LoadToken()
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrSignedOut
		}
		return nil, fmt.Errorf("load token: %w", err)
	}
	if tok.RefreshToken == "" {
		return nil, ErrSignedOut
	}
	cfg := c.config(nil)
	src := NewPersistSource(cfg.TokenSource(ctx, tok), tok.AccessToken, s.SaveToken)
	return oauth2.NewClient(ctx, oauth2.ReuseTokenSource(tok, src)), nil
}
