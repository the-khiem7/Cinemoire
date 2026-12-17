package shell

import (
	"context"
	"errors"
	"strconv"
	"time"

	"cinemoire/internal/wizard"
)

// Startup is the Windows startup entry. startup.Entry satisfies it.
type Startup interface {
	Enabled() (bool, error)
	Enable() error
	Disable() error
}

// ApplyStartup runs at every start once setup is finished. A new install (no
// choice stored yet) gets the startup entry and the choice "on" (CNM-D9).
// With "on" stored, an entry that still exists is written again, so it
// follows the program when it was moved; an entry removed outside the app is
// respected and the stored choice becomes "off".
func ApplyStartup(settingsPath string, st Startup) error {
	if st == nil {
		return errors.New("shell: no startup entry")
	}
	on, stored := wizard.LoadStartWithWindows(settingsPath)
	switch {
	case !stored:
		if err := st.Enable(); err != nil {
			return err
		}
		return wizard.SaveStartWithWindows(settingsPath, true)
	case on:
		enabled, err := st.Enabled()
		if err != nil {
			return err
		}
		if !enabled {
			return wizard.SaveStartWithWindows(settingsPath, false)
		}
		return st.Enable()
	}
	return nil
}

// SettingsOptions connects the Settings window to the rest of the app.
type SettingsOptions struct {
	// SettingsPath is settings.json. Required.
	SettingsPath string
	// Startup is the Windows startup entry. Required.
	Startup Startup
	// PickFolder shows the folder dialog and returns the choice, "" when cancelled.
	PickFolder func() (string, error)
	// SignedIn reports whether a sign-in is stored. Required.
	SignedIn func() bool
	// Identify reads the YouTube channel title; may be nil.
	Identify func(ctx context.Context) string
	// SetUpAgain opens the setup wizard at its first step.
	SetUpAgain func()
	// OpenLimit opens the Custom bandwidth prompt, the same one as the tray's.
	OpenLimit func()
	// Version is shown in the footer.
	Version string
}

// LimitOption is one choice of the bandwidth list.
type LimitOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// SettingsView is what the Settings window shows. It holds no secret, no
// token and no email.
type SettingsView struct {
	Folder string `json:"folder"`
	// FolderNote is one line shown under the folder when it is not usable.
	FolderNote string `json:"folderNote"`
	// Limit is the Value of the selected LimitOption.
	Limit        string        `json:"limit"`
	LimitOptions []LimitOption `json:"limitOptions"`
	Startup      bool          `json:"startup"`
	OBS          bool          `json:"obs"`
	// Account is "Signed in as <channel>", "Signed in" or "Signed out".
	Account string `json:"account"`
	Version string `json:"version"`
}

// SettingsResult is the answer to a change: whether it worked, one line of
// text when it did not, and the window as it is now.
type SettingsResult struct {
	OK      bool         `json:"ok"`
	Message string       `json:"message"`
	View    SettingsView `json:"view"`
}

// Value of the Custom choice in the bandwidth list.
const LimitCustomValue = "custom"

// LimitChoices are the bandwidth choices, the same as the tray submenu: No
// limit, the presets, and Custom (with its value while a custom limit is set).
func LimitChoices(limit int64) (options []LimitOption, selected string) {
	options = []LimitOption{{Value: "0", Label: LabelNoLimit}}
	selected = "0"
	for _, p := range Presets {
		v := strconv.FormatInt(p, 10)
		options = append(options, LimitOption{Value: v, Label: PresetLabel(p)})
		if p == limit {
			selected = v
		}
	}
	options = append(options, LimitOption{Value: LimitCustomValue, Label: CustomLabel(limit)})
	if IsCustom(limit) {
		selected = LimitCustomValue
	}
	return options, selected
}

// SettingsAPI is the service bound to the Settings window.
type SettingsAPI struct {
	core *Core
	opt  SettingsOptions
}

// NewSettingsAPI returns the bound service of the Settings window.
func NewSettingsAPI(c *Core, o SettingsOptions) (*SettingsAPI, error) {
	if c == nil || o.SettingsPath == "" || o.Startup == nil || o.SignedIn == nil {
		return nil, errors.New("shell: Core, SettingsPath, Startup and SignedIn are required")
	}
	return &SettingsAPI{core: c, opt: o}, nil
}

// State returns the window content.
func (s *SettingsAPI) State() SettingsView {
	v := SettingsView{Folder: s.core.Folder(), Version: s.opt.Version}
	if v.Folder != "" {
		if _, chk := wizard.CheckFolder(v.Folder); !chk.OK {
			v.FolderNote = chk.Message
		}
	} else {
		v.FolderNote = "No folder chosen."
	}
	v.LimitOptions, v.Limit = LimitChoices(s.core.Limit())
	// The registry is the truth: a removed entry shows unticked.
	v.Startup, _ = s.opt.Startup.Enabled()
	v.OBS = wizard.LoadOBSWebsocket(s.opt.SettingsPath)
	v.Account = s.accountText()
	return v
}

func (s *SettingsAPI) signedIn() bool {
	if !s.opt.SignedIn() {
		return false
	}
	if e := s.core.engine(); e != nil && e.Status().Reason == "signed_out" {
		return false
	}
	return true
}

func (s *SettingsAPI) accountText() string {
	if !s.signedIn() {
		return "Signed out"
	}
	if t := wizard.LoadChannel(s.opt.SettingsPath); t != "" {
		return "Signed in as " + t
	}
	return "Signed in"
}

// Account returns the Google account line. When signed in and no channel
// title is known yet it asks YouTube once, up to a few seconds, and keeps
// the title.
func (s *SettingsAPI) Account() string {
	if s.signedIn() && wizard.LoadChannel(s.opt.SettingsPath) == "" && s.opt.Identify != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		t := s.opt.Identify(ctx)
		cancel()
		if t != "" {
			_ = wizard.SaveChannel(s.opt.SettingsPath, t)
		}
	}
	return s.accountText()
}

func (s *SettingsAPI) result(ok bool, msg string) SettingsResult {
	return SettingsResult{OK: ok, Message: msg, View: s.State()}
}

// ChangeFolder shows the folder picker and applies the choice like SetFolder.
func (s *SettingsAPI) ChangeFolder() SettingsResult {
	if s.opt.PickFolder == nil {
		return s.result(false, "The folder dialog is not available.")
	}
	p, err := s.opt.PickFolder()
	if err != nil {
		return s.result(false, "Could not open the folder dialog.")
	}
	if p == "" {
		return s.result(true, "") // cancelled
	}
	return s.SetFolder(p)
}

// SetFolder applies a recording folder at once: the watcher moves to it and
// the queue stays. A folder that does not exist is refused.
func (s *SettingsAPI) SetFolder(path string) SettingsResult {
	r := s.core.SetFolder(path)
	return s.result(r.OK, r.Message)
}

// SetLimit applies one of the bandwidth choices at once. Custom opens the
// same prompt as the tray menu.
func (s *SettingsAPI) SetLimit(value string) SettingsResult {
	if value == LimitCustomValue {
		if s.opt.OpenLimit != nil {
			s.opt.OpenLimit()
		}
		return s.result(true, "")
	}
	bps, err := strconv.ParseInt(value, 10, 64)
	ok := err == nil && bps == 0
	for _, p := range Presets {
		ok = ok || (err == nil && bps == p)
	}
	if !ok {
		return s.result(false, "Choose one of the listed limits.")
	}
	if err := s.core.SetLimit(bps); err != nil {
		return s.result(false, "Could not save the limit.")
	}
	return s.result(true, "")
}

// SetStartup adds or removes the Windows startup entry at once.
func (s *SettingsAPI) SetStartup(on bool) SettingsResult {
	var err error
	if on {
		err = s.opt.Startup.Enable()
	} else {
		err = s.opt.Startup.Disable()
	}
	if err != nil {
		return s.result(false, "Could not change the Windows startup entry.")
	}
	if err := wizard.SaveStartWithWindows(s.opt.SettingsPath, on); err != nil {
		return s.result(false, "Could not save the choice.")
	}
	return s.result(true, "")
}

// SetOBS stores the obs-websocket switch. It changes nothing else (CNM-D8).
func (s *SettingsAPI) SetOBS(on bool) SettingsResult {
	if err := wizard.SaveOBSWebsocket(s.opt.SettingsPath, on); err != nil {
		return s.result(false, "Could not save the choice.")
	}
	return s.result(true, "")
}

// SetUpAgain opens the setup wizard. The stored sign-in stays in use until
// a new one succeeds.
func (s *SettingsAPI) SetUpAgain() {
	if s.opt.SetUpAgain != nil {
		s.opt.SetUpAgain()
	}
}
