//go:build windows

package uninstall

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"cinemoire/internal/auth"
	"cinemoire/internal/startup"
)

// SingleInstanceID is the unique ID of the app's single-instance lock. The UI
// library names the lock's mutex "wails-app-<ID>-sim" in the session
// namespace.
const SingleInstanceID = "cinemoire.desktop.single-instance"

const idYes = 6 // IDYES

const (
	mutexName = "wails-app-" + SingleInstanceID + "-sim"
	quitEvent = `Local\Cinemoire.quit`
	stopWait  = 20 * time.Second
)

// Real returns the parts that act on this PC. dataDir is %APPDATA%\Cinemoire.
func Real(dataDir string) Deps {
	exe, _ := os.Executable()
	return Deps{
		Dialog:        messageBoxes{},
		Stopper:       runningApp{},
		Startup:       startup.Registry(),
		StartupName:   startup.DefaultName,
		Notifications: NotificationRemover{Keys: hkcu{}, TempDir: os.TempDir(), Files: osFiles{}},
		Credentials:   auth.NewStore(),
		Files:         osFiles{},
		DataDir:       dataDir,
		WebViewDir:    WebViewDirFor(filepath.Dir(dataDir), exe),
	}
}

type messageBoxes struct{}

func (messageBoxes) Confirm(title, text string) bool {
	r, _ := windows.MessageBox(0, windows.StringToUTF16Ptr(text), windows.StringToUTF16Ptr(title),
		windows.MB_YESNO|windows.MB_DEFBUTTON2|windows.MB_ICONQUESTION)
	return r == idYes
}

func (messageBoxes) Inform(title, text string) {
	_, _ = windows.MessageBox(0, windows.StringToUTF16Ptr(text), windows.StringToUTF16Ptr(title),
		windows.MB_OK|windows.MB_ICONINFORMATION)
}

type osFiles struct{}

func (osFiles) RemoveAll(path string) error { return os.RemoveAll(path) }

// hkcu is a KeyTree on HKEY_CURRENT_USER.
type hkcu struct{}

func (hkcu) GetString(path, name string) (string, bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	return v, err == nil, err
}

func (hkcu) DeleteTree(path string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	subs, err := k.ReadSubKeyNames(-1)
	k.Close()
	if err != nil {
		return err
	}
	for _, s := range subs {
		if err := (hkcu{}).DeleteTree(path + `\` + s); err != nil {
			return err
		}
	}
	if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// runningApp finds a running Cinémoire by its single-instance mutex and asks it
// to quit through the event it listens on.
type runningApp struct{}

func isRunning() bool {
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, windows.StringToUTF16Ptr(mutexName))
	if err != nil {
		return false
	}
	windows.CloseHandle(h)
	return true
}

func (runningApp) Stop() error {
	if !isRunning() {
		return nil
	}
	ev, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, windows.StringToUTF16Ptr(quitEvent))
	if err != nil {
		return errors.New("the running Cinémoire does not answer a quit request")
	}
	err = windows.SetEvent(ev)
	windows.CloseHandle(ev)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(stopWait)
	for time.Now().Before(deadline) {
		if !isRunning() {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("the running Cinémoire did not quit in time")
}

// ListenQuit makes the running app answer the quit request of -uninstall: it
// calls onQuit once when the request arrives. It returns at once.
func ListenQuit(onQuit func()) error {
	ev, err := windows.CreateEvent(nil, 1, 0, windows.StringToUTF16Ptr(quitEvent))
	if err != nil && ev == 0 {
		return err
	}
	go func() {
		if r, _ := windows.WaitForSingleObject(ev, windows.INFINITE); r == windows.WAIT_OBJECT_0 {
			onQuit()
		}
	}()
	return nil
}
