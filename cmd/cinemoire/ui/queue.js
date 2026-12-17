// The queue window. It draws the snapshot the Go side sends: once at start,
// then on every "queue:snapshot" event, and once every few seconds as a
// safety net. Text from the Go side is always set with textContent.
const SERVICE = "cinemoire/internal/shell.QueueAPI.";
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
  list: $("#list"),
  empty: $("#empty"),
  head: $("#head"),
  counts: $("#counts"),
  msg: $("#msg"),
  pause: $("#pauseBtn"),
};

const rows = new Map(); // job id -> row element
let msgTimer = null;

function say(text) {
  el.msg.textContent = text || "";
  clearTimeout(msgTimer);
  if (text) msgTimer = setTimeout(() => (el.msg.textContent = ""), 4000);
}

function make(tag, cls, text) {
  const n = document.createElement(tag);
  if (cls) n.className = cls;
  if (text !== undefined) n.textContent = text;
  return n;
}

function buildRow(id) {
  const row = make("div", "row");
  row.setAttribute("role", "listitem");
  const name = make("div", "name");
  name.append(make("div", "title"), make("div", "meta"));
  const prog = make("div", "prog");
  const bar = make("div", "bar");
  bar.append(make("b"));
  prog.append(bar, make("div", "pct"), make("div", "detail"));
  const tag = make("span", "tag");
  const acts = make("div", "acts");
  row.append(name, prog, tag, acts);
  row.dataset.id = id;
  return row;
}

function action(label, fn) {
  const b = make("button", "link", label);
  b.type = "button";
  b.addEventListener("click", fn);
  return b;
}

async function run(method, id) {
  try {
    const r = await call(method, id);
    if (r && !r.ok) say(r.message);
  } catch (e) {
    say("Something went wrong.");
  }
}

function fill(row, r) {
  row.className = "row " + r.state;
  const title = row.querySelector(".title");
  title.textContent = r.title;
  title.title = r.title;
  const meta = row.querySelector(".meta");
  meta.textContent = r.file + " - " + r.size;
  meta.title = r.file;

  const uploading = r.state === "uploading";
  row.querySelector(".bar").hidden = !uploading;
  row.querySelector(".pct").hidden = !uploading;
  const detail = row.querySelector(".detail");
  detail.hidden = uploading;
  if (uploading) {
    row.querySelector(".bar b").style.width = r.percent + "%";
    row.querySelector(".pct").textContent = r.percent + "%" + (r.speed ? " - " + r.speed : "");
  } else {
    detail.textContent = r.detail;
    detail.title = r.detail;
  }

  const tag = row.querySelector(".tag");
  tag.textContent = r.stateLabel;
  tag.className = "tag " + r.state;

  // Buttons are rebuilt only when the set of actions changes, so a click is never lost to a redraw.
  const acts = row.querySelector(".acts");
  const key = [r.retry, r.remove, r.open].join();
  if (acts.dataset.key !== key) {
    acts.dataset.key = key;
    acts.replaceChildren();
    if (r.open) acts.append(action("Open on YouTube", () => run("OpenVideo", r.id)));
    if (r.retry) acts.append(action("Retry", () => run("Retry", r.id)));
    if (r.remove) acts.append(action("Remove", () => run("Remove", r.id)));
  }
}

function render(s) {
  el.head.textContent =
    "Paused: " + (s.paused ? "yes" : "no") + "  |  Limit: " + s.limit + (s.notice ? "  |  " + s.notice : "");
  el.counts.textContent = s.footer;
  el.pause.textContent = s.pauseLabel;
  el.empty.hidden = s.rows.length > 0;
  el.list.hidden = s.rows.length === 0;

  const seen = new Set();
  let prev = null;
  for (const r of s.rows) {
    seen.add(r.id);
    let row = rows.get(r.id);
    if (!row) {
      row = buildRow(r.id);
      rows.set(r.id, row);
    }
    fill(row, r);
    // Keep the DOM order equal to the snapshot order with the fewest moves.
    const want = prev ? prev.nextSibling : el.list.firstChild;
    if (row !== want) el.list.insertBefore(row, want);
    prev = row;
  }
  for (const [id, row] of rows) {
    if (!seen.has(id)) {
      row.remove();
      rows.delete(id);
    }
  }
}

async function refresh() {
  try {
    render(await call("Snapshot"));
  } catch (e) {
    /* the app is closing */
  }
}

el.pause.addEventListener("click", async () => {
  try {
    render(await call("TogglePause"));
  } catch (e) {
    say("Something went wrong.");
  }
});

window.addEventListener("focus", refresh);
refresh();
setInterval(refresh, 5000);

try {
  const { Events } = await import("/wails/runtime.js");
  Events.On("queue:snapshot", (ev) => render(ev.data));
} catch (e) {
  setInterval(refresh, 1000); // no event channel: poll
}
