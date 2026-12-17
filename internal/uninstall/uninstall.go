// Package uninstall implements "cinemoire.exe -uninstall": one confirmation,
// then it stops a running Cinémoire and removes what the app put on this PC
// (the start with Windows entry, the notification registration, the saved
// Google sign-in, and the app data folder). The recordings folder and the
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
}

// Run asks once and, after Yes, removes everything. It reports whether the
// removal ran. After No nothing changes. When the running app cannot be
// stopped, nothing is removed.
func Run(d Deps) (bool, error) {
	if err := checkDataDir(d.DataDir); err != nil {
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

// NotificationRemover removes the notification registration from a KeyTree.
type NotificationRemover struct{ Keys KeyTree }

// Remove deletes the activator CLSID key named by the app's registration, then
// the registration itself. A GUID that is not a plain GUID is not followed.
func (n NotificationRemover) Remove() error {
	guid, ok, err := n.Keys.GetString(AppIDKey, ActivatorValue)
	if err != nil {
		return err
	}
	var errs []error
	if ok && strings.TrimSpace(guid) != "" {
		if guidPattern.MatchString(guid) {
			errs = append(errs, n.Keys.DeleteTree(fmt.Sprintf(clsidKeyPattern, guid)))
		} else {
			errs = append(errs, errors.New("the stored activator is not a GUID, left alone"))
		}
	}
	errs = append(errs, n.Keys.DeleteTree(AppIDKey))
	return errors.Join(errs...)
}
