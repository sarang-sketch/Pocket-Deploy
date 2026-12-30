"use strict";

const byId = id => document.getElementById(id);
const frame = byId("preview");
const prevFrame = byId("prevPreview");
const network = byId("network");
const presets = { phone: [390, 844], tablet: [768, 1024], desktop: [1440, 900] };
const categoryLabels = {
  visual: "Visual",
  interaction: "Interaction",
  content: "Content",
  performance: "Performance",
};
let state;
let busy = false;
let polling;
let toastTimer;
let marked;
let activeRouteNote = null;
let recheckToken = 0;
let comparing = false;
let comparePane = "after";
let pendingPacketFile = null;
let pendingPacketMeta = null;
let pendingPacketStale = false;
let packetBusy = false;
let suppressNextNoteToast = false;
let compatLoadedFor = null;
let htmlReportVersion = 0;
let offlineTestBusy = false;
let importTargetWorkspace = false;
let runtimeBusy = false;
let runtimeLogTimer = null;
let runtimeLogsFetching = false;
let runtimeEnvKeySig = "";
let runtimeProjectKey = "";
let lastAuthGateKey = "";
let lastRenderedNoteScope = "";
let mergeLocalObj = null;
let mergeIncomingObj = null;
let mergeResponse = null;
let mergeChoices = new Map();
let mergeBusy = false;
let mergeToken = 0;
const mergeFileTokens = { local: 0, incoming: 0 };
let mergeAbort = null;

function notify(message) {
  const toast = byId("toast");
  toast.querySelector("span").textContent = message;
  toast.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { toast.hidden = true; }, 5500);
}

byId("toast").querySelector("button").onclick = () => { byId("toast").hidden = true; };

function shortHash(hash) {
  if (!hash) return "";
  const idx = hash.indexOf(":");
  if (idx >= 0 && hash.length > idx + 13) return hash.slice(0, idx + 13) + "…";
  return hash.length > 16 ? hash.slice(0, 16) + "…" : hash;
}

function fileSize(bytes) {
  if (typeof bytes !== "number" || Number.isNaN(bytes)) return "";
  return bytes >= 1048576 ? (bytes / 1048576).toFixed(1) + " MiB"
    : bytes >= 1024 ? (bytes / 1024).toFixed(1) + " KiB" : bytes + " bytes";
}

function signedFileSize(delta) {
  if (!delta) return "0 bytes";
  return (delta > 0 ? "+" : "-") + fileSize(Math.abs(delta));
}

function countOf(value) {
  return Array.isArray(value) ? value.length : typeof value === "number" ? value : 0;
}

function listOf(value) {
  return Array.isArray(value) ? value : [];
}

function downloadFilename(disposition, fallback) {
  if (!disposition) return fallback;
  const star = /filename\*\s*=\s*UTF-8''([^;]+)/i.exec(disposition);
  if (star) {
    try { return decodeURIComponent(star[1].trim()); } catch { /* fall through */ }
  }
  const plain = /filename\s*=\s*"([^"]+)"|filename\s*=\s*([^;\s]+)/i.exec(disposition);
  return plain ? (plain[1] || plain[2]).trim() : fallback;
}

async function downloadFromApi(url, fallbackName) {
  try {
    const response = await fetch(url);
    if (!response.ok) {
      let message = "Couldn't download file. Try again.";
      try {
        const err = await response.json();
        if (err.error) message = err.error;
      } catch { /* non-JSON error body */ }
      throw Error(message);
    }
    const blob = await response.blob();
    const filename = downloadFilename(response.headers.get("Content-Disposition"), fallbackName);
    const objectUrl = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.download = filename;
    a.href = objectUrl;
    a.click();
    setTimeout(() => URL.revokeObjectURL(objectUrl), 1000);
  } catch (error) {
    notify(error instanceof TypeError ? "Check that PocketDeploy is running and try again." : error.message);
  }
}

function confirmAction(title, message, action, offerUpdate = false) {
  const dialog = byId("confirm");
  byId("confirmTitle").textContent = title;
  byId("confirmText").textContent = message;
  byId("proceed").textContent = action;
  const hasAlt = !!offerUpdate;
  byId("updateBuild").hidden = !hasAlt;
  byId("updateBuild").textContent = typeof offerUpdate === "string" ? offerUpdate : "Update build";
  byId("proceed").className = hasAlt ? "outline" : "primary";
  dialog.returnValue = "cancel";
  dialog.showModal();
  return new Promise(resolve => {
    dialog.addEventListener("close", () => resolve(dialog.returnValue), { once: true });
  });
}

function controls() {
  const disabled = !state || busy || !byId("connection").hidden;
  for (const id of ["project", "workspaceBtn", "workspaceAddFolder", "workspaceAddFile", "runtimeBtn", "dropHint", "openFile", "openExport", "refresh", "solo", "end", "spa", "useSample", "clear", "openPacket", "savePacket", "saveNotes", "previewHtmlReport", "openMergeDialog"]) {
    const el = byId(id);
    if (el) el.disabled = disabled;
  }
  byId("testOfflineBtn").disabled = disabled || offlineTestBusy;
  const clearDiag = byId("clearDiagnostics");
  if (clearDiag) clearDiag.disabled = disabled;
  byId("start").disabled = disabled || !network.value;
  for (const button of document.querySelectorAll(".resolveNote")) button.disabled = disabled;
  for (const button of document.querySelectorAll(".workspaceSwitch, .workspaceRemove")) {
    button.disabled = disabled || button.dataset.locked === "1";
  }
  network.disabled = disabled || network.length < 2;
  const packetActionDisabled = packetBusy || disabled || pendingPacketStale;
  byId("packetSaveCurrent").disabled = packetBusy || disabled;
  byId("packetRestore").disabled = packetActionDisabled;
  byId("packetMerge").disabled = packetActionDisabled;
  byId("packetAttach").disabled = packetActionDisabled;
  byId("packetAttachMerge").disabled = packetActionDisabled;
  const rtDisabled = disabled || runtimeBusy;
  const rt = state?.runtime;
  const rtValid = rt?.validation?.valid !== false;
  byId("runtimeStartBtn").disabled = rtDisabled || !rt?.hasBackend || !rtValid;
  byId("runtimeAllowAuthCheckbox").disabled = rtDisabled || !rt?.hasBackend;
  byId("runtimeRestartBtn").disabled = rtDisabled || !rt?.hasBackend;
  byId("runtimeStopBtn").disabled = rtDisabled;
  byId("runtimeClearLogs").disabled = rtDisabled;
  byId("runMergeBtn").disabled = !mergeLocalObj || !mergeIncomingObj || mergeBusy || !byId("connection").hidden;
  updateMergeDownloadState();
}

// Ignore an in-flight poll once a mutation begins, even if its response
// arrives later. A stale response could otherwise reopen a stopped share.
async function poll() {
  if (busy || polling) return;
  const controller = new AbortController();
  polling = controller;
  const timeout = setTimeout(() => controller.abort(), 6000);
  try {
    const response = await fetch("/api/state", { signal: controller.signal });
    if (!response.ok) throw Error();
    const data = await response.json();
    if (!controller.signal.aborted) render(data);
  } catch {
    if (polling === controller) {
      byId("connection").hidden = false;
      controls();
    }
  } finally {
    clearTimeout(timeout);
    if (polling === controller) polling = null;
  }
}

async function change(action, body = {}, revision) {
  if (busy) return false;
  polling?.abort();
  polling = null;
  busy = true;
  controls();
  byId("settingsError").hidden = true;
  byId("workspaceError").hidden = true;
  const headers = { "X-PocketDeploy": "1" };
  if (revision != null) headers["X-PocketDeploy-Revision"] = String(revision);
  if (!(body instanceof FormData)) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(body);
  }
  try {
    const response = await fetch("/api/" + action, { method: "POST", headers, body });
    const data = await response.json();
    if (!response.ok) throw Error(data.error || "Try again in a moment.");
    if (data && data.project) render(data);
    else await poll();
    return true;
  } catch (error) {
    const message = error instanceof TypeError ? "Check that PocketDeploy is running and try again." : error.message;
    if (byId("workspaceDialog").open) {
      byId("workspaceError").textContent = message;
      byId("workspaceError").hidden = false;
    } else if (byId("settings").open) {
      byId("settingsError").textContent = message;
      byId("settingsError").hidden = false;
    } else {
      notify(message);
    }
    return false;
  } finally {
    busy = false;
    controls();
  }
}

function fit() {
  const space = byId("space");
  const currStage = byId("currStage");
  const device = byId("device");
  const dw = device.offsetWidth;
  const dh = device.offsetHeight;
  if (!dw || !dh) return;
  if (!comparing) {
    const scale = Math.min(1, (currStage.clientWidth - 8) / dw, (currStage.clientHeight - 8) / dh);
    const clamped = Math.max(0, scale);
    space.style.setProperty("--scale", clamped);
    space.style.setProperty("--compare-scale", clamped);
    return;
  }
  const stages = [byId("prevStage"), currStage].filter(s => s.clientWidth > 0 && s.clientHeight > 0);
  if (!stages.length) return;
  const minW = Math.min(...stages.map(s => s.clientWidth - 8));
  const minH = Math.min(...stages.map(s => s.clientHeight - 8));
  const scale = Math.max(0, Math.min(1, minW / dw, minH / dh));
  space.style.setProperty("--scale", scale);
  space.style.setProperty("--compare-scale", scale);
}

function showMark(note) {
  marked = note?.spot ? note : null;
  for (const id of ["pin", "prevPin"]) {
    const pin = byId(id);
    if (marked) {
      pin.style.setProperty("--dx", marked.spot.x - marked.width / 2 + "px");
      pin.style.setProperty("--dy", marked.spot.y - marked.height / 2 + "px");
    }
    pin.hidden = !marked;
  }
  byId("unpin").hidden = !marked;
  byId("dropHint").hidden = !!marked;
  byId("unpin").querySelector("span").textContent = marked?.message || "";
  byId("unpin").setAttribute("aria-label", "Dismiss mark: " + (marked?.message || ""));
  for (const button of document.querySelectorAll("#notes [aria-pressed]")) {
    button.setAttribute("aria-pressed", String(button.dataset.id === String(marked?.id)));
  }
}

function resize(width, height, note) {
  showMark(note);
  const preset = Object.keys(presets).find(name => {
    const [w, h] = presets[name];
    return (w === width && h === height) || (h === width && w === height);
  });
  const shape = Math.min(width, height) < 600 ? "phone" : width < 1024 ? "tablet" : "desktop";
  byId("device").dataset.type = preset || shape;
  byId("prevDevice").dataset.type = preset || shape;
  frame.width = width;
  frame.height = height;
  prevFrame.width = width;
  prevFrame.height = height;
  byId("dimensions").textContent = width + " × " + height;
  for (const button of document.querySelectorAll("[data-size]")) {
    button.setAttribute("aria-pressed", String(preset === button.dataset.size));
  }
  fit();
}

for (const button of document.querySelectorAll("[data-size]")) {
  button.onclick = () => resize(...presets[button.dataset.size]);
}
byId("rotate").onclick = () => resize(Number(frame.height), Number(frame.width));
byId("unpin").onclick = () => showMark();
document.addEventListener("keydown", event => {
  if (event.key === "Escape" && marked && !document.querySelector("dialog[open]")) showMark();
});
const resizeObserver = new ResizeObserver(fit);
resizeObserver.observe(byId("space"));
resizeObserver.observe(byId("currStage"));
window.addEventListener("resize", fit);
resize(...presets.phone);

function hideRecheckBanner() {
  recheckToken++;
  byId("recheckBanner").hidden = true;
  byId("recheckText").textContent = "";
}
byId("recheckDismiss").onclick = hideRecheckBanner;

function resolvePreviewRoute(rawRoute, previewBase) {
  if (typeof rawRoute !== "string" || !previewBase) return null;
  const clean = rawRoute.trim();
  if (!clean.startsWith("/") || clean.startsWith("//") || clean.includes("\\")) return null;
  try {
    const base = new URL(previewBase);
    const target = new URL(clean.replace(/^\/+/, ""), base);
    if (target.origin !== base.origin) return null;
    return { route: clean, url: target.href };
  } catch {
    return null;
  }
}

function desiredPreviewUrl(baseUrl) {
  if (activeRouteNote?.route && baseUrl) {
    const resolved = resolvePreviewRoute(activeRouteNote.route, baseUrl);
    if (resolved) return resolved.url;
  }
  return baseUrl;
}

function updateCompareLabels() {
  const routeSuffix = activeRouteNote?.route ? " · " + activeRouteNote.route : "";
  const prev = state?.previousBuild;
  if (prev) {
    byId("prevLabel").textContent = "Before · Build " + prev.build + routeSuffix;
    byId("tabBefore").textContent = "Before · Build " + prev.build;
  }
  if (state?.project) {
    byId("tabAfter").textContent = "After · Build " + state.project.build;
    byId("currLabel").textContent = "After · Build " + state.project.build + routeSuffix;
  }
}

async function refreshRecheckBanner(targetNote) {
  if (!targetNote || !state?.preview) return;
  const banner = byId("recheckBanner");
  const textEl = byId("recheckText");
  const token = ++recheckToken;
  const sizePart = targetNote.width && targetNote.height ? (" at " + targetNote.width + " × " + targetNote.height) : "";
  const baseMsg = "Rechecking " + targetNote.route + sizePart + (targetNote.spot ? " (marked spot shown)" : "");
  textEl.textContent = baseMsg + " — checking page status…";
  banner.hidden = false;
  try {
    const resp = await fetch("/api/recheck?route=" + encodeURIComponent(targetNote.route), { cache: "no-store" });
    const data = await resp.json().catch(() => ({}));
    if (token !== recheckToken || !resp.ok || typeof data.status !== "number") throw Error();
    const parts = [
      "After · Build " + (data.currentBuild || state.project?.build || "?") + ": HTTP " + data.currentStatus +
      (data.currentStatus === 404 ? " (missing in this build)" : ""),
    ];
    if (data.hasPrevious) {
      const prevStat = typeof data.previousStatus === "number"
        ? "HTTP " + data.previousStatus + (data.previousStatus === 404 ? " (missing in Before build)" : "")
        : "status unavailable";
      parts.push("Before · Build " + data.previousBuild + ": " + prevStat + (comparing ? "" : " (open Compare to inspect side by side)"));
    }
    if (targetNote.build && data.hasPrevious && targetNote.build < data.previousBuild) {
      parts.push("Note recorded on Build " + targetNote.build + " (older than comparison Before · Build " + data.previousBuild + ")");
    }
    textEl.textContent = baseMsg + " · " + parts.join(" · ") + ". Route opened only; scroll, login, and form state require manual verification.";
  } catch {
    if (token !== recheckToken) return;
    textEl.textContent = baseMsg + ". Route opened only; scroll, login, and form state require manual verification.";
  }
}

async function recheckNoteRoute(note) {
  if (!state?.preview || !note) return;
  const resolved = resolvePreviewRoute(note.route, state.preview);
  if (!resolved) {
    notify("Cannot open that route in the local preview.");
    return;
  }
  activeRouteNote = {
    id: note.id,
    route: resolved.route,
    build: note.build,
    width: note.width,
    height: note.height,
    spot: !!note.spot,
  };
  resize(note.width, note.height, note.spot ? note : undefined);
  byId("loading").hidden = false;
  frame.src = resolved.url;
  byId("external").href = resolved.url;
  if (comparing && state?.previousBuild?.preview) {
    const prevResolved = resolvePreviewRoute(resolved.route, state.previousBuild.preview);
    if (prevResolved) {
      byId("prevLabel").textContent = "Loading Build " + state.previousBuild.build + " · " + resolved.route + "…";
      prevFrame.src = prevResolved.url;
    }
  }
  if (comparing) updateCompareLabels();
  document.querySelector(".canvas").scrollIntoView({ block: "nearest" });
  await refreshRecheckBanner(activeRouteNote);
}

function reload() {
  showMark();
  activeRouteNote = null;
  hideRecheckBanner();
  byId("loading").hidden = false;
  frame.src = state.preview;
  byId("external").href = state.preview;
}
frame.onload = () => { byId("loading").hidden = true; };
prevFrame.onload = () => {
  const prev = state?.previousBuild;
  if (prev) updateCompareLabels();
};
byId("refresh").onclick = () => {
  reload();
  if (comparing && state?.previousBuild?.preview) {
    byId("prevLabel").textContent = "Loading Build " + state.previousBuild.build + "…";
    prevFrame.src = state.previousBuild.preview;
  }
};

function setComparePane(pane) {
  comparePane = pane === "before" ? "before" : "after";
  byId("space").dataset.pane = comparePane;
  byId("tabBefore").setAttribute("aria-selected", String(comparePane === "before"));
  byId("tabAfter").setAttribute("aria-selected", String(comparePane === "after"));
  fit();
}

function setCompare(next) {
  const canCompare = !!state?.previousBuild?.preview;
  comparing = canCompare && !!next;
  byId("compareToggle").setAttribute("aria-pressed", String(comparing));
  byId("space").classList.toggle("comparing", comparing);
  byId("compareBar").hidden = !comparing;
  byId("prevSlot").hidden = !comparing;
  byId("currLabel").hidden = !comparing;
  if (comparing) {
    const prev = state.previousBuild;
    const prevUrl = desiredPreviewUrl(prev.preview);
    const currUrl = desiredPreviewUrl(state.preview);
    // Following a link inside a preview does not change its src attribute.
    // Reopen the marked page in both panes when starting a comparison.
    if (currUrl && (activeRouteNote || frame.getAttribute("src") !== currUrl)) {
      byId("loading").hidden = false;
      frame.src = currUrl;
      byId("external").href = currUrl;
    }
    if (activeRouteNote || prevFrame.getAttribute("src") !== prevUrl) {
      byId("prevLabel").textContent = "Loading Build " + prev.build + (activeRouteNote?.route ? " · " + activeRouteNote.route : "") + "…";
      prevFrame.src = prevUrl;
    }
    updateCompareLabels();
    setComparePane(comparePane);
    if (activeRouteNote && !byId("recheckBanner").hidden) {
      refreshRecheckBanner(activeRouteNote);
    }
  } else {
    prevFrame.removeAttribute("src");
    if (activeRouteNote && !byId("recheckBanner").hidden) {
      refreshRecheckBanner(activeRouteNote);
    }
  }
  fit();
  requestAnimationFrame(fit);
}

function renderCompare(previous) {
  const prevBuild = state.previousBuild;
  const toggle = byId("compareToggle");
  toggle.hidden = !prevBuild;
  if (!prevBuild) {
    if (comparing) setCompare(false);
    byId("diffDetails").hidden = true;
    return;
  }
  const diff = prevBuild.diff || {};
  const added = countOf(diff.added);
  const changed = countOf(diff.changed);
  const removed = countOf(diff.removed);
  const summaryText = "Build " + prevBuild.build + " → Build " + state.project.build +
    " · +" + added + " ~" + changed + " -" + removed;
  byId("diffSummary").querySelector("span").textContent = summaryText;
  byId("diffDetails").hidden = false;
  byId("diffDetailsSummary").textContent = "Changes: " + summaryText;
  const content = byId("diffContent");
  const lines = [];
  if (typeof diff.prevBytes === "number" && typeof diff.nextBytes === "number") {
    const delta = document.createElement("div");
    delta.className = "diffDelta";
    delta.textContent = fileSize(diff.prevBytes) + " → " + fileSize(diff.nextBytes) +
      " (" + signedFileSize(diff.byteDelta ?? (diff.nextBytes - diff.prevBytes)) + ")";
    lines.push(delta);
  }
  for (const [label, symbol, cls, raw] of [
    ["Added", "+", "diffAdd", diff.added],
    ["Changed", "~", "diffChg", diff.changed],
    ["Removed", "-", "diffRem", diff.removed],
  ]) {
    const items = listOf(raw);
    const count = countOf(raw);
    if (!count) continue;
    const block = document.createElement("div");
    const head = document.createElement("div");
    head.className = "detailSubhead";
    head.textContent = label + " (" + count + ")";
    block.append(head);
    if (items.length) {
      const ul = document.createElement("ul");
      ul.className = "detailList";
      for (const path of items) {
        const li = document.createElement("li");
        const tag = document.createElement("span");
        tag.className = "diffTag " + cls;
        tag.textContent = symbol;
        const code = document.createElement("code");
        code.textContent = String(path);
        li.append(tag, code);
        ul.append(li);
      }
      block.append(ul);
    }
    lines.push(block);
  }
  const unchanged = countOf(diff.unchanged);
  if (unchanged) {
    const note = document.createElement("div");
    note.className = "compatSub";
    note.textContent = unchanged + (unchanged === 1 ? " unchanged file" : " unchanged files");
    lines.push(note);
  }
  if (!lines.length) {
    const empty = document.createElement("div");
    empty.textContent = "No file differences reported.";
    lines.push(empty);
  }
  content.replaceChildren(...lines);

  if (comparing && previous?.previousBuild?.preview !== prevBuild.preview) {
    const prevUrl = desiredPreviewUrl(prevBuild.preview);
    byId("prevLabel").textContent = "Loading Build " + prevBuild.build + (activeRouteNote?.route ? " · " + activeRouteNote.route : "") + "…";
    prevFrame.src = prevUrl;
  }
  if (comparing) {
    updateCompareLabels();
  }
}

byId("compareToggle").onclick = () => setCompare(!comparing);
byId("tabBefore").onclick = () => setComparePane("before");
byId("tabAfter").onclick = () => setComparePane("after");
for (const tab of [byId("tabBefore"), byId("tabAfter")]) {
  tab.addEventListener("keydown", event => {
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
    event.preventDefault();
    const target = tab === byId("tabBefore") ? byId("tabAfter") : byId("tabBefore");
    target.click();
    target.focus();
  });
}
byId("diffSummary").onclick = () => {
  byId("settingsError").hidden = true;
  byId("diffDetails").open = true;
  byId("settings").showModal();
  byId("diffDetails").scrollIntoView({ block: "nearest" });
};

byId("manifest").ontoggle = async () => {
  if (!byId("manifest").open) return;
  const list = byId("files");
  const preview = state.preview;
  list.textContent = "Loading files…";
  try {
    const response = await fetch("/api/files");
    if (!response.ok) throw Error();
    const data = await response.json();
    if (preview !== state.preview) return;
    if (data.preview !== preview) throw Error();
    list.replaceChildren(...data.files.map(file => {
      const row = document.createElement("li");
      const size = document.createElement("span");
      size.textContent = fileSize(file.bytes);
      row.append(file.name, size);
      return row;
    }));
  } catch {
    if (preview === state.preview) list.textContent = "Couldn't load the list. Reopen it to retry.";
  }
};

function appendListSection(container, title, items) {
  const list = listOf(items);
  if (!list.length) return;
  const block = document.createElement("div");
  const head = document.createElement("div");
  head.className = "detailSubhead";
  head.textContent = title + " (" + list.length + ")";
  const ul = document.createElement("ul");
  ul.className = "detailList";
  for (const item of list) {
    const li = document.createElement("li");
    li.textContent = typeof item === "string" ? item
      : item && typeof item === "object" ? formatRef(item) : String(item);
    ul.append(li);
  }
  block.append(head, ul);
  container.append(block);
}

function formatRef(ref) {
  const parts = [];
  if (ref.path) parts.push(ref.path);
  if (ref.file) parts.push(ref.file);
  if (ref.target) parts.push(ref.target);
  if (ref.ref) parts.push(ref.ref);
  if (ref.url) parts.push(ref.url);
  if (ref.message) parts.push(ref.message);
  if (ref.reason) parts.push(ref.reason);
  if (ref.status != null) parts.push(String(ref.status));
  return parts.length ? parts.join(" · ") : JSON.stringify(ref);
}

function renderFailedRequestsBlock(container) {
  const fails = listOf(state?.failedRequests);
  if (!fails.length) return;
  const block = document.createElement("div");
  const head = document.createElement("div");
  head.className = "compatFailsHead";
  const label = document.createElement("span");
  label.className = "detailSubhead";
  label.textContent = "Observed failed requests (" + fails.length + ")";
  const clearBtn = document.createElement("button");
  clearBtn.type = "button";
  clearBtn.id = "clearDiagnostics";
  clearBtn.textContent = "Clear log";
  clearBtn.disabled = busy || !byId("connection").hidden;
  clearBtn.onclick = async () => {
    if (await change("diagnostics/clear", {}, state.revision)) {
      notify("Diagnostics log cleared.");
      if (byId("compatDetails").open) renderCompatBody(lastCompatData);
    }
  };
  head.append(label, clearBtn);
  const ul = document.createElement("ul");
  ul.className = "detailList";
  for (const item of fails) {
    const li = document.createElement("li");
    const code = document.createElement("code");
    const status = item.status != null ? item.status + " " : "";
    const count = item.count > 1 ? " (×" + item.count + ")" : "";
    code.textContent = status + (item.path || "") + count;
    li.append(code);
    ul.append(li);
  }
  block.append(head, ul);
  container.append(block);
}

let lastCompatData = null;

function renderCompatBody(data) {
  const body = byId("compatBody");
  body.replaceChildren();
  if (data) {
    const breakdown = data.breakdown;
    if (breakdown && typeof breakdown === "object") {
      const entries = Object.entries(breakdown).filter(([, value]) => {
        if (typeof value === "number") return value > 0;
        if (value && typeof value === "object") return (value.count || value.files || value.bytes || 0) > 0;
        return false;
      });
      if (entries.length) {
        const block = document.createElement("div");
        const head = document.createElement("div");
        head.className = "detailSubhead";
        head.textContent = "Asset breakdown";
        const grid = document.createElement("div");
        grid.className = "breakdownGrid";
        for (const [key, value] of entries) {
          const cell = document.createElement("div");
          cell.className = "breakdownCell";
          const name = document.createElement("span");
          name.textContent = key;
          const metric = document.createElement("strong");
          if (typeof value === "number") {
            metric.textContent = String(value);
          } else {
            const count = value.count ?? value.files;
            metric.textContent = count != null ? String(count) : fileSize(value.bytes);
            if (typeof value.bytes === "number") cell.title = fileSize(value.bytes);
          }
          cell.append(name, metric);
          grid.append(cell);
        }
        block.append(head, grid);
        body.append(block);
      }
    }
    appendListSection(body, "Missing assets", data.missingAssets);
    appendListSection(body, "Local multi-page links", data.localLinks);
    appendListSection(body, "External hosts", data.externalHosts);
    appendListSection(body, "API references", data.apiRefs);
    appendListSection(body, "Localhost references", data.localhostRefs);
    appendListSection(body, "Source references", data.sourceRefs);
    appendListSection(body, "Dynamic warnings", data.dynamicWarnings);
    appendListSection(body, "Warnings", data.warnings);
  }
  renderFailedRequestsBlock(body);
  if (!body.children.length) {
    const ok = document.createElement("div");
    ok.textContent = "No offline compatibility issues found.";
    body.append(ok);
  }
}

byId("compatDetails").ontoggle = async () => {
  if (!byId("compatDetails").open) return;
  const preview = state.preview;
  if (compatLoadedFor === preview && lastCompatData) {
    renderCompatBody(lastCompatData);
    return;
  }
  byId("compatBody").textContent = "Checking compatibility…";
  try {
    const response = await fetch("/api/compatibility");
    if (!response.ok) throw Error();
    const data = await response.json();
    if (preview !== state.preview) return;
    compatLoadedFor = preview;
    lastCompatData = data;
    renderCompatBody(data);
  } catch {
    if (preview === state.preview) {
      byId("compatBody").textContent = "Couldn't load compatibility details. Reopen to retry.";
    }
  }
};

function renderCompatibilitySummary(project) {
  const compat = project.compatibility;
  const fails = listOf(state?.failedRequests);
  const section = byId("compatSection");
  if (!compat && !fails.length) {
    section.hidden = true;
    return;
  }
  section.hidden = false;
  const badge = byId("compatBadge");
  const status = compat?.status === "unsupported" ? "unsupported"
    : compat?.status === "degraded" ? "degraded"
    : compat?.status === "ready" ? "ready" : "";
  badge.hidden = !status;
  badge.className = "badge" + (status ? " " + status : "");
  badge.textContent = status === "ready" ? "Ready"
    : status === "degraded" ? "Degraded"
    : status === "unsupported" ? "Unsupported" : "";
  const parts = [];
  if (compat) {
    if (compat.missingCount) parts.push(compat.missingCount + " missing");
    if (compat.localLinkCount) parts.push(compat.localLinkCount + (compat.localLinkCount === 1 ? " local link" : " local links"));
    if (compat.externalCount) parts.push(compat.externalCount + " external");
    if (compat.apiCount) parts.push(compat.apiCount + " API");
    if (compat.localhostCount) parts.push(compat.localhostCount + " localhost");
    if (compat.dynamicCount) parts.push(compat.dynamicCount + (compat.dynamicCount === 1 ? " dynamic warning" : " dynamic warnings"));
  }
  if (fails.length) parts.push(fails.length + " failed preview " + (fails.length === 1 ? "request" : "requests"));
  const sub = byId("compatSummaryLine");
  sub.hidden = !parts.length;
  sub.textContent = parts.join(" · ");
  if (byId("compatDetails").open) renderCompatBody(lastCompatData);
}

byId("copyFingerprint").onclick = async () => {
  const hash = state?.project?.fingerprint;
  if (!hash) return;
  try {
    await navigator.clipboard.writeText(hash);
    notify("Fingerprint copied.");
  } catch {
    notify("Copy blocked by browser. Full fingerprint is in the tooltip.");
  }
};

function syncHtmlExportLink() {
  const portable = byId("portableData").checked;
  byId("exportHtml").href = portable ? "/api/export-html?portable=1" : "/api/export-html";
}
byId("portableData").onchange = () => {
  syncHtmlExportLink();
  byId("htmlReportBox").hidden = true;
  byId("htmlReportBox").replaceChildren();
};

byId("previewHtmlReport").onclick = async () => {
  const box = byId("htmlReportBox");
  const version = ++htmlReportVersion;
  const portable = byId("portableData").checked;
  const query = portable ? "?portable=1" : "";
  box.hidden = false;
  box.classList.remove("hasError");
  box.textContent = "Checking offline export…";
  try {
    const response = await fetch("/api/export-html-report" + query);
    const data = await response.json();
    if (version !== htmlReportVersion) return;
    const report = data.report && typeof data.report === "object" ? data.report : data;
    box.replaceChildren();
    if (!response.ok || data.error) {
      box.classList.add("hasError");
      const err = document.createElement("div");
      err.textContent = data.error || "Offline export failed checks.";
      box.append(err);
    }
    const headline = document.createElement("div");
    headline.className = "line";
    const statusText = document.createElement("strong");
    const status = report.status || (data.error ? "unsupported" : "ready");
    statusText.textContent = "Status: " + status;
    const sizeText = document.createElement("span");
    sizeText.textContent = typeof report.outputBytes === "number" ? fileSize(report.outputBytes) : "";
    headline.append(statusText, sizeText);
    box.append(headline);
    const summary = document.createElement("div");
    summary.textContent = countOf(report.embeddedAssets) + " embedded · " +
      countOf(report.unembeddedAssets) + " unembedded · Portable backup: " +
      (report.portableDataIncluded ? "Included" : "Off");
    box.append(summary);
    const note = document.createElement("div");
    note.className = "reportNote";
    note.textContent = status === "ready"
      ? "Static checks passed — test in the offline sandbox or open via file:// before distributing."
      : "Offline limitations detected — test in the offline sandbox or download a hosted ZIP for full routing.";
    box.append(note);
    appendListSection(box, "Unembedded assets", report.unembeddedAssets);
    appendListSection(box, "Local multi-page links", report.localLinks);
    appendListSection(box, "External references", report.externalRefs);
    appendListSection(box, "API references", report.apiRefs);
    appendListSection(box, "Localhost references", report.localhostRefs);
    appendListSection(box, "Dynamic code warnings", report.dynamicWarnings);
    appendListSection(box, "Warnings", report.warnings);
  } catch {
    if (version !== htmlReportVersion) return;
    box.classList.add("hasError");
    box.textContent = "Couldn't check offline export. Try again.";
  }
};

byId("testOfflineBtn").onclick = async () => {
  if (offlineTestBusy || busy || !state) return;
  offlineTestBusy = true;
  byId("settingsError").hidden = true;
  controls();
  try {
    const response = await fetch("/api/offline-test", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-PocketDeploy": "1",
        "X-PocketDeploy-Revision": String(state.revision),
      },
      body: JSON.stringify({ portable: byId("portableData").checked }),
    });
    const data = await response.json().catch(() => ({}));
    if (!response.ok || !data.url) throw Error(data.error || "Could not start the offline sandbox.");
    const status = data.report?.status || "ready";
    byId("offlineSandboxLead").textContent = "Static status: " + status +
      ". Rendered from an isolated loopback origin with external network requests blocked (connect-src 'none'). Open the downloaded HTML via file:// for a final offline check.";
    byId("offlineSandboxFrame").src = data.url;
    byId("offlineSandboxLink").href = data.url;
    byId("offlineSandboxDialog").showModal();
  } catch (error) {
    const message = error instanceof TypeError ? "Check that PocketDeploy is running and try again." : error.message;
    byId("settingsError").textContent = message;
    byId("settingsError").hidden = false;
  } finally {
    offlineTestBusy = false;
    controls();
  }
};

byId("offlineSandboxDialog").addEventListener("close", () => {
  byId("offlineSandboxFrame").removeAttribute("src");
});

byId("exportHtml").onclick = async event => {
  const compatStatus = state?.project?.compatibility?.status;
  if (compatStatus !== "degraded" && compatStatus !== "unsupported") return;
  event.preventDefault();
  const href = byId("exportHtml").href;
  const projectName = state?.project?.name || "site";
  const choice = await confirmAction(
    "Site has offline limitations (" + compatStatus + ")",
    "This site contains multi-page links, external hosts, or backend endpoints that may fail offline. A hosted ZIP keeps routing and assets intact.",
    "Download HTML anyway",
    "Download hosted ZIP",
  );
  if (choice === "update") {
    await downloadFromApi("/api/export", projectName + ".zip");
  } else if (choice === "ok") {
    await downloadFromApi(href, projectName + "-offline.html");
  }
};

function renderProject(project) {
  byId("name").textContent = project.name;
  byId("projectName").textContent = project.name;
  document.title = project.name + " · PocketDeploy";
  byId("sample").hidden = !project.sample;
  byId("build").hidden = project.build === 1;
  byId("build").textContent = "Build " + project.build;
  byId("useSample").hidden = project.sample;
  const fp = project.fingerprint || "";
  byId("fingerprintRow").hidden = !fp;
  byId("fingerprint").textContent = shortHash(fp);
  byId("fingerprint").title = fp;
  byId("spa").checked = project.spa;
  byId("routingHint").textContent = project.spa
    ? "This setting is for previews. On your host, rewrite app routes like /about to /index.html so refresh works."
    : "Use this for apps with routes like /about that all open the same index.html.";
  byId("metadata").textContent = project.files + (project.files === 1 ? " file, " : " files, ") + fileSize(project.bytes);
  const warnings = project.warnings || [];
  byId("review").hidden = byId("warnings").hidden = !warnings.length;
  byId("warnings").replaceChildren(...warnings.map(warning => {
    const item = document.createElement("li");
    item.textContent = warning;
    return item;
  }));
  renderCompatibilitySummary(project);
}

function renderNetwork(networks) {
  const selected = network.value;
  network.replaceChildren(...networks.map(n => {
    const option = new Option(n.name + " · " + n.ip, n.ip);
    option.dataset.label = networks.filter(other => other.name === n.name).length > 1 ? option.text : n.name;
    return option;
  }));
  if (networks.some(n => n.ip === selected)) network.value = selected;
  const offline = networks.length === 0;
  byId("networkRow").hidden = byId("start").hidden = byId("linkHint").hidden = offline;
  byId("noNetwork").hidden = !offline;
  byId("introTitle").textContent = offline ? "Review on this computer" : "Try it on your phone";
  byId("introHint").textContent = offline
    ? "Open a second tab to try the site and send feedback. No Wi-Fi needed."
    : "Connect both devices to the same Wi-Fi, then start sharing to get a QR code.";
  byId("solo").className = offline ? "primary" : "textButton";
  byId("networkArrow").hidden = networks.length < 2;
  network.onchange();
}
network.onchange = () => {
  const selected = network.selectedOptions[0];
  byId("networkDisplay").textContent = selected?.dataset.label || "";
  byId("networkRow").title = selected?.text || "";
};

function renderShare(sharing) {
  const solo = !!sharing?.localOnly;
  const live = !!sharing && !solo;
  byId("intro").hidden = !!sharing;
  byId("live").hidden = byId("keepOpen").hidden = !live;
  byId("soloPanel").hidden = !solo;
  byId("end").hidden = !sharing;
  byId("end").querySelector("span").textContent = solo ? "End local review" : "Stop sharing";
  if (solo) byId("reviewer").href = sharing.url;
  else byId("reviewer").removeAttribute("href");
  if (byId("zoom").open) byId("zoom").close();
  byId("url").value = live ? sharing.url : "";
  if (live) {
    byId("qr").src = "/api/qr.png?rev=" + state.revision;
  } else {
    byId("qr").removeAttribute("src");
  }
}

function renderPacketBanner() {
  const info = state.packetInfo;
  const banner = byId("packetBanner");
  if (!info) {
    banner.hidden = true;
    return;
  }
  banner.hidden = false;
  const warnTone = !info.matched || !!info.originDiffers;
  banner.classList.toggle("mismatch", warnTone);
  banner.querySelector("use").setAttribute("href", warnTone ? "#alert" : "#check-circle");
  const originHash = info.fingerprint ? " (" + shortHash(info.fingerprint) + ")" : "";
  const saved = info.target ? "Packet saved for Build " + info.target.build + " (" + shortHash(info.target.fingerprint) + ")" : "Packet";
  if (!info.matched) {
    banner.querySelector("span").textContent = saved + " · Originally reviewed on Build " + info.build + originHash + " · Check against current build " + (state.project?.build ?? "");
  } else if (info.originDiffers) {
    banner.querySelector("span").textContent = saved + " matches · Originally reviewed on Build " + info.build + originHash + " · Verify fixes manually";
  } else {
    banner.querySelector("span").textContent = "Restored packet · Build " + info.build + " matches this site · Verify fixes manually";
  }
  const tip = [];
  if (info.fingerprint) tip.push("Reviewed origin: " + shortHash(info.fingerprint));
  if (state.project?.fingerprint) tip.push("Current: " + shortHash(state.project.fingerprint));
  if (Array.isArray(info.sources) && info.sources.length > 1) tip.push(info.sources.length + " note origins");
  if (info.savedAt) {
    const dt = new Date(info.savedAt);
    if (!Number.isNaN(dt.getTime())) tip.push("Saved " + dt.toLocaleString());
  }
  banner.title = tip.join(" · ");
}

function noteMetaKey(note) {
  return JSON.stringify([
    note.category || "",
    note.route || "",
    note.steps || "",
    note.diagnostics || null,
  ]);
}

function syncNoteExtras(row, note) {
  row._note = note;
  const key = noteMetaKey(note);
  if (row.dataset.meta === key) return;
  row.dataset.meta = key;
  const extras = row.querySelector(".noteExtras");
  extras.replaceChildren();

  const cat = typeof note.category === "string" ? note.category.toLowerCase() : "";
  const route = typeof note.route === "string" ? note.route.trim() : "";
  const safeRoute = route ? resolvePreviewRoute(route, state?.preview) : null;
  if (categoryLabels[cat] || route) {
    const ctx = document.createElement("div");
    ctx.className = "noteContext";
    if (categoryLabels[cat]) {
      const tag = document.createElement("span");
      tag.className = "noteTag cat-" + cat;
      tag.textContent = categoryLabels[cat];
      ctx.append(tag);
    }
    if (route) {
      const routeEl = document.createElement("code");
      routeEl.className = "noteRoute";
      routeEl.dir = "ltr";
      routeEl.textContent = route;
      ctx.append(routeEl);
    }
    if (safeRoute) {
      const recheckBtn = document.createElement("button");
      recheckBtn.type = "button";
      recheckBtn.className = "textButton recheckNoteBtn";
      recheckBtn.textContent = "Recheck this page";
      recheckBtn.onclick = () => recheckNoteRoute(row._note || note);
      ctx.append(recheckBtn);
    }
    extras.append(ctx);
  }

  const steps = typeof note.steps === "string" ? note.steps.trim() : "";
  if (steps) {
    const box = document.createElement("div");
    box.className = "noteSteps";
    const label = document.createElement("span");
    label.className = "stepsLabel";
    label.textContent = "Steps";
    const text = document.createElement("div");
    text.className = "stepsText";
    text.dir = "auto";
    text.textContent = steps;
    box.append(label, text);
    extras.append(box);
  }

  const diag = note.diagnostics;
  const failed = listOf(diag?.failedRequests);
  const hasLoad = typeof diag?.loadTimeMs === "number" && Number.isFinite(diag.loadTimeMs);
  const hasDpr = typeof diag?.pixelRatio === "number" && Number.isFinite(diag.pixelRatio);
  if (hasLoad || hasDpr || failed.length) {
    const details = document.createElement("details");
    details.className = "noteDiag";
    const summary = document.createElement("summary");
    summary.textContent = failed.length
      ? "Diagnostics (" + failed.length + " failed)"
      : "Diagnostics";
    const body = document.createElement("div");
    body.className = "diagBody";
    if (hasLoad || hasDpr) {
      const metrics = document.createElement("div");
      metrics.className = "diagLine";
      if (hasLoad) {
        const load = document.createElement("span");
        load.textContent = "Load: " + Math.round(diag.loadTimeMs) + " ms";
        metrics.append(load);
      }
      if (hasDpr) {
        const dpr = document.createElement("span");
        dpr.textContent = "DPR: " + diag.pixelRatio + "×";
        metrics.append(dpr);
      }
      body.append(metrics);
    }
    if (failed.length) {
      const ul = document.createElement("ul");
      ul.className = "diagFails";
      for (const req of failed) {
        const li = document.createElement("li");
        const status = req.status != null ? req.status + " " : "";
        const count = req.count > 1 ? " (×" + req.count + ")" : "";
        li.textContent = status + (req.path || "") + count;
        ul.append(li);
      }
      body.append(ul);
    }
    details.append(summary, body);
    extras.append(details);
  }
}

function noteRow(note, scopeKey) {
  const row = document.createElement("li");
  row._note = note;
  row.dataset.note = note.id;
  row.dataset.noteKey = scopeKey + ":" + note.id;
  const text = document.createElement("p");
  text.textContent = note.message;
  text.dir = "auto";
  text.id = "note-" + scopeKey.replace(/[^a-zA-Z0-9_-]/g, "_") + "-" + note.id;
  const extras = document.createElement("div");
  extras.className = "noteExtras";
  const details = document.createElement("div");
  details.className = "line";
  const size = document.createElement("button");
  size.className = "textButton";
  size.textContent = note.width + " × " + note.height;
  size.title = "Preview at this screen size";
  size.setAttribute("aria-label", "Preview at " + size.textContent);
  if (note.spot) {
    size.title = "Show the marked spot at this size";
    size.setAttribute("aria-label", "Show marked spot at " + size.textContent);
    size.setAttribute("aria-pressed", "false");
    size.dataset.id = note.id;
    size.prepend(byId("unpin").querySelector("svg").cloneNode(true));
  }
  size.onclick = () => {
    const cur = row._note || note;
    if (cur.id === marked?.id) return showMark();
    resize(cur.width, cur.height, cur);
    document.querySelector(".canvas").scrollIntoView({ block: "nearest" });
  };
  const time = document.createElement("time");
  time.dateTime = note.created;
  const date = new Date(note.created);
  time.textContent = date.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });
  time.title = date.toLocaleString();
  const status = document.createElement("div");
  status.className = "noteStatus";
  const origin = document.createElement("span");
  const toggle = document.createElement("button");
  toggle.className = "textButton resolveNote";
  toggle.setAttribute("aria-describedby", text.id);
  toggle.onclick = async () => {
    const cur = row._note || note;
    const resolved = !row.classList.contains("resolved");
    if (await change("resolve", { id: cur.id, resolved }, state.revision) && row.hidden) {
      byId("filterNotes").focus();
    }
  };
  status.append(origin, toggle);
  details.append(note.device, size, time);
  row.append(text, extras, details, status);
  return row;
}

let openOnly = false;
byId("filterNotes").onclick = () => {
  openOnly = !openOnly;
  renderNotes(state.notes);
};

function renderNotes(previous) {
  const notes = state.notes;
  const scopeKey = String(state.activeProjectId || "default") + ":" + String(state.inboxGen ?? 0);
  const scopeChanged = lastRenderedNoteScope !== "" && lastRenderedNoteScope !== scopeKey;
  lastRenderedNoteScope = scopeKey;
  const done = notes.filter(note => note.resolved).length;
  const open = notes.length - done;
  if (!done) openOnly = false;
  const summary = done + " of " + notes.length + " resolved";
  byId("progress").hidden = byId("exportReview").hidden = !notes.length;
  byId("summary").textContent = summary;
  byId("completed").max = notes.length || 1;
  byId("completed").value = done;
  byId("filterNotes").hidden = !done;
  byId("filterNotes").textContent = openOnly ? "Show all" : "Hide resolved";
  byId("caughtUp").hidden = !openOnly || !!open;
  byId("exportReview").textContent = open
    ? open + (open === 1 ? " note is" : " notes are") + " still open. You can export now or check the fixes first."
    : "All feedback resolved. Notes stay out of the ZIP.";
  byId("count").textContent = notes.length;
  byId("count").classList.toggle("active", !!notes.length);
  byId("noNotes").hidden = !!notes.length;
  document.querySelector(".noteActions").hidden = !notes.length;
  byId("sharing").classList.toggle("hasNotes", !!notes.length);
  const list = byId("notes");
  if (list.dataset.scope !== scopeKey) {
    list.dataset.scope = scopeKey;
    list.replaceChildren();
    showMark();
  }
  if (marked && !notes.some(note => note.id === marked.id)) showMark();
  // Reuse rows keyed by workspace project and inbox generation to isolate notes cleanly across switches.
  const rows = new Map([...list.children].map(row => [row.dataset.noteKey || "", row]));
  const added = [];
  for (const note of notes) {
    const key = scopeKey + ":" + note.id;
    let row = rows.get(key);
    if (!row) {
      row = noteRow(note, scopeKey);
      added.push(row);
    } else {
      rows.delete(key);
    }
    syncNoteExtras(row, note);
    row.hidden = openOnly && note.resolved;
    row.classList.toggle("resolved", note.resolved);
    row.querySelector(".noteStatus span").textContent =
      (note.resolved ? "Resolved" : "Open") + " · Build " + note.build;
    row.querySelector(".resolveNote").textContent = note.resolved ? "Reopen" : "Resolve";
    if (row.hidden && marked?.id === note.id) showMark();
  }
  for (const obsolete of rows.values()) obsolete.remove();
  list.prepend(...added);
  const suppress = suppressNextNoteToast;
  suppressNextNoteToast = false;
  if (previous && added.length && !suppress && !scopeChanged) notify("New feedback from " + notes[0].device);
}

function safeExternalUrl(raw) {
  if (typeof raw !== "string" || !raw.trim()) return "";
  try {
    const parsed = new URL(raw.trim());
    return parsed.protocol === "https:" || parsed.protocol === "http:" ? parsed.href : "";
  } catch {
    return "";
  }
}

function normalizeRuntimeState(raw) {
  const s = typeof raw === "string" ? raw.trim().toLowerCase() : "";
  return s || "stopped";
}

function runtimeStateText(raw) {
  const s = normalizeRuntimeState(raw);
  const labels = {
    stopped: "Stopped",
    starting: "Starting",
    running: "Running",
    healthy: "Healthy",
    crashed: "Crashed",
    failed: "Failed",
    error: "Error",
  };
  return labels[s] || (s.charAt(0).toUpperCase() + s.slice(1));
}

function isRuntimeActive(raw) {
  const s = normalizeRuntimeState(raw);
  return s === "starting" || s === "running" || s === "healthy";
}

function formatShortChecksum(raw) {
  if (typeof raw !== "string" || !raw) return "";
  const clean = raw.startsWith("sha256:") ? raw.slice(7) : raw;
  return clean.length > 12 ? clean.slice(0, 12) + "…" : clean;
}

function makeBadge(text, cls = "") {
  const el = document.createElement("span");
  el.className = "badge" + (cls ? " " + cls : "");
  el.textContent = text;
  return el;
}

function addMetaRow(dl, label, content) {
  const dt = document.createElement("dt");
  dt.textContent = label;
  const dd = document.createElement("dd");
  if (content instanceof Node) dd.append(content);
  else dd.textContent = String(content);
  dl.append(dt, dd);
}

function renderWorkspaceButton() {
  const items = listOf(state?.workspace);
  const btn = byId("workspaceBtn");
  if (items.length <= 1) {
    btn.hidden = true;
    return;
  }
  const activeIdx = Math.max(0, items.findIndex(item => item.active || item.id === state.activeProjectId));
  const label = (activeIdx + 1) + " / " + items.length;
  byId("workspaceCount").textContent = label;
  btn.setAttribute("aria-label", "Workspace " + label + ". Switch project");
  btn.hidden = false;
}

function createWorkspaceRow(projectId) {
  const li = document.createElement("li");
  li.dataset.projectId = projectId;
  const top = document.createElement("div");
  top.className = "workspaceTop";
  const name = document.createElement("span");
  name.className = "workspaceName";
  const badges = document.createElement("div");
  badges.className = "workspaceBadges";
  top.append(name, badges);

  const meta = document.createElement("div");
  meta.className = "workspaceMeta";

  const actions = document.createElement("div");
  actions.className = "workspaceItemActions";
  const switchBtn = document.createElement("button");
  switchBtn.type = "button";
  switchBtn.className = "outline workspaceSwitch";
  switchBtn.dataset.action = "switch";
  switchBtn.onclick = async () => {
    const item = li._item;
    if (!item) return;
    if (await change("workspace/select", { id: item.id })) {
      byId("workspaceDialog").close();
      notify("Switched to " + (item.name || "project") + ".");
    }
  };

  const removeBtn = document.createElement("button");
  removeBtn.type = "button";
  removeBtn.className = "outline workspaceRemove";
  removeBtn.dataset.action = "remove";
  removeBtn.textContent = "Remove";
  removeBtn.onclick = async () => {
    const item = li._item;
    const rev = state?.revision;
    if (!item) return;
    const totalNotes = typeof item.totalNotes === "number" ? item.totalNotes : 0;
    const rtActive = isRuntimeActive(item.runtimeState);
    if (totalNotes > 0 || rtActive) {
      const impact = [
        totalNotes > 0 && ("remove " + totalNotes + (totalNotes === 1 ? " note" : " notes")),
        rtActive && "stop its running backend",
      ].filter(Boolean).join(" and ");
      const choice = await confirmAction("Remove " + (item.name || "project") + "?",
        "Removing this project from the workspace will " + impact + ".",
        "Remove");
      if (choice !== "ok") return;
    }
    if (await change("workspace/remove", { id: item.id }, rev)) {
      notify("Removed " + (item.name || "project") + " from workspace.");
    }
  };
  actions.append(switchBtn, removeBtn);
  li.append(top, meta, actions);
  return li;
}

function updateWorkspaceRow(li, item, onlyOne) {
  li._item = item;
  const isActive = !!(item.active || item.id === state.activeProjectId);
  li.className = "workspaceItem" + (isActive ? " active" : "");
  li.querySelector(".workspaceName").textContent = item.name || item.id || "Untitled";

  const badges = li.querySelector(".workspaceBadges");
  const nextBadges = [];
  if (isActive) nextBadges.push(makeBadge("Active", "ready"));
  if (item.sample) nextBadges.push(makeBadge("Sample"));
  if (item.build > 1) nextBadges.push(makeBadge("Build " + item.build));
  const compat = item.compatibilityStatus;
  if (compat === "ready" || compat === "degraded" || compat === "unsupported") {
    nextBadges.push(makeBadge(compat === "ready" ? "Ready" : compat === "degraded" ? "Degraded" : "Unsupported", compat));
  }
  if (item.hasManifest || item.runtimeState) {
    const rtState = normalizeRuntimeState(item.runtimeState);
    nextBadges.push(makeBadge("Backend: " + runtimeStateText(rtState), rtState));
  }
  badges.replaceChildren(...nextBadges);

  const files = typeof item.files === "number" ? item.files : 0;
  const openNotes = typeof item.openNotes === "number" ? item.openNotes : 0;
  const totalNotes = typeof item.totalNotes === "number" ? item.totalNotes : 0;
  const parts = [files + (files === 1 ? " file" : " files")];
  if (totalNotes > 0) parts.push(openNotes + " open / " + totalNotes + (totalNotes === 1 ? " note" : " notes"));
  else parts.push("No notes");
  li.querySelector(".workspaceMeta").textContent = parts.join(" · ");

  const switchBtn = li.querySelector(".workspaceSwitch");
  const nextSwitchLabel = isActive ? "Current" : "Switch";
  if (switchBtn.textContent !== nextSwitchLabel) switchBtn.textContent = nextSwitchLabel;
  switchBtn.dataset.locked = isActive ? "1" : "0";
  switchBtn.disabled = busy || isActive;

  const removeBtn = li.querySelector(".workspaceRemove");
  removeBtn.dataset.locked = onlyOne ? "1" : "0";
  removeBtn.disabled = busy || onlyOne;
}

function renderWorkspaceDialog() {
  const list = byId("workspaceList");
  const items = listOf(state?.workspace);
  if (!items.length) {
    const empty = document.createElement("li");
    empty.className = "workspaceMeta";
    empty.textContent = "No projects open in this workspace.";
    list.replaceChildren(empty);
    return;
  }
  const existing = new Map();
  const currentIds = [];
  for (const el of list.children) {
    if (el.dataset.projectId) {
      existing.set(el.dataset.projectId, el);
      currentIds.push(el.dataset.projectId);
    }
  }
  const onlyOne = items.length <= 1;
  const sameOrder = currentIds.length === items.length && items.every((item, idx) => currentIds[idx] === item.id);
  if (sameOrder) {
    for (const item of items) updateWorkspaceRow(existing.get(item.id), item, onlyOne);
    return;
  }
  const activeEl = document.activeElement;
  const focusedLi = activeEl && list.contains(activeEl) ? activeEl.closest("li[data-project-id]") : null;
  const focusedId = focusedLi?.dataset?.projectId || "";
  const focusedAction = focusedLi ? activeEl?.dataset?.action || "" : "";
  const focusedIdx = focusedLi ? currentIds.indexOf(focusedId) : -1;

  const rows = items.map(item => {
    const row = existing.get(item.id) || createWorkspaceRow(item.id);
    updateWorkspaceRow(row, item, onlyOne);
    return row;
  });
  list.replaceChildren(...rows);

  if (focusedLi && !list.contains(document.activeElement)) {
    const targetRow = rows.find(r => r.dataset.projectId === focusedId)
      || rows[Math.min(Math.max(0, focusedIdx), rows.length - 1)];
    const candidate = (focusedAction && targetRow?.querySelector(`[data-action="${focusedAction}"]`))
      || targetRow?.querySelector("button:enabled");
    if (candidate && !candidate.disabled) candidate.focus();
    else byId("workspaceAddFolder").focus();
  }
}

function renderRuntimeButton() {
  const rt = state?.runtime;
  const btn = byId("runtimeBtn");
  const shareNote = byId("runtimeShareNote");
  if (!rt) {
    btn.hidden = true;
    shareNote.hidden = true;
    return;
  }
  const rtState = normalizeRuntimeState(rt.status?.state);
  const label = runtimeStateText(rtState);
  btn.dataset.state = rtState;
  byId("runtimeStateLabel").textContent = label;
  btn.setAttribute("aria-label", "Backend: " + label);
  btn.hidden = false;
  shareNote.hidden = false;
}

function clearRuntimeEnvInputs() {
  for (const input of byId("runtimeEnvInputs").querySelectorAll("input[data-env-key]")) {
    input.value = "";
  }
}

function stopRuntimeLogPolling() {
  if (runtimeLogTimer != null) {
    clearInterval(runtimeLogTimer);
    runtimeLogTimer = null;
  }
}

function startRuntimeLogPolling() {
  stopRuntimeLogPolling();
  fetchRuntimeLogs();
  runtimeLogTimer = setInterval(() => {
    if (!byId("runtimeDialog").open || !state?.runtime) {
      stopRuntimeLogPolling();
      return;
    }
    fetchRuntimeLogs();
  }, 2000);
}

function formatLogTime(raw) {
  if (!raw) return "";
  const dt = new Date(raw);
  if (Number.isNaN(dt.getTime())) return String(raw);
  return dt.toLocaleTimeString([], { hour12: false, hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

async function fetchRuntimeLogs() {
  if (runtimeLogsFetching || !state?.runtime || !byId("runtimeDialog").open) return;
  runtimeLogsFetching = true;
  try {
    const response = await fetch("/api/runtime/logs", { cache: "no-store" });
    if (!response.ok) return;
    const data = await response.json();
    const el = byId("runtimeLogs");
    const wasNearBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 28;
    const logs = listOf(data?.logs);
    if (!logs.length) {
      const empty = document.createElement("span");
      empty.className = "logEmpty";
      empty.textContent = "No backend logs yet.";
      el.replaceChildren(empty);
      return;
    }
    const nodes = logs.map(entry => {
      const line = document.createElement("span");
      const stream = String(entry?.stream || "").toLowerCase();
      line.className = "logRow" + (stream === "stderr" ? " logStderr" : "");
      const ts = formatLogTime(entry?.time);
      if (ts) {
        const timeEl = document.createElement("span");
        timeEl.className = "logTime";
        timeEl.textContent = ts;
        line.append(timeEl);
      }
      const prefix = stream === "stderr" ? "[stderr] " : "";
      line.append(prefix + String(entry?.line ?? ""));
      return line;
    });
    el.replaceChildren(...nodes);
    if (wasNearBottom) el.scrollTop = el.scrollHeight;
  } catch {
    // Keep existing logs visible on transient fetch failures.
  } finally {
    runtimeLogsFetching = false;
  }
}

function renderMigrationsInto(listEl, blockEl, migrations) {
  const raw = listOf(migrations);
  if (!raw.length) {
    blockEl.hidden = true;
    listEl.replaceChildren();
    return;
  }
  const items = raw.map(entry => {
    if (typeof entry === "string") return { file: entry, hash: "", applied: null };
    return {
      file: String(entry?.file || entry?.path || entry?.name || "migration.sql"),
      hash: String(entry?.sha256 || entry?.checksum || entry?.hash || ""),
      applied: typeof entry?.applied === "boolean" ? entry.applied : null,
    };
  }).sort((a, b) => a.file.localeCompare(b.file));
  const nodes = items.map(item => {
    const li = document.createElement("li");
    const nameWrap = document.createElement("span");
    const code = document.createElement("code");
    code.textContent = item.file;
    nameWrap.append(code);
    if (item.applied === true) {
      nameWrap.append(" ");
      nameWrap.append(makeBadge("Applied", "ready"));
    }
    const right = document.createElement("span");
    right.className = "migrationHash";
    if (item.hash) {
      right.textContent = formatShortChecksum(item.hash);
      right.title = item.hash;
    }
    li.append(nameWrap, right);
    return li;
  });
  listEl.replaceChildren(...nodes);
  blockEl.hidden = false;
}

function renderCommandArgv(argv) {
  const list = listOf(argv);
  if (!list.length) return "None configured";
  const wrap = document.createElement("div");
  wrap.className = "cmdArgList";
  for (const arg of list) {
    const chip = document.createElement("code");
    chip.className = "cmdArg";
    chip.textContent = String(arg);
    wrap.append(chip);
  }
  return wrap;
}

function renderIssueText(item) {
  if (typeof item === "string") return item;
  if (item && typeof item === "object") {
    const parts = [];
    if (item.severity || item.level) parts.push(String(item.severity || item.level).toUpperCase());
    if (item.field) parts.push(String(item.field));
    if (item.message) parts.push(String(item.message));
    else if (item.reason) parts.push(String(item.reason));
    return parts.length ? parts.join(": ") : JSON.stringify(item);
  }
  return String(item);
}

function googleCheckBadge(status) {
  const s = String(status || "").toLowerCase();
  const cls = s === "ready" ? "ready" : s === "error" ? "unsupported" : "degraded";
  const label = s === "ready" ? "Ready" : s === "error" ? "Error" : s === "warning" ? "Warning" : s;
  return makeBadge(label, cls);
}

function renderGoogleProfile(profile) {
  const block = byId("runtimeGoogleBlock");
  if (!profile || typeof profile !== "object" || profile.enabled === false) {
    block.hidden = true;
    block.replaceChildren();
    return;
  }
  const nodes = [];
  const head = document.createElement("div");
  head.className = "line";
  const title = document.createElement("span");
  title.className = "detailSubhead";
  title.textContent = "Google Auth & Cloud profile";
  head.append(title, makeBadge(profile.configured ? "Configured" : "Unconfigured", profile.configured ? "ready" : "degraded"));
  nodes.push(head);

  const checks = listOf(profile.checks).filter(c => c && c.status !== "not-configured");
  if (checks.length) {
    const ul = document.createElement("ul");
    ul.className = "googleCheckList";
    for (const check of checks) {
      const li = document.createElement("li");
      li.className = "googleCheckItem";
      li.append(googleCheckBadge(check.status));
      if (check.layer) {
        const layer = document.createElement("strong");
        layer.textContent = String(check.layer) + ":";
        li.append(layer);
      }
      const msg = document.createElement("span");
      msg.textContent = String(check.message || "");
      li.append(msg);
      const safeUrl = safeExternalUrl(check.providerUrl);
      if (safeUrl) {
        const link = document.createElement("a");
        link.className = "googleConsoleLink";
        link.href = safeUrl;
        link.target = "_blank";
        link.rel = "noopener noreferrer";
        link.textContent = "Open console →";
        li.append(link);
      }
      ul.append(li);
    }
    nodes.push(ul);
  }

  const missingKeys = listOf(profile.missingEnvKeys).filter(k => typeof k === "string" && k);
  if (missingKeys.length) {
    const missingRow = document.createElement("div");
    missingRow.className = "googleMissingRow";
    const label = document.createElement("span");
    label.textContent = "Missing env vars:";
    missingRow.append(label);
    for (const key of missingKeys) {
      const code = document.createElement("code");
      code.textContent = key;
      missingRow.append(code);
    }
    nodes.push(missingRow);
  }

  if (profile.lanCallbackWarning) {
    const lanWarn = document.createElement("div");
    lanWarn.className = "reportNote";
    lanWarn.textContent = "LAN callback notice: phone previews use a private LAN IP, which OAuth providers typically reject unless explicitly added or tested on localhost.";
    nodes.push(lanWarn);
  }

  if (!checks.length && !missingKeys.length && !profile.lanCallbackWarning && profile.configured) {
    block.hidden = true;
    block.replaceChildren();
    return;
  }
  block.replaceChildren(...nodes);
  block.hidden = false;
}

function renderHostEnvKeys(requiredKeys, backendKeys, missingKeys, envKeysSet) {
  const block = byId("runtimeHostEnvBlock");
  const list = byId("runtimeHostEnvList");
  const backendSet = new Set(listOf(backendKeys));
  const missingSet = new Set(listOf(missingKeys));
  const setLookup = new Set(listOf(envKeysSet));
  const hostKeys = listOf(requiredKeys).filter(k => typeof k === "string" && k && !backendSet.has(k));
  if (!hostKeys.length) {
    block.hidden = true;
    list.replaceChildren();
    return;
  }
  const items = hostKeys.map(key => {
    const li = document.createElement("li");
    const code = document.createElement("code");
    code.textContent = key;
    const isSet = setLookup.has(key) || !missingSet.has(key);
    li.append(code, makeBadge(isSet ? "Set in host env" : "Not set", isSet ? "ready" : "degraded"));
    return li;
  });
  list.replaceChildren(...items);
  block.hidden = false;
}

function syncRuntimeEnvInputs(requiredKeys, envKeysSet) {
  const keys = listOf(requiredKeys).filter(k => typeof k === "string" && k);
  const setLookup = new Set(listOf(envKeysSet));
  const block = byId("runtimeEnvBlock");
  const container = byId("runtimeEnvInputs");
  if (!keys.length) {
    block.hidden = true;
    container.replaceChildren();
    runtimeEnvKeySig = "";
    return;
  }
  block.hidden = false;
  const nextProjectKey = String(state?.activeProjectId || state?.project?.name || "");
  const nextSig = nextProjectKey + "|" + JSON.stringify(keys);
  if (runtimeEnvKeySig === nextSig && runtimeProjectKey === nextProjectKey) {
    // Update "Already set" pills in place without clearing focused password inputs.
    for (const field of container.querySelectorAll(".envField")) {
      const key = field.dataset.envKey;
      const existingPill = field.querySelector(".envSetPill");
      const isSet = setLookup.has(key);
      if (isSet && !existingPill) {
        const pill = makeBadge("Already set", "ready");
        pill.classList.add("envSetPill");
        field.querySelector(".envFieldLabel").append(pill);
      } else if (!isSet && existingPill) {
        existingPill.remove();
      }
    }
    return;
  }
  runtimeEnvKeySig = nextSig;
  runtimeProjectKey = nextProjectKey;
  const fields = keys.map(key => {
    const field = document.createElement("div");
    field.className = "envField";
    field.dataset.envKey = key;
    const label = document.createElement("label");
    label.className = "envFieldLabel";
    const id = "env-input-" + key.replace(/[^a-zA-Z0-9_-]/g, "_");
    label.htmlFor = id;
    const code = document.createElement("code");
    code.textContent = key;
    label.append(code);
    if (setLookup.has(key)) {
      const pill = makeBadge("Already set", "ready");
      pill.classList.add("envSetPill");
      label.append(pill);
    }
    const input = document.createElement("input");
    input.id = id;
    input.type = "password";
    input.autocomplete = "new-password";
    input.spellcheck = false;
    input.dataset.envKey = key;
    input.placeholder = setLookup.has(key) ? "Leave blank to keep existing value" : "Enter value";
    field.append(label, input);
    return field;
  });
  container.replaceChildren(...fields);
}

function renderRuntimeDialog() {
  const rt = state?.runtime;
  if (!rt) {
    if (byId("runtimeDialog").open) byId("runtimeDialog").close();
    return;
  }
  const status = rt.status || {};
  const validation = rt.validation || {};
  const rtState = normalizeRuntimeState(status.state);
  const active = isRuntimeActive(rtState);
  const crashed = rtState === "crashed" || rtState === "failed" || rtState === "error";

  const badge = byId("runtimeDialogBadge");
  badge.className = "badge " + rtState;
  badge.textContent = runtimeStateText(rtState);

  const manifestBar = byId("runtimeManifestBar");
  const chips = [];
  if (rt.manifestName) {
    const m = document.createElement("code");
    m.className = "cmdArg";
    m.textContent = rt.manifestName;
    chips.push(m);
  }
  if (validation.schema) chips.push(makeBadge(String(validation.schema)));
  if (validation.deployTarget) chips.push(makeBadge("Target: " + validation.deployTarget));
  if (validation.authProvider) chips.push(makeBadge("Auth: " + validation.authProvider));
  manifestBar.hidden = !chips.length;
  manifestBar.replaceChildren(...chips);

  byId("runtimeApproval").hidden = active;
  byId("runtimeLive").hidden = !active;
  byId("runtimeLogsSection").hidden = !(active || crashed);

  const dbPath = status.dbPath || "";
  const dbCell = (() => {
    const wrap = document.createElement("span");
    const parts = [];
    if (validation.databaseType) parts.push(String(validation.databaseType));
    if (dbPath) {
      if (parts.length) wrap.append(parts.join(" · ") + " · ");
      const code = document.createElement("code");
      code.textContent = dbPath;
      wrap.append(code);
    } else if (parts.length) {
      wrap.append(parts.join(" · "));
    } else {
      wrap.append("Not configured");
    }
    if (typeof status.dbExists === "boolean") {
      wrap.append(" ");
      wrap.append(makeBadge(status.dbExists ? "Exists · preserved" : "Will initialize", status.dbExists ? "ready" : ""));
    }
    return wrap;
  })();

  const migrationsData = listOf(validation.migrations).length ? validation.migrations : status.migrations;

  if (!active) {
    byId("runtimeApprovalHeading").textContent = crashed
      ? "Backend stopped unexpectedly"
      : (rt.hasBackend ? "Review before starting" : "No runnable backend configured");
    const crashBox = byId("runtimeCrashBox");
    if (crashed && (status.lastError || status.exitCode != null)) {
      const bits = [];
      if (status.exitCode != null) bits.push("Exit code " + status.exitCode);
      if (status.lastError) bits.push(String(status.lastError));
      crashBox.textContent = bits.join(" · ");
      crashBox.hidden = false;
    } else {
      crashBox.hidden = true;
    }

    const dl = byId("runtimeApprovalMeta");
    dl.replaceChildren();
    addMetaRow(dl, "Command", renderCommandArgv(rt.command));
    if (rt.projectDir) {
      const dir = document.createElement("code");
      dir.textContent = rt.projectDir;
      addMetaRow(dl, "Working dir", dir);
    }
    if (validation.runtime) {
      let rtLabel;
      let rtCls;
      if (typeof validation.runtime === "object") {
        const r = validation.runtime;
        const name = r.runtime || r.executable || "backend";
        const detail = r.available === false ? "unavailable" : (r.version || "available");
        rtLabel = name + " · " + detail;
        rtCls = r.available === false || validation.valid === false ? "unsupported" : "ready";
      } else {
        rtLabel = String(validation.runtime) + (validation.valid === false ? " · Check issues" : " · Checked");
        rtCls = validation.valid === false ? "unsupported" : "ready";
      }
      addMetaRow(dl, "Runtime", makeBadge(rtLabel, rtCls));
    }
    if (validation.databaseType || dbPath || typeof status.dbExists === "boolean") {
      addMetaRow(dl, "Database", dbCell);
    }
    if (listOf(status.apiPrefixes).length) {
      addMetaRow(dl, "API prefixes", status.apiPrefixes.join(", "));
    }
    if (typeof status.autoRestarts === "number" && status.autoRestarts > 0) {
      addMetaRow(dl, "Auto-restarts", status.autoRestarts + " / 3");
    }

    renderMigrationsInto(byId("runtimeMigrationsList"), byId("runtimeMigrationsBlock"), migrationsData);
    renderGoogleProfile(validation.googleProfile);

    const issues = listOf(validation.issues);
    const issuesBlock = byId("runtimeIssuesBlock");
    if (issues.length) {
      const head = document.createElement("div");
      head.className = "detailSubhead";
      head.textContent = "Validation issues (" + issues.length + ")";
      const ul = document.createElement("ul");
      ul.className = "detailList";
      for (const issue of issues) {
        const li = document.createElement("li");
        li.textContent = renderIssueText(issue);
        ul.append(li);
      }
      issuesBlock.replaceChildren(head, ul);
      issuesBlock.hidden = false;
    } else {
      issuesBlock.hidden = true;
      issuesBlock.replaceChildren();
    }

    const fallbacks = listOf(validation.fallbackNotes);
    const fallbackBlock = byId("runtimeFallbackBlock");
    if (fallbacks.length) {
      const head = document.createElement("div");
      head.className = "detailSubhead";
      head.textContent = "Fallback notes";
      const ul = document.createElement("ul");
      ul.className = "detailList";
      for (const note of fallbacks) {
        const li = document.createElement("li");
        li.textContent = renderIssueText(note);
        ul.append(li);
      }
      fallbackBlock.replaceChildren(head, ul);
      fallbackBlock.hidden = false;
    } else {
      fallbackBlock.hidden = true;
      fallbackBlock.replaceChildren();
    }

    const backendKeys = Array.isArray(validation.backendEnvKeys)
      ? listOf(validation.backendEnvKeys)
      : (listOf(rt.requiredEnvKeys).length ? rt.requiredEnvKeys : validation.requiredEnvKeys);
    syncRuntimeEnvInputs(backendKeys, rt.envKeysSet);
    renderHostEnvKeys(validation.requiredEnvKeys, backendKeys, validation.googleProfile?.missingEnvKeys, rt.envKeysSet);

    const authRequested = validation.authProvider === "google-oauth" || validation.authProvider === "firebase-auth";
    const authGateNeeded = !!(authRequested && validation.googleProfile?.enabled && validation.authConfigured === false);
    const nextGateKey = String(state?.activeProjectId || "") + "|" + (authGateNeeded ? "1" : "0");
    byId("runtimeAuthGateBlock").hidden = !authGateNeeded;
    if (lastAuthGateKey !== nextGateKey) {
      byId("runtimeAllowAuthCheckbox").checked = false;
      lastAuthGateKey = nextGateKey;
    }
  } else {
    const dl = byId("runtimeLiveMeta");
    dl.replaceChildren();
    if (status.pid != null && status.pid > 0) addMetaRow(dl, "PID", String(status.pid));
    if (status.port != null && status.port > 0) addMetaRow(dl, "Port", String(status.port));
    if (status.backendUrl) {
      const urlCode = document.createElement("code");
      urlCode.textContent = status.backendUrl;
      addMetaRow(dl, "Backend URL", urlCode);
    }
    if (listOf(status.apiPrefixes).length) {
      addMetaRow(dl, "API prefixes", status.apiPrefixes.join(", "));
    }
    if (validation.databaseType || dbPath || typeof status.dbExists === "boolean") {
      addMetaRow(dl, "Database", dbCell);
    }
    if (status.startedAt) {
      const dt = new Date(status.startedAt);
      addMetaRow(dl, "Started", Number.isNaN(dt.getTime()) ? String(status.startedAt) : dt.toLocaleTimeString([], { hour: "numeric", minute: "2-digit", second: "2-digit" }));
    }
    addMetaRow(dl, "Restarts", String(typeof status.restarts === "number" ? status.restarts : 0));
    if (typeof status.autoRestarts === "number" && status.autoRestarts > 0) {
      addMetaRow(dl, "Auto-restarts", status.autoRestarts + " / 3");
    }
    renderMigrationsInto(byId("runtimeLiveMigrationsList"), byId("runtimeLiveMigrationsBlock"), migrationsData);
  }
}

async function postRuntime(action, body = {}, revision) {
  if (runtimeBusy || !state) return false;
  runtimeBusy = true;
  byId("runtimeError").hidden = true;
  controls();
  const headers = { "Content-Type": "application/json", "X-PocketDeploy": "1" };
  if (revision != null) headers["X-PocketDeploy-Revision"] = String(revision);
  try {
    const response = await fetch("/api/runtime/" + action, {
      method: "POST",
      headers,
      body: JSON.stringify(body),
    });
    const data = await response.json().catch(() => ({}));
    if (!response.ok) throw Error(data.error || "Backend action failed.");
    if (data && data.project) render(data);
    else await poll();
    if (byId("runtimeDialog").open) fetchRuntimeLogs();
    return true;
  } catch (error) {
    const message = error instanceof TypeError ? "Check that PocketDeploy is running and try again." : error.message;
    byId("runtimeError").textContent = message;
    byId("runtimeError").hidden = false;
    return false;
  } finally {
    runtimeBusy = false;
    controls();
  }
}

// Data backup merge tool
function backupRecordCount(obj) {
  if (obj && typeof obj === "object" && obj.records && typeof obj.records === "object" && !Array.isArray(obj.records)) {
    return Object.keys(obj.records).length;
  }
  return null;
}

function updateMergeDownloadState() {
  const btn = byId("downloadMergedBtn");
  if (!btn) return;
  if (!mergeResponse || !mergeResponse.merged) {
    btn.disabled = true;
    return;
  }
  const conflicts = listOf(mergeResponse.conflicts);
  const unresolved = conflicts.filter(c => !mergeChoices.has(String(c.key))).length;
  btn.disabled = unresolved > 0;
}

function formatMergeValue(raw) {
  if (raw === undefined) return "(missing)";
  try {
    return JSON.stringify(raw, null, 2);
  } catch {
    return String(raw);
  }
}

function renderMergeResult() {
  const section = byId("mergeResult");
  if (!mergeResponse) {
    section.hidden = true;
    updateMergeDownloadState();
    return;
  }
  section.hidden = false;
  const conflicts = listOf(mergeResponse.conflicts);
  const resolvedCount = conflicts.filter(c => mergeChoices.has(String(c.key))).length;
  const summary = byId("mergeSummary");
  summary.replaceChildren(
    makeBadge("+" + (mergeResponse.added ?? 0) + " added", "ready"),
    makeBadge("~" + (mergeResponse.updated ?? 0) + " updated", "starting"),
    makeBadge((mergeResponse.unchanged ?? 0) + " unchanged"),
    makeBadge(
      conflicts.length + (conflicts.length === 1 ? " conflict" : " conflicts"),
      conflicts.length > 0 && resolvedCount < conflicts.length ? "degraded" : "ready",
    ),
  );
  if (conflicts.length > 0) {
    const prog = document.createElement("span");
    prog.className = "workspaceMeta";
    prog.textContent = resolvedCount + " of " + conflicts.length + " resolved";
    summary.append(prog);
  }

  const container = byId("mergeConflicts");
  container.replaceChildren();
  if (conflicts.length > 1) {
    const allRow = document.createElement("div");
    allRow.className = "mergeAllRow";
    const keepAll = document.createElement("button");
    keepAll.type = "button";
    keepAll.className = "outline";
    keepAll.textContent = "Keep all local";
    keepAll.onclick = () => {
      for (const c of conflicts) mergeChoices.set(String(c.key), "local");
      renderMergeResult();
    };
    const useAll = document.createElement("button");
    useAll.type = "button";
    useAll.className = "outline";
    useAll.textContent = "Use all incoming";
    useAll.onclick = () => {
      for (const c of conflicts) mergeChoices.set(String(c.key), "incoming");
      renderMergeResult();
    };
    allRow.append(keepAll, useAll);
    container.append(allRow);
  }

  for (const conflict of conflicts) {
    const key = String(conflict.key ?? "");
    const choice = mergeChoices.get(key) || "";
    const card = document.createElement("div");
    card.className = "conflictCard" + (choice ? " resolved" : "");

    const head = document.createElement("div");
    head.className = "conflictHead";
    const keyEl = document.createElement("span");
    keyEl.className = "conflictKey";
    keyEl.textContent = key;
    const statusBadge = makeBadge(
      choice === "local" ? "Kept local" : choice === "incoming" ? "Using incoming" : "Choose a version",
      choice ? "ready" : "degraded",
    );
    head.append(keyEl, statusBadge);
    card.append(head);

    if (conflict.reason) {
      const reason = document.createElement("div");
      reason.className = "conflictReason";
      reason.textContent = String(conflict.reason);
      card.append(reason);
    }

    const sides = document.createElement("div");
    sides.className = "conflictSides";
    for (const [side, title, btnLabel] of [
      ["local", "Local", "Keep local"],
      ["incoming", "Incoming", "Use incoming"],
    ]) {
      const box = document.createElement("div");
      box.className = "conflictSide" + (choice === side ? " selected" : "");
      const sideTitle = document.createElement("div");
      sideTitle.className = "conflictSideTitle";
      sideTitle.textContent = title;
      const pre = document.createElement("pre");
      pre.className = "conflictValue";
      pre.textContent = formatMergeValue(conflict[side]);
      const pick = document.createElement("button");
      pick.type = "button";
      pick.className = "outline";
      pick.textContent = btnLabel;
      pick.setAttribute("aria-pressed", String(choice === side));
      pick.onclick = () => {
        mergeChoices.set(key, side);
        renderMergeResult();
      };
      box.append(sideTitle, pre, pick);
      sides.append(box);
    }
    card.append(sides);
    container.append(card);
  }
  updateMergeDownloadState();
}

async function readJsonFile(file) {
  if (!file) return null;
  if (file.size > 16 * 1024 * 1024) throw Error("Choose a JSON backup up to 16 MiB.");
  const text = await file.text();
  let parsed;
  try {
    parsed = JSON.parse(text);
  } catch {
    throw Error(file.name + " is not valid JSON.");
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw Error(file.name + " must be a JSON backup object.");
  }
  return parsed;
}

async function runDataMerge() {
  if (!mergeLocalObj || !mergeIncomingObj) return;
  mergeAbort?.abort();
  const controller = new AbortController();
  mergeAbort = controller;
  const token = ++mergeToken;
  mergeBusy = true;
  byId("mergeError").hidden = true;
  controls();
  try {
    const response = await fetch("/api/data/merge", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-PocketDeploy": "1" },
      body: JSON.stringify({ local: mergeLocalObj, incoming: mergeIncomingObj }),
      signal: controller.signal,
    });
    const data = await response.json().catch(() => ({}));
    if (token !== mergeToken || controller.signal.aborted) return;
    if (!response.ok) throw Error(data.error || "Could not merge these backups.");
    mergeResponse = data;
    mergeChoices = new Map();
    renderMergeResult();
  } catch (error) {
    if (error?.name === "AbortError" || token !== mergeToken) return;
    const message = error instanceof TypeError ? "Check that PocketDeploy is running and try again." : error.message;
    byId("mergeError").textContent = message;
    byId("mergeError").hidden = false;
    mergeResponse = null;
    renderMergeResult();
  } finally {
    if (mergeAbort === controller) {
      mergeAbort = null;
      mergeBusy = false;
      controls();
    }
  }
}

function buildMergedBackup() {
  const clone = obj => (typeof structuredClone === "function" ? structuredClone(obj) : JSON.parse(JSON.stringify(obj)));
  const out = clone(mergeResponse.merged);
  const target = out && typeof out === "object" && out.records && typeof out.records === "object" && !Array.isArray(out.records)
    ? out.records
    : (out && typeof out === "object" && !Array.isArray(out) ? out : null);
  if (!target) return out;
  for (const conflict of listOf(mergeResponse.conflicts)) {
    const key = String(conflict.key ?? "");
    if (!key || key === "__proto__" || key === "constructor" || key === "prototype") continue;
    const side = mergeChoices.get(key);
    if (!side) continue;
    const sourceBackup = side === "local" ? mergeLocalObj : mergeIncomingObj;
    const hasRecord = sourceBackup?.records && typeof sourceBackup.records === "object" &&
      Object.prototype.hasOwnProperty.call(sourceBackup.records, key);
    const val = hasRecord ? sourceBackup.records[key] : conflict[side];
    if (val === undefined) delete target[key];
    else target[key] = clone(val);
  }
  return out;
}

function render(next) {
  const previous = state;
  state = next;
  byId("connection").hidden = true;
  if (previous?.activeProjectId !== next.activeProjectId) {
    openOnly = false;
    showMark();
    runtimeEnvKeySig = "";
    clearRuntimeEnvInputs();
  }
  if (previous?.preview !== next.preview) {
    byId("manifest").open = false;
    byId("compatDetails").open = false;
    byId("files").replaceChildren();
    byId("compatBody").replaceChildren();
    byId("htmlReportBox").hidden = true;
    byId("htmlReportBox").replaceChildren();
    compatLoadedFor = null;
    lastCompatData = null;
    htmlReportVersion++;
    byId("version").textContent = "PocketDeploy " + next.version;
    reload();
  }
  if (previous?.revision !== next.revision ||
      JSON.stringify(previous?.failedRequests) !== JSON.stringify(next.failedRequests) ||
      JSON.stringify(previous?.previousBuild) !== JSON.stringify(next.previousBuild)) {
    renderProject(next.project);
    renderCompare(previous);
  }
  renderWorkspaceButton();
  if (byId("workspaceDialog").open) renderWorkspaceDialog();
  renderRuntimeButton();
  const prevRtState = previous?.runtime ? normalizeRuntimeState(previous.runtime.status?.state) : "";
  const nextRtState = next?.runtime ? normalizeRuntimeState(next.runtime.status?.state) : "";
  if (previous?.activeProjectId === next.activeProjectId &&
      previous?.preview === next.preview &&
      prevRtState && prevRtState !== "healthy" && nextRtState === "healthy") {
    reload();
  }
  if (byId("runtimeDialog").open) renderRuntimeDialog();
  if (JSON.stringify(previous?.networks) !== JSON.stringify(next.networks)) renderNetwork(next.networks || []);
  if (Boolean(previous?.sharing) !== Boolean(next.sharing)) {
    // Leave room inside the two-second inbox target for delivery and rendering.
    clearInterval(pollTimer);
    pollTimer = setInterval(poll, next.sharing ? 1000 : 2000);
  }
  if (!previous || previous.sharing?.url !== next.sharing?.url) renderShare(next.sharing);
  if (next.sharing) byId("visitors").textContent = next.sharing.visitors + " viewing";
  if (previous?.revision !== next.revision ||
      JSON.stringify(previous?.packetInfo) !== JSON.stringify(next.packetInfo)) {
    renderPacketBanner();
    renderNotes(previous?.notes);
  }
  if (byId("packetDialog").open && pendingPacketMeta &&
      (pendingPacketMeta.projectId !== next.activeProjectId || pendingPacketMeta.revision !== next.revision)) {
    pendingPacketStale = true;
    byId("packetError").textContent = "Live review notes or active project changed while this dialog was open. Re-open the packet before importing.";
    byId("packetError").hidden = false;
  }
  controls();
}

for (const button of document.querySelectorAll("[data-dismiss]")) {
  button.onclick = () => button.closest("dialog").close();
}
for (const dialog of document.querySelectorAll("dialog")) {
  dialog.addEventListener("click", event => {
    if (event.target !== dialog) return;
    const rect = dialog.getBoundingClientRect();
    if (event.clientX < rect.left || event.clientX > rect.right ||
        event.clientY < rect.top || event.clientY > rect.bottom) dialog.close();
  });
}
byId("packetDialog").addEventListener("close", () => {
  pendingPacketFile = null;
  pendingPacketMeta = null;
  pendingPacketStale = false;
  byId("packetError").hidden = true;
});
byId("workspaceBtn").onclick = () => {
  byId("workspaceError").hidden = true;
  renderWorkspaceDialog();
  byId("workspaceDialog").showModal();
};
byId("workspaceAddFolder").hidden = !("webkitdirectory" in byId("workspaceDirectory"));
byId("workspaceAddFolder").onclick = () => byId("workspaceDirectory").click();
byId("workspaceAddFile").onclick = () => byId("workspaceFile").click();
byId("workspaceDirectory").onchange = event => {
  const files = Array.from(event.target.files, file => ({ file, path: file.webkitRelativePath }));
  event.target.value = "";
  openFolder(files, true);
};
byId("workspaceFile").onchange = event => {
  const file = event.target.files[0];
  event.target.value = "";
  if (file) openFile(file, true);
};
byId("runtimeBtn").onclick = () => {
  if (!state?.runtime) return;
  byId("runtimeError").hidden = true;
  runtimeEnvKeySig = "";
  renderRuntimeDialog();
  byId("runtimeDialog").showModal();
  if (!byId("runtimeLogsSection").hidden) startRuntimeLogPolling();
};
byId("runtimeDialog").addEventListener("close", () => {
  stopRuntimeLogPolling();
  clearRuntimeEnvInputs();
  byId("runtimeError").hidden = true;
});
byId("runtimeStartBtn").onclick = async () => {
  const env = {};
  for (const input of byId("runtimeEnvInputs").querySelectorAll("input[data-env-key]")) {
    const key = input.dataset.envKey;
    const value = input.value;
    input.value = "";
    if (key && value !== "") env[key] = value;
  }
  const allowUnconfiguredAuth = byId("runtimeAllowAuthCheckbox").checked;
  const ok = await postRuntime("start", { approved: true, allowUnconfiguredAuth, env }, state.revision);
  if (ok && !byId("runtimeLogsSection").hidden) startRuntimeLogPolling();
};
byId("runtimeRestartBtn").onclick = async () => {
  const ok = await postRuntime("restart", {});
  if (ok && !byId("runtimeLogsSection").hidden) startRuntimeLogPolling();
};
byId("runtimeStopBtn").onclick = async () => {
  await postRuntime("stop", {});
};
byId("runtimeClearLogs").onclick = async () => {
  if (runtimeBusy || !state) return;
  try {
    const response = await fetch("/api/runtime/logs/clear", {
      method: "POST",
      headers: { "X-PocketDeploy": "1", "Content-Type": "application/json" },
      body: "{}",
    });
    if (!response.ok) {
      const err = await response.json().catch(() => ({}));
      throw Error(err.error || "Could not clear logs.");
    }
    await fetchRuntimeLogs();
  } catch (error) {
    byId("runtimeError").textContent = error instanceof TypeError ? "Check that PocketDeploy is running and try again." : error.message;
    byId("runtimeError").hidden = false;
  }
};
byId("openMergeDialog").onclick = () => {
  byId("mergeError").hidden = true;
  byId("mergeDialog").showModal();
};
for (const [inputId, metaId, side] of [
  ["mergeLocalFile", "mergeLocalMeta", "local"],
  ["mergeIncomingFile", "mergeIncomingMeta", "incoming"],
]) {
  byId(inputId).onchange = async event => {
    const file = event.target.files[0];
    byId("mergeError").hidden = true;
    const mySideToken = ++mergeFileTokens[side];
    ++mergeToken;
    mergeAbort?.abort();
    mergeAbort = null;
    mergeBusy = false;
    mergeResponse = null;
    mergeChoices = new Map();
    renderMergeResult();
    controls();
    if (!file) {
      if (side === "local") mergeLocalObj = null;
      else mergeIncomingObj = null;
      byId(metaId).textContent = "No file chosen";
      controls();
      return;
    }
    try {
      const parsed = await readJsonFile(file);
      if (mySideToken !== mergeFileTokens[side]) return;
      if (side === "local") mergeLocalObj = parsed;
      else mergeIncomingObj = parsed;
      const count = backupRecordCount(parsed);
      byId(metaId).textContent = file.name + (count != null ? " · " + count + (count === 1 ? " record" : " records") : "");
      controls();
      if (mergeLocalObj && mergeIncomingObj) await runDataMerge();
      else renderMergeResult();
    } catch (error) {
      if (mySideToken !== mergeFileTokens[side]) return;
      if (side === "local") mergeLocalObj = null;
      else mergeIncomingObj = null;
      byId(metaId).textContent = "Invalid backup file";
      byId("mergeError").textContent = error.message;
      byId("mergeError").hidden = false;
      renderMergeResult();
      controls();
    }
  };
}
byId("runMergeBtn").onclick = runDataMerge;
byId("downloadMergedBtn").onclick = () => {
  if (!mergeResponse?.merged) return;
  const conflicts = listOf(mergeResponse.conflicts);
  if (conflicts.some(c => !mergeChoices.has(String(c.key)))) return;
  const out = buildMergedBackup();
  const blob = new Blob([JSON.stringify(out, null, 2) + "\n"], { type: "application/json" });
  const objectUrl = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = objectUrl;
  a.download = (state?.project?.name || "pocketdeploy") + "-merged-backup.json";
  a.click();
  setTimeout(() => URL.revokeObjectURL(objectUrl), 1000);
};
byId("helpButton").onclick = () => byId("guide").showModal();
byId("project").onclick = byId("openExport").onclick = byId("review").onclick = () => {
  byId("settingsError").hidden = true;
  byId("settings").showModal();
};
byId("spa").onchange = async () => {
  if (!await change("settings", { spa: byId("spa").checked })) byId("spa").checked = state.project.spa;
};

async function replace(action, data) {
  if (busy || !state) return;
  const revision = state.revision;
  let keep = false;
  if (action !== "sample" && (state.notes.length || state.project.build > 1 || state.project.spa)) {
    const impact = state.sharing ? " Either choice ends the current review link." : "";
    const choice = await confirmAction("Is this an updated build?",
      "Update build keeps feedback and routing so you can check fixes. Start fresh clears both for a different project." + impact,
      "Start fresh", true);
    if (choice !== "update" && choice !== "ok") return;
    keep = choice === "update";
  } else if (state.sharing || state.notes.length) {
    const impact = [
      state.sharing && (state.sharing.localOnly ? "end the local review" : "stop sharing"),
      state.notes.length && "clear feedback",
    ].filter(Boolean).join(" and ");
    const confirmed = await confirmAction("Replace this project?",
      "Opening another project will " + impact + ". Download anything you want to keep first.",
      action === "sample" ? "Switch to sample" : "Open project");
    if (confirmed !== "ok") return;
  }
  byId("loading").hidden = false;
  if (await change(keep ? action + "?keep=1" : action, data, revision)) {
    byId("settings").close();
    if (state.project.warnings?.length) byId("settings").showModal();
    else if (keep) notify("Build " + state.project.build + " loaded. Feedback and routing kept.");
  } else {
    byId("loading").hidden = true;
  }
}

async function addProjectToWorkspace(action, data) {
  if (busy || !state) return;
  const beforeIds = new Set(listOf(state.workspace).map(item => item.id));
  if (await change(action, data)) {
    const added = listOf(state.workspace).find(item => !beforeIds.has(item.id));
    notify("Added " + (added?.name || state.project?.name || "project") + " to workspace.");
    if (byId("workspaceDialog").open) renderWorkspaceDialog();
  }
}

function openFile(file, toWorkspace = false) {
  if (!file || !/\.(html?|zip)$/i.test(file.name)) return notify("Choose an HTML file, a website folder or a ZIP containing index.html.");
  if (file.size > 64 * 1024 * 1024) return notify("Choose a file up to 64 MiB.");
  const data = new FormData();
  data.append("file", file);
  return toWorkspace ? addProjectToWorkspace("workspace/add", data) : replace("import", data);
}

function openFolder(files, toWorkspace = false) {
  if (!files.length) return notify("Choose a folder containing index.html.");
  if (files.length > 2000) return notify("Choose a built website with up to 2,000 files.");
  if (files.reduce((sum, entry) => sum + entry.file.size, 0) > 64 * 1024 * 1024) {
    return notify("Choose a folder up to 64 MiB.");
  }
  const data = new FormData();
  for (const { path, file } of files) data.append(encodeURIComponent(path), file, file.name);
  return toWorkspace ? addProjectToWorkspace("workspace/add-folder", data) : replace("folder", data);
}

byId("useSample").onclick = () => replace("sample");
byId("openFile").onclick = byId("dropHint").onclick = () => {
  byId("addToWorkspace").checked = false;
  importTargetWorkspace = false;
  byId("importer").showModal();
};
byId("chooseFolder").hidden = !("webkitdirectory" in byId("directory"));
for (const [button, input] of [["chooseFolder", "directory"], ["chooseFile", "file"]]) {
  byId(button).onclick = () => {
    importTargetWorkspace = byId("addToWorkspace").checked;
    byId("importer").close();
    byId(input).click();
  };
}
byId("directory").onchange = event => {
  const files = Array.from(event.target.files, file => ({ file, path: file.webkitRelativePath }));
  event.target.value = "";
  const toWorkspace = importTargetWorkspace;
  importTargetWorkspace = false;
  openFolder(files, toWorkspace);
};
byId("file").onchange = event => {
  const file = event.target.files[0];
  event.target.value = "";
  const toWorkspace = importTargetWorkspace;
  importTargetWorkspace = false;
  if (file) openFile(file, toWorkspace);
};

// Packet inspection & import flow (always inspects before mutating state).
function renderPacketVerification(packet, verification) {
  const matched = !!verification?.matched;
  const originDiffers = !!verification?.originDiffers;
  const liveNotes = state?.notes || [];
  const liveTotal = liveNotes.length;
  const liveOpen = liveNotes.filter(n => !n.resolved).length;
  const notice = byId("packetVerifyStatus");
  const okBanner = matched && !liveTotal && !originDiffers;
  notice.className = "verifyNotice " + (okBanner ? "verifyOk" : "verifyWarn");
  const icon = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  const use = document.createElementNS("http://www.w3.org/2000/svg", "use");
  use.setAttribute("href", okBanner ? "#check-circle" : "#alert");
  icon.append(use);
  const text = document.createElement("span");
  const baseMessage = verification?.message || (matched
    ? "This packet matches the current site fingerprint."
    : "This packet was saved for a different site or build.");
  text.textContent = liveTotal > 0
    ? baseMessage + " Current inbox has " + liveTotal + (liveTotal === 1 ? " note" : " notes") + " — merge with current or save it before replacing."
    : baseMessage;
  notice.replaceChildren(icon, text);

  const meta = byId("packetMeta");
  meta.replaceChildren();
  const rows = [
    ["Packet project", verification?.packetName || packet?.name || "Unknown", false],
    ["Packet build", verification?.packetBuild != null ? "Build " + verification.packetBuild : "—", false],
    ["Packet notes", (verification?.totalNotes ?? 0) + " total · " + (verification?.openNotes ?? 0) + " open", false],
    ["Packet fingerprint", verification?.packetFingerprint || packet?.fingerprint || "—", true],
  ];
  if (verification?.sourceFingerprint) {
    rows.push(["Original reviewed build", (verification.sourceName || "Unknown") + " · Build " + (verification.sourceBuild || "?"), false]);
    rows.push(["Original fingerprint", verification.sourceFingerprint, true]);
  }
  rows.push(
    ["Current site", verification?.currentName || state?.project?.name || "—", false],
    ["Current inbox", liveTotal + " total · " + liveOpen + " open", false],
    ["Current fingerprint", verification?.currentFingerprint || state?.project?.fingerprint || "—", true],
  );
  for (const [label, value, isHash] of rows) {
    const dt = document.createElement("dt");
    dt.textContent = label;
    const dd = document.createElement("dd");
    if (isHash && value !== "—") {
      const code = document.createElement("code");
      code.textContent = shortHash(value);
      code.title = value;
      dd.append(code);
    } else {
      dd.textContent = value;
    }
    meta.append(dt, dd);
  }
  byId("packetSaveCurrent").hidden = !(liveTotal > 0);
  byId("packetRestore").hidden = !matched;
  byId("packetRestore").textContent = liveTotal > 0 ? "Replace inbox" : "Restore review";
  byId("packetMerge").hidden = !(matched && liveTotal > 0);
  byId("packetAttach").hidden = matched;
  byId("packetAttach").textContent = liveTotal > 0 ? "Replace anyway" : "Attach to this build anyway";
  byId("packetAttachMerge").hidden = !(matched === false && liveTotal > 0);
}

byId("openPacket").onclick = () => byId("packetFile").click();
byId("packetFile").onchange = async event => {
  const file = event.target.files[0];
  event.target.value = "";
  if (!file) return;
  if (file.size > 8 * 1024 * 1024) return notify("Choose a packet file up to 8 MiB.");
  const startRev = state?.revision;
  const startProject = state?.activeProjectId;
  const data = new FormData();
  data.append("file", file);
  try {
    const response = await fetch("/api/packet/inspect", {
      method: "POST",
      headers: { "X-PocketDeploy": "1" },
      body: data,
    });
    const result = await response.json();
    if (!response.ok) throw Error(result.error || "Could not read this review packet.");
    pendingPacketFile = file;
    pendingPacketMeta = {
      projectId: startProject ?? state?.activeProjectId,
      revision: startRev ?? state?.revision,
      matched: !!result.verification?.matched,
    };
    pendingPacketStale = !state || state.activeProjectId !== pendingPacketMeta.projectId || state.revision !== pendingPacketMeta.revision;
    renderPacketVerification(result.packet, result.verification);
    if (pendingPacketStale) {
      byId("packetError").textContent = "Live review notes or active project changed while inspecting this packet. Re-open the packet before importing.";
      byId("packetError").hidden = false;
    } else {
      byId("packetError").hidden = true;
    }
    controls();
    byId("packetDialog").showModal();
  } catch (error) {
    notify(error instanceof TypeError ? "Check that PocketDeploy is running and try again." : error.message);
  }
};

async function importPendingPacket(mode, action = "replace") {
  if (!pendingPacketFile || packetBusy || busy || !state || pendingPacketStale) return;
  polling?.abort();
  polling = null;
  packetBusy = true;
  busy = true;
  controls();
  byId("packetError").hidden = true;
  const data = new FormData();
  data.append("file", pendingPacketFile);
  let conflict = false;
  try {
    const url = "/api/packet/import?mode=" + encodeURIComponent(mode) + "&action=" + encodeURIComponent(action);
    const response = await fetch(url, {
      method: "POST",
      headers: {
        "X-PocketDeploy": "1",
        "X-PocketDeploy-Revision": String(pendingPacketMeta?.revision ?? state.revision),
      },
      body: data,
    });
    const result = await response.json();
    if (!response.ok) {
      if (result.verification) renderPacketVerification(result.packet, result.verification);
      conflict = response.status === 409;
      if (conflict) pendingPacketStale = true;
      throw Error(result.error || "Could not import this review packet.");
    }
    suppressNextNoteToast = true;
    byId("packetDialog").close();
    render(result);
    notify(
      action === "merge"
        ? (mode === "exact" ? "Merged packet notes with current review." : "Merged packet notes onto this build.")
        : (mode === "exact" ? "Review packet restored." : "Review packet attached to this build."),
    );
  } catch (error) {
    const message = error instanceof TypeError ? "Check that PocketDeploy is running and try again." : error.message;
    byId("packetError").textContent = message;
    byId("packetError").hidden = false;
  } finally {
    packetBusy = false;
    busy = false;
    controls();
    if (conflict) poll();
  }
}

byId("packetSaveCurrent").onclick = () => {
  if (state?.project) downloadFromApi("/api/packet", state.project.name + ".pocketreview");
};
byId("packetRestore").onclick = () => importPendingPacket("exact", "replace");
byId("packetMerge").onclick = () => importPendingPacket("exact", "merge");
byId("packetAttach").onclick = () => importPendingPacket("attach", "replace");
byId("packetAttachMerge").onclick = () => importPendingPacket("attach", "merge");

// Directory readers may return only a batch of entries per call. Stop early
// for large trees rather than enumerating an entire source repository.
async function readDroppedFolder(root) {
  const files = [];
  let entries = 0;
  async function visit(folder, depth) {
    const reader = folder.createReader();
    while (true) {
      const batch = await new Promise((resolve, reject) => reader.readEntries(resolve, reject));
      if (!batch.length) return;
      for (const entry of batch) {
        if (++entries > 4000 || depth > 32 || files.length >= 2000) {
          throw Error("Choose a built website with up to 2,000 files.");
        }
        if (entry.isDirectory) {
          await visit(entry, depth + 1);
        } else {
          const file = await new Promise((resolve, reject) => entry.file(resolve, reject));
          files.push({ file, path: entry.fullPath.slice(1) });
        }
      }
    }
  }
  await visit(root, 1);
  return files;
}

function canDrop() {
  return !byId("openFile").disabled && !document.querySelector("dialog[open]");
}
window.addEventListener("dragover", event => {
  if (!event.dataTransfer.types.includes("Files")) return;
  event.preventDefault();
  const allowed = canDrop();
  event.dataTransfer.dropEffect = allowed ? "copy" : "none";
  byId("drop").hidden = !allowed;
});
window.addEventListener("dragleave", event => {
  if (!event.relatedTarget) byId("drop").hidden = true;
});
window.addEventListener("drop", async event => {
  event.preventDefault();
  byId("drop").hidden = true;
  if (!canDrop()) return;
  if (event.dataTransfer.files.length !== 1) return notify("Drop one project at a time.");
  const entry = event.dataTransfer.items[0]?.webkitGetAsEntry?.();
  if (!entry?.isDirectory) return openFile(event.dataTransfer.files[0]);
  busy = true;
  controls();
  byId("loading").hidden = false;
  let files;
  try {
    files = await readDroppedFolder(entry);
  } catch (error) {
    return notify(error instanceof DOMException ? "Can’t read this folder. Try Open project instead." : error.message);
  } finally {
    busy = false;
    controls();
    byId("loading").hidden = true;
  }
  openFolder(files);
});

byId("start").onclick = async () => {
  if (await change("start", { ip: network.value })) byId("enlarge").focus({ preventScroll: true });
};
byId("solo").onclick = async () => {
  if (await change("solo")) byId("reviewer").focus({ preventScroll: true });
};
byId("end").onclick = async () => {
  const solo = state.sharing?.localOnly;
  if (!await change("stop")) return;
  byId(solo ? "solo" : "start").focus({ preventScroll: true });
  notify(solo ? "Local review ended." : "Sharing stopped. The old link no longer works.");
};
byId("enlarge").onclick = () => {
  byId("largeQr").src = byId("qr").src;
  byId("largeUrl").textContent = state.sharing.url;
  byId("zoom").showModal();
};
byId("url").onclick = event => event.target.select();
byId("copyLink").onclick = async () => {
  const input = byId("url");
  try {
    await navigator.clipboard.writeText(input.value);
    notify("Link copied.");
  } catch {
    input.select();
    notify("Link selected. Use your device’s copy command.");
  }
};
byId("saveNotes").onclick = () => downloadFromApi("/api/report", state.project.name + "-feedback.md");
byId("savePacket").onclick = () => downloadFromApi("/api/packet", state.project.name + ".pocketreview");
byId("clear").onclick = async () => {
  const revision = state.revision;
  if (await confirmAction("Clear all feedback?", "This permanently removes the notes from this project.", "Clear all") === "ok") {
    await change("clear", {}, revision);
  }
};

syncHtmlExportLink();
let pollTimer = setInterval(poll, 2000);
poll();
