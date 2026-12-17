"use strict";

// Calls the Go service bound in cmd/cinemoire. The Wails runtime answers
// POST /wails/runtime; object 0 / method 0 is a bound method call by name.
const SERVICE = "cinemoire/internal/wizard.Service.";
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

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

const TOTAL = 6;
let state = null;
let shownStep = -1;
let poll = null;
let clientNote = null; // result of the last client check, kept while on step 4
let folderNote = null;
let parseTimer = null;

const el = {
  count: $("#count"),
  dots: $$("#dots li"),
  back: $("#backBtn"),
  next: $("#nextBtn"),
  error: $("#error"),
  clientText: $("#clientText"),
  clientStatus: $("#clientStatus"),
  signIn: $("#signInBtn"),
  cancel: $("#cancelBtn"),
  progress: $("#progress"),
  signStatus: $("#signStatus"),
  folder: $("#folder"),
  browse: $("#browseBtn"),
  folderStatus: $("#folderStatus"),
};

function say(node, text, kind) {
  node.textContent = text || "";
  node.classList.toggle("ok", kind === "ok");
  node.classList.toggle("err", kind === "err");
}

function showError(text) {
  el.error.textContent = text || "";
}

async function act(method, ...args) {
  try {
    return await call(method, ...args);
  } catch (e) {
    showError("Something went wrong. Close the window and open it again.");
    return null;
  }
}

function apply(next) {
  if (!next) return;
  const stepChanged = next.step !== shownStep;
  state = next;
  showError(next.error || "");
  render(stepChanged);
}

function render(stepChanged) {
  const s = state;
  $$(".step").forEach((n) => (n.hidden = Number(n.dataset.step) !== s.step));
  el.dots.forEach((d, i) => d.classList.toggle("on", i <= s.step));
  el.count.textContent = s.step + 1 + " / " + TOTAL;

  el.back.hidden = s.step === 0;
  el.back.disabled = s.signing;
  el.next.textContent = s.step === 0 ? "Start" : s.step === TOTAL - 1 ? "Finish" : "Next";
  el.next.disabled = s.step === TOTAL - 1 ? !s.folderOk : !s.canNext;

  if (stepChanged) {
    shownStep = s.step;
    $$("[data-open-msg]").forEach((n) => (n.textContent = ""));
    const h = $(".step:not([hidden]) h1");
    if (h) h.focus();
  }

  // Step 3: consent choice.
  $$('input[name="consent"]').forEach((r) => (r.checked = r.value === s.consent));

  // Step 4: client. The text is never kept on screen once it is valid.
  if (s.clientOk && !el.clientText.value) {
    say(el.clientStatus, clientNote && clientNote.ok ? clientNote.message : "JSON looks valid. Paste another file to replace it.", "ok");
  }

  // Step 5: sign in.
  el.signIn.hidden = s.signing;
  el.cancel.hidden = !s.signing;
  el.progress.hidden = !s.signing;
  el.signIn.textContent = s.signedIn ? "Sign in again" : "Sign in with Google";
  if (s.signing) {
    say(el.signStatus, "Waiting for the browser. Finish the sign in there.", "");
  } else if (s.signedIn) {
    say(el.signStatus, s.account ? "Signed in as " + s.account : "Signed in", "ok");
  } else if (s.signInMessage) {
    say(el.signStatus, s.signInMessage, "err");
  } else {
    say(el.signStatus, "", "");
  }

  // Step 6: folder.
  if (document.activeElement !== el.folder && s.folder) el.folder.value = s.folder;
  if (s.folderOk && !folderNote) say(el.folderStatus, "Folder found.", "ok");

  if (s.signing && !poll) poll = setInterval(refresh, 700);
  if (!s.signing && poll) {
    clearInterval(poll);
    poll = null;
  }
}

async function refresh() {
  apply(await act("State"));
}

// Navigation.
el.next.addEventListener("click", async () => {
  if (!state) return;
  if (state.step === TOTAL - 1) {
    const st = await act("Finish");
    if (st && !st.error) {
      el.next.disabled = true;
      el.back.disabled = true;
      say(el.folderStatus, "All set. This window closes now.", "ok");
    }
    apply(st);
    return;
  }
  clientNote = null;
  apply(await act("Next"));
});
el.back.addEventListener("click", async () => {
  clientNote = null;
  folderNote = null;
  apply(await act("Back"));
});

// Pages in the Google Cloud console (a fixed list, chosen in Go).
$$("[data-open]").forEach((b) =>
  b.addEventListener("click", async () => {
    const r = await act("OpenConsolePage", b.dataset.open);
    const msg = b.closest(".step").querySelector("[data-open-msg]");
    if (msg) msg.textContent = r && !r.ok ? r.message : "";
  }),
);

// Step 3.
$$('input[name="consent"]').forEach((r) =>
  r.addEventListener("change", async () => apply(await act("SetConsent", r.value))),
);

// Step 4.
async function checkClient(text) {
  const r = await act("ParseClientJSON", text);
  if (!r) return;
  clientNote = r;
  if (r.ok) {
    el.clientText.value = "";
    say(el.clientStatus, "JSON looks valid", "ok");
    refresh();
  } else {
    say(el.clientStatus, r.message, text.trim() ? "err" : "");
  }
}
el.clientText.addEventListener("input", () => {
  clearTimeout(parseTimer);
  const text = el.clientText.value;
  if (!text.trim()) {
    say(el.clientStatus, "", "");
    return;
  }
  parseTimer = setTimeout(() => checkClient(text), 250);
});
["dragenter", "dragover"].forEach((t) =>
  el.clientText.addEventListener(t, (e) => {
    e.preventDefault();
    el.clientText.classList.add("over");
  }),
);
["dragleave", "drop"].forEach((t) => el.clientText.addEventListener(t, () => el.clientText.classList.remove("over")));
el.clientText.addEventListener("drop", async (e) => {
  e.preventDefault();
  const f = e.dataTransfer && e.dataTransfer.files[0];
  if (!f) return;
  if (f.size > 64 * 1024) {
    say(el.clientStatus, "This file is too big to be a client file.", "err");
    return;
  }
  await checkClient(await f.text());
});
// A file dropped outside the box must not make the page navigate to it.
["dragover", "drop"].forEach((t) => window.addEventListener(t, (e) => e.preventDefault()));

// Step 5.
el.signIn.addEventListener("click", async () => {
  const r = await act("SignIn");
  if (r && !r.ok) say(el.signStatus, r.message, "err");
  else refresh();
});
el.cancel.addEventListener("click", async () => {
  await act("CancelSignIn");
  refresh();
});

// Step 6.
async function checkFolder(path) {
  const r = await act("SetFolder", path);
  if (!r) return;
  folderNote = r;
  say(el.folderStatus, r.message, r.ok ? "ok" : path.trim() ? "err" : "");
  refresh();
}
el.browse.addEventListener("click", async () => {
  const r = await act("PickFolder");
  if (!r) return;
  if (r.ok || r.message) {
    folderNote = r;
    say(el.folderStatus, r.message, r.ok ? "ok" : "err");
  }
  await refresh();
  if (state.folder) el.folder.value = state.folder;
});
el.folder.addEventListener("change", () => checkFolder(el.folder.value));
el.folder.addEventListener("input", () => {
  // Typing invalidates the earlier check until the field is committed.
  el.next.disabled = true;
});
el.folder.addEventListener("keydown", (e) => {
  if (e.key === "Enter") checkFolder(el.folder.value);
});

refresh();
