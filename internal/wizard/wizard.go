// Package wizard is the logic behind the setup window: the six steps, the
// checks that gate each one, the fixed list of Google Cloud pages it may open,
// the client JSON check, the sign-in run and the settings file. It has no GUI
// code; the window is built in cmd/cinemoire and calls these methods.
//
// Secrets: the OAuth client and the token go to the auth store only. Nothing
// returned to the frontend, written to the settings file or put in an error
// message contains the client secret or a token.
package wizard

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"cinemoire/internal/auth"
)

// The six steps, in order.
const (
	StepWelcome = iota
	StepProject
	StepConsent
	StepClient
	StepSignIn
	StepFolder
	stepCount
)

// Consent screen outcomes the user can choose.
const (
	ConsentProduction = "production"
	ConsentTesting    = "testing"
)

// maxClientJSON is the largest client text accepted; real files are about 400 bytes.
const maxClientJSON = 64 * 1024

// State is what the frontend draws. It holds no secret.
type State struct {
	Step          int    `json:"step"`
	CanNext       bool   `json:"canNext"`
	Consent       string `json:"consent"`
	ClientOK      bool   `json:"clientOk"`
	SignedIn      bool   `json:"signedIn"`
	Account       string `json:"account"`
	Signing       bool   `json:"signing"`
	SignInMessage string `json:"signInMessage"`
	Folder        string `json:"folder"`
	FolderOK      bool   `json:"folderOk"`
	Done          bool   `json:"done"`
	// Error is a friendly sentence when the action that returned this state failed.
	Error string `json:"error,omitempty"`
}

// Check is the result of validating a pasted client or a folder.
type Check struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// Options connects the service to the outside world. Store and SettingsPath are required.
type Options struct {
	Store        auth.Store
	SettingsPath string
	// OpenURL opens a page in the system browser. Required.
	OpenURL func(url string) error
	// PickFolder shows the folder dialog and returns the chosen path ("" when cancelled).
	PickFolder func() (string, error)
	// Identify returns a display name for the signed-in account; may be nil.
	// It runs after the token is stored and must not fail the sign-in.
	Identify func(ctx context.Context) string
	// OnFinish runs after the settings file is written; may be nil.
	OnFinish func()
	// OnSignedIn runs after a sign in succeeded and its token is stored; may be nil.
	OnSignedIn func()
}

// Service is bound to the frontend. All exported methods are callable from it.
type Service struct {
	opt Options
	// signIn and trustURL are replaced in tests.
	signIn   func(context.Context, auth.Client, auth.Options) (*oauth2.Token, error)
	trustURL func(u *url.URL) bool

	mu       sync.Mutex
	set      Settings
	clientOK bool
	signedIn bool
	account  string
	signing  bool
	cancel   context.CancelFunc
	message  string
	// pending is a new client pasted while another one is signed in. It is
	// kept here, not in the store, until a sign in with it succeeds, so the
	// old sign-in keeps working until then.
	pending *auth.Client
}

// New loads the saved settings and the auth store state.
func New(o Options) (*Service, error) {
	if o.Store == nil || o.SettingsPath == "" || o.OpenURL == nil {
		return nil, errors.New("wizard: Store, SettingsPath and OpenURL are required")
	}
	set, err := LoadSettings(o.SettingsPath)
	if err != nil {
		return nil, err
	}
	s := &Service{opt: o, set: set, signIn: auth.SignIn, trustURL: isGoogleURL}
	s.clientOK, s.signedIn = storeState(o.Store)
	// Resume where the user stopped, but never past a step whose check fails.
	if r := s.reachable(); s.set.Step > r {
		s.set.Step = r
	}
	if s.set.Step < 0 {
		s.set.Step = 0
	}
	return s, nil
}

func storeState(st auth.Store) (clientOK, signedIn bool) {
	if _, err := st.LoadClient(); err == nil {
		clientOK = true
	}
	if t, err := st.LoadToken(); err == nil && t.RefreshToken != "" {
		signedIn = true
	}
	return
}

// NeedsSetup reports whether the wizard must open by itself: no stored client
// or token, or the wizard was never finished.
func NeedsSetup(st auth.Store, settingsPath string) bool {
	set, err := LoadSettings(settingsPath)
	if err != nil || !set.WizardDone {
		return true
	}
	ok, in := storeState(st)
	return !ok || !in
}

// passes reports whether the check that lets the user leave step i holds.
// Caller holds s.mu.
func (s *Service) passes(i int) bool {
	switch i {
	case StepConsent:
		return s.set.Consent == ConsentProduction || s.set.Consent == ConsentTesting
	case StepClient:
		return s.clientOK
	case StepSignIn:
		return s.signedIn
	case StepFolder:
		return checkFolder(s.set.Folder).OK
	}
	return true
}

// reachable is the highest step the user may be on now. Caller holds s.mu or is New.
func (s *Service) reachable() int {
	for i := 0; i < stepCount-1; i++ {
		if !s.passes(i) {
			return i
		}
	}
	return stepCount - 1
}

func (s *Service) state() State {
	return State{
		Step:          s.set.Step,
		CanNext:       s.set.Step < stepCount-1 && s.passes(s.set.Step),
		Consent:       s.set.Consent,
		ClientOK:      s.clientOK,
		SignedIn:      s.signedIn,
		Account:       s.account,
		Signing:       s.signing,
		SignInMessage: s.message,
		Folder:        s.set.Folder,
		FolderOK:      s.set.Folder != "" && checkFolder(s.set.Folder).OK,
		Done:          s.set.WizardDone,
	}
}

// State returns the current state.
func (s *Service) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state()
}

// fail returns the state with an error sentence. Caller holds s.mu.
func (s *Service) fail(msg string) State {
	st := s.state()
	st.Error = msg
	return st
}

func (s *Service) save() error { return SaveSettings(s.opt.SettingsPath, s.set) }

// Next moves to the next step when the check of the current step passes.
func (s *Service) Next() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.set.Step >= stepCount-1 || !s.passes(s.set.Step) {
		return s.fail("This step is not finished yet.")
	}
	s.set.Step++
	if err := s.save(); err != nil {
		s.set.Step--
		return s.fail("Could not save your progress.")
	}
	return s.state()
}

// Back moves to the previous step.
func (s *Service) Back() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.signing {
		return s.fail("Cancel the sign in first.")
	}
	if s.set.Step > 0 {
		s.set.Step--
		if err := s.save(); err != nil {
			s.set.Step++
			return s.fail("Could not save your progress.")
		}
	}
	return s.state()
}

// Restart goes back to the first step, keeping the stored client and token.
// The tray and Settings use it for "Set up again". The settings are read
// again first, since Settings may have changed the folder since.
func (s *Service) Restart() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	if set, err := LoadSettings(s.opt.SettingsPath); err == nil {
		s.set = set
	}
	s.clientOK, s.signedIn = storeState(s.opt.Store)
	s.pending = nil
	s.set.Step = 0
	_ = s.save()
	return s.state()
}

// SetConsent records which consent screen outcome the user got.
func (s *Service) SetConsent(mode string) State {
	s.mu.Lock()
	defer s.mu.Unlock()
	if mode != ConsentProduction && mode != ConsentTesting {
		return s.fail("Choose one of the two options.")
	}
	s.set.Consent = mode
	if err := s.save(); err != nil {
		return s.fail("Could not save your choice.")
	}
	return s.state()
}

// consolePages is the only list of pages OpenConsolePage opens.
var consolePages = map[string]string{
	"project":     "https://console.cloud.google.com/projectcreate",
	"api":         "https://console.cloud.google.com/apis/library/youtube.googleapis.com",
	"consent":     "https://console.cloud.google.com/auth/overview",
	"audience":    "https://console.cloud.google.com/auth/audience",
	"credentials": "https://console.cloud.google.com/apis/credentials",
}

// OpenConsolePage opens one of a fixed list of Google Cloud console pages in
// the system browser. kind is one of project, api, consent, audience, credentials.
func (s *Service) OpenConsolePage(kind string) Check {
	u, ok := consolePages[kind]
	if !ok {
		return Check{Message: "That page is not available."}
	}
	if err := s.opt.OpenURL(u); err != nil {
		return Check{Message: "Could not open the browser. Open console.cloud.google.com yourself."}
	}
	return Check{OK: true}
}

// Friendly messages for the client JSON. Shown as is.
const (
	msgEmptyClient = "Paste the JSON text or drop the file here."
	msgWebClient   = "This is a Web application client. Create a new client of type Desktop app, then download its JSON."
	msgBadClient   = "This is not a Google client file. Download the JSON from the Credentials page and paste it here."
	msgNoFields    = "The file has no client ID or no client secret. Download it again from the Credentials page."
	msgBigClient   = "This text is too long to be a client file."
	msgHostClient  = "This file points to a server that is not Google. Download a fresh file from the Credentials page."
	msgSaveClient  = "Could not save the client in Windows Credential Manager."
)

// ParseClientJSON checks the text of the OAuth client file. When it is valid
// the client goes to the auth store. The text and the secret are never
// returned or logged.
func (s *Service) ParseClientJSON(text string) Check {
	if strings.TrimSpace(text) == "" {
		return Check{Message: msgEmptyClient}
	}
	if len(text) > maxClientJSON {
		return Check{Message: msgBigClient}
	}
	c, err := auth.ParseClient([]byte(text))
	switch {
	case errors.Is(err, auth.ErrWebClient):
		return Check{Message: msgWebClient}
	case errors.Is(err, auth.ErrMissingField):
		return Check{Message: msgNoFields}
	case err != nil:
		return Check{Message: msgBadClient}
	}
	// The sign-in sends the client secret to these addresses, so they must be Google's.
	for _, raw := range []string{c.AuthURI, c.TokenURI} {
		if raw == "" {
			continue
		}
		u, perr := url.Parse(raw)
		if perr != nil || !s.trustURL(u) {
			return Check{Message: msgHostClient}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.signing {
		return Check{Message: "Wait for the sign in to finish, or cancel it."}
	}
	if old, err := s.opt.Store.LoadClient(); err == nil && old.ID != c.ID {
		if _, terr := s.opt.Store.LoadToken(); terr == nil {
			// A different client needs a new sign in. The stored client and
			// token stay in use until that sign in succeeds.
			s.pending = &c
			s.clientOK = true
			s.signedIn, s.account = false, ""
			return Check{OK: true, Message: "Valid Desktop app client."}
		}
	}
	s.pending = nil
	if old, err := s.opt.Store.LoadClient(); err == nil && old.ID != c.ID {
		s.signedIn, s.account = false, ""
	}
	if err := s.opt.Store.SaveClient(c); err != nil {
		return Check{Message: msgSaveClient}
	}
	s.clientOK = true
	return Check{OK: true, Message: "Valid Desktop app client."}
}

func isGoogleURL(u *url.URL) bool {
	if u.Scheme != "https" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "google.com" || strings.HasSuffix(h, ".google.com") ||
		h == "googleapis.com" || strings.HasSuffix(h, ".googleapis.com")
}

// SignIn starts the browser sign in and returns at once. The frontend reads
// the outcome from State (Signing, SignedIn, SignInMessage).
func (s *Service) SignIn() Check {
	s.mu.Lock()
	if s.signing {
		s.mu.Unlock()
		return Check{Message: "Sign in is already running."}
	}
	client, err := s.opt.Store.LoadClient()
	if s.pending != nil {
		client, err = *s.pending, nil
	}
	if err != nil {
		s.mu.Unlock()
		return Check{Message: "Add your client file first (step 4)."}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.signing, s.cancel, s.message = true, cancel, ""
	s.mu.Unlock()

	go s.runSignIn(ctx, cancel, client)
	return Check{OK: true}
}

func (s *Service) runSignIn(ctx context.Context, cancel context.CancelFunc, client auth.Client) {
	defer cancel()
	tok, err := s.signIn(ctx, client, auth.Options{Open: func(u string) error {
		p, perr := url.Parse(u)
		if perr != nil || !s.trustURL(p) {
			return errors.New("refused address")
		}
		return s.opt.OpenURL(u)
	}})

	var account string
	if err == nil {
		if serr := s.storeSignIn(client, tok); serr != nil {
			err = serr
		} else if s.opt.Identify != nil {
			ictx, icancel := context.WithTimeout(ctx, 10*time.Second)
			account = s.opt.Identify(ictx)
			icancel()
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.signing, s.cancel = false, nil
	if err != nil {
		s.signedIn, s.account = false, ""
		s.message = signInMessage(err)
		return
	}
	s.signedIn, s.account, s.message = true, account, ""
	if s.pending != nil && s.pending.ID == client.ID {
		s.pending = nil
	}
	// The channel title is shown in Settings; a failed write only hides it.
	_ = SaveChannel(s.opt.SettingsPath, account)
	if s.opt.OnSignedIn != nil {
		go s.opt.OnSignedIn() // not under s.mu: the callback may call back into the service
	}
}

// storeSignIn stores the token of a finished sign in, and the client it was
// made with when that one is new. On a failed write the old pair is put back.
func (s *Service) storeSignIn(c auth.Client, tok *oauth2.Token) error {
	old, oerr := s.opt.Store.LoadClient()
	if oerr == nil && old.ID == c.ID {
		return s.opt.Store.SaveToken(tok)
	}
	oldTok, terr := s.opt.Store.LoadToken()
	if err := s.opt.Store.SaveClient(c); err != nil {
		return err
	}
	if err := s.opt.Store.SaveToken(tok); err != nil {
		if oerr == nil {
			_ = s.opt.Store.SaveClient(old)
			if terr == nil {
				_ = s.opt.Store.SaveToken(oldTok)
			}
		}
		return err
	}
	return nil
}

// signInMessage turns a sign-in failure into a short sentence. The error text
// itself is never shown.
func signInMessage(err error) string {
	var re *oauth2.RetrieveError
	text := err.Error()
	switch {
	case errors.Is(err, context.Canceled):
		return "Sign in was cancelled."
	case strings.Contains(text, "access_denied"):
		return "Access was not allowed. Try again and allow upload access."
	case strings.Contains(text, "timed out"):
		return "The sign in took too long. Try again."
	case strings.Contains(text, "open browser"):
		return "Could not open the browser."
	case errors.As(err, &re) && re.ErrorCode == "invalid_client":
		return "Google did not accept this client. Check the file from step 4."
	case strings.Contains(text, "exchange code"):
		return "Google did not finish the sign in. Check the file from step 4 and try again."
	case strings.Contains(text, "listen on loopback"):
		return "Could not wait for the browser on this computer."
	}
	return "Sign in did not finish. Try again."
}

// CancelSignIn stops a running sign in.
func (s *Service) CancelSignIn() {
	s.mu.Lock()
	c := s.cancel
	s.mu.Unlock()
	if c != nil {
		c()
	}
}

// PickFolder shows the folder dialog and checks the choice like SetFolder.
func (s *Service) PickFolder() Check {
	if s.opt.PickFolder == nil {
		return Check{Message: "Type the folder path instead."}
	}
	p, err := s.opt.PickFolder()
	if err != nil {
		return Check{Message: "Could not open the folder dialog."}
	}
	if p == "" {
		return Check{}
	}
	return s.SetFolder(p)
}

// SetFolder validates the recording folder and keeps it when it is fine.
func (s *Service) SetFolder(path string) Check {
	path = cleanPath(path)
	c := checkFolder(path)
	if !c.OK {
		s.mu.Lock()
		s.set.Folder = ""
		s.mu.Unlock()
		return c
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set.Folder = path
	if err := s.save(); err != nil {
		return Check{Message: "Could not save the folder."}
	}
	return c
}

// Finish writes the settings file with the wizard-done flag.
func (s *Service) Finish() State {
	s.mu.Lock()
	for i := 0; i < stepCount; i++ {
		if !s.passes(i) {
			st := s.fail("Some steps are not finished yet.")
			s.mu.Unlock()
			return st
		}
	}
	s.set.WizardDone = true
	s.set.Step = stepCount - 1
	err := s.save()
	var st State
	if err != nil {
		s.set.WizardDone = false
		st = s.fail("Could not save the settings.")
	} else {
		st = s.state()
	}
	s.mu.Unlock()
	if err == nil && s.opt.OnFinish != nil {
		s.opt.OnFinish()
	}
	return st
}
