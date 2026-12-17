package shell

import (
	"fmt"
	"strconv"

	"cinemoire/internal/engine"
	"cinemoire/internal/queue"
)

// IconKind is the dot on the tray icon: none while idle, red when something
// needs attention, an animated ring while uploading.
type IconKind string

const (
	IconIdle      IconKind = "idle"
	IconAttention IconKind = "attention"
	IconUploading IconKind = "uploading"
)

// Labels of the tray menu, as in the approved sketch.
const (
	LabelOpenQueue = "Open queue"
	LabelPause     = "Pause uploads"
	LabelResume    = "Resume uploads"
	LabelBandwidth = "Bandwidth limit"
	LabelSettings  = "Settings..."
	LabelSetUp     = "Set up Google again..."
	LabelQuit      = "Quit"
	LabelNoLimit   = "No limit"
	LabelCustom    = "Custom..."
)

// AppName is the display name used in the tooltip, the queue header and toasts.
const AppName = "Cinémoire"

// TrayView is everything the tray shows for one moment.
type TrayView struct {
	// Tooltip is the tray tooltip and the first line of the menu.
	Tooltip string
	Icon    IconKind
	// PauseLabel is the text of the pause entry.
	PauseLabel string
	// Limit is the current cap in bytes per second, 0 for none.
	Limit int64
}

// PresetLabel is the menu text of a preset, such as "5 MB/s".
func PresetLabel(bytesPerSecond int64) string { return LimitText(bytesPerSecond) }

// CustomLabel is the text of the Custom entry: it carries the value while a
// custom limit is in force.
func CustomLabel(limit int64) string {
	if IsCustom(limit) {
		return fmt.Sprintf("Custom... (%s)", LimitText(limit))
	}
	return LabelCustom
}

// IsCustom reports whether a limit is neither "none" nor one of the presets.
func IsCustom(limit int64) bool {
	if limit <= 0 {
		return false
	}
	for _, p := range Presets {
		if p == limit {
			return false
		}
	}
	return true
}

// BuildTray maps an engine status to the tray. paused is the user's pause
// switch, which Status.Engine hides while signed out.
func BuildTray(st engine.Status, paused bool, limit int64) TrayView {
	v := TrayView{Icon: IconIdle, PauseLabel: LabelPause, Limit: limit}
	if paused {
		v.PauseLabel = LabelResume
	}
	uploading := st.Counts[queue.Uploading]
	switch st.Kind {
	case engine.StatusAttention:
		v.Icon = IconAttention
		switch st.Reason {
		case "signed_out":
			v.Tooltip = AppName + " - signed out"
		case "quota":
			v.Tooltip = AppName + " - daily quota reached"
		default:
			v.Tooltip = fmt.Sprintf("%s - %d failed", AppName, max(1, st.Counts[queue.Failed]))
		}
	case engine.StatusUploading:
		v.Icon = IconUploading
		n := max(1, uploading)
		v.Tooltip = fmt.Sprintf("%s - %d uploading (%d%%)", AppName, n, clampPercent(st.Percent))
	default:
		if paused {
			v.Tooltip = AppName + " - paused"
		} else {
			v.Tooltip = AppName + " - idle"
		}
	}
	return v
}

func clampPercent(p int) int { return min(100, max(0, p)) }

// Menu entry IDs. A preset has the ID IDPresetPrefix followed by its bytes per second.
const (
	IDHeader       = "header"
	IDOpenQueue    = "open_queue"
	IDPause        = "pause"
	IDBandwidth    = "bandwidth"
	IDNoLimit      = "limit_none"
	IDPresetPrefix = "limit_"
	IDCustom       = "limit_custom"
	IDSettings     = "settings"
	IDSetUp        = "set_up"
	IDQuit         = "quit"
)

// MenuEntry is one line of the tray menu.
type MenuEntry struct {
	ID        string
	Label     string
	Separator bool
	Disabled  bool
	// Check marks an entry that shows a check mark when Checked is true.
	Check, Checked bool
	Sub            []MenuEntry
}

// BuildMenu returns the tray menu for a view, as in the approved sketch: a
// status line, then Open queue, Pause or Resume, Bandwidth limit with its
// submenu, Settings, Set up again, and Quit.
func BuildMenu(v TrayView) []MenuEntry {
	sub := []MenuEntry{{ID: IDNoLimit, Label: LabelNoLimit, Check: true, Checked: v.Limit <= 0}}
	for _, p := range Presets {
		sub = append(sub, MenuEntry{ID: IDPresetPrefix + strconv.FormatInt(p, 10), Label: PresetLabel(p), Check: true, Checked: v.Limit == p})
	}
	sub = append(sub, MenuEntry{ID: IDCustom, Label: CustomLabel(v.Limit), Check: true, Checked: IsCustom(v.Limit)})
	return []MenuEntry{
		{ID: IDHeader, Label: v.Tooltip, Disabled: true},
		{Separator: true},
		{ID: IDOpenQueue, Label: LabelOpenQueue},
		{ID: IDPause, Label: v.PauseLabel},
		{ID: IDBandwidth, Label: LabelBandwidth, Sub: sub},
		{Separator: true},
		{ID: IDSettings, Label: LabelSettings},
		{ID: IDSetUp, Label: LabelSetUp},
		{Separator: true},
		{ID: IDQuit, Label: LabelQuit},
	}
}
