package wizard

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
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
	// keyBandwidth is owned by the tray, not by Settings: the wizard keeps no
	// copy of it, so saving the wizard keys never overwrites a newer limit.
	keyBandwidth = "bandwidth_limit"
)

// fileMu serializes read-modify-write cycles on the settings file inside one process.
var fileMu sync.Mutex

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
	fileMu.Lock()
	defer fileMu.Unlock()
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
	return writeRaw(path, m)
}

// LoadBandwidthLimit returns the upload speed cap in bytes per second stored
// in the settings file; 0 means no limit. A missing, negative or unreadable
// value gives 0.
func LoadBandwidthLimit(path string) int64 {
	fileMu.Lock()
	defer fileMu.Unlock()
	m, err := readRaw(path)
	if err != nil {
		return 0
	}
	var v int64
	if json.Unmarshal(m[keyBandwidth], &v) != nil || v < 0 {
		return 0
	}
	return v
}

// SaveBandwidthLimit stores the cap in bytes per second (0 for none) and
// leaves every other key as it is.
func SaveBandwidthLimit(path string, bytesPerSecond int64) error {
	if bytesPerSecond < 0 {
		bytesPerSecond = 0
	}
	fileMu.Lock()
	defer fileMu.Unlock()
	m, err := readRaw(path)
	if err != nil {
		m = map[string]json.RawMessage{}
	}
	b, _ := json.Marshal(bytesPerSecond)
	m[keyBandwidth] = b
	return writeRaw(path, m)
}

// writeRaw writes the settings atomically (temp file in the same folder, then rename).
func writeRaw(path string, m map[string]json.RawMessage) error {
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
