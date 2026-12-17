// The small bandwidth prompt: one number, saved by the Go side.
const SERVICE = "cinemoire/internal/shell.LimitAPI.";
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

const input = document.querySelector("#v");
const err = document.querySelector("#err");

async function closeWindow() {
  try {
    const { Window } = await import("/wails/runtime.js");
    Window.Close();
  } catch (e) {
    window.close();
  }
}

document.querySelector("#cancel").addEventListener("click", closeWindow);
window.addEventListener("keydown", (e) => {
  if (e.key === "Escape") closeWindow();
});
document.querySelector("#f").addEventListener("submit", async (e) => {
  e.preventDefault();
  err.textContent = "";
  try {
    const r = await call("Apply", input.value);
    if (r && r.ok) return closeWindow();
    err.textContent = (r && r.message) || "Could not set the limit.";
  } catch (x) {
    err.textContent = "Could not set the limit.";
  }
});

try {
  input.value = (await call("Current")) || "0";
} catch (e) {
  input.value = "";
}
input.focus();
input.select();
