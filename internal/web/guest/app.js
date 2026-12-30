const $ = selector => document.querySelector(selector);
const frame = $("iframe");
const dialog = $("dialog");
const message = $("#message");
const send = $("#send");
const feedback = $("#feedback");
const retry = $("#retry");
const notice = $("#connection");
const pick = $("#pick");
const cursor = $("#cursor");
let viewport;
let spot;
let pending = false;
let checking = false;
let expired = false;
let failures = 0;
let toastTimer;

async function request(path, options) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 8000);
  try {
    const response = await fetch("/_pd/" + path, {
      ...options, cache: "no-store", signal: controller.signal,
    });
    if (response.status === 403) {
      expired = true;
      showUnavailable();
      throw new Error("This link has expired. Ask the host for a new one.");
    }
    const data = await response.json();
    if (!response.ok) throw new Error(data.error || "Please try again.");
    return data;
  } finally {
    clearTimeout(timer);
  }
}

function showUnavailable() {
  if (!pick.hidden) finishMark();
  $("#headline").textContent = expired ? "This link has expired" : "Can’t reach the preview";
  $("#detail").textContent = expired
    ? "Ask the host to share a new link or QR code."
    : "Check your Wi-Fi or ask the host if sharing is still on.";
  feedback.disabled = true;
  frame.hidden = true;
  updateButton();
  notice.hidden = false;
  retry.hidden = expired;
}

async function connect() {
  if (checking || expired) return;
  checking = true;
  retry.disabled = true;
  retry.textContent = "Checking…";
  try {
    const state = await request("state");
    if (expired) return;
    if (!state.preview) throw new Error("No preview available.");
    failures = 0;
    if (frame.src !== state.preview) frame.src = state.preview;
    $("#name").textContent = state.name;
    document.title = state.name + " · PocketDeploy";
    notice.hidden = true;
    frame.hidden = false;
    feedback.disabled = false;
    if (dialog.open) updateButton();
  } catch {
    // A single missed heartbeat shouldn't interrupt an active preview.
    if (++failures >= 2 || frame.hidden) showUnavailable();
  } finally {
    checking = false;
    retry.textContent = "Try again";
    retry.disabled = false;
  }
}

retry.addEventListener("click", connect);
window.addEventListener("online", connect);
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) connect();
});
setInterval(() => {
  if (!document.hidden && !expired) connect();
}, 6000);
connect();

function updateButton() {
  send.disabled = pending || expired || !message.value.trim();
  $("#mark").disabled = pending || expired || frame.hidden;
  $("#removeMark").disabled = pending;
  send.textContent = pending ? "Sending…" : "Send note";
}

function updateContext() {
  $("#mark span").textContent = spot ? "Move spot" : "Mark a spot";
  $("#mark").classList.toggle("active", !!spot);
  $("#removeMark").hidden = !spot;
  $("#context").textContent = "The host gets your note" + (spot ? ", marked position and " : " and ") +
    "preview size (" + viewport.width + " × " + viewport.height + ").";
}

function openNote() {
  updateContext();
  $("#error").hidden = true;
  updateButton();
  if (!dialog.open) dialog.showModal();
}

feedback.addEventListener("click", () => {
  if (pending) return;
  // A draft's mark belongs to the viewport where it was placed. Reopening
  // after a rotation must not pair the old coordinates with the new size.
  if (!spot) viewport = { width: frame.clientWidth, height: frame.clientHeight };
  openNote();
});

// The picker covers the frame without reading or modifying the project's DOM.
function picking(active) {
  $("#name").hidden = feedback.hidden = frame.inert = active;
  $("#instruction").hidden = $("#cancelMark").hidden = pick.hidden = !active;
}

function finishMark() {
  picking(false);
  openNote();
}

function moveCursor(x, y) {
  cursor.style.left = Math.max(0, Math.min(pick.clientWidth - 1, Math.floor(x))) + "px";
  cursor.style.top = Math.max(0, Math.min(pick.clientHeight - 1, Math.floor(y))) + "px";
  cursor.hidden = false;
}

$("#mark").onclick = () => {
  dialog.close();
  picking(true);
  cursor.hidden = true;
  pick.focus();
  if (spot) moveCursor(spot.x, spot.y);
};
$("#cancelMark").onclick = finishMark;
$("#removeMark").onclick = () => {
  spot = null;
  viewport = { width: frame.clientWidth, height: frame.clientHeight };
  updateContext();
  $("#mark").focus();
};
document.addEventListener("keydown", event => {
  if (pick.hidden) return;
  if (event.key === "Escape") {
    event.preventDefault();
    finishMark();
    return;
  }
  const delta = { ArrowUp: [0,-1], ArrowDown: [0,1], ArrowLeft: [-1,0], ArrowRight: [1,0] }[event.key];
  if (event.target !== pick || !delta) return;
  event.preventDefault();
  const step = event.shiftKey ? 1 : 10;
  moveCursor((cursor.hidden ? pick.clientWidth / 2 : cursor.offsetLeft) + delta[0] * step,
    (cursor.hidden ? pick.clientHeight / 2 : cursor.offsetTop) + delta[1] * step);
});
pick.addEventListener("click", event => {
  const rect = pick.getBoundingClientRect();
  if (event.detail) moveCursor(event.clientX - rect.left, event.clientY - rect.top);
  else if (cursor.hidden) moveCursor(rect.width / 2, rect.height / 2);
  viewport = { width: frame.clientWidth, height: frame.clientHeight };
  spot = { x: cursor.offsetLeft, y: cursor.offsetTop };
  finishMark();
});
$("#close").addEventListener("click", () => dialog.close());
message.addEventListener("input", updateButton);
$("form").addEventListener("submit", async event => {
  event.preventDefault();
  if (send.disabled) return;
  const error = $("#error");
  pending = true;
  message.readOnly = true;
  error.hidden = true;
  updateButton();
  try {
    await request("notes", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-PocketDeploy": "1" },
      body: JSON.stringify({ message: message.value.trim(), ...viewport, spot }),
    });
    message.value = "";
    spot = null;
    dialog.close();
    $("#toast").textContent = "Note sent to the host";
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { $("#toast").textContent = ""; }, 3000);
  } catch (failure) {
    error.textContent = failure instanceof TypeError || failure.name === "AbortError" || failure instanceof SyntaxError
      ? "Couldn’t confirm delivery. Your draft is here. Check with the host before sending again."
      : failure.message;
    error.hidden = false;
  } finally {
    pending = false;
    message.readOnly = false;
    updateButton();
  }
});
