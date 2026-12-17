package uninstall

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/oauth2"

	"cinemoire/internal/auth"
	"cinemoire/internal/startup"
)

type fakeDialog struct {
	yes      bool
	title    string
	text     string
	informed []string
}

func (d *fakeDialog) Confirm(title, text string) bool { d.title, d.text = title, text; return d.yes }
func (d *fakeDialog) Inform(_, text string)           { d.informed = append(d.informed, text) }

type fakeStopper struct {
	calls int
	err   error
}

func (s *fakeStopper) Stop() error { s.calls++; return s.err }

type fakeFiles struct{ removed []string }

func (f *fakeFiles) RemoveAll(p string) error { f.removed = append(f.removed, p); return nil }

// fakeKeys is an in-memory registry under HKEY_CURRENT_USER.
type fakeKeys struct {
	values  map[string]string // "path|name" -> value
	deleted []string
}

func (k *fakeKeys) GetString(path, name string) (string, bool, error) {
	v, ok := k.values[path+"|"+name]
	return v, ok, nil
}
func (k *fakeKeys) DeleteTree(path string) error { k.deleted = append(k.deleted, path); return nil }

type rig struct {
	dlg    *fakeDialog
	stop   *fakeStopper
	files  *fakeFiles
	run    *startup.MemoryStore
	creds  *auth.MemoryStore
	keys   *fakeKeys
	deps   Deps
	dataDr string
}

const testGUID = "{12345678-1234-1234-1234-123456789abc}"

func newRig(yes bool) *rig {
	r := &rig{
		dlg:    &fakeDialog{yes: yes},
		stop:   &fakeStopper{},
		files:  &fakeFiles{},
		run:    startup.NewMemoryStore(),
		creds:  auth.NewMemoryStore(),
		keys:   &fakeKeys{values: map[string]string{AppIDKey + "|" + ActivatorValue: testGUID}},
		dataDr: filepath.Join(t_abs(), "Roaming", DataDirName),
	}
	_ = r.run.Set(startup.DefaultName, `"x"`)
	r.run.MarkTurnedOff(startup.DefaultName)
	_ = r.creds.SaveClient(auth.Client{ID: "id", Secret: "secret"})
	_ = r.creds.SaveToken(&oauth2.Token{AccessToken: "a", RefreshToken: "r"})
	r.deps = Deps{
		Dialog: r.dlg, Stopper: r.stop, Startup: r.run, StartupName: startup.DefaultName,
		Notifications: NotificationRemover{Keys: r.keys}, Credentials: r.creds, Files: r.files,
		DataDir: r.dataDr,
	}
	return r
}

// t_abs returns an absolute directory that is never touched: only fakes see it.
func t_abs() string {
	p, _ := filepath.Abs(filepath.Join("testdata-not-used"))
	return p
}

func TestMessageTextIsTheApprovedText(t *testing.T) {
	want := "Remove Cinémoire from this PC? This removes the start with Windows entry, the notification registration, " +
		"your Google sign-in saved by Cinémoire, and its settings and queue. Your recordings and your YouTube videos " +
		"are not touched. You can delete Cinemoire.exe yourself afterwards."
	if Text != want {
		t.Errorf("text differs from the pack:\n got %q\nwant %q", Text, want)
	}
	if Title != "Uninstall Cinémoire" || DoneText != "Cinémoire was removed." {
		t.Errorf("title or done text differs: %q %q", Title, DoneText)
	}
	r := newRig(false)
	if _, err := Run(r.deps); err != nil {
		t.Fatal(err)
	}
	if r.dlg.title != Title || r.dlg.text != Text {
		t.Errorf("dialog shown %q / %q", r.dlg.title, r.dlg.text)
	}
}

func TestYesRemovesExactlyTheListedItems(t *testing.T) {
	r := newRig(true)
	removed, err := Run(r.deps)
	if err != nil || !removed {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	if r.stop.calls != 1 {
		t.Errorf("stop called %d times", r.stop.calls)
	}
	if _, ok, _ := r.run.Get(startup.DefaultName); ok || r.run.TurnedOff(startup.DefaultName) {
		t.Error("Run value or StartupApproved mark left")
	}
	wantKeys := []string{`Software\Classes\CLSID\` + testGUID, `Software\Classes\AppUserModelId\Cinemoire`}
	if !reflect.DeepEqual(r.keys.deleted, wantKeys) {
		t.Errorf("registry keys removed: %v, want %v", r.keys.deleted, wantKeys)
	}
	if _, err := r.creds.LoadToken(); !errors.Is(err, auth.ErrNotFound) {
		t.Error("token left")
	}
	if _, err := r.creds.LoadClient(); !errors.Is(err, auth.ErrNotFound) {
		t.Error("client left")
	}
	if !reflect.DeepEqual(r.files.removed, []string{r.dataDr}) {
		t.Errorf("folders removed: %v, want only %v", r.files.removed, r.dataDr)
	}
	if !reflect.DeepEqual(r.dlg.informed, []string{DoneText}) {
		t.Errorf("messages after Yes: %q", r.dlg.informed)
	}
}

func TestNoChangesNothing(t *testing.T) {
	r := newRig(false)
	removed, err := Run(r.deps)
	if err != nil || removed {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	if r.stop.calls != 0 || len(r.files.removed) != 0 || len(r.keys.deleted) != 0 || len(r.dlg.informed) != 0 {
		t.Errorf("No changed something: stop=%d files=%v keys=%v msgs=%v", r.stop.calls, r.files.removed, r.keys.deleted, r.dlg.informed)
	}
	if _, ok, _ := r.run.Get(startup.DefaultName); !ok || !r.run.TurnedOff(startup.DefaultName) {
		t.Error("startup entry changed")
	}
	if _, err := r.creds.LoadToken(); err != nil {
		t.Error("token removed")
	}
}

func TestRunningAppThatWillNotStopBlocksTheRemoval(t *testing.T) {
	r := newRig(true)
	r.stop.err = errors.New("still running")
	removed, err := Run(r.deps)
	if err == nil || removed {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	if len(r.files.removed) != 0 || len(r.keys.deleted) != 0 {
		t.Error("something was removed while the app still runs")
	}
	if _, ok, _ := r.run.Get(startup.DefaultName); !ok {
		t.Error("startup entry removed")
	}
}

func TestRefusesAnotherFolder(t *testing.T) {
	for _, dir := range []string{"", "Cinemoire", filepath.Join(t_abs(), "Documents"), filepath.Join(t_abs(), "Cinemoire-old")} {
		r := newRig(true)
		r.deps.DataDir = dir
		if removed, err := Run(r.deps); err == nil || removed {
			t.Errorf("dir %q: removed=%v err=%v", dir, removed, err)
		}
		if len(r.files.removed) != 0 || r.dlg.text != "" {
			t.Errorf("dir %q: acted anyway", dir)
		}
	}
}

func TestNotificationRemoverFollowsOnlyAGUID(t *testing.T) {
	keys := &fakeKeys{values: map[string]string{AppIDKey + "|" + ActivatorValue: `..\..\Run`}}
	err := NotificationRemover{Keys: keys}.Remove()
	if err == nil {
		t.Error("a non-GUID activator was accepted")
	}
	for _, k := range keys.deleted {
		if strings.Contains(k, "Run") {
			t.Errorf("followed a non-GUID: %v", keys.deleted)
		}
	}
	// No registration at all: only the (absent) app key is asked for.
	empty := &fakeKeys{values: map[string]string{}}
	if err := (NotificationRemover{Keys: empty}).Remove(); err != nil || !reflect.DeepEqual(empty.deleted, []string{AppIDKey}) {
		t.Errorf("empty: %v %v", err, empty.deleted)
	}
}
