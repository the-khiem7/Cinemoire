package wizard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestBandwidthLimitKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s", "settings.json")
	if got := LoadBandwidthLimit(path); got != 0 {
		t.Fatalf("missing file gives %d", got)
	}
	if err := SaveSettings(path, Settings{Folder: "f", WizardDone: true}); err != nil {
		t.Fatal(err)
	}
	if err := SaveBandwidthLimit(path, 5<<20); err != nil {
		t.Fatal(err)
	}
	if got := LoadBandwidthLimit(path); got != 5<<20 {
		t.Fatalf("limit = %d", got)
	}
	// Saving the wizard keys later keeps the limit, and the limit keeps the wizard keys.
	if err := SaveSettings(path, Settings{Folder: "g", WizardDone: true, Step: 5}); err != nil {
		t.Fatal(err)
	}
	if got := LoadBandwidthLimit(path); got != 5<<20 {
		t.Fatalf("limit lost by the wizard save: %d", got)
	}
	set, _ := LoadSettings(path)
	if set.Folder != "g" || !set.WizardDone {
		t.Fatalf("wizard keys: %+v", set)
	}
	// A negative value is stored as no limit; a damaged value reads as no limit.
	if err := SaveBandwidthLimit(path, -3); err != nil || LoadBandwidthLimit(path) != 0 {
		t.Fatal("negative limit")
	}
	raw, _ := os.ReadFile(path)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	m["bandwidth_limit"] = "fast"
	b, _ := json.Marshal(m)
	_ = os.WriteFile(path, b, 0o600)
	if LoadBandwidthLimit(path) != 0 {
		t.Fatal("text value must read as no limit")
	}
	m["bandwidth_limit"] = -7
	b, _ = json.Marshal(m)
	_ = os.WriteFile(path, b, 0o600)
	if LoadBandwidthLimit(path) != 0 {
		t.Fatal("negative value must read as no limit")
	}
}
