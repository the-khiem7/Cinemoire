package wizard

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Settings is the part of the settings file the wizard owns. The file never
// holds secrets: the OAuth client and the token live only in the auth store.
type Settings struct {
	// Folder is the recording folder.
	Folder string
	// WizardDone is true once the wizard was finished.
	WizardDone bool
	// Step is the wizard step to resume at (0 based).
	Step int
	// Consent is "production" or "testing" ("" when not chosen yet).
	Consent string
}

// Keys written to the settings file. Other keys in the file are kept as they are.
const (
	keyFolder  = "folder"
	keyDone    = "wizard_done"
	keyStep    = "wizard_step"
	keyConsent = "consent_status"
)

// DefaultSettingsPath returns <config dir>/Cinemoire/settings.json, which is
// %APPDATA%\Cinemoire\settings.json on Windows.
func DefaultSettingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Cinemoire", "settings.json"), nil
}

func readRaw(path string) (map[string]json.RawMessage, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]json.RawMessage{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string]json.RawMessage{}
	if len(b) == 0 {
		return m, nil
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("settings file is damaged: %w", err)
	}
	return m, nil
}

// LoadSettings reads the wizard settings. A missing file gives zero settings.
func LoadSettings(path string) (Settings, error) {
	m, err := readRaw(path)
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	_ = json.Unmarshal(m[keyFolder], &s.Folder)
	_ = json.Unmarshal(m[keyDone], &s.WizardDone)
	_ = json.Unmarshal(m[keyStep], &s.Step)
	_ = json.Unmarshal(m[keyConsent], &s.Consent)
	return s, nil
}

// SaveSettings writes the wizard keys and keeps any other key already in the
// file. The write is atomic (temp file in the same folder, then rename).
func SaveSettings(path string, s Settings) error {
	m, err := readRaw(path)
	if err != nil {
		// A damaged file is replaced rather than blocking setup.
		m = map[string]json.RawMessage{}
	}
	set := func(k string, v any) {
		b, _ := json.Marshal(v)
		m[k] = b
	}
	set(keyFolder, s.Folder)
	set(keyDone, s.WizardDone)
	set(keyStep, s.Step)
	set(keyConsent, s.Consent)
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "settings-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
