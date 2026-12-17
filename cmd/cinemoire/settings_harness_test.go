package main

// This harness loads the embedded Settings page in headless Edge with the
// real Settings service behind it (stub engine, a fake startup entry, no
// registry, no network). A driver page clicks through the controls the way a
// user does and copies the result out for the checks.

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
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cinemoire/internal/engine"
	"cinemoire/internal/shell"
	"cinemoire/internal/wizard"
)

type memStartup struct {
	mu sync.Mutex
	on bool
}

func (m *memStartup) Enabled() (bool, error) { m.mu.Lock(); defer m.mu.Unlock(); return m.on, nil }
func (m *memStartup) Enable() error          { m.mu.Lock(); m.on = true; m.mu.Unlock(); return nil }
func (m *memStartup) Disable() error         { m.mu.Lock(); m.on = false; m.mu.Unlock(); return nil }

type setHarness struct {
	core   *shell.Core
	path   string
	run    *memStartup
	srv    *httptest.Server
	picked string
	mu     sync.Mutex
	setups int
	limits int
	calls  []string
}

const driverJS = `
const f = document.createElement("iframe");
f.style.cssText = "width:540px;height:548px;border:0";
f.src = "/settings.html";
document.body.append(f);
const wait = (ms) => new Promise((r) => setTimeout(r, ms));
f.onload = async () => {
  await wait(300);
  const d = f.contentDocument;
  const out = {};
  const ctl = [...d.querySelectorAll("button, select, input")];
  out.focusable = ctl.map((c) => c.id + ":" + c.tagName + ":" + (c.tabIndex >= 0) + ":" + !c.disabled);
  out.labels = [...d.querySelectorAll(".set .label > :first-child")].map((n) => n.textContent);
  out.before = d.body.innerText;
  const fire = (n) => n.dispatchEvent(new Event("change", { bubbles: true }));
  d.querySelector("#startup").checked = false; fire(d.querySelector("#startup"));
  await wait(200);
  const sel = d.querySelector("#limit"); sel.value = "5242880"; fire(sel);
  await wait(200);
  d.querySelector("#obs").checked = true; fire(d.querySelector("#obs"));
  await wait(200);
  d.querySelector("#change").click();
  await wait(300);
  out.folderErr = d.querySelector("#e-folder").textContent;
  d.querySelector("#setup").click();
  await wait(200);
  sel.value = "custom"; fire(sel);
  await wait(200);
  out.after = d.body.innerText;
  out.limitValue = sel.value;
  out.fits = d.documentElement.scrollHeight <= f.clientHeight && d.querySelector("main").scrollHeight <= d.querySelector("main").clientHeight;
  const pre = document.createElement("pre"); pre.id = "out"; pre.textContent = JSON.stringify(out); document.body.append(pre);
};`

func newSetHarness(t *testing.T) *setHarness {
	t.Helper()
	dir := t.TempDir()
	h := &setHarness{path: filepath.Join(dir, "settings.json"), run: &memStartup{on: true}}
	folder := filepath.Join(dir, "Recordings")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := wizard.SaveSettings(h.path, wizard.Settings{Folder: folder, WizardDone: true}); err != nil {
		t.Fatal(err)
	}
	_ = wizard.SaveChannel(h.path, "Sample Channel")
	core, err := shell.New(shell.Options{SettingsPath: h.path, OpenURL: func(string) error { return nil }, Debounce: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	h.core = core
	eng := &stubEngine{evs: make(chan engine.Event, 4), notes: make(chan engine.Notice, 4)}
	if err := core.Start(context.Background(), func() (shell.Engine, error) { return eng, nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(core.Stop)
	api, err := shell.NewSettingsAPI(core, shell.SettingsOptions{
		SettingsPath: h.path,
		Startup:      h.run,
		PickFolder:   func() (string, error) { return h.picked, nil },
		SignedIn:     func() bool { return true },
		SetUpAgain:   func() { h.mu.Lock(); h.setups++; h.mu.Unlock() },
		OpenLimit:    func() { h.mu.Lock(); h.limits++; h.mu.Unlock() },
		Version:      "0.1",
	})
	if err != nil {
		t.Fatal(err)
	}

	assets, err := fs.Sub(uiFiles, "ui")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(assets))
	mux.HandleFunc("/__drive.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<!doctype html><meta charset=utf-8><body><script type=module>"+driverJS+"</script>")
	})
	mux.HandleFunc("/wails/runtime.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		io.WriteString(w, `export const Events = { On() { return () => {}; } };
export const Window = { Close() {} };`)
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
		var s string
		var b bool
		if len(req.Args.Args) > 0 {
			_ = json.Unmarshal(req.Args.Args[0], &s)
			_ = json.Unmarshal(req.Args.Args[0], &b)
		}
		m := strings.TrimPrefix(req.Args.MethodName, "cinemoire/internal/shell.SettingsAPI.")
		h.mu.Lock()
		h.calls = append(h.calls, m)
		h.mu.Unlock()
		var out any
		switch m {
		case "State":
			out = api.State()
		case "Account":
			out = api.Account()
		case "ChangeFolder":
			out = api.ChangeFolder()
		case "SetLimit":
			out = api.SetLimit(s)
		case "SetStartup":
			out = api.SetStartup(b)
		case "SetOBS":
			out = api.SetOBS(b)
		case "SetUpAgain":
			api.SetUpAgain()
			w.WriteHeader(200)
			return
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

func TestSettingsPage(t *testing.T) {
	edge := findEdge(t)
	h := newSetHarness(t)
	h.picked = filepath.Join(t.TempDir(), "does-not-exist")

	dom := string(runEdge(t, edge, "--window-size=900,700", "--dump-dom", h.srv.URL+"/__drive.html"))
	raw := between(dom, `<pre id="out">`, `</pre>`)
	raw = strings.NewReplacer("&quot;", `"`, "&amp;", "&", "&lt;", "<", "&gt;", ">").Replace(raw)
	var out struct {
		Focusable  []string `json:"focusable"`
		Labels     []string `json:"labels"`
		Before     string   `json:"before"`
		After      string   `json:"after"`
		FolderErr  string   `json:"folderErr"`
		LimitValue string   `json:"limitValue"`
		Fits       bool     `json:"fits"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("driver output %q: %v", raw, err)
	}

	// The five rows and nothing else.
	want := []string{"Recording folder", "Bandwidth limit", "Start with Windows", "OBS connection (obs-websocket)", "Google account"}
	if strings.Join(out.Labels, "|") != strings.Join(want, "|") {
		t.Fatalf("rows %q", out.Labels)
	}
	for _, s := range []string{"Recordings", "Change", "No limit", "Signed in as Sample Channel", "Set up again",
		"If the consent screen is in Testing, Google signs you out every 7 days.", "Version 0.1", "Close"} {
		if !strings.Contains(out.Before, s) {
			t.Errorf("page lacks %q", s)
		}
	}
	if strings.Contains(out.Before, "Save") {
		t.Error("the page has a Save control")
	}
	// Every control is a native focusable element: Tab, Space and Enter work.
	if len(out.Focusable) != 6 {
		t.Errorf("controls %q", out.Focusable)
	}
	for _, c := range out.Focusable {
		if !strings.HasSuffix(c, ":true:true") {
			t.Errorf("control not keyboard reachable: %s", c)
		}
	}
	if !out.Fits {
		t.Error("the content does not fit the window without scrolling")
	}

	// Each change reached the service at once.
	if on, _ := h.run.Enabled(); on {
		t.Error("unticking did not remove the startup entry")
	}
	if h.core.Limit() != 5<<20 || wizard.LoadBandwidthLimit(h.path) != 5<<20 {
		t.Errorf("limit %d", h.core.Limit())
	}
	if !wizard.LoadOBSWebsocket(h.path) {
		t.Error("obs switch not stored")
	}
	if out.FolderErr != "This folder does not exist." {
		t.Errorf("folder refusal %q", out.FolderErr)
	}
	if set, _ := wizard.LoadSettings(h.path); !strings.HasSuffix(set.Folder, "Recordings") {
		t.Errorf("a refused folder was saved: %q", set.Folder)
	}
	h.mu.Lock()
	setups, limits := h.setups, h.limits
	h.mu.Unlock()
	if setups != 1 || limits != 1 {
		t.Errorf("set up again %d, custom prompt %d", setups, limits)
	}
	// Custom opens the prompt; the list shows the limit in force again.
	if out.LimitValue != "5242880" {
		t.Errorf("list after Custom shows %q", out.LimitValue)
	}
	for _, secret := range []string{"token", "secret", "@"} {
		if strings.Contains(strings.ToLower(out.After), secret) {
			t.Errorf("page shows %q", secret)
		}
	}
}

func TestSettingsCompareImages(t *testing.T) {
	outDir := os.Getenv("CINEMOIRE_UI_COMPARE")
	if outDir == "" {
		t.Skip("set CINEMOIRE_UI_COMPARE to a folder to render the comparison pictures")
	}
	edge := findEdge(t)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "sketches", "settings-sketch.html"))
	if err != nil {
		t.Fatal(err)
	}
	sketch := string(raw)
	css := between(sketch, "<style>", "</style>")
	frag := `<div class="win" style="width:540px">` + between(sketch, `<div class="win" style="width:540px">`, `<h2>Acceptance</h2>`)
	write := func(name, html string) string {
		p := filepath.Join(outDir, name)
		if err := os.WriteFile(p, []byte(html), 0o644); err != nil {
			t.Fatal(err)
		}
		return "file:///" + filepath.ToSlash(p)
	}
	sketchPNG := filepath.Join(outDir, "settings-sketch.png")
	shot(t, edge, write("settings-sketch.html", "<!doctype html><meta charset=utf-8><style>"+css+"body{padding:0;margin:0}.row{display:block}</style><body>"+frag), sketchPNG, 540, 580)

	type scene struct {
		name, caption string
		setup         func(h *setHarness)
		scale         string
	}
	scenes := []scene{
		{"settings-1-default", "signed in, startup on, no limit", nil, "1"},
		{"settings-2-changed", "custom limit, startup off, obs on, folder gone, no channel title", func(h *setHarness) {
			_ = h.core.SetLimit(3<<20 + 1<<19)
			_ = h.run.Disable()
			_ = wizard.SaveOBSWebsocket(h.path, true)
			_ = wizard.SaveFolder(h.path, `D:\Recordings\Missing folder`)
			_ = wizard.SaveChannel(h.path, "")
		}, "1"},
		{"settings-3-scale125", "at 125% scaling", nil, "1.25"},
	}
	for _, sc := range scenes {
		h := newSetHarness(t)
		if sc.setup != nil {
			sc.setup(h)
		}
		ours := filepath.Join(outDir, sc.name+"-built.png")
		runEdge(t, edge, "--window-size=540,548", "--force-device-scale-factor="+sc.scale, "--screenshot="+ours, h.srv.URL+"/settings.html")
		b1, _ := os.ReadFile(sketchPNG)
		b2, err := os.ReadFile(ours)
		if err != nil {
			t.Fatal(err)
		}
		body := fmt.Sprintf(`<div style="display:flex;gap:28px;padding:24px;background:#eceae4;font:13px 'Segoe UI',sans-serif;color:#1c1c1e;align-items:flex-start">
<figure style="margin:0"><figcaption style="margin:0 0 8px;font-weight:600">Approved sketch</figcaption><img src="data:image/png;base64,%s" style="display:block;border:1px solid #d9d7d1"></figure>
<figure style="margin:0"><figcaption style="margin:0 0 8px;font-weight:600">Built UI - %s</figcaption><img src="data:image/png;base64,%s" style="display:block;border:1px solid #d9d7d1"></figure></div>`,
			base64.StdEncoding.EncodeToString(b1), sc.caption, base64.StdEncoding.EncodeToString(b2))
		shot(t, edge, write("compose-"+sc.name+".html", "<!doctype html><meta charset=utf-8><body style=margin:0>"+body), filepath.Join(outDir, sc.name+".png"), 540+690+28*3+8, 700+60)
	}
}
