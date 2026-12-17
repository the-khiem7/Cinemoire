package wizard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cinemoire/internal/auth"
)

const fakeSecret = "test-secret-value-1234"

func clientJSON(kind, tokenURI string) string {
	return `{"` + kind + `":{"client_id":"id-1.apps.example","client_secret":"` + fakeSecret +
		`","auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"` + tokenURI + `"}}`
}

type rig struct {
	svc      *Service
	store    *auth.MemoryStore
	settings string
	mu       sync.Mutex
	opened   []string
	finished bool
	browser  func(u string)
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{store: auth.NewMemoryStore(), settings: filepath.Join(t.TempDir(), "sub", "settings.json")}
	s, err := New(Options{
		Store:        r.store,
		SettingsPath: r.settings,
		OpenURL: func(u string) error {
			r.mu.Lock()
			r.opened = append(r.opened, u)
			b := r.browser
			r.mu.Unlock()
			if b != nil {
				go b(u)
			}
			return nil
		},
		OnFinish: func() { r.finished = true },
	})
	if err != nil {
		t.Fatal(err)
	}
	r.svc = s
	return r
}

func (r *rig) openedURLs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.opened...)
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// fakeGoogle serves a token endpoint and trusts its host in the service.
func (r *rig) fakeGoogle(t *testing.T, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if status != 200 {
			w.WriteHeader(status)
			w.Write([]byte(`{"error":"invalid_client"}`))
			return
		}
		w.Write([]byte(`{"access_token":"acc-1","refresh_token":"ref-1","token_type":"Bearer","expires_in":3600}`))
	}))
	t.Cleanup(srv.Close)
	host := mustParse(t, srv.URL).Host
	r.svc.trustURL = func(u *url.URL) bool { return isGoogleURL(u) || u.Host == host }
	// The "browser" follows the redirect with a code and the state.
	r.browser = func(u string) {
		p, _ := url.Parse(u)
		q := p.Query()
		cb := q.Get("redirect_uri") + "?code=abc&state=" + url.QueryEscape(q.Get("state"))
		if resp, err := http.Get(cb); err == nil {
			resp.Body.Close()
		}
	}
	return srv
}

func mustParse(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestStepsAreGated(t *testing.T) {
	r := newRig(t)
	s := r.svc
	dir := t.TempDir()

	if st := s.State(); st.Step != StepWelcome || !st.CanNext {
		t.Fatalf("start: %+v", st)
	}
	for i := 0; i < 2; i++ { // welcome, project
		if err := s.Next().Error; err != "" {
			t.Fatalf("next %d: %v", i, err)
		}
	}
	if st := s.State(); st.Step != StepConsent || st.CanNext {
		t.Fatalf("consent step must wait for a choice: %+v", st)
	}
	if s.Next().Error == "" {
		t.Fatal("next passed without a consent choice")
	}
	if s.SetConsent("maybe").Error == "" {
		t.Fatal("unknown consent accepted")
	}
	if err := s.SetConsent(ConsentTesting).Error; err != "" {
		t.Fatal(err)
	}
	if err := s.Next().Error; err != "" {
		t.Fatal(err)
	}
	if s.Next().Error == "" {
		t.Fatal("client step passed without a client")
	}
	if c := s.ParseClientJSON(clientJSON("installed", "https://oauth2.googleapis.com/token")); !c.OK {
		t.Fatalf("valid client refused: %q", c.Message)
	}
	if err := s.Next().Error; err != "" {
		t.Fatal(err)
	}
	if s.Next().Error == "" {
		t.Fatal("sign in step passed without a token")
	}
	if err := r.store.SaveToken(tokenWithRefresh()); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.signedIn = true
	s.mu.Unlock()
	if err := s.Next().Error; err != "" {
		t.Fatal(err)
	}
	if st := s.State(); st.Step != StepFolder || st.CanNext {
		t.Fatalf("last step: %+v", st)
	}
	if s.Finish().Error == "" {
		t.Fatal("finish without a folder")
	}
	if c := s.SetFolder(dir); !c.OK {
		t.Fatalf("folder refused: %q", c.Message)
	}
	if err := s.Finish().Error; err != "" {
		t.Fatal(err)
	}
	if !r.finished || !s.State().Done {
		t.Fatal("finish did not complete")
	}

	// Back works and stops at the first step.
	for i := 0; i < 10; i++ {
		s.Back()
	}
	if s.State().Step != StepWelcome {
		t.Fatalf("back stopped at %d", s.State().Step)
	}
}

func TestResumeAtSavedStep(t *testing.T) {
	r := newRig(t)
	r.svc.SetConsent(ConsentProduction)
	r.svc.Next() // welcome -> project
	r.svc.Next() // project -> consent
	r.svc.Next() // consent -> client
	if r.svc.State().Step != StepClient {
		t.Fatalf("setup: %+v", r.svc.State())
	}
	again, err := New(Options{Store: r.store, SettingsPath: r.settings, OpenURL: func(string) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if st := again.State(); st.Step != StepClient || st.Consent != ConsentProduction {
		t.Fatalf("not resumed: %+v", st)
	}

	// A saved step past a failing check is pulled back.
	raw, _ := os.ReadFile(r.settings)
	m := map[string]any{}
	json.Unmarshal(raw, &m)
	m["wizard_step"] = 5
	raw, _ = json.Marshal(m)
	os.WriteFile(r.settings, raw, 0o600)
	again, _ = New(Options{Store: r.store, SettingsPath: r.settings, OpenURL: func(string) error { return nil }})
	if st := again.State(); st.Step != StepClient {
		t.Fatalf("resume went past the client check: %+v", st)
	}
}

func TestRestartKeepsSignIn(t *testing.T) {
	r := newRig(t)
	r.svc.SetConsent(ConsentTesting)
	r.svc.Next()
	if st := r.svc.Restart(); st.Step != 0 || st.Consent != ConsentTesting {
		t.Fatalf("%+v", st)
	}
}

func TestConsolePageAllowList(t *testing.T) {
	r := newRig(t)
	for _, k := range []string{"project", "api", "consent", "audience", "credentials"} {
		if c := r.svc.OpenConsolePage(k); !c.OK {
			t.Fatalf("%s: %v", k, c.Message)
		}
	}
	for _, u := range r.openedURLs() {
		if !strings.HasPrefix(u, "https://console.cloud.google.com/") {
			t.Fatalf("opened %q", u)
		}
	}
	before := len(r.openedURLs())
	for _, k := range []string{"", "https://example.com", "http://console.cloud.google.com/", "../etc", "PROJECT",
		"https://console.cloud.google.com.evil.example/", "file:///C:/Windows/notepad.exe", "cmd /c calc"} {
		if r.svc.OpenConsolePage(k).OK {
			t.Fatalf("kind %q was accepted", k)
		}
	}
	if len(r.openedURLs()) != before {
		t.Fatal("a rejected kind opened a page")
	}
}

func TestParseClientJSONMessages(t *testing.T) {
	r := newRig(t)
	cases := []struct {
		name, text, want string
		ok               bool
	}{
		{"empty", "  ", msgEmptyClient, false},
		{"web", clientJSON("web", "https://oauth2.googleapis.com/token"), msgWebClient, false},
		{"not json", "hello", msgBadClient, false},
		{"other json", `{"a":1}`, msgBadClient, false},
		{"no secret", `{"installed":{"client_id":"x"}}`, msgNoFields, false},
		{"foreign token host", clientJSON("installed", "https://evil.example/token"), msgHostClient, false},
		{"plain http token host", clientJSON("installed", "http://oauth2.googleapis.com/token"), msgHostClient, false},
		{"too big", strings.Repeat("a", maxClientJSON+1), msgBigClient, false},
		{"good", clientJSON("installed", "https://oauth2.googleapis.com/token"), "", true},
	}
	for _, c := range cases {
		got := r.svc.ParseClientJSON(c.text)
		if got.OK != c.ok || (!c.ok && got.Message != c.want) {
			t.Errorf("%s: %+v", c.name, got)
		}
		if strings.Contains(got.Message, fakeSecret) {
			t.Errorf("%s: message shows the secret", c.name)
		}
	}
	if cl, err := r.store.LoadClient(); err != nil || cl.Secret != fakeSecret {
		t.Fatalf("good client not stored: %v", err)
	}
}

func TestBadClientDoesNotReplaceStoredOne(t *testing.T) {
	r := newRig(t)
	r.svc.ParseClientJSON(clientJSON("installed", "https://oauth2.googleapis.com/token"))
	r.svc.ParseClientJSON(clientJSON("web", "https://oauth2.googleapis.com/token"))
	if _, err := r.store.LoadClient(); err != nil {
		t.Fatal("stored client lost")
	}
}

func TestNewClientKeepsOldSignInUntilNewOneSucceeds(t *testing.T) {
	r := newRig(t)
	r.svc.ParseClientJSON(clientJSON("installed", "https://oauth2.googleapis.com/token"))
	r.store.SaveToken(tokenWithRefresh())
	r.svc.mu.Lock()
	r.svc.signedIn = true
	r.svc.mu.Unlock()

	// A different client, then a sign in Google rejects: the old pair stays.
	bad := r.fakeGoogle(t, 401)
	other := strings.Replace(clientJSON("installed", bad.URL+"/token"), "id-1", "id-2", 1)
	if c := r.svc.ParseClientJSON(other); !c.OK {
		t.Fatal(c.Message)
	}
	if r.svc.State().SignedIn {
		t.Fatal("the wizard counts the old sign-in for a new client")
	}
	if c, _ := r.store.LoadClient(); c.ID != "id-1.apps.example" {
		t.Fatalf("stored client replaced before the sign in: %q", c.ID)
	}
	if tok, err := r.store.LoadToken(); err != nil || tok.RefreshToken != "ref-0" {
		t.Fatal("old token dropped before the sign in")
	}
	r.svc.SignIn()
	waitFor(t, "failed sign in", func() bool { return !r.svc.State().Signing })
	if c, _ := r.store.LoadClient(); c.ID != "id-1.apps.example" {
		t.Fatalf("a failed sign in replaced the client: %q", c.ID)
	}
	if tok, err := r.store.LoadToken(); err != nil || tok.RefreshToken != "ref-0" {
		t.Fatal("a failed sign in dropped the old token")
	}

	// The same client against a Google that accepts: now both are replaced.
	good := r.fakeGoogle(t, 200)
	other = strings.Replace(clientJSON("installed", good.URL+"/token"), "id-1", "id-2", 1)
	if c := r.svc.ParseClientJSON(other); !c.OK {
		t.Fatal(c.Message)
	}
	r.svc.SignIn()
	waitFor(t, "sign in", func() bool { return !r.svc.State().Signing })
	if !r.svc.State().SignedIn {
		t.Fatalf("%+v", r.svc.State())
	}
	if c, _ := r.store.LoadClient(); c.ID != "id-2.apps.example" {
		t.Fatalf("client after the sign in: %q", c.ID)
	}
	if tok, err := r.store.LoadToken(); err != nil || tok.RefreshToken != "ref-1" {
		t.Fatal("new token not stored")
	}
}

func TestNewClientWithoutTokenReplacesAtOnce(t *testing.T) {
	r := newRig(t)
	r.svc.ParseClientJSON(clientJSON("installed", "https://oauth2.googleapis.com/token"))
	other := strings.Replace(clientJSON("installed", "https://oauth2.googleapis.com/token"), "id-1", "id-2", 1)
	if c := r.svc.ParseClientJSON(other); !c.OK {
		t.Fatal(c.Message)
	}
	if c, _ := r.store.LoadClient(); c.ID != "id-2.apps.example" {
		t.Fatalf("client = %q", c.ID)
	}
}

func TestRestartReadsTheFolderAgain(t *testing.T) {
	r := newRig(t)
	first, second := t.TempDir(), t.TempDir()
	if c := r.svc.SetFolder(first); !c.OK {
		t.Fatal(c.Message)
	}
	// Settings changes the folder while the wizard service lives on.
	if err := SaveFolder(r.settings, second); err != nil {
		t.Fatal(err)
	}
	if st := r.svc.Restart(); st.Folder != second {
		t.Fatalf("folder after restart = %q, want the one Settings saved", st.Folder)
	}
	if set, _ := LoadSettings(r.settings); set.Folder != second {
		t.Fatalf("restart wrote back the old folder: %q", set.Folder)
	}
}

func TestSignInSavesChannelTitle(t *testing.T) {
	r := newRig(t)
	srv := r.fakeGoogle(t, 200)
	r.svc.opt.Identify = func(context.Context) string { return "My channel" }
	r.svc.ParseClientJSON(clientJSON("installed", srv.URL+"/token"))
	r.svc.SignIn()
	waitFor(t, "sign in", func() bool { return !r.svc.State().Signing })
	if got := LoadChannel(r.settings); got != "My channel" {
		t.Fatalf("channel = %q", got)
	}
}
func TestSignInStoresTokenNotInState(t *testing.T) {
	r := newRig(t)
	srv := r.fakeGoogle(t, 200)
	r.svc.opt.Identify = func(context.Context) string { return "My channel" }
	if c := r.svc.ParseClientJSON(clientJSON("installed", srv.URL+"/token")); !c.OK {
		t.Fatal(c.Message)
	}
	if c := r.svc.SignIn(); !c.OK {
		t.Fatal(c.Message)
	}
	waitFor(t, "sign in", func() bool { return !r.svc.State().Signing })
	st := r.svc.State()
	if !st.SignedIn || st.Account != "My channel" || st.SignInMessage != "" {
		t.Fatalf("%+v", st)
	}
	tok, err := r.store.LoadToken()
	if err != nil || tok.RefreshToken != "ref-1" {
		t.Fatalf("token not stored: %v", err)
	}
	b, _ := json.Marshal(st)
	for _, secret := range []string{fakeSecret, "acc-1", "ref-1"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("state shows %q", secret)
		}
	}
	// The browser got a Google-style authorization address.
	u := r.openedURLs()
	if len(u) != 1 || !strings.Contains(u[0], "code_challenge_method=S256") {
		t.Fatalf("opened: %v", u)
	}
}

func TestSignInRejectedByGoogle(t *testing.T) {
	r := newRig(t)
	srv := r.fakeGoogle(t, 401)
	r.svc.ParseClientJSON(clientJSON("installed", srv.URL+"/token"))
	if c := r.svc.SignIn(); !c.OK {
		t.Fatal(c.Message)
	}
	waitFor(t, "sign in end", func() bool { return !r.svc.State().Signing })
	st := r.svc.State()
	if st.SignedIn || !strings.Contains(st.SignInMessage, "Google did not accept") {
		t.Fatalf("%+v", st)
	}
	if _, err := r.store.LoadToken(); err == nil {
		t.Fatal("token stored after a failed sign in")
	}
}

func TestSignInCancel(t *testing.T) {
	r := newRig(t)
	r.svc.trustURL = func(u *url.URL) bool { return true }
	r.svc.ParseClientJSON(clientJSON("installed", "https://oauth2.googleapis.com/token"))
	if c := r.svc.SignIn(); !c.OK { // the browser never answers
		t.Fatal(c.Message)
	}
	waitFor(t, "browser open", func() bool { return len(r.openedURLs()) == 1 })
	if r.svc.SignIn().OK {
		t.Fatal("second sign in started while one runs")
	}
	if r.svc.Back().Error == "" {
		t.Fatal("back allowed while signing in")
	}
	r.svc.CancelSignIn()
	waitFor(t, "cancel", func() bool { return !r.svc.State().Signing })
	if st := r.svc.State(); st.SignedIn || st.SignInMessage != "Sign in was cancelled." {
		t.Fatalf("%+v", st)
	}
}

func TestSignInNeedsClient(t *testing.T) {
	r := newRig(t)
	if r.svc.SignIn().OK {
		t.Fatal("sign in without a client")
	}
}

func TestSignInRefusesNonGoogleAuthAddress(t *testing.T) {
	r := newRig(t)
	// The client points the browser at a foreign host; trustURL is the default.
	r.store.SaveClient(auth.Client{ID: "i", Secret: "s", AuthURI: "https://evil.example/auth"})
	r.svc.clientOK = true
	if c := r.svc.SignIn(); !c.OK {
		t.Fatal(c.Message)
	}
	waitFor(t, "end", func() bool { return !r.svc.State().Signing })
	if len(r.openedURLs()) != 0 {
		t.Fatalf("opened %v", r.openedURLs())
	}
}

func TestSettingsFileHasNoSecrets(t *testing.T) {
	r := newRig(t)
	srv := r.fakeGoogle(t, 200)
	dir := t.TempDir()
	r.svc.ParseClientJSON(clientJSON("installed", srv.URL+"/token"))
	r.svc.SetConsent(ConsentProduction)
	r.svc.SignIn()
	waitFor(t, "sign in", func() bool { return r.svc.State().SignedIn })
	r.svc.SetFolder(dir)
	if err := r.svc.Finish().Error; err != "" {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(r.settings)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{fakeSecret, "acc-1", "ref-1", "id-1"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("settings file holds %q", secret)
		}
	}
	got, err := LoadSettings(r.settings)
	if err != nil {
		t.Fatal(err)
	}
	if !got.WizardDone || got.Folder != filepath.Clean(dir) || got.Consent != ConsentProduction {
		t.Fatalf("%+v", got)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(r.settings), "*.tmp"))
	if len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestSaveSettingsKeepsOtherKeys(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(p, []byte(`{"limit":5,"folder":"old"}`), 0o600)
	if err := SaveSettings(p, Settings{Folder: "new"}); err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	raw, _ := os.ReadFile(p)
	json.Unmarshal(raw, &m)
	if m["limit"] != float64(5) || m["folder"] != "new" {
		t.Fatalf("%v", m)
	}
}

func TestCheckFolder(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	os.WriteFile(file, []byte("x"), 0o600)
	cases := []struct {
		name, path string
		ok         bool
	}{
		{"empty", "", false},
		{"relative", "recordings", false},
		{"missing", filepath.Join(dir, "nope"), false},
		{"file", file, false},
		{"folder", dir, true},
	}
	for _, c := range cases {
		if got := checkFolder(c.path); got.OK != c.ok || got.Message == "" {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	if got := cleanPath(`  "` + dir + `"  `); got != filepath.Clean(dir) {
		t.Fatalf("cleanPath: %q", got)
	}
	r := newRig(t)
	if c := r.svc.SetFolder(filepath.Join(dir, "nope")); c.OK || r.svc.State().FolderOK {
		t.Fatal("missing folder kept")
	}
}

func TestPickFolder(t *testing.T) {
	dir := t.TempDir()
	r := newRig(t)
	r.svc.opt.PickFolder = func() (string, error) { return dir, nil }
	c := r.svc.PickFolder()
	if !c.OK || r.svc.State().Folder != filepath.Clean(dir) {
		t.Fatalf("%+v", c)
	}
	r.svc.opt.PickFolder = func() (string, error) { return "", nil }
	if c := r.svc.PickFolder(); c.OK || c.Message != "" {
		t.Fatalf("cancelled dialog: %+v", c)
	}
}

func TestNeedsSetup(t *testing.T) {
	r := newRig(t)
	if !NeedsSetup(r.store, r.settings) {
		t.Fatal("fresh machine does not need setup")
	}
	r.store.SaveClient(auth.Client{ID: "i", Secret: "s"})
	r.store.SaveToken(tokenWithRefresh())
	if !NeedsSetup(r.store, r.settings) {
		t.Fatal("unfinished wizard does not need setup")
	}
	SaveSettings(r.settings, Settings{WizardDone: true})
	if NeedsSetup(r.store, r.settings) {
		t.Fatal("finished setup still needed")
	}
	r.store.Delete()
	if !NeedsSetup(r.store, r.settings) {
		t.Fatal("missing client or token not noticed")
	}
}

func TestSignInMessages(t *testing.T) {
	cases := map[string]string{
		"authorization denied: access_denied": "Access was not allowed. Try again and allow upload access.",
		"timed out after 5m0s waiting":        "The sign in took too long. Try again.",
		"open browser: x":                     "Could not open the browser.",
		"something odd " + fakeSecret:         "Sign in did not finish. Try again.",
	}
	for in, want := range cases {
		got := signInMessage(errString(in))
		if got != want {
			t.Errorf("%q -> %q", in, got)
		}
		if strings.Contains(got, fakeSecret) {
			t.Error("message shows the secret")
		}
	}
}
