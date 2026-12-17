// The Settings window. Every change is sent at once; there is no Save button.
// The Go side answers with the whole window, which is drawn again. Text from
// the Go side is always set with textContent.
const SERVICE = "cinemoire/internal/shell.SettingsAPI.";
const clientId = Math.random().toString(36).slice(2);
let callSeq = 0;

async function call(method, ...args) {
  const body = {
    object: 0,
    method: 0,
    args: { "call-id": clientId + "-" + ++callSeq, methodName: SERVICE + method, args },
  };
  const res = await fetch("/wails/runtime", {
    method: "POST",
    headers: { "Content-Type": "application/json", "x-wails-client-id": clientId },
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error("call failed");
  const type = res.headers.get("Content-Type") || "";
  return type.includes("application/json") ? res.json() : null;
}

const $ = (sel) => document.querySelector(sel);
const el = {
  folder: $("#folder"),
  folderErr: $("#e-folder"),
  change: $("#change"),
  limit: $("#limit"),
  startup: $("#startup"),
  obs: $("#obs"),
  account: $("#account"),
  setup: $("#setup"),
  version: $("#version"),
  msg: $("#msg"),
  close: $("#close"),
};

let msgTimer = null;
function say(text) {
  el.msg.textContent = text || "";
  clearTimeout(msgTimer);
  if (text) msgTimer = setTimeout(() => (el.msg.textContent = ""), 5000);
}

function render(v) {
  if (!v) return;
  // The marks keep a path readable in the right-to-left box that shows its end.
  el.folder.textContent = v.folder ? "\u200E" + v.folder + "\u200E" : "No folder chosen";
  el.folder.title = v.folder || "";
  el.folder.classList.toggle("missing", !!v.folderNote);
  if (v.folderNote) el.folderErr.textContent = v.folderNote;

  const key = v.limitOptions.map((o) => o.value + "=" + o.label).join("|");
  if (el.limit.dataset.key !== key) {
    el.limit.dataset.key = key;
    el.limit.replaceChildren(
      ...v.limitOptions.map((o) => {
        const opt = document.createElement("option");
        opt.value = o.value;
        opt.textContent = o.label;
        return opt;
      }),
    );
  }
  el.limit.value = v.limit;

  el.startup.checked = v.startup;
  el.obs.checked = v.obs;
  el.account.textContent = v.account;
  el.version.textContent = v.version ? "Version " + v.version : "";
}

// apply sends one change and draws the answer; a refusal is one line of text.
async function apply(method, arg, onError) {
  try {
    const r = await call(method, arg);
    if (!r) return;
    render(r.view);
    if (!r.ok) (onError || say)(r.message || "Could not change this setting.");
    return r;
  } catch (e) {
    say("Something went wrong.");
  }
}

async function refresh() {
  try {
    render(await call("State"));
  } catch (e) {
    /* the app is closing */
  }
}

async function closeWindow() {
  try {
    const { Window } = await import("/wails/runtime.js");
    Window.Close();
  } catch (e) {
    window.close();
  }
}

el.change.addEventListener("click", async () => {
  el.folderErr.textContent = "";
  const r = await apply("ChangeFolder", undefined, (m) => (el.folderErr.textContent = m));
  if (r && r.ok) el.folderErr.textContent = r.view.folderNote || "";
});
el.limit.addEventListener("change", () => apply("SetLimit", el.limit.value));
el.startup.addEventListener("change", () => apply("SetStartup", el.startup.checked));
el.obs.addEventListener("change", () => apply("SetOBS", el.obs.checked));
el.setup.addEventListener("click", async () => {
  try {
    await call("SetUpAgain");
  } catch (e) {
    say("Something went wrong.");
  }
});
el.close.addEventListener("click", closeWindow);
window.addEventListener("keydown", (e) => {
  if (e.key === "Escape") closeWindow();
});
window.addEventListener("focus", refresh);

await refresh();
// The channel title may need one question to YouTube; it never blocks the window.
call("Account")
  .then((a) => {
    if (a) el.account.textContent = a;
  })
  .catch(() => {});

try {
  const { Events } = await import("/wails/runtime.js");
  Events.On("settings:changed", (ev) => render(ev.data));
} catch (e) {
  setInterval(refresh, 2000); // no event channel: poll
}
