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
	webDir string
	tmpDir string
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
		webDir: filepath.Join(t_abs(), "Roaming", "Cinemoire.exe"),
		tmpDir: filepath.Join(t_abs(), "Temp"),
	}
	_ = r.run.Set(startup.DefaultName, `"x"`)
	r.run.MarkTurnedOff(startup.DefaultName)
	_ = r.creds.SaveClient(auth.Client{ID: "id", Secret: "secret"})
	_ = r.creds.SaveToken(&oauth2.Token{AccessToken: "a", RefreshToken: "r"})
	r.deps = Deps{
		Dialog: r.dlg, Stopper: r.stop, Startup: r.run, StartupName: startup.DefaultName,
		Notifications: NotificationRemover{Keys: r.keys, TempDir: r.tmpDir, Files: r.files}, Credentials: r.creds, Files: r.files,
		DataDir: r.dataDr, WebViewDir: r.webDir,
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
	// Exactly these paths, and nothing else in %APPDATA% or %TEMP%.
	wantFiles := []string{filepath.Join(r.tmpDir, "Cinemoire"+testGUID+".png"), r.dataDr, r.webDir}
	if !reflect.DeepEqual(r.files.removed, wantFiles) {
		t.Errorf("paths removed: %v, want exactly %v", r.files.removed, wantFiles)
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

func TestImageNameAndWebViewDirRules(t *testing.T) {
	if got := ImageName(testGUID); got != "Cinemoire{12345678-1234-1234-1234-123456789abc}.png" {
		t.Errorf("image name %q", got)
	}
	appData := filepath.Join(t_abs(), "Roaming")
	if got := WebViewDirFor(appData, filepath.Join(t_abs(), "Apps", "Cinemoire.exe")); got != filepath.Join(appData, "Cinemoire.exe") {
		t.Errorf("web view dir %q", got)
	}
}

func TestRefusesAnotherWebViewFolder(t *testing.T) {
	roaming := filepath.Join(t_abs(), "Roaming")
	for _, dir := range []string{
		"", "Cinemoire.exe", // not absolute
		roaming,                                          // the whole %APPDATA%
		filepath.Join(roaming, "Cinemoire"),              // the data folder
		filepath.Join(roaming, "Other"),                  // no .exe name
		filepath.Join(roaming, "Other", "Cinemoire.exe"), // not beside the data folder
		filepath.Join(t_abs(), "Temp", "Cinemoire.exe"),
	} {
		r := newRig(true)
		r.deps.WebViewDir = dir
		if removed, err := Run(r.deps); err == nil || removed {
			t.Errorf("dir %q: removed=%v err=%v", dir, removed, err)
		}
		if len(r.files.removed) != 0 || r.dlg.text != "" || r.stop.calls != 0 {
			t.Errorf("dir %q: acted anyway", dir)
		}
	}
}

func TestNotificationImageOnlyWithAGUID(t *testing.T) {
	tmp := filepath.Join(t_abs(), "Temp")
	// A stored value that is not a GUID must not build a file name.
	files := &fakeFiles{}
	keys := &fakeKeys{values: map[string]string{AppIDKey + "|" + ActivatorValue: `..\x`}}
	_ = NotificationRemover{Keys: keys, TempDir: tmp, Files: files}.Remove()
	// No registration: the GUID is unknown, so no image is touched.
	none := &fakeFiles{}
	if err := (NotificationRemover{Keys: &fakeKeys{values: map[string]string{}}, TempDir: tmp, Files: none}).Remove(); err != nil {
		t.Fatal(err)
	}
	// A relative temp folder is refused.
	rel := &fakeFiles{}
	keys2 := &fakeKeys{values: map[string]string{AppIDKey + "|" + ActivatorValue: testGUID}}
	_ = NotificationRemover{Keys: keys2, TempDir: "Temp", Files: rel}.Remove()
	for name, f := range map[string]*fakeFiles{"non-GUID": files, "no registration": none, "relative temp": rel} {
		if len(f.removed) != 0 {
			t.Errorf("%s: removed %v", name, f.removed)
		}
	}
}

func TestCallbackKeyRemovedOnlyWhenItIsOurs(t *testing.T) {
	key := `Software\Classes\CLSID\` + CallbackCLSID
	cases := []struct {
		cmd  string
		want bool
	}{
		{`C:\Apps\Cinemoire.exe`, true},
		{`"C:\Program Files\Tools\cinemoire.exe" %1`, true},
		{`"C:\Apps\Other.exe" %1`, false},
		{`C:\Apps\Cinemoire.exe.bak`, false},
	}
	for _, c := range cases {
		k := &fakeKeys{values: map[string]string{key + `\LocalServer32|`: c.cmd}}
		if err := (NotificationRemover{Keys: k}).Remove(); err != nil {
			t.Fatal(err)
		}
		got := false
		for _, d := range k.deleted {
			if d == key {
				got = true
			}
		}
		if got != c.want {
			t.Errorf("%q: removed=%v, want %v", c.cmd, got, c.want)
		}
	}
	k := &fakeKeys{values: map[string]string{}}
	if err := (NotificationRemover{Keys: k}).Remove(); err != nil {
		t.Fatal(err)
	}
	for _, d := range k.deleted {
		if d == key {
			t.Error("removed a callback key that does not exist")
		}
	}
}
