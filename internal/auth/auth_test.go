package auth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

const (
	fakeID     = "fake-client-id.example"
	fakeSecret = "fake-secret-value"
)

func TestParseClient(t *testing.T) {
	good := `{"installed":{"client_id":"` + fakeID + `","client_secret":"` + fakeSecret + `","auth_uri":"https://a.example/auth","token_uri":"https://a.example/token"}}`
	c, err := ParseClient([]byte(good))
	if err != nil || c.ID != fakeID || c.Secret != fakeSecret || c.TokenURI != "https://a.example/token" {
		t.Fatalf("good: %+v %v", c, err)
	}
	if strings.Contains(c.String(), fakeSecret) {
		t.Error("String leaks the secret")
	}
	cases := []struct {
		name, in string
		want     error
	}{
		{"web", `{"web":{"client_id":"x","client_secret":"` + fakeSecret + `"}}`, ErrWebClient},
		{"malformed", `{"installed":`, ErrBadClient},
		{"not object", `[1]`, ErrBadClient},
		{"no section", `{"other":{}}`, ErrBadClient},
		{"bad section", `{"installed":"x"}`, ErrBadClient},
		{"no id", `{"installed":{"client_secret":"` + fakeSecret + `"}}`, ErrMissingField},
		{"no secret", `{"installed":{"client_id":"` + fakeID + `"}}`, ErrMissingField},
	}
	for _, tc := range cases {
		_, err := ParseClient([]byte(tc.in))
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v want %v", tc.name, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), fakeSecret) {
			t.Errorf("%s: error leaks the secret", tc.name)
		}
	}
}

type fakeEndpoint struct {
	srv      *httptest.Server
	refresh  atomic.Int32
	grant    atomic.Value // "ok" or "invalid"
	lastForm atomic.Value // url.Values of the last code exchange
}

func newFakeEndpoint(t *testing.T) *fakeEndpoint {
	f := &fakeEndpoint{}
	f.grant.Store("ok")
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		if r.Form.Get("grant_type") == "refresh_token" {
			if f.grant.Load() == "invalid" {
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`)
				return
			}
			n := f.refresh.Add(1)
			io.WriteString(w, `{"access_token":"fake-access-`+string(rune('0'+n))+`","token_type":"Bearer","expires_in":3600}`)
			return
		}
		f.lastForm.Store(r.Form)
		io.WriteString(w, `{"access_token":"fake-access-0","refresh_token":"fake-refresh","token_type":"Bearer","expires_in":3600}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeEndpoint) client() Client {
	return Client{ID: fakeID, Secret: fakeSecret, AuthURI: f.srv.URL + "/auth", TokenURI: f.srv.URL + "/token"}
}

func get(t *testing.T, u string) int {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Error(err)
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestSignIn(t *testing.T) {
	f := newFakeEndpoint(t)
	var gotURL url.Values
	var wrongStatus int
	tok, err := SignIn(context.Background(), f.client(), Options{
		Timeout: 10 * time.Second,
		Open: func(s string) error {
			u, _ := url.Parse(s)
			gotURL = u.Query()
			redir := gotURL.Get("redirect_uri")
			go func() {
				wrongStatus = get(t, redir+"?code=evil&state=wrong")
				get(t, redir+"?code=fake-code&state="+gotURL.Get("state"))
			}()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != "fake-access-0" || tok.RefreshToken != "fake-refresh" {
		t.Errorf("token %+v", tok)
	}
	if wrongStatus != http.StatusBadRequest {
		t.Errorf("wrong state status = %d", wrongStatus)
	}
	if !strings.HasPrefix(gotURL.Get("redirect_uri"), "http://127.0.0.1:") {
		t.Errorf("redirect %q", gotURL.Get("redirect_uri"))
	}
	if gotURL.Get("code_challenge_method") != "S256" || gotURL.Get("code_challenge") == "" {
		t.Error("PKCE challenge missing")
	}
	if gotURL.Get("access_type") != "offline" || gotURL.Get("prompt") != "consent" || gotURL.Get("state") == "" {
		t.Errorf("query %v", gotURL)
	}
	if got := gotURL.Get("scope"); got != strings.Join(DefaultScopes, " ") {
		t.Errorf("scope %q", got)
	}
	form := f.lastForm.Load().(url.Values)
	if form.Get("code") != "fake-code" || form.Get("code_verifier") == "" {
		t.Errorf("exchange form %v", form)
	}
}

func TestSignInWrongStateOnlyThenTimeout(t *testing.T) {
	f := newFakeEndpoint(t)
	_, err := SignIn(context.Background(), f.client(), Options{
		Timeout: 300 * time.Millisecond,
		Open: func(s string) error {
			u, _ := url.Parse(s)
			go get(t, u.Query().Get("redirect_uri")+"?code=x&state=wrong")
			return nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("got %v", err)
	}
	if f.lastForm.Load() != nil {
		t.Error("code exchanged despite wrong state")
	}
}

func TestSignInCancelAndOpenError(t *testing.T) {
	f := newFakeEndpoint(t)
	ctx, cancel := context.WithCancel(context.Background())
	_, err := SignIn(ctx, f.client(), Options{Open: func(string) error { cancel(); return nil }})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancel: %v", err)
	}
	_, err = SignIn(context.Background(), f.client(), Options{Open: func(string) error { return errors.New("no browser") }})
	if err == nil || !strings.Contains(err.Error(), "no browser") {
		t.Errorf("open error: %v", err)
	}
	if _, err = SignIn(context.Background(), f.client(), Options{}); err == nil {
		t.Error("nil Open accepted")
	}
}

func storeRoundTrip(t *testing.T, s Store) {
	t.Helper()
	if _, err := s.LoadClient(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty client: %v", err)
	}
	if _, err := s.LoadToken(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty token: %v", err)
	}
	c := Client{ID: fakeID, Secret: fakeSecret}
	exp := time.Unix(1900000000, 0)
	tok := &oauth2.Token{AccessToken: "fake-access", TokenType: "Bearer", RefreshToken: "fake-refresh", Expiry: exp}
	if err := s.SaveClient(c); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveToken(tok); err != nil {
		t.Fatal(err)
	}
	gc, err := s.LoadClient()
	if err != nil || gc != c {
		t.Fatalf("client %+v %v", gc, err)
	}
	gt, err := s.LoadToken()
	if err != nil || gt.AccessToken != "fake-access" || gt.RefreshToken != "fake-refresh" || !gt.Expiry.Equal(exp) || gt.TokenType != "Bearer" {
		t.Fatalf("token %+v %v", gt, err)
	}
	tok.AccessToken = "fake-access-2"
	if err := s.SaveToken(tok); err != nil {
		t.Fatal(err)
	}
	if gt, _ = s.LoadToken(); gt.AccessToken != "fake-access-2" {
		t.Error("overwrite failed")
	}
	if err := s.Delete(); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(); err != nil {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := s.LoadToken(); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
}

func TestMemoryStore(t *testing.T) { storeRoundTrip(t, NewMemoryStore()) }

func TestHTTPClientRefreshPersistsAndSignedOut(t *testing.T) {
	f := newFakeEndpoint(t)
	s := NewMemoryStore()
	if _, err := HTTPClient(context.Background(), s); err == nil {
		t.Fatal("no client accepted")
	}
	_ = s.SaveClient(f.client())
	if _, err := HTTPClient(context.Background(), s); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("no token: %v", err)
	}
	_ = s.SaveToken(&oauth2.Token{AccessToken: "fake-old", RefreshToken: "fake-refresh", Expiry: time.Now().Add(-time.Hour)})

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.Header.Get("Authorization"))
	}))
	defer api.Close()

	hc, err := HTTPClient(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := hc.Get(api.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "Bearer fake-access-1" {
		t.Errorf("auth header %q", body)
	}
	if st, _ := s.LoadToken(); st.AccessToken != "fake-access-1" || st.RefreshToken != "fake-refresh" {
		t.Errorf("stored %+v", st)
	}

	// Expired and revoked.
	f.grant.Store("invalid")
	_ = s.SaveToken(&oauth2.Token{AccessToken: "fake-old", RefreshToken: "fake-refresh", Expiry: time.Now().Add(-time.Hour)})
	hc, err = HTTPClient(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = hc.Get(api.URL); !errors.Is(err, ErrSignedOut) {
		t.Errorf("invalid_grant: %v", err)
	}
}
