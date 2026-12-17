package main

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"cinemoire/internal/shell"
)

// trayActions are what the menu entries do. Each one is called from the UI
// thread and hands slow work to another goroutine itself.
type trayActions struct {
	openQueue  func()
	openLimit  func()
	openConfig func() // placeholder for Settings, see newTray
	setUpAgain func()
	quit       func()
}

// tray owns the tray icon and its menu. The text, the check marks and the
// icon follow shell.TrayView and shell.BuildMenu; refresh brings them up to date.
type tray struct {
	core *shell.Core
	act  trayActions
	icon *application.SystemTray

	items map[string]*application.MenuItem

	mu     sync.Mutex
	last   shell.TrayView
	shown  map[string]shell.MenuEntry // what each item shows now
	frame  int
	wake   chan struct{}
	inited bool
}

func newTray(app *application.App, core *shell.Core, act trayActions) *tray {
	t := &tray{
		core: core, act: act, wake: make(chan struct{}, 1),
		items: map[string]*application.MenuItem{}, shown: map[string]shell.MenuEntry{},
	}

	v := core.Tray()
	menu := app.NewMenu()
	t.build(menu, shell.BuildMenu(v))

	t.icon = app.SystemTray.New()
	t.icon.SetIcon(shell.TrayIcon(v.Icon, 0, false))
	t.icon.SetDarkModeIcon(shell.TrayIcon(v.Icon, 0, true))
	t.icon.SetTooltip(v.Tooltip)
	t.icon.SetMenu(menu)
	t.icon.OnClick(act.openQueue)
	t.icon.OnRightClick(func() { t.icon.OpenMenu() })

	go t.animate()
	go t.poll()
	return t
}

// build creates the native items for the entries.
func (t *tray) build(menu *application.Menu, entries []shell.MenuEntry) {
	for _, e := range entries {
		switch {
		case e.Separator:
			menu.AddSeparator()
		case len(e.Sub) > 0:
			t.build(menu.AddSubmenu(e.Label), e.Sub)
		default:
			var it *application.MenuItem
			if e.Check {
				it = menu.AddCheckbox(e.Label, e.Checked)
			} else {
				it = menu.Add(e.Label)
			}
			it.SetEnabled(!e.Disabled)
			id, check := e.ID, e.Check
			it.OnClick(func(*application.Context) { t.click(id, check) })
			t.items[e.ID] = it
			t.shown[e.ID] = e
		}
	}
}

func flatten(entries []shell.MenuEntry, out *[]shell.MenuEntry) {
	for _, e := range entries {
		if e.Sub != nil {
			flatten(e.Sub, out)
		} else if !e.Separator {
			*out = append(*out, e)
		}
	}
}

// click runs the action of one entry.
func (t *tray) click(id string, check bool) {
	if check {
		// The click toggled the box by itself; forget what it shows so the
		// next refresh puts the real state back.
		t.mu.Lock()
		delete(t.shown, id)
		t.mu.Unlock()
	}
	switch {
	case id == shell.IDOpenQueue:
		t.act.openQueue()
	case id == shell.IDPause:
		t.core.TogglePause()
	case id == shell.IDNoLimit:
		_ = t.core.SetLimit(0)
	case id == shell.IDCustom:
		t.act.openLimit()
	case strings.HasPrefix(id, shell.IDPresetPrefix):
		if bps, err := strconv.ParseInt(strings.TrimPrefix(id, shell.IDPresetPrefix), 10, 64); err == nil {
			_ = t.core.SetLimit(bps)
		}
	case id == shell.IDSettings:
		// Settings has no approved sketch yet (CNM-D6). Until it has, this
		// entry only opens the folder that holds settings.json.
		t.act.openConfig()
	case id == shell.IDSetUp:
		t.act.setUpAgain()
	case id == shell.IDQuit:
		t.act.quit()
	}
	t.refresh()
}

// refresh applies the current view: only what changed is touched.
func (t *tray) refresh() {
	v := t.core.Tray()
	var flat []shell.MenuEntry
	flatten(shell.BuildMenu(v), &flat)

	t.mu.Lock()
	old, first := t.last, !t.inited
	t.last, t.inited = v, true
	frame := t.frame
	var changed []shell.MenuEntry
	for _, e := range flat {
		if s, ok := t.shown[e.ID]; !ok || s.Label != e.Label || s.Checked != e.Checked {
			changed = append(changed, e)
			t.shown[e.ID] = e
		}
	}
	t.mu.Unlock()

	if len(changed) > 0 {
		// Menu items belong to the UI thread.
		application.InvokeAsync(func() {
			for _, e := range changed {
				it := t.items[e.ID]
				if it == nil {
					continue
				}
				it.SetLabel(e.Label)
				if e.Check {
					it.SetChecked(e.Checked)
				}
			}
		})
	}
	if first || v.Tooltip != old.Tooltip {
		t.icon.SetTooltip(v.Tooltip)
	}
	if first || v.Icon != old.Icon {
		t.setIcon(v.Icon, frame)
		select {
		case t.wake <- struct{}{}:
		default:
		}
	}
}

func (t *tray) setIcon(kind shell.IconKind, frame int) {
	t.icon.SetIcon(shell.TrayIcon(kind, frame, false))
	t.icon.SetDarkModeIcon(shell.TrayIcon(kind, frame, true))
}

// animate turns the ring while an upload runs. Idle, it waits with no timer.
func (t *tray) animate() {
	for {
		t.mu.Lock()
		uploading := t.last.Icon == shell.IconUploading
		t.mu.Unlock()
		if !uploading {
			<-t.wake
			continue
		}
		select {
		case <-time.After(110 * time.Millisecond):
		case <-t.wake:
			continue
		}
		t.mu.Lock()
		t.frame = (t.frame + 1) % shell.Frames
		f, still := t.frame, t.last.Icon == shell.IconUploading
		t.mu.Unlock()
		if still {
			t.setIcon(shell.IconUploading, f)
		}
	}
}

// poll refreshes the tray now and then, for changes no event announces, such
// as the end of a daily quota wait.
func (t *tray) poll() {
	for range time.Tick(10 * time.Second) {
		t.refresh()
	}
}
