package main

// This harness loads the embedded queue page in headless Edge with the real
// shell service behind it (no Wails, no engine, no network). It checks the
// page logic from the rendered DOM and, when CINEMOIRE_UI_COMPARE names a
// folder, writes side by side pictures of the approved sketch and the built UI.
//
// It is skipped when Edge is not installed.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cinemoire/internal/engine"
	"cinemoire/internal/queue"
	"cinemoire/internal/shell"
)

var edgePaths = []string{
	`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
	`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
}

func findEdge(t *testing.T) string {
	t.Helper()
	for _, p := range edgePaths {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	t.Skip("Edge is not installed")
	return ""
}

// stubEngine is a fixed list of jobs for the shell service.
type stubEngine struct {
	mu     sync.Mutex
	jobs   []queue.Job
	paused bool
	reason string
	pct    int
	evs    chan engine.Event
	notes  chan engine.Notice
	once   sync.Once
	nonce  sync.Once
}

func (s *stubEngine) Jobs() []queue.Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]queue.Job(nil), s.jobs...)
}

func (s *stubEngine) Status() engine.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := engine.Status{Kind: engine.StatusIdle, Counts: map[queue.State]int{}, Reason: s.reason, Percent: s.pct}
	for _, j := range s.jobs {
		st.Counts[j.State]++
	}
	return st
}
func (s *stubEngine) Pause()                  { s.mu.Lock(); s.paused = true; s.mu.Unlock() }
func (s *stubEngine) Resume()                 { s.mu.Lock(); s.paused = false; s.mu.Unlock() }
func (s *stubEngine) Paused() bool            { s.mu.Lock(); defer s.mu.Unlock(); return s.paused }
func (s *stubEngine) Retry(string) error      { return nil }
func (s *stubEngine) Remove(string) error     { return nil }
func (s *stubEngine) SetBandwidthLimit(int64) {}
func (s *stubEngine) SignedIn()               {}
func (s *stubEngine) SetFolder(string) error  { return nil }
func (s *stubEngine) Subscribe() (<-chan engine.Event, func()) {
	return s.evs, func() { s.once.Do(func() { close(s.evs) }) }
}
func (s *stubEngine) SubscribeNotices() (<-chan engine.Notice, func()) {
	return s.notes, func() { s.nonce.Do(func() { close(s.notes) }) }
}
func (s *stubEngine) Run(ctx context.Context) error { <-ctx.Done(); return nil }

func day(h, m int) time.Time { return time.Date(2026, 12, 18, h, m, 0, 0, time.UTC) }

// sketchJobs are the five rows of the approved sketch.
func sketchJobs() []queue.Job {
	return []queue.Job{
		{ID: "r1", Title: "2026-12-17 18-05 - Session", Path: `D:\Recordings\2026-12-17 18-05-02.mkv`, Size: 2 << 30, State: queue.Failed,
			Error: "processing: YouTube could not process the video.", CreatedAt: day(1, 0)},
		{ID: "r2", Title: "2026-12-17 22-40 - Session", Path: `D:\Recordings\2026-12-17 22-40-30.mkv`, Size: 860 << 20, State: queue.Done,
			VideoID: "dQw4w9WgXcQ", CreatedAt: day(2, 0)},
		{ID: "r3", Title: "2026-12-18 11-20 - Session", Path: `D:\Recordings\2026-12-18 11-20-44.mkv`, Size: 1<<30 + 100<<20, State: queue.Processing, CreatedAt: day(3, 0)},
		{ID: "r4", Title: "2026-12-18 14-03 - Session", Path: `D:\Recordings\2026-12-18 14-03-11.mkv`, Size: 3<<30 + 400<<20, State: queue.Uploading, CreatedAt: day(4, 0)},
		{ID: "r5", Title: "2026-12-18 14-40 - Session", Path: `D:\Recordings\2026-12-18 14-40-09.mkv`, Size: 540 << 20, State: queue.Queued, CreatedAt: day(5, 0)},
	}
}

type harness struct {
	core *shell.Core
	eng  *stubEngine
	srv  *httptest.Server
	next func() shell.Snapshot // what the stub event channel delivers
}

func newHarness(t *testing.T, jobs []queue.Job, limit int64) *harness {
	t.Helper()
	dir := t.TempDir()
	core, err := shell.New(shell.Options{
		SettingsPath: filepath.Join(dir, "settings.json"),
		OpenURL:      func(string) error { return nil },
		Debounce:     time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{core: core, eng: &stubEngine{jobs: jobs, evs: make(chan engine.Event, 4), notes: make(chan engine.Notice, 4)}}
	if err := core.Start(context.Background(), func() (shell.Engine, error) { return h.eng, nil }); err != nil {
		t.Fatal(err)
	}
	_ = core.SetLimit(limit)
	t.Cleanup(core.Stop)

	assets, err := fs.Sub(uiFiles, "ui")
	if err != nil {
		t.Fatal(err)
	}
	queueAPI, limitAPI := shell.NewQueueAPI(core), shell.NewLimitAPI(core)
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(assets))
	// A stand-in for the Wails runtime module. Events.On delivers one
	// snapshot from /__next after a short delay, as the Go side would.
	mux.HandleFunc("/wails/runtime.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		io.WriteString(w, `export const Events = { On(name, cb) { setTimeout(async () => {
  const r = await fetch("/__next"); if (r.ok) cb({ name, data: await r.json() }); }, 800); return () => {}; } };
export const Window = { Close() {} };`)
	})
	mux.HandleFunc("/__next", func(w http.ResponseWriter, r *http.Request) {
		if h.next == nil {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(h.next())
	})
	mux.HandleFunc("/wails/runtime", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Args struct {
				MethodName string            `json:"methodName"`
				Args       []json.RawMessage `json:"args"`
			} `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad", 400)
			return
		}
		str := func() string {
			var s string
			if len(req.Args.Args) > 0 {
				_ = json.Unmarshal(req.Args.Args[0], &s)
			}
			return s
		}
		var out any
		switch strings.TrimPrefix(req.Args.MethodName, "cinemoire/internal/shell.") {
		case "QueueAPI.Snapshot":
			out = queueAPI.Snapshot()
		case "QueueAPI.TogglePause":
			out = queueAPI.TogglePause()
		case "QueueAPI.Retry":
			out = queueAPI.Retry(str())
		case "QueueAPI.Remove":
			out = queueAPI.Remove(str())
		case "QueueAPI.OpenVideo":
			out = queueAPI.OpenVideo(str())
		case "LimitAPI.Current":
			out = limitAPI.Current()
		case "LimitAPI.Apply":
			out = limitAPI.Apply(str())
		default:
			http.Error(w, "unknown method", 404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	h.srv = httptest.NewServer(mux)
	t.Cleanup(h.srv.Close)
	return h
}

// uploading tells the service the upload in flight is at sent of total.
func (h *harness) uploading(id string, sent, total, speed int64) {
	for _, j := range h.eng.Jobs() {
		if j.ID == id {
			h.core.Observe(engine.Event{Job: j, Sent: sent, Total: total, Speed: speed})
		}
	}
}

func runEdge(t *testing.T, edge string, args ...string) []byte {
	t.Helper()
	profile := t.TempDir()
	base := []string{"--headless=new", "--disable-gpu", "--no-first-run", "--hide-scrollbars",
		"--force-device-scale-factor=1", "--user-data-dir=" + profile, "--virtual-time-budget=3000"}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, edge, append(base, args...)...)
	// Output goes to a file: a pipe would stay open as long as any Edge helper lives.
	outFile := filepath.Join(profile, "stdout.txt")
	f, err := os.Create(outFile)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd.Stdout = f
	if err := cmd.Run(); err != nil {
		t.Fatalf("edge: %v", err)
	}
	b, _ := os.ReadFile(outFile)
	return b
}

func dumpDOM(t *testing.T, edge, url string) string {
	return string(runEdge(t, edge, "--window-size=720,460", "--dump-dom", url))
}

func shot(t *testing.T, edge, url, out string, w, h int) {
	t.Helper()
	runEdge(t, edge, fmt.Sprintf("--window-size=%d,%d", w, h), "--screenshot="+out, url)
	if fi, err := os.Stat(out); err != nil || fi.Size() == 0 {
		t.Fatalf("no screenshot %s", out)
	}
}

func contains(t *testing.T, dom string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(dom, w) {
			t.Errorf("page lacks %q", w)
		}
	}
}

func TestQueuePageStates(t *testing.T) {
	edge := findEdge(t)

	// Sketch rows, as the real service renders them.
	h := newHarness(t, sketchJobs(), 0)
	h.uploading("r4", 620, 1000, 18<<20)
	time.Sleep(20 * time.Millisecond)
	dom := dumpDOM(t, edge, h.srv.URL+"/queue.html")
	contains(t, dom,
		"Cinémoire - Queue", "Paused: no", "Limit: none",
		"2026-12-18 14-03 - Session", "2026-12-18 14-03-11.mkv - 3.4 GB",
		"62% - 18 MB/s", "Uploading", "Processing", "YouTube is processing",
		"Done", "Moved to Recycle Bin", "Open on YouTube", "860 MB",
		"Failed", "Processing failed: YouTube could not process the video. Local file kept.", ">Retry<",
		"Queued", ">Remove<", "1 uploading - 1 processing - 1 queued - 1 failed", "Pause all")
	if strings.Count(dom, `class="row `) != 5 {
		t.Errorf("rows in the page: %d, want 5", strings.Count(dom, `class="row `))
	}
	if strings.Contains(dom, "Nothing to upload.") && !strings.Contains(dom, `id="empty" hidden`) {
		t.Error("the empty line shows with rows present")
	}

	// Empty.
	he := newHarness(t, nil, 0)
	dom = dumpDOM(t, edge, he.srv.URL+"/queue.html")
	contains(t, dom, "Nothing to upload. Recordings in your folder appear here.", "Nothing active")
	if strings.Contains(dom, `id="empty" hidden`) {
		t.Error("empty line hidden with no rows")
	}

	// Paused, limited, and waiting for a sign in.
	hp := newHarness(t, sketchJobs()[3:], 5<<20)
	hp.eng.Pause()
	hp.eng.reason = "signed_out"
	dom = dumpDOM(t, edge, hp.srv.URL+"/queue.html")
	contains(t, dom, "Paused: yes", "Limit: 5 MB/s", "Signed out", "Resume all")

	// Titles are text, never markup.
	hx := newHarness(t, []queue.Job{{ID: "x", Title: `<img src=x onerror=alert(1)>`, Path: `D:\a.mkv`, State: queue.Queued, CreatedAt: day(1, 1)}}, 0)
	dom = dumpDOM(t, edge, hx.srv.URL+"/queue.html")
	if strings.Contains(dom, "<img src=x") {
		t.Error("a title was inserted as markup")
	}
	contains(t, dom, "&lt;img src=x onerror=alert(1)&gt;")
}

func TestQueuePageLiveUpdate(t *testing.T) {
	edge := findEdge(t)
	h := newHarness(t, sketchJobs(), 0)
	h.uploading("r4", 620, 1000, 18<<20)
	time.Sleep(20 * time.Millisecond)
	// The page loads this snapshot first. The event, 0.8 s later, brings
	// another one: the upload at 81%, the failed row gone, a new queued row.
	h.next = func() shell.Snapshot {
		h.eng.mu.Lock()
		h.eng.jobs = append(h.eng.jobs[1:], queue.Job{ID: "r6", Title: "Brand new recording", Path: `D:\Recordings\new.mkv`, Size: 1 << 20, State: queue.Queued, CreatedAt: day(9, 0)})
		h.eng.mu.Unlock()
		h.uploading("r4", 810, 1000, 20<<20)
		return h.core.Snapshot()
	}
	dom := dumpDOM(t, edge, h.srv.URL+"/queue.html")
	contains(t, dom, "81% - 20 MB/s", "Brand new recording")
	if strings.Contains(dom, "62% - 18 MB/s") || strings.Contains(dom, "2026-12-17 18-05 - Session") {
		t.Error("the page kept rows the event removed")
	}
	if got := strings.Count(dom, `class="row `); got != 5 {
		t.Errorf("rows after the event: %d, want 5", got)
	}
}

// ---- side by side pictures ----

func TestUICompareImages(t *testing.T) {
	outDir := os.Getenv("CINEMOIRE_UI_COMPARE")
	if outDir == "" {
		t.Skip("set CINEMOIRE_UI_COMPARE to a folder to render the comparison pictures")
	}
	edge := findEdge(t)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sketchPath := os.Getenv("CINEMOIRE_SKETCH_HTML")
	if sketchPath == "" {
		sketchPath = filepath.Join("..", "..", "docs", "sketches", "ui-sketches.html")
	}
	raw, err := os.ReadFile(sketchPath)
	if err != nil {
		t.Fatal(err)
	}
	sketch := string(raw)
	css := between(sketch, "<style>", "</style>")
	queueFrag := between(sketch, `<div class="win" style="width:720px">`, `<div class="ac">`)
	queueFrag = `<div class="win" style="width:720px">` + queueFrag
	trayFrag := between(sketch, `<div class="row"><div><div class="tray">`, `<div class="ac">`)
	trayFrag = `<div class="row"><div><div class="tray">` + trayFrag

	page := func(name, body string, extraCSS string) string {
		p := filepath.Join(outDir, name)
		html := "<!doctype html><meta charset=utf-8><style>" + css + "body{padding:0;margin:0}" + extraCSS + "</style><body>" + body
		if err := os.WriteFile(p, []byte(html), 0o644); err != nil {
			t.Fatal(err)
		}
		return "file:///" + filepath.ToSlash(p)
	}
	dataURI := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b)
	}
	// compose puts the sketch picture on the left and ours on the right.
	compose := func(name, caption, sketchPNG, ourPNG string, w, h int) {
		body := fmt.Sprintf(`<div style="display:flex;gap:28px;padding:24px;background:#eceae4;font:13px 'Segoe UI',sans-serif;color:#1c1c1e;align-items:flex-start">
<figure style="margin:0"><figcaption style="margin:0 0 8px;font-weight:600">Approved sketch</figcaption><img src="%s" style="display:block;border:1px solid #d9d7d1"></figure>
<figure style="margin:0"><figcaption style="margin:0 0 8px;font-weight:600">Built UI - %s</figcaption><img src="%s" style="display:block;border:1px solid #d9d7d1"></figure></div>`,
			dataURI(sketchPNG), caption, dataURI(ourPNG))
		u := page("compose-"+name+".html", body, "")
		shot(t, edge, u, filepath.Join(outDir, name+".png"), 2*w+28*3+8, h+80)
	}

	// The approved queue sketch, alone.
	sketchQueuePNG := filepath.Join(outDir, "sketch-queue.png")
	shot(t, edge, page("sketch-queue.html", queueFrag, ""), sketchQueuePNG, 720, 440)

	type scenario struct {
		name, caption string
		jobs          []queue.Job
		limit         int64
		setup         func(h *harness)
	}
	scenarios := []scenario{
		{"queue-1-all-states", "Queued, Uploading, Processing, Done, Failed rows", sketchJobs(), 0, func(h *harness) { h.uploading("r4", 620, 1000, 18<<20) }},
		{"queue-2-empty", "empty state", nil, 0, nil},
		{"queue-3-paused-limit", "paused, limit 5 MB/s, signed out", sketchJobs()[3:], 5 << 20, func(h *harness) {
			h.eng.Pause()
			h.eng.reason = "signed_out"
			h.eng.jobs[0].State = queue.Paused
		}},
		{"queue-4-failed-recycle", "failed, paused and long failure", []queue.Job{
			{ID: "a", Title: "2026-12-18 09-12 - Session", Path: `D:\Recordings\2026-12-18 09-12-00.mkv`, Size: 4 << 30, State: queue.Failed,
				Error: "recycle: the video is processed but the local file was kept: the file is in use by another program", CreatedAt: day(2, 0)},
			{ID: "b", Title: "2026-12-18 10-02 - Session", Path: `D:\Recordings\2026-12-18 10-02-00.mkv`, Size: 700 << 20, State: queue.Paused, CreatedAt: day(3, 0)},
			{ID: "c", Title: "2026-12-18 12-30 - Session", Path: `D:\Recordings\2026-12-18 12-30-00.mkv`, Size: 90 << 20, State: queue.Queued, Error: "daily upload quota reached", CreatedAt: day(4, 0)},
		}, 0, nil},
	}
	for _, sc := range scenarios {
		h := newHarness(t, sc.jobs, sc.limit)
		if sc.setup != nil {
			sc.setup(h)
		}
		time.Sleep(20 * time.Millisecond)
		ours := filepath.Join(outDir, sc.name+"-built.png")
		shot(t, edge, h.srv.URL+"/queue.html", ours, 720, 460)
		compose(sc.name, sc.caption, sketchQueuePNG, ours, 720, 460)
	}

	// Tray: the labels come from shell.BuildMenu, the same list the tray is built from.
	menuHTML := func(v shell.TrayView) string {
		var b strings.Builder
		var walk func(es []shell.MenuEntry)
		walk = func(es []shell.MenuEntry) {
			for _, e := range es {
				switch {
				case e.Separator:
					b.WriteString("<hr>")
				case len(e.Sub) > 0:
					fmt.Fprintf(&b, "<div>%s<span class=mute>%s &#9656;</span></div>", e.Label, shell.LimitText(v.Limit))
				case e.Disabled:
					fmt.Fprintf(&b, "<div><b>%s</b></div>", e.Label)
				default:
					fmt.Fprintf(&b, "<div>%s</div>", e.Label)
				}
			}
		}
		walk(shell.BuildMenu(v))
		return b.String()
	}
	subHTML := func(v shell.TrayView) string {
		var b strings.Builder
		for _, e := range shell.BuildMenu(v) {
			for _, s := range e.Sub {
				mark := ""
				if s.Checked {
					mark = " &#10003;"
				}
				fmt.Fprintf(&b, "<div>%s%s</div>", s.Label, mark)
			}
		}
		return b.String()
	}
	icon := func(kind shell.IconKind, frame int, dark bool, px int) string {
		bg := "#f3f3f3"
		if dark {
			bg = "#202020"
		}
		return fmt.Sprintf(`<span style="display:inline-block;background:%s;padding:8px;border-radius:6px;margin:0 6px 6px 0"><img src="data:image/png;base64,%s" width=%d height=%d style="display:block"></span>`,
			bg, base64.StdEncoding.EncodeToString(shell.TrayIcon(kind, frame, dark)), px, px)
	}
	idle := shell.BuildTray(engine.Status{Kind: engine.StatusIdle}, false, 0)
	upl := shell.BuildTray(engine.Status{Kind: engine.StatusUploading, Percent: 62, Counts: map[queue.State]int{queue.Uploading: 1}}, false, 0)
	att := shell.BuildTray(engine.Status{Kind: engine.StatusAttention, Reason: "failed", Counts: map[queue.State]int{queue.Failed: 1}}, false, 5<<20)
	pau := shell.BuildTray(engine.Status{Kind: engine.StatusIdle}, true, 3<<20)

	var icons strings.Builder
	for _, dark := range []bool{false, true} {
		icons.WriteString("<div>")
		icons.WriteString(icon(shell.IconIdle, 0, dark, 32) + icon(shell.IconAttention, 0, dark, 32))
		for f := 0; f < shell.Frames; f += 2 {
			icons.WriteString(icon(shell.IconUploading, f, dark, 32))
		}
		icons.WriteString(icon(shell.IconIdle, 0, dark, 16) + icon(shell.IconAttention, 0, dark, 16) + icon(shell.IconUploading, 3, dark, 16))
		icons.WriteString("</div>")
	}
	ourTray := fmt.Sprintf(`<div style="padding:24px;font:14px/1.5 'Segoe UI',sans-serif">
<div class=row style="gap:24px">
 <div><div class=tray>%s</div><div class=menu>%s</div></div>
 <div class=menu style="width:230px"><div class=mute>Bandwidth submenu</div><hr>%s</div>
 <div><div class=tray>%s</div><div class=menu>%s</div><div class=menu style="width:230px;margin-top:10px">%s</div></div>
 <div><div class=tray>%s</div><div class=menu>%s</div></div>
</div>
<p class=mute style="max-width:880px">Menu entries are the list the tray is built from (shell.BuildMenu), drawn here with the sketch styles. The native Windows popup is not reproduced. Right: tooltip and menu for idle with a custom limit and paused, uploading, and attention. Icons below: idle, attention, the ring in six of its twelve frames, then 16 px, on a light and a dark taskbar.</p>
%s</div>`,
		upl.Tooltip, menuHTML(upl), subHTML(upl),
		pau.Tooltip, menuHTML(pau), subHTML(pau),
		att.Tooltip, menuHTML(att), icons.String())
	_ = idle
	ourTrayPNG := filepath.Join(outDir, "tray-built.png")
	shot(t, edge, page("tray-built.html", ourTray, ".mute{color:#7a7a80}"), ourTrayPNG, 1180, 760)
	sketchTrayPNG := filepath.Join(outDir, "sketch-tray.png")
	shot(t, edge, page("sketch-tray.html", `<div style="padding:24px">`+trayFrag+`</div>`, ""), sketchTrayPNG, 900, 360)
	body := fmt.Sprintf(`<div style="padding:24px;background:#eceae4;font:13px 'Segoe UI',sans-serif;color:#1c1c1e">
<div style="font-weight:600;margin-bottom:8px">Approved sketch</div><img src="%s" style="display:block;border:1px solid #d9d7d1;margin-bottom:24px">
<div style="font-weight:600;margin-bottom:8px">Built tray (labels and icons from the real code)</div><img src="%s" style="display:block;border:1px solid #d9d7d1"></div>`,
		dataURI(sketchTrayPNG), dataURI(ourTrayPNG))
	shot(t, edge, page("compose-tray.html", body, ""), filepath.Join(outDir, "tray-compare.png"), 1240, 1300)
}

func between(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	s = s[i+len(start):]
	j := strings.Index(s, end)
	if j < 0 {
		return s
	}
	return s[:j]
}
