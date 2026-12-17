// Command cinemoire is the desktop app: a tray icon that opens the setup
// wizard on first run, or on request with -wizard or from the tray menu.
//
// Build without a console window:
//
//	go build -trimpath -ldflags "-s -w -H windowsgui" -o cinemoire.exe ./cmd/cinemoire
package main

import (
	"bytes"
	"embed"
	"flag"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"cinemoire/internal/auth"
	"cinemoire/internal/wizard"
)

//go:embed ui
var uiFiles embed.FS

// Fixed window size of the wizard, in device independent pixels.
const (
	wizardWidth  = 540
	wizardHeight = 700
)

func main() {
	showWizard := flag.Bool("wizard", false, "open the setup wizard at start")
	flag.Parse()

	settingsPath, err := wizard.DefaultSettingsPath()
	if err != nil {
		log.Fatal(err)
	}
	store := auth.NewStore()

	var (
		app *application.App
		mu  sync.Mutex
		win *application.WebviewWindow
		svc *wizard.Service
	)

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
		OnFinish: func() {
			// Let the answer reach the page before the window goes away.
			go func() {
				time.Sleep(1200 * time.Millisecond)
				application.InvokeAsync(closeWizard(&mu, &win))
			}()
		},
	})
	if err != nil {
		log.Fatal(err)
	}

	assets, err := fs.Sub(uiFiles, "ui")
	if err != nil {
		log.Fatal(err)
	}

	// The window is created when needed and destroyed on close, which
	// releases the WebView (idle RAM goal).
	openWizard := func() {
		mu.Lock()
		defer mu.Unlock()
		if win != nil {
			win.Show()
			win.Focus()
			return
		}
		w := app.Window.NewWithOptions(application.WebviewWindowOptions{
			Title:                      "Cinémoire setup",
			Width:                      wizardWidth,
			Height:                     wizardHeight,
			MinWidth:                   wizardWidth,
			MinHeight:                  wizardHeight,
			MaxWidth:                   wizardWidth,
			MaxHeight:                  wizardHeight,
			DisableResize:              true,
			MaximiseButtonState:        application.ButtonDisabled,
			DefaultContextMenuDisabled: true,
			BackgroundColour:           application.NewRGB(246, 245, 242),
			URL:                        "/",
			InitialPosition:            application.WindowCentered,
		})
		w.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) {
			svc.CancelSignIn()
			mu.Lock()
			win = nil
			mu.Unlock()
		})
		win = w
	}

	app = application.New(application.Options{
		Name:        "Cinemoire",
		Description: "Uploads finished recordings to YouTube as private",
		Services:    []application.Service{application.NewService(svc)},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		// Nothing may reach a log: bound calls carry the client file.
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Windows: application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "cinemoire.desktop.single-instance",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if wizard.NeedsSetup(store, settingsPath) {
					application.InvokeAsync(openWizard)
				}
			},
		},
	})

	menu := app.NewMenu()
	menu.Add("Set up Google again").OnClick(func(*application.Context) {
		svc.Restart()
		openWizard()
	})
	menu.AddSeparator()
	menu.Add("Quit").OnClick(func(*application.Context) { app.Quit() })

	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon())
	tray.SetTooltip("Cinémoire")
	tray.SetMenu(menu)

	if *showWizard || wizard.NeedsSetup(store, settingsPath) {
		application.InvokeAsync(openWizard)
	}

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// closeWizard returns a function that closes the wizard window if it is open.
func closeWizard(mu *sync.Mutex, win **application.WebviewWindow) func() {
	return func() {
		mu.Lock()
		w := *win
		mu.Unlock()
		if w != nil {
			w.Close()
		}
	}
}

// trayIcon draws a deep red ring with a dot, a small mark that needs no image file.
func trayIcon() []byte {
	const n = 64
	red := color.NRGBA{R: 138, G: 31, B: 45, A: 255}
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	c := float64(n-1) / 2
	cover := func(d, lo, hi float64) float64 { // 1 inside [lo,hi], soft 1px edge
		a := math.Min(d-lo+0.5, hi-d+0.5)
		return math.Max(0, math.Min(1, a))
	}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			d := math.Hypot(float64(x)-c, float64(y)-c)
			a := math.Max(cover(d, 22, 29), cover(d, 0, 9))
			if a > 0 {
				p := red
				p.A = uint8(a * 255)
				img.SetNRGBA(x, y, p)
			}
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}
