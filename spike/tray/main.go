package main

import (
	"bytes"
	"flag"
	"image"
	"image/color"
	"image/png"
	"log"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func icon() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: 40, B: 60, A: 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

const page = `<!doctype html><meta charset="utf-8"><body style="font-family:sans-serif"><h3>Tray spike</h3><p>Hello from the window.</p>`

func main() {
	// Test hooks so the measurement can run without clicking the tray menu.
	openAfter := flag.Duration("open-after", 0, "open the window after this delay (0 = never)")
	closeAfter := flag.Duration("close-after", 5*time.Second, "close the window this long after auto-open")
	flag.Parse()

	app := application.New(application.Options{
		Name:        "TraySpike",
		Description: "Idle RAM spike",
		Windows:     application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
	})

	var mu sync.Mutex
	var win *application.WebviewWindow

	// The window is created on demand and destroyed on close, which
	// releases its WebView2 controller and child processes.
	open := func() {
		mu.Lock()
		defer mu.Unlock()
		if win != nil {
			win.Show()
			win.Focus()
			return
		}
		w := app.Window.NewWithOptions(application.WebviewWindowOptions{
			Title:  "Tray spike",
			Width:  360,
			Height: 200,
			HTML:   page,
		})
		w.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) {
			mu.Lock()
			win = nil
			mu.Unlock()
		})
		win = w
	}

	menu := app.NewMenu()
	menu.Add("Open window").OnClick(func(*application.Context) { open() })
	menu.Add("Quit").OnClick(func(*application.Context) { app.Quit() })

	tray := app.SystemTray.New()
	tray.SetIcon(icon())
	tray.SetTooltip("Tray spike")
	tray.SetMenu(menu)
	tray.OnClick(open)

	if *openAfter > 0 {
		go func() {
			time.Sleep(*openAfter)
			application.InvokeAsync(open)
			time.Sleep(*closeAfter)
			application.InvokeAsync(func() {
				mu.Lock()
				w := win
				mu.Unlock()
				if w != nil {
					w.Close()
				}
			})
		}()
	}

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

