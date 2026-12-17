// Package startup adds and removes the per-user entry that starts the app
// when the user signs in to Windows. The real store writes only under
// HKEY_CURRENT_USER, so no administrator rights are needed.
//
// An uninstaller removes the value Name under RunKey, and the value of the
// same name under ApprovedKey that Windows may have added.
package startup

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// Registry paths under HKEY_CURRENT_USER.
const (
	// RunKey holds one value per program started at sign in.
	RunKey = `Software\Microsoft\Windows\CurrentVersion\Run`
	// ApprovedKey is where Windows (Task Manager, Settings > Apps > Startup)
	// records that the user turned an entry off.
	ApprovedKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
)

// DefaultName is the value name the app uses.
const DefaultName = "Cinemoire"

// Store holds the startup values: the Run key and the "turned off" marks
// Windows keeps beside it. The real store is the registry; tests use a
// MemoryStore.
type Store interface {
	// Get returns the command stored under name and whether one is stored.
	Get(name string) (string, bool, error)
	// Set stores the command under name and clears a "turned off" mark.
	Set(name, command string) error
	// Delete removes the command and the mark; absent values are not an error.
	Delete(name string) error
	// TurnedOff reports whether Windows marked the entry as turned off.
	TurnedOff(name string) bool
}

// Entry is one startup entry: a value name, the command it runs and where it
// is stored.
type Entry struct {
	Name    string
	Command string
	Store   Store
}

// ForExe returns the entry for the running program, quoted so a path with
// spaces works, in the real store. Started this way the app shows only its
// tray icon. A build with the testhooks tag can switch to a MemoryStore and
// another name through environment variables; a normal build cannot.
func ForExe() (Entry, error) {
	exe, err := os.Executable()
	if err != nil {
		return Entry{}, err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	e := Entry{Name: DefaultName, Command: Command(exe), Store: Registry()}
	hook(&e)
	return e, nil
}

// Command is the command line stored for exe.
func Command(exe string) string { return `"` + exe + `"` }

var errNoStore = errors.New("startup: name and store are required")

// Enabled reports whether the entry starts the app: its value exists and
// Windows has not marked it turned off.
func (e Entry) Enabled() (bool, error) {
	if e.Name == "" || e.Store == nil {
		return false, errNoStore
	}
	_, ok, err := e.Store.Get(e.Name)
	if err != nil || !ok {
		return false, err
	}
	return !e.Store.TurnedOff(e.Name), nil
}

// Current returns the stored command, "" when there is none.
func (e Entry) Current() (string, error) {
	if e.Name == "" || e.Store == nil {
		return "", errNoStore
	}
	v, _, err := e.Store.Get(e.Name)
	return v, err
}

// Enable stores the command, so ticking the box always takes effect.
func (e Entry) Enable() error {
	if e.Name == "" || e.Store == nil || e.Command == "" {
		return errors.New("startup: name, command and store are required")
	}
	return e.Store.Set(e.Name, e.Command)
}

// Disable removes the entry and its mark at once.
func (e Entry) Disable() error {
	if e.Name == "" || e.Store == nil {
		return errNoStore
	}
	return e.Store.Delete(e.Name)
}

// MemoryStore is a Store in memory, for tests.
type MemoryStore struct {
	mu   sync.Mutex
	vals map[string]string
	off  map[string]bool
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{vals: map[string]string{}, off: map[string]bool{}}
}

func (m *MemoryStore) Get(name string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.vals[name]
	return v, ok, nil
}

func (m *MemoryStore) Set(name, command string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.vals[name] = command
	delete(m.off, name)
	return nil
}

func (m *MemoryStore) Delete(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.vals, name)
	delete(m.off, name)
	return nil
}

func (m *MemoryStore) TurnedOff(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.off[name]
}

// MarkTurnedOff records the mark Windows writes when the user turns the
// entry off outside the app.
func (m *MemoryStore) MarkTurnedOff(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.off[name] = true
}
