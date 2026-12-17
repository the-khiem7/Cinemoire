package shell

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"cinemoire/internal/engine"
	"cinemoire/internal/queue"
	"cinemoire/internal/wizard"
)

// fakeStartup stands in for the registry entry.
type fakeStartup struct {
	mu      sync.Mutex
	on      bool
	writes  int
	err     error
	removed int
}

func (f *fakeStartup) Enabled() (bool, error) { f.mu.Lock(); defer f.mu.Unlock(); return f.on, nil }
func (f *fakeStartup) Enable() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.on = true
	f.writes++
	return nil
}
func (f *fakeStartup) Disable() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.on = false
	f.removed++
	return nil
}

type settingsRig struct {
	core     *Core
	path     string
	eng      *fakeEngine
	start    *fakeStartup
	api      *SettingsAPI
	signedIn bool
	picked   string
	limits   int
	setups   int
	idents   int
	ident    string
}

func newSettingsRig(t *testing.T) *settingsRig {
	t.Helper()
	c, path, _ := newCore(t, nil)
	r := &settingsRig{core: c, path: path, eng: newFake(), start: &fakeStartup{}, signedIn: true}
	folder := t.TempDir()
	if err := wizard.SaveSettings(path, wizard.Settings{Folder: folder, WizardDone: true}); err != nil {
		t.Fatal(err)
	}
	start(t, c, r.eng)
	api, err := NewSettingsAPI(c, SettingsOptions{
		SettingsPath: path,
		Startup:      r.start,
		PickFolder:   func() (string, error) { return r.picked, nil },
		SignedIn:     func() bool { return r.signedIn },
		Identify:     func(context.Context) string { r.idents++; return r.ident },
		SetUpAgain:   func() { r.setups++ },
		OpenLimit:    func() { r.limits++ },
		Version:      "0.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	r.api = api
	return r
}

func TestSettingsRowsAndNoSecrets(t *testing.T) {
	r := newSettingsRig(t)
	if err := wizard.SaveChannel(r.path, "My channel"); err != nil {
		t.Fatal(err)
	}
	v := r.api.State()
	if v.Folder == "" || v.FolderNote != "" || v.Limit != "0" || v.Startup || v.OBS ||
		v.Account != "Signed in as My channel" || v.Version != "0.1" {
		t.Fatalf("%+v", v)
	}
	var labels []string
	for _, o := range v.LimitOptions {
		labels = append(labels, o.Label)
	}
	if got := strings.Join(labels, "|"); got != "No limit|2 MB/s|5 MB/s|10 MB/s|Custom..." {
		t.Fatalf("limit choices %q", got)
	}
	v.Folder = ""
	b, _ := json.Marshal(v)
	for _, k := range []string{"token", "secret", "email", "@"} {
		if strings.Contains(strings.ToLower(string(b)), k) {
			t.Fatalf("view mentions %q: %s", k, b)
		}
	}
	// The view has the five rows' fields and nothing else besides the version.
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	want := []string{"folder", "folderNote", "limit", "limitOptions", "startup", "obs", "account", "version"}
	if len(m) != len(want) {
		t.Fatalf("fields %v", m)
	}
	for _, k := range want {
		if _, ok := m[k]; !ok {
			t.Errorf("field %s missing", k)
		}
	}
}

func TestSettingsLimitChoicesMatchTrayMenu(t *testing.T) {
	for _, limit := range []int64{0, 2 << 20, 5 << 20, 10 << 20, 3<<20 + 1<<19} {
		opts, sel := LimitChoices(limit)
		var sub []MenuEntry
		for _, e := range BuildMenu(BuildTray(engine.Status{Kind: engine.StatusIdle}, false, limit)) {
			if e.ID == IDBandwidth {
				sub = e.Sub
			}
		}
		if len(sub) != len(opts) {
			t.Fatalf("limit %d: %d choices, tray has %d", limit, len(opts), len(sub))
		}
		for i := range sub {
			if sub[i].Label != opts[i].Label {
				t.Errorf("limit %d choice %d: %q vs tray %q", limit, i, opts[i].Label, sub[i].Label)
			}
			if sub[i].Checked != (opts[i].Value == sel) {
				t.Errorf("limit %d choice %d: selection differs from the tray check", limit, i)
			}
		}
	}
}

func trayLimitChecked(c *Core) string {
	for _, e := range BuildMenu(c.Tray()) {
		for _, s := range e.Sub {
			if s.Checked {
				return s.Label
			}
		}
	}
	return ""
}

func TestBandwidthSyncBetweenSettingsAndTray(t *testing.T) {
	r := newSettingsRig(t)
	changed := make(chan struct{}, 8)
	r.core.OnChange(func() { changed <- struct{}{} })

	// Settings to tray, engine and file.
	res := r.api.SetLimit(strconv.FormatInt(5<<20, 10))
	if !res.OK || res.View.Limit != strconv.FormatInt(5<<20, 10) {
		t.Fatalf("%+v", res)
	}
	if r.eng.limit != 5<<20 || wizard.LoadBandwidthLimit(r.path) != 5<<20 || trayLimitChecked(r.core) != "5 MB/s" {
		t.Fatalf("engine %d file %d tray %q", r.eng.limit, wizard.LoadBandwidthLimit(r.path), trayLimitChecked(r.core))
	}
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("no change callback for the tray")
	}

	// Tray to Settings.
	if err := r.core.SetLimit(2 << 20); err != nil {
		t.Fatal(err)
	}
	if v := r.api.State(); v.Limit != strconv.FormatInt(2<<20, 10) {
		t.Fatalf("settings shows %q", v.Limit)
	}
	// A custom value from the tray prompt shows as Custom with its value.
	if r := r.core.SetLimitText("3.5"); !r.OK {
		t.Fatal(r.Message)
	}
	v := r.api.State()
	if v.Limit != LimitCustomValue || v.LimitOptions[len(v.LimitOptions)-1].Label != "Custom... (3.5 MB/s)" {
		t.Fatalf("%+v", v)
	}
	// Custom in Settings opens the same prompt and changes nothing by itself.
	if res := r.api.SetLimit(LimitCustomValue); !res.OK || r.limits != 1 || r.core.Limit() != 3<<20+1<<19 {
		t.Fatalf("custom: %+v limits=%d", res, r.limits)
	}
	// No limit, and values outside the list are refused.
	if res := r.api.SetLimit("0"); !res.OK || r.eng.limit != 0 || trayLimitChecked(r.core) != "No limit" {
		t.Fatalf("no limit: %+v", res)
	}
	for _, bad := range []string{"", "-1", "123", "fast"} {
		if res := r.api.SetLimit(bad); res.OK || res.Message == "" {
			t.Errorf("%q accepted", bad)
		}
	}
	// It survives a restart.
	_ = r.api.SetLimit(strconv.FormatInt(10<<20, 10))
	c2, _ := New(Options{SettingsPath: r.path, OpenURL: func(string) error { return nil }})
	if c2.Limit() != 10<<20 {
		t.Fatalf("after restart %d", c2.Limit())
	}
}

func TestSettingsFolder(t *testing.T) {
	r := newSettingsRig(t)
	old := r.api.State().Folder

	// A folder that does not exist is refused with one line, nothing changes.
	missing := filepath.Join(t.TempDir(), "gone")
	res := r.api.SetFolder(missing)
	if res.OK || res.Message != "This folder does not exist." || strings.Contains(res.Message, "\n") {
		t.Fatalf("%+v", res)
	}
	if res.View.Folder != old || r.eng.folder != "" {
		t.Fatal("a refused folder was applied")
	}

	// The picker's choice goes to the running engine and the file.
	next := t.TempDir()
	r.picked = next
	res = r.api.ChangeFolder()
	if !res.OK || res.View.Folder != next || r.eng.folder != next {
		t.Fatalf("%+v engine=%q", res, r.eng.folder)
	}
	if set, _ := wizard.LoadSettings(r.path); set.Folder != next || !set.WizardDone {
		t.Fatalf("file %+v", set)
	}

	// Cancelled picker: nothing changes.
	r.picked = ""
	if res = r.api.ChangeFolder(); !res.OK || res.View.Folder != next {
		t.Fatalf("%+v", res)
	}

	// The engine refuses: the old folder stays.
	r.eng.folderEr = errors.New("no")
	other := t.TempDir()
	if res = r.api.SetFolder(other); res.OK || res.View.Folder != next {
		t.Fatalf("%+v", res)
	}
	r.eng.folderEr = nil

	// A stored folder that disappeared shows one line.
	if err := wizard.SaveFolder(r.path, missing); err != nil {
		t.Fatal(err)
	}
	if v := r.api.State(); v.FolderNote != "This folder does not exist." {
		t.Fatalf("%+v", v)
	}
}

func TestSettingsFolderWithoutEngine(t *testing.T) {
	c, path, _ := newCore(t, nil)
	next := t.TempDir()
	if r := c.SetFolder(next); !r.OK || c.Folder() != next {
		t.Fatalf("%+v", r)
	}
	if set, _ := wizard.LoadSettings(path); set.Folder != next {
		t.Fatal("not saved")
	}
}

func TestSettingsStartup(t *testing.T) {
	r := newSettingsRig(t)
	if res := r.api.SetStartup(true); !res.OK || !res.View.Startup || !r.start.on {
		t.Fatalf("%+v", res)
	}
	if on, stored := wizard.LoadStartWithWindows(r.path); !on || !stored {
		t.Fatal("choice not stored")
	}
	if res := r.api.SetStartup(false); !res.OK || res.View.Startup || r.start.on || r.start.removed != 1 {
		t.Fatalf("%+v", res)
	}
	if on, _ := wizard.LoadStartWithWindows(r.path); on {
		t.Fatal("off not stored")
	}
	// The box follows the registry, not the file.
	_ = r.api.SetStartup(true)
	r.start.on = false // removed outside the app
	if r.api.State().Startup {
		t.Fatal("a removed entry shows ticked")
	}
	r.start.err = errors.New("denied")
	if res := r.api.SetStartup(true); res.OK || res.Message == "" {
		t.Fatalf("%+v", res)
	}
}

func TestApplyStartup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	st := &fakeStartup{}
	// New install: on, entry written.
	if err := ApplyStartup(path, st); err != nil {
		t.Fatal(err)
	}
	if on, stored := wizard.LoadStartWithWindows(path); !on || !stored || !st.on || st.writes != 1 {
		t.Fatalf("new install: on=%v stored=%v entry=%v", on, stored, st.on)
	}
	// Next start with the entry present: written again (the program may have moved).
	if err := ApplyStartup(path, st); err != nil || st.writes != 2 {
		t.Fatalf("refresh: writes=%d err=%v", st.writes, err)
	}
	// Entry removed outside the app: respected, never added back.
	st.on = false
	if err := ApplyStartup(path, st); err != nil || st.on {
		t.Fatal("a removed entry was added back")
	}
	if on, _ := wizard.LoadStartWithWindows(path); on {
		t.Fatal("stored choice still on")
	}
	// Off stays off.
	if err := ApplyStartup(path, st); err != nil || st.on || st.writes != 2 {
		t.Fatal("off was changed")
	}
}

func TestSettingsOBSChangesNothingElse(t *testing.T) {
	r := newSettingsRig(t)
	before := r.api.State()
	if before.OBS {
		t.Fatal("obs-websocket on by default")
	}
	res := r.api.SetOBS(true)
	if !res.OK || !res.View.OBS || !wizard.LoadOBSWebsocket(r.path) {
		t.Fatalf("%+v", res)
	}
	after := res.View
	after.OBS = false
	if b1, b2 := mustJSON(before), mustJSON(after); b1 != b2 {
		t.Fatalf("other rows changed:\n%s\n%s", b1, b2)
	}
	if r.eng.limit != 0 || r.eng.folder != "" || r.start.writes != 0 || r.start.removed != 0 {
		t.Fatal("the switch touched something else")
	}
	if res := r.api.SetOBS(false); !res.OK || res.View.OBS {
		t.Fatalf("%+v", res)
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestSettingsAccount(t *testing.T) {
	r := newSettingsRig(t)
	// Signed in, title unknown: State does not wait for YouTube; Account asks once.
	if v := r.api.State(); v.Account != "Signed in" || r.idents != 0 {
		t.Fatalf("%+v idents=%d", v, r.idents)
	}
	r.ident = "Channel A"
	if got := r.api.Account(); got != "Signed in as Channel A" || r.idents != 1 {
		t.Fatalf("%q idents=%d", got, r.idents)
	}
	if got := r.api.Account(); got != "Signed in as Channel A" || r.idents != 1 {
		t.Fatalf("asked again: %q idents=%d", got, r.idents)
	}
	// No title from YouTube: "Signed in".
	_ = wizard.SaveChannel(r.path, "")
	r.ident = ""
	if got := r.api.Account(); got != "Signed in" {
		t.Fatalf("%q", got)
	}
	// The engine reports signed out.
	r.eng.mu.Lock()
	r.eng.status = engine.Status{Kind: engine.StatusAttention, Reason: "signed_out", Counts: map[queue.State]int{}}
	r.eng.mu.Unlock()
	if got := r.api.State().Account; got != "Signed out" {
		t.Fatalf("%q", got)
	}
	// No stored sign-in.
	r.signedIn = false
	if got := r.api.Account(); got != "Signed out" {
		t.Fatalf("%q", got)
	}
	r.api.SetUpAgain()
	if r.setups != 1 {
		t.Fatal("set up again not called")
	}
}

func TestNewSettingsAPIRequires(t *testing.T) {
	c, path, _ := newCore(t, nil)
	if _, err := NewSettingsAPI(c, SettingsOptions{SettingsPath: path}); err == nil {
		t.Fatal("missing options accepted")
	}
}
