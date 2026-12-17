package shell

import (
	"strconv"
	"testing"

	"cinemoire/internal/engine"
)

func TestBuildMenuMatchesSketch(t *testing.T) {
	v := BuildTray(engine.Status{Kind: engine.StatusIdle}, false, 0)
	var labels []string
	var subs []string
	for _, e := range BuildMenu(v) {
		if e.Separator {
			continue
		}
		labels = append(labels, e.Label)
		for _, s := range e.Sub {
			subs = append(subs, s.Label)
		}
	}
	// The status line, then the six entries of the sketch and nothing else.
	want := []string{"Cinémoire - idle", "Open queue", "Pause uploads", "Bandwidth limit", "Settings...", "Set up Google again...", "Quit"}
	if len(labels) != len(want) {
		t.Fatalf("entries %q", labels)
	}
	for i := range want {
		if labels[i] != want[i] {
			t.Errorf("entry %d = %q, want %q", i, labels[i], want[i])
		}
	}
	wantSub := []string{"No limit", "2 MB/s", "5 MB/s", "10 MB/s", "Custom..."}
	if len(subs) != len(wantSub) {
		t.Fatalf("submenu %q", subs)
	}
	for i := range wantSub {
		if subs[i] != wantSub[i] {
			t.Errorf("submenu %d = %q, want %q", i, subs[i], wantSub[i])
		}
	}
}

func checked(entries []MenuEntry) []string {
	var out []string
	for _, e := range entries {
		if e.Checked {
			out = append(out, e.Label)
		}
		out = append(out, checked(e.Sub)...)
	}
	return out
}

func TestBuildMenuChecksAndPause(t *testing.T) {
	idle := engine.Status{Kind: engine.StatusIdle}
	for limit, want := range map[int64]string{0: "No limit", 2 << 20: "2 MB/s", 5 << 20: "5 MB/s", 10 << 20: "10 MB/s", 3 << 20: "Custom... (3 MB/s)"} {
		got := checked(BuildMenu(BuildTray(idle, false, limit)))
		if len(got) != 1 || got[0] != want {
			t.Errorf("limit %d: checked %q, want only %q", limit, got, want)
		}
	}
	paused := BuildMenu(BuildTray(idle, true, 0))
	for _, e := range paused {
		if e.ID == IDPause && e.Label != "Resume uploads" {
			t.Errorf("pause label while paused = %q", e.Label)
		}
	}
	// The preset IDs carry the byte rate the tray applies.
	for _, e := range paused {
		for _, s := range e.Sub {
			if len(s.ID) > len(IDPresetPrefix) && s.ID != IDCustom && s.ID != IDNoLimit {
				if _, err := strconv.ParseInt(s.ID[len(IDPresetPrefix):], 10, 64); err != nil {
					t.Errorf("preset ID %q has no rate", s.ID)
				}
			}
		}
	}
}
