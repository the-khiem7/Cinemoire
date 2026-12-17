package wizard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsWindowKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s", "settings.json")

	// A new install: nothing stored, the obs-websocket switch is off.
	if on, stored := LoadStartWithWindows(path); on || stored {
		t.Fatalf("new install: on=%v stored=%v", on, stored)
	}
	if LoadOBSWebsocket(path) {
		t.Fatal("obs-websocket must be off by default")
	}
	if LoadChannel(path) != "" {
		t.Fatal("channel set on a new install")
	}

	if err := SaveSettings(path, Settings{Folder: "f", WizardDone: true, Consent: ConsentTesting}); err != nil {
		t.Fatal(err)
	}
	if err := SaveBandwidthLimit(path, 2<<20); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		SaveStartWithWindows(path, false),
		SaveOBSWebsocket(path, true),
		SaveChannel(path, "My channel"),
		SaveFolder(path, "g"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if on, stored := LoadStartWithWindows(path); on || !stored {
		t.Fatalf("start with windows: on=%v stored=%v", on, stored)
	}
	if !LoadOBSWebsocket(path) || LoadChannel(path) != "My channel" {
		t.Fatal("switch or channel not stored")
	}
	set, _ := LoadSettings(path)
	if set.Folder != "g" || !set.WizardDone || set.Consent != ConsentTesting || LoadBandwidthLimit(path) != 2<<20 {
		t.Fatalf("other keys changed: %+v", set)
	}

	// The wizard save keeps the Settings keys.
	if err := SaveSettings(path, set); err != nil {
		t.Fatal(err)
	}
	if on, stored := LoadStartWithWindows(path); on || !stored || !LoadOBSWebsocket(path) {
		t.Fatal("wizard save dropped a Settings key")
	}

	// The key names in the file are the documented ones.
	raw, _ := os.ReadFile(path)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["obs_websocket"] != true || m["start_with_windows"] != false || m["channel_title"] != "My channel" || m["folder"] != "g" {
		t.Fatalf("file: %s", raw)
	}

	if err := SaveChannel(path, ""); err != nil || LoadChannel(path) != "" {
		t.Fatal("channel not removed")
	}
	if err := SaveStartWithWindows(path, true); err != nil {
		t.Fatal(err)
	}
	if on, _ := LoadStartWithWindows(path); !on {
		t.Fatal("start with windows not turned on")
	}
}

func TestCheckFolderExported(t *testing.T) {
	dir := t.TempDir()
	p, c := CheckFolder(`  "` + dir + `"  `)
	if !c.OK || p != filepath.Clean(dir) {
		t.Fatalf("%q %+v", p, c)
	}
	_, c = CheckFolder(filepath.Join(dir, "missing"))
	if c.OK || c.Message != "This folder does not exist." {
		t.Fatalf("%+v", c)
	}
}
