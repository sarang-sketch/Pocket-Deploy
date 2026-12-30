const $ = selector => document.querySelector(selector);
const frame = $("iframe");
const dialog = $("dialog");
const message = $("#message");
const moreContext = $("#moreContext");
const route = $("#route");
const routePreview = $("#routePreview");
const category = $("#category");
const steps = $("#steps");
const includeDiagnostics = $("#includeDiagnostics");
const diagPreview = $("#diagPreview");
const send = $("#send");
const feedback = $("#feedback");
const retry = $("#retry");
const notice = $("#connection");
const pick = $("#pick");
const cursor = $("#cursor");
const CATEGORY_LABELS = {
  visual: "Visual",
  interaction: "Interaction",
  content: "Content",
  performance: "Performance",
};
let viewport;
let spot;
let pending = false;
let checking = false;
let expired = false;
let failures = 0;
let toastTimer;
let diagRequestId = 0;
let diagState = { status: "idle", failedRequests: [] };
let frameLoadStart = null;
let iframeLoadMs = null;
let draftClientId = "";
let draftAttemptSig = "";
let uncertainMessage = "";

function currentDraftPayload() {
  const payload = {
    message: message.value.trim(),
    ...(viewport || { width: 0, height: 0 }),
    spot,
    includeDiagnostics: includeDiagnostics.checked,
  };
  const cleanedRoute = sanitizeRoute(route.value);
  if (cleanedRoute) payload.route = cleanedRoute;
  if (CATEGORY_LABELS[category.value]) payload.category = category.value;
  const trimmedSteps = steps.value.trim().slice(0, 500);
  if (trimmedSteps) payload.steps = trimmedSteps;
  return payload;
}

function draftSignature(p) {
  return JSON.stringify({
    m: p.message || "",
    w: p.width || 0,
    h: p.height || 0,
    s: p.spot ? [p.spot.x, p.spot.y] : null,
    r: p.route || "",
    c: p.category || "",
    t: p.steps || "",
    d: !!p.includeDiagnostics,
  });
}

function isEditedRetry() {
  return Boolean(uncertainMessage && draftAttemptSig && draftSignature(currentDraftPayload()) !== draftAttemptSig);
}

function syncRetryError() {
  const error = $("#error");
  if (!error) return;
  if (isEditedRetry()) {
    error.textContent = "Your draft changed after the unconfirmed attempt — sending now submits the edited note separately.";
    error.hidden = false;
  } else if (uncertainMessage) {
    error.textContent = uncertainMessage;
    error.hidden = false;
  }
}

function makeClientId() {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return "n_" + Date.now().toString(36) + "_" + Math.random().toString(36).slice(2, 10);
}

frame.addEventListener("load", () => {
  if (frameLoadStart != null) {
    iframeLoadMs = Math.max(1, Math.round(performance.now() - frameLoadStart));
    frameLoadStart = null;
    if (includeDiagnostics.checked && dialog.open) loadDiagnostics();
  }
});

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
    if (frame.getAttribute("src") !== state.preview) {
      frameLoadStart = performance.now();
      iframeLoadMs = null;
      frame.src = state.preview;
    }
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

function sanitizeRoute(raw) {
  let value = (raw || "").trim();
  if (!value) return "";
  let hadOrigin = false;
  if (/^https?:\/\//i.test(value)) {
    try {
      value = new URL(value).pathname;
      hadOrigin = true;
    } catch {
      return "";
    }
  } else if (/^\/\/[^/]/.test(value)) {
    try {
      value = new URL("http:" + value).pathname;
      hadOrigin = true;
    } catch {
      return "";
    }
  } else {
    if (/^[a-z][a-z0-9+.-]*:/i.test(value)) return "";
    value = value.split(/[?#]/, 1)[0];
  }
  value = value.replace(/[\u0000-\u001f\u007f]+/g, "").trim();
  if (!value) return hadOrigin ? "/" : "";
  if (!value.startsWith("/")) value = "/" + value;
  value = value.replace(/\/{2,}/g, "/");
  return value.slice(0, 200);
}

function updateRoutePreview() {
  const raw = route.value.trim();
  if (!raw) {
    routePreview.textContent = "";
    routePreview.hidden = true;
    return;
  }
  const cleaned = sanitizeRoute(raw);
  if (cleaned === raw) {
    routePreview.textContent = "";
    routePreview.hidden = true;
    return;
  }
  routePreview.textContent = cleaned ? "Will send: " + cleaned : "No route path will be sent.";
  routePreview.hidden = false;
}

function getLoadTimeMs() {
  return iframeLoadMs;
}

function getPixelRatio() {
  const ratio = window.devicePixelRatio;
  if (Number.isFinite(ratio) && ratio > 0) return Math.round(ratio * 1000) / 1000;
  return null;
}

function renderDiagnostics() {
  if (!includeDiagnostics.checked) {
    diagPreview.replaceChildren();
    diagPreview.hidden = true;
    return;
  }
  diagPreview.hidden = false;
  const heading = document.createElement("p");
  heading.className = "diagHeading";
  heading.textContent = "Included in this note";

  const list = document.createElement("ul");
  list.className = "diagList";

  const loadItem = document.createElement("li");
  const loadTimeMs = getLoadTimeMs();
  loadItem.textContent = loadTimeMs !== null
    ? "Load time: " + loadTimeMs + " ms"
    : "Load time: unavailable (not sent)";
  list.append(loadItem);

  const ratioItem = document.createElement("li");
  const pixelRatio = getPixelRatio();
  ratioItem.textContent = pixelRatio !== null
    ? "Pixel ratio: " + pixelRatio + "×"
    : "Pixel ratio: unavailable (not sent)";
  list.append(ratioItem);

  const requestsItem = document.createElement("li");
  if (diagState.status === "loading" || diagState.status === "idle") {
    requestsItem.textContent = "Failed local requests: checking…";
  } else if (diagState.status === "error") {
    requestsItem.textContent = "Failed local requests: couldn’t load (won’t block sending)";
  } else if (diagState.failedRequests.length === 0) {
    requestsItem.textContent = "No failed local requests observed";
  } else {
    requestsItem.textContent = "Failed local requests:";
    const sub = document.createElement("ul");
    sub.className = "diagSublist";
    for (const item of diagState.failedRequests) {
      const li = document.createElement("li");
      li.textContent = item.status + " " + item.path + (item.count > 1 ? " (×" + item.count + ")" : "");
      sub.append(li);
    }
    requestsItem.append(sub);
  }
  list.append(requestsItem);

  diagPreview.replaceChildren(heading, list);
}

async function loadDiagnostics() {
  const id = ++diagRequestId;
  if (diagState.status !== "ready") {
    diagState = { status: "loading", failedRequests: [] };
  }
  renderDiagnostics();
  try {
    const data = await request("diagnostics");
    if (id !== diagRequestId || !includeDiagnostics.checked) return;
    const list = Array.isArray(data?.failedRequests)
      ? data.failedRequests
          .filter(item => item && typeof item.path === "string" && item.path &&
            Number.isFinite(item.status) && Number.isFinite(item.count) && item.count > 0)
          .map(item => ({
            path: item.path,
            status: Math.trunc(item.status),
            count: Math.trunc(item.count),
          }))
      : [];
    diagState = { status: "ready", failedRequests: list };
  } catch {
    if (id !== diagRequestId || !includeDiagnostics.checked || expired) return;
    diagState = { status: "error", failedRequests: [] };
  }
  renderDiagnostics();
}

function joinList(items) {
  if (items.length <= 1) return items[0] || "";
  return items.slice(0, -1).join(", ") + " and " + items[items.length - 1];
}

function updateButton() {
  send.disabled = pending || expired || !message.value.trim();
  message.readOnly = pending;
  route.readOnly = pending;
  steps.readOnly = pending;
  category.disabled = pending || expired;
  includeDiagnostics.disabled = pending || expired;
  $("#mark").disabled = pending || expired || frame.hidden;
  $("#removeMark").disabled = pending;
  const edited = isEditedRetry();
  send.textContent = pending ? "Sending…" : (edited ? "Send edited note separately" : (uncertainMessage ? "Retry sending note" : "Send note"));
}

function updateContext() {
  $("#mark span").textContent = spot ? "Move spot" : "Mark a spot";
  $("#mark").classList.toggle("active", !!spot);
  $("#removeMark").hidden = !spot;
  const parts = ["your note"];
  if (spot) parts.push("marked position");
  const cleanedRoute = sanitizeRoute(route.value);
  if (cleanedRoute) parts.push("route (" + cleanedRoute + ")");
  if (CATEGORY_LABELS[category.value]) parts.push("category (" + CATEGORY_LABELS[category.value] + ")");
  if (steps.value.trim()) parts.push("steps");
  if (includeDiagnostics.checked) parts.push("diagnostics");
  parts.push("preview size (" + viewport.width + " × " + viewport.height + ")");
  $("#context").textContent = "The host gets " + joinList(parts) + ".";
  syncRetryError();
  updateButton();
}

function openNote() {
  updateRoutePreview();
  if (includeDiagnostics.checked && !pending && !expired) loadDiagnostics();
  else renderDiagnostics();
  updateContext();
  const error = $("#error");
  if (isEditedRetry()) {
    syncRetryError();
  } else if (uncertainMessage) {
    error.textContent = uncertainMessage;
    error.hidden = false;
  } else {
    error.hidden = true;
    error.textContent = "";
  }
  updateButton();
  if (!dialog.open) dialog.showModal();
}

feedback.addEventListener("click", () => {
  // A draft's mark belongs to the viewport where it was placed. Reopening
  // after a rotation must not pair the old coordinates with the new size.
  if (!spot && !pending && !uncertainMessage) viewport = { width: frame.clientWidth, height: frame.clientHeight };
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
message.addEventListener("input", () => {
  // An empty input can be a cut or a temporary edit. Undo must still retry
  // the unconfirmed submission with the same ID, even after closing the dialog.
  syncRetryError();
  updateButton();
});
route.addEventListener("input", () => {
  updateRoutePreview();
  if (viewport) updateContext();
  else { syncRetryError(); updateButton(); }
});
category.addEventListener("change", () => {
  if (viewport) updateContext();
  else { syncRetryError(); updateButton(); }
});
steps.addEventListener("input", () => {
  if (viewport) updateContext();
  else { syncRetryError(); updateButton(); }
});
includeDiagnostics.addEventListener("change", () => {
  if (includeDiagnostics.checked) {
    loadDiagnostics();
  } else {
    diagRequestId++;
    diagState = { status: "idle", failedRequests: [] };
    renderDiagnostics();
  }
  if (viewport) updateContext();
  else { syncRetryError(); updateButton(); }
});
$("form").addEventListener("submit", async event => {
  event.preventDefault();
  if (send.disabled) return;
  const error = $("#error");
  const payload = currentDraftPayload();
  const sig = draftSignature(payload);
  const previousRetry = uncertainMessage;
  if (!draftClientId || (draftAttemptSig && sig !== draftAttemptSig)) {
    draftClientId = makeClientId();
  }
  draftAttemptSig = sig;
  pending = true;
  uncertainMessage = "";
  error.hidden = true;
  updateButton();
  payload.clientId = draftClientId;
  if (includeDiagnostics.checked) {
    const loadTimeMs = getLoadTimeMs();
    const pixelRatio = getPixelRatio();
    if (loadTimeMs !== null) payload.loadTimeMs = loadTimeMs;
    if (pixelRatio !== null) payload.pixelRatio = pixelRatio;
  }
  try {
    await request("notes", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-PocketDeploy": "1" },
      body: JSON.stringify(payload),
    });
    message.value = "";
    spot = null;
    route.value = "";
    category.value = "";
    steps.value = "";
    draftClientId = "";
    draftAttemptSig = "";
    uncertainMessage = "";
    includeDiagnostics.checked = false;
    diagRequestId++;
    diagState = { status: "idle", failedRequests: [] };
    moreContext.open = false;
    updateRoutePreview();
    renderDiagnostics();
    dialog.close();
    $("#toast").textContent = "Note sent to the host";
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { $("#toast").textContent = ""; }, 3000);
  } catch (failure) {
    const msg = failure instanceof TypeError || failure.name === "AbortError" || failure instanceof SyntaxError
      ? "Couldn’t confirm delivery. Your draft is here. Check with the host before sending again — retrying reuses the same note ID."
      : failure.message;
    uncertainMessage = msg || previousRetry;
    error.textContent = uncertainMessage;
    error.hidden = false;
  } finally {
    pending = false;
    updateButton();
  }
});
