// Package uninstall implements "cinemoire.exe -uninstall": one confirmation,
// then it stops a running Cinémoire and removes what the app put on this PC
// (the start with Windows entry, the notification registration and its image
// in the temp folder, the saved Google sign-in, the app data folder, and the
// folder the web view keeps next to it). The recordings folder and the
// YouTube videos are never touched.
//
// Every removal sits behind a small interface, so tests run on fakes and
// write nothing to the real profile.
package uninstall

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// The approved texts of the confirmation (decision CNM-D15).
const (
	Title = "Uninstall Cinémoire"
	Text  = "Remove Cinémoire from this PC? This removes the start with Windows entry, " +
		"the notification registration, your Google sign-in saved by Cinémoire, and its " +
		"settings and queue. Your recordings and your YouTube videos are not touched. " +
		"You can delete Cinemoire.exe yourself afterwards."
	DoneText = "Cinémoire was removed."
)

// DataDirName is the name of the folder under %APPDATA% that the removal
// accepts; any other folder name is refused.
const DataDirName = "Cinemoire"

// Dialog shows the two message boxes.
type Dialog interface {
	// Confirm asks a Yes/No question with No as the default and reports Yes.
	Confirm(title, text string) bool
	// Inform shows a message with an OK button.
	Inform(title, text string)
}

// Stopper stops a running Cinémoire and returns once it is gone, or an error
// when it did not go. It returns nil when none runs.
type Stopper interface{ Stop() error }

// Startup removes the start with Windows entry and its StartupApproved mark.
// The startup.Store of the app satisfies it.
type Startup interface{ Delete(name string) error }

// Notifications removes the notification registration.
type Notifications interface{ Remove() error }

// Credentials removes the stored Google sign-in (the client and the token).
// The auth.Store of the app satisfies it.
type Credentials interface{ Delete() error }

// Files removes a folder tree.
type Files interface{ RemoveAll(path string) error }

// Deps are the parts Run works with.
type Deps struct {
	Dialog        Dialog
	Stopper       Stopper
	Startup       Startup
	StartupName   string
	Notifications Notifications
	Credentials   Credentials
	Files         Files
	// DataDir is the app data folder, %APPDATA%\Cinemoire.
	DataDir string
	// WebViewDir is the folder WebView2 keeps its data in: the UI library
	// uses %APPDATA%\<name of the exe> (chromium.go, "dataPath = filepath.Join(
	// os.Getenv("AppData"), currentExeName)") when the app sets no path, and
	// this app sets none. It sits beside DataDir.
	WebViewDir string
}

// Run asks once and, after Yes, removes everything. It reports whether the
// removal ran. After No nothing changes. When the running app cannot be
// stopped, nothing is removed.
func Run(d Deps) (bool, error) {
	if err := checkDataDir(d.DataDir); err != nil {
		return false, err
	}
	if err := checkWebViewDir(d.WebViewDir, d.DataDir); err != nil {
		return false, err
	}
	if !d.Dialog.Confirm(Title, Text) {
		return false, nil
	}
	if err := d.Stopper.Stop(); err != nil {
		d.Dialog.Inform(Title, "Cinémoire is still running and could not be closed, so nothing was removed. Quit it from the tray icon and try again.")
		return false, fmt.Errorf("stop running app: %w", err)
	}
	var errs []error
	step := func(what string, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", what, err))
		}
	}
	step("start with Windows entry", d.Startup.Delete(d.StartupName))
	step("notification registration", d.Notifications.Remove())
	step("Google sign-in", d.Credentials.Delete())
	step("app data folder", d.Files.RemoveAll(d.DataDir))
	step("web view folder", d.Files.RemoveAll(d.WebViewDir))
	if err := errors.Join(errs...); err != nil {
		d.Dialog.Inform(Title, "Cinémoire could not remove everything. Close Cinémoire and run the removal again.")
		return false, err
	}
	d.Dialog.Inform(Title, DoneText)
	return true, nil
}

func checkDataDir(dir string) error {
	if dir == "" || !filepath.IsAbs(dir) || filepath.Base(filepath.Clean(dir)) != DataDirName {
		return errors.New("uninstall: refusing to remove a folder that is not the app data folder")
	}
	return nil
}

// WebViewDirFor is the folder the web view uses for an exe at exePath: the
// UI library puts it at %APPDATA%\<file name of the exe>. appData is the
// folder that holds DataDir, %APPDATA%.
func WebViewDirFor(appData, exePath string) string {
	return filepath.Join(appData, filepath.Base(exePath))
}

// checkWebViewDir accepts only a folder named like an exe (ending in .exe)
// that sits in the same parent as the app data folder, and is not that folder.
func checkWebViewDir(dir, dataDir string) error {
	bad := errors.New("uninstall: refusing to remove a folder that is not the web view folder")
	if dir == "" || !filepath.IsAbs(dir) {
		return bad
	}
	dir = filepath.Clean(dir)
	if !strings.EqualFold(filepath.Ext(dir), ".exe") || !strings.EqualFold(filepath.Dir(dir), filepath.Dir(filepath.Clean(dataDir))) {
		return bad
	}
	return nil
}

// KeyTree is the registry access the notification removal needs, under
// HKEY_CURRENT_USER.
type KeyTree interface {
	// GetString returns the string value name of key path, and whether it exists.
	GetString(path, name string) (string, bool, error)
	// DeleteTree removes a key with everything below it; an absent key is not an error.
	DeleteTree(path string) error
}

// Registry locations of the notification registration, written by the
// notification service of the UI library: the AppUserModelId key named after
// the app, whose CustomActivator value holds the GUID of the activator, and
// the CLSID key of that GUID.
const (
	AppIDKey        = `Software\Classes\AppUserModelId\Cinemoire`
	ActivatorValue  = "CustomActivator"
	clsidKeyPattern = `Software\Classes\CLSID\%s`
)

var guidPattern = regexp.MustCompile(`^\{[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\}$`)

// ImageName is the file name of the notification image: the notification
// service writes filepath.Join(os.TempDir(), appName+guid+".png") with the app
// name "Cinemoire" and the GUID of the activator (notifications_windows.go,
// "wn.iconPath = filepath.Join(os.TempDir(), wn.appName+wn.appGUID+".png")").
func ImageName(guid string) string { return AppName + guid + ".png" }

// AppName is the application name the notification service files its
// registration and image under.
const AppName = "Cinemoire"

// NotificationRemover removes the notification registration from a KeyTree
// and, when Files is set, the notification image in TempDir.
type NotificationRemover struct {
	Keys KeyTree
	// TempDir is the temp folder (os.TempDir); Files removes the image there.
	TempDir string
	Files   Files
}

// Remove deletes the notification image named by the app's GUID, the
// activator CLSID key of that GUID, then the registration itself. The image
// is read from the registration before it goes, and only the one exact file
// name is removed. A GUID that is not a plain GUID is not followed.
func (n NotificationRemover) Remove() error {
	guid, ok, err := n.Keys.GetString(AppIDKey, ActivatorValue)
	if err != nil {
		return err
	}
	var errs []error
	if ok && strings.TrimSpace(guid) != "" {
		if guidPattern.MatchString(guid) {
			if n.Files != nil && filepath.IsAbs(n.TempDir) {
				errs = append(errs, n.Files.RemoveAll(filepath.Join(n.TempDir, ImageName(guid))))
			}
			errs = append(errs, n.Keys.DeleteTree(fmt.Sprintf(clsidKeyPattern, guid)))
		} else {
			errs = append(errs, errors.New("the stored activator is not a GUID, left alone"))
		}
	}
	errs = append(errs, n.removeCallbackKey())
	errs = append(errs, n.Keys.DeleteTree(AppIDKey))
	return errors.Join(errs...)
}

// CallbackCLSID is the fixed class ID that the toast library registers for its
// notification callback, with LocalServer32 set to the exe that registered it.
// Other apps that use the same library share this ID, so the key is removed
// only when it points to Cinemoire.exe.
const CallbackCLSID = "{0F82E845-CB89-4039-BDBF-67CA33254C76}"

func (n NotificationRemover) removeCallbackKey() error {
	key := fmt.Sprintf(clsidKeyPattern, CallbackCLSID)
	cmd, ok, err := n.Keys.GetString(key+`\LocalServer32`, "")
	if err != nil || !ok {
		return err
	}
	if !strings.EqualFold(exeName(cmd), "Cinemoire.exe") {
		return nil
	}
	return n.Keys.DeleteTree(key)
}

// exeName returns the file name of the program in a LocalServer32 command
// line, which may be quoted and may carry arguments.
func exeName(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if strings.HasPrefix(cmd, `"`) {
		if end := strings.Index(cmd[1:], `"`); end >= 0 {
			cmd = cmd[1 : end+1]
		}
	} else if i := strings.Index(strings.ToLower(cmd), ".exe "); i >= 0 {
		cmd = cmd[:i+4]
	}
	return filepath.Base(strings.ReplaceAll(cmd, `\`, "/"))
}
