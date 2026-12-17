# Tray idle RAM spike (Phase 1, step 1C)

Setup: Go 1.26.1 windows/amd64, Wails v3.1.0 (latest stable tag), WebView2 runtime 159.0.4402.55, Windows.
Build: `go build -trimpath -ldflags "-s -w -H windowsgui" -o traySpike.exe .`
Exe size: 12,008,448 bytes (11.45 MiB).

Design: the tray icon and menu (Open window, Quit) live in the main process. The window is created on demand and destroyed on close (Wails default close behavior), with `DisableQuitOnLastWindowClosed` set so the app stays in the tray. No window exists while idle, so no WebView2 controller exists either.

Measurement: `measure.ps1` walks the process tree under `traySpike.exe`, reading private working set (`WorkingSetPrivate`, perf counter) and commit (`PrivateMemorySize64`). Test flags `-open-after` and `-close-after` open and close the window on timers (same `open` function as the menu and tray click).

| Moment | Main privWS | Main commit | Child processes | Children privWS | Children commit |
|---|---|---|---|---|---|
| (a) 60 s after start, window never opened | 3.6 MB | 48.6 MB | 0 | 0 | 0 |
| window open (about 10 s after open) | 5.2 MB | 50.9 MB | 6 msedgewebview2 | 68.9 MB | 121.9 MB |
| (b) closed, 15 s after close | 5.4 MB | 51.2 MB | 0 | 0 | 0 |
| (b) closed, 60 s after close | 5.3 MB | 51.1 MB | 0 | 0 | 0 |

Main process working set (not private) is 14.9 MB before opening and 24.5 MB after the first close; private working set stays about 5 MB.

Result: the WebView is released. After the window closes, the process tree under the app has no msedgewebview2 child (Get-Process count went from 13 back to 7 system-wide; the 7 belong to other applications). Idle total is about 5 MB private working set, about 51 MB commit (mostly Go runtime and reserved heap).

Problems and notes:
- Closing the last window quits the app on Windows unless `WindowsOptions.DisableQuitOnLastWindowClosed` is true.
- Not tested: a real click on the tray menu (no automation of the notification area). The menu handler calls the same `open` function the timer test uses.
- After the first open and close, main private working set rises about 1.8 MB and does not return; 60 s later it was still flat.
