// Command cinemoire is the desktop app: a tray icon with the upload queue, the
// toasts, and the setup wizard that opens on first run, or on request with
// -wizard or from the tray menu.
//
// Build without a console window:
//
//	pwsh scripts/build.ps1
//
// which stamps the version shown in Settings with -X main.version. The icon and
// the file details come from rsrc_windows_amd64.syso (see build/winres.ps1).
//
// "cinemoire.exe -uninstall" asks once and then removes everything the app put
// on this PC; see package uninstall.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"cinemoire/internal/auth"
	"cinemoire/internal/engine"
	"cinemoire/internal/shell"
	"cinemoire/internal/startup"
	"cinemoire/internal/uninstall"
	"cinemoire/internal/wizard"
)

// version is shown in the Settings footer; a release build sets it.
var version = "0.1"

//go:embed ui
var uiFiles embed.FS

// Fixed window sizes, in device independent pixels.
const (
	wizardWidth, wizardHeight = 540, 700
	queueWidth, queueHeight   = 720, 460
	limitWidth, limitHeight   = 360, 214
	setWidth, setHeight       = 540, 580
)

// slot keeps one window that is created when needed and destroyed on close,
// which releases its WebView: with no window open no WebView process lives.
type slot struct {
	mu  sync.Mutex
	win *application.WebviewWindow
	// onClose runs when the user closes the window.
	onClose func()
}

func (s *slot) isOpen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.win != nil
}

// show focuses the window when it is open, and creates it with make otherwise.
func (s *slot) show(make func() *application.WebviewWindow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.win != nil {
		s.win.Show()
		s.win.Focus()
		return
	}
	w := make()
	w.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) {
		if s.onClose != nil {
			s.onClose()
		}
		s.mu.Lock()
		s.win = nil
		s.mu.Unlock()
	})
	s.win = w
}

func (s *slot) close() {
	s.mu.Lock()
	w := s.win
	s.mu.Unlock()
	if w != nil {
		w.Close()
	}
}

func main() {
	showWizard := flag.Bool("wizard", false, "open the setup wizard at start")
	doUninstall := flag.Bool("uninstall", false, "remove Cinémoire from this PC after one confirmation")
	flag.Parse()

	settingsPath, err := wizard.DefaultSettingsPath()
	if err != nil {
		log.Fatal(err)
	}
	dataDir := filepath.Dir(settingsPath) // %APPDATA%\Cinemoire
	if *doUninstall {
		if _, err := uninstall.Run(uninstall.Real(dataDir)); err != nil {
			os.Exit(1)
		}
		return
	}
	store := auth.NewStore()

	appCtx, stopApp := context.WithCancel(context.Background())
	defer stopApp()

	var (
		app      *application.App
		core     *shell.Core
		svc      *wizard.Service
		notifier = notifications.New()
		wizSlot  = &slot{}
		qSlot    = &slot{}
		limSlot  = &slot{}
		setSlot  = &slot{}
	)
	runEntry, err := startup.ForExe()
	if err != nil {
		log.Fatal(err)
	}

	core, err = shell.New(shell.Options{
		SettingsPath: settingsPath,
		OpenURL:      func(u string) error { return app.Browser.OpenURL(u) },
		Toast: func(t shell.Toast) {
			// One toast per engine notice; a failed toast must not stop the engine.
			_ = notifier.SendNotification(notifications.NotificationOptions{ID: t.ID, Title: t.Title, Body: t.Body})
		},
	})
	if err != nil {
		log.Fatal(err)
	}

	// startEngine builds the engine from the saved settings and the stored
	// sign-in, and runs it for the life of the process (or until the next call).
	startEngine := func() {
		err := core.Start(appCtx, func() (shell.Engine, error) {
			set, err := wizard.LoadSettings(settingsPath)
			if err != nil {
				return nil, err
			}
			client, err := auth.HTTPClient(appCtx, store)
			if err != nil {
				return nil, err
			}
			e, err := engine.New(engine.Config{
				Dir:            set.Folder,
				QueuePath:      filepath.Join(dataDir, "queue.json"),
				StateDir:       filepath.Join(dataDir, "uploads"),
				Client:         client,
				BandwidthLimit: core.Limit(),
			})
			if err != nil {
				return nil, err
			}
			return e, nil
		})
		if err == nil {
			core.SignedIn() // a token is present: the sign-in the engine may wait for exists
		}
	}

	svc, err = wizard.New(wizard.Options{
		Store:        store,
		SettingsPath: settingsPath,
		OpenURL:      func(u string) error { return app.Browser.OpenURL(u) },
		PickFolder: func() (string, error) {
			p, err := app.Dialog.OpenFile().
				SetTitle("Recording folder").
				CanChooseFiles(false).
				CanChooseDirectories(true).
				CanCreateDirectories(true).
				PromptForSingleSelection()
			if err != nil && p == "" {
				return "", nil // the dialog was cancelled
			}
			return p, err
		},
		Identify: wizard.YouTubeChannel(store),
		// A new sign-in may come with a new client: the engine restarts so
		// it uses the new pair. An upload in flight resumes where it stopped.
		OnSignedIn: func() {
			if core.Running() {
				go startEngine()
			}
		},
		OnFinish: func() {
			// The engine starts (or restarts with the new folder) once the wizard is done.
			go startEngine()
			go func() { _ = shell.ApplyStartup(settingsPath, runEntry) }()
			// Let the answer reach the page before the window goes away.
			go func() {
				time.Sleep(1200 * time.Millisecond)
				application.InvokeAsync(wizSlot.close)
			}()
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	wizSlot.onClose = svc.CancelSignIn

	assets, err := fs.Sub(uiFiles, "ui")
	if err != nil {
		log.Fatal(err)
	}

	newWindow := func(o application.WebviewWindowOptions) *application.WebviewWindow {
		o.MinWidth, o.MinHeight, o.MaxWidth, o.MaxHeight = o.Width, o.Height, o.Width, o.Height
		o.DisableResize = true
		o.MaximiseButtonState = application.ButtonDisabled
		o.DefaultContextMenuDisabled = true
		o.BackgroundColour = application.NewRGB(246, 245, 242)
		o.InitialPosition = application.WindowCentered
		return app.Window.NewWithOptions(o)
	}
	openWizard := func() {
		wizSlot.show(func() *application.WebviewWindow {
			return newWindow(application.WebviewWindowOptions{
				Title: "Cinémoire setup", Width: wizardWidth, Height: wizardHeight, URL: "/",
			})
		})
	}
	openQueue := func() {
		qSlot.show(func() *application.WebviewWindow {
			return newWindow(application.WebviewWindowOptions{
				Title: "Cinémoire - Queue", Width: queueWidth, Height: queueHeight, URL: "/queue.html",
			})
		})
	}
	openSettings := func() {
		setSlot.show(func() *application.WebviewWindow {
			return newWindow(application.WebviewWindowOptions{
				Title: shell.AppName + " - Settings", Width: setWidth, Height: setHeight, URL: "/settings.html",
			})
		})
	}
	openLimit := func() {
		limSlot.show(func() *application.WebviewWindow {
			return newWindow(application.WebviewWindowOptions{
				Title: "Bandwidth limit", Width: limitWidth, Height: limitHeight, URL: "/limit.html",
			})
		})
	}

	setUpAgain := func() {
		svc.Restart()
		application.InvokeAsync(openWizard)
	}
	settingsAPI, err := shell.NewSettingsAPI(core, shell.SettingsOptions{
		SettingsPath: settingsPath,
		Startup:      runEntry,
		PickFolder: func() (string, error) {
			p, err := app.Dialog.OpenFile().
				SetTitle("Recording folder").
				CanChooseFiles(false).
				CanChooseDirectories(true).
				CanCreateDirectories(true).
				PromptForSingleSelection()
			if err != nil && p == "" {
				return "", nil // the dialog was cancelled
			}
			return p, err
		},
		SignedIn: func() bool {
			t, err := store.LoadToken()
			return err == nil && t.RefreshToken != ""
		},
		Identify:   wizard.YouTubeChannel(store),
		SetUpAgain: setUpAgain,
		OpenLimit:  func() { application.InvokeAsync(openLimit) },
		Version:    version,
	})
	if err != nil {
		log.Fatal(err)
	}

	app = application.New(application.Options{
		Name:        "Cinemoire",
		Icon:        shell.AppIcon(),
		Description: "Uploads finished recordings to YouTube as private",
		Services: []application.Service{
			application.NewService(svc),
			application.NewService(shell.NewQueueAPI(core)),
			application.NewService(shell.NewLimitAPI(core)),
			application.NewService(settingsAPI),
			application.NewService(notifier),
		},
		Assets: application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		// Nothing may reach a log: bound calls carry the client file.
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Windows: application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: uninstall.SingleInstanceID,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if wizard.NeedsSetup(store, settingsPath) {
					application.InvokeAsync(openWizard)
				} else {
					application.InvokeAsync(openQueue)
				}
			},
		},
		// An upload in flight goes back to queued with its resume point kept,
		// so the next start continues it.
		OnShutdown: func() { core.Stop(); stopApp() },
	})

	// "-uninstall" from a second process asks this one to quit.
	_ = uninstall.ListenQuit(func() { application.InvokeAsync(app.Quit) })

	t := newTray(app, core, trayActions{
		openQueue:    func() { application.InvokeAsync(openQueue) },
		openLimit:    func() { application.InvokeAsync(openLimit) },
		openSettings: func() { application.InvokeAsync(openSettings) },
		setUpAgain:   setUpAgain,
		quit:         func() { confirmQuit(app, core) },
	})
	var (
		shownMu    sync.Mutex
		shownLimit = core.Limit()
	)
	core.OnChange(func() {
		t.refresh()
		if qSlot.isOpen() {
			app.Event.Emit("queue:snapshot", core.Snapshot())
		}
		// A limit set in the tray or the Custom prompt shows in Settings at once.
		shownMu.Lock()
		l := core.Limit()
		changed := l != shownLimit
		shownLimit = l
		shownMu.Unlock()
		if changed && setSlot.isOpen() {
			app.Event.Emit("settings:changed", settingsAPI.State())
		}
	})

	setup := wizard.NeedsSetup(store, settingsPath)
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		// The notification service is ready now; the engine may start.
		if !setup {
			go startEngine()
			go func() { _ = shell.ApplyStartup(settingsPath, runEntry) }()
		}
		t.refresh()
	})
	if *showWizard || setup {
		application.InvokeAsync(openWizard)
	} else if testOpen() == "settings" {
		application.InvokeAsync(openSettings)
	}

	if err := app.Run(); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

// confirmQuit quits at once when nothing is uploading, and asks once when an
// upload is in flight.
func confirmQuit(app *application.App, core *shell.Core) {
	if !core.Uploading() {
		app.Quit()
		return
	}
	d := app.Dialog.Question().
		SetTitle(shell.AppName).
		SetMessage("An upload is running.\nIf you quit now it stops, and continues the next time " + shell.AppName + " starts.")
	quit := d.AddButton("Quit")
	keep := d.AddButton("Keep running")
	quit.OnClick(app.Quit)
	d.SetDefaultButton(keep).SetCancelButton(keep)
	d.Show()
}
