"use strict";

const byId = id => document.getElementById(id);
const frame = byId("preview");
const network = byId("network");
const presets = { phone: [390, 844], tablet: [768, 1024], desktop: [1440, 900] };
let state;
let busy = false;
let polling;
let toastTimer;
let marked;

function notify(message) {
  const toast = byId("toast");
  toast.querySelector("span").textContent = message;
  toast.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { toast.hidden = true; }, 5500);
}

byId("toast").querySelector("button").onclick = () => { byId("toast").hidden = true; };

function confirmAction(title, message, action, offerUpdate = false) {
  const dialog = byId("confirm");
  byId("confirmTitle").textContent = title;
  byId("confirmText").textContent = message;
  byId("proceed").textContent = action;
  byId("updateBuild").hidden = !offerUpdate;
  byId("proceed").className = offerUpdate ? "outline" : "primary";
  dialog.returnValue = "cancel";
  dialog.showModal();
  return new Promise(resolve => {
    dialog.addEventListener("close", () => resolve(dialog.returnValue), { once: true });
  });
}

function controls() {
  const disabled = !state || busy || !byId("connection").hidden;
  for (const id of ["project", "dropHint", "openFile", "openExport", "refresh", "solo", "end", "spa", "useSample", "clear"]) {
    byId(id).disabled = disabled;
  }
  byId("start").disabled = disabled || !network.value;
  for (const button of document.querySelectorAll(".resolveNote")) button.disabled = disabled;
  network.disabled = disabled || network.length < 2;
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
    render(data);
    return true;
  } catch (error) {
    const message = error instanceof TypeError ? "Check that PocketDeploy is running and try again." : error.message;
    if (byId("settings").open) {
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
  const device = byId("device");
  const scale = Math.min(1, (space.clientWidth - 8) / device.offsetWidth, (space.clientHeight - 8) / device.offsetHeight);
  space.style.setProperty("--scale", Math.max(0, scale));
}

function showMark(note) {
  marked = note?.spot ? note : null;
  const pin = byId("pin");
  if (marked) {
    pin.style.setProperty("--dx", marked.spot.x - marked.width / 2 + "px");
    pin.style.setProperty("--dy", marked.spot.y - marked.height / 2 + "px");
  }
  pin.hidden = byId("unpin").hidden = !marked;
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
  frame.width = width;
  frame.height = height;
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
new ResizeObserver(fit).observe(byId("space"));
resize(...presets.phone);

function reload() {
  showMark();
  byId("loading").hidden = false;
  frame.src = state.preview;
  byId("external").href = state.preview;
}
frame.onload = () => { byId("loading").hidden = true; };
byId("refresh").onclick = reload;

function fileSize(bytes) {
  return bytes >= 1048576 ? (bytes / 1048576).toFixed(1) + " MiB"
    : bytes >= 1024 ? (bytes / 1024).toFixed(1) + " KiB" : bytes + " bytes";
}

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

function renderProject(project) {
  byId("name").textContent = project.name;
  byId("projectName").textContent = project.name;
  document.title = project.name + " · PocketDeploy";
  byId("sample").hidden = !project.sample;
  byId("build").hidden = project.build === 1;
  byId("build").textContent = "Build " + project.build;
  byId("useSample").hidden = project.sample;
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

function noteRow(note) {
  const row = document.createElement("li");
  row.dataset.note = note.id;
  const text = document.createElement("p");
  text.textContent = note.message;
  text.dir = "auto";
  text.id = "note-" + note.id;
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
    if (note.id === marked?.id) return showMark();
    resize(note.width, note.height, note);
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
    const resolved = !row.classList.contains("resolved");
    if (await change("resolve", { id: note.id, resolved }, state.revision) && row.hidden) {
      byId("filterNotes").focus();
    }
  };
  status.append(origin, toggle);
  details.append(note.device, size, time);
  row.append(text, details, status);
  return row;
}

let openOnly = false;
byId("filterNotes").onclick = () => {
  openOnly = !openOnly;
  renderNotes(state.notes);
};

function renderNotes(previous) {
  const notes = state.notes;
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
  if (marked && !notes.some(note => note.id === marked.id)) showMark();
  // Reuse rows so incoming notes and status updates preserve keyboard focus.
  const list = byId("notes");
  const rows = new Map([...list.children].map(row => [Number(row.dataset.note), row]));
  const added = [];
  for (const note of notes) {
    const row = rows.get(note.id) || noteRow(note);
    if (!rows.delete(note.id)) added.push(row);
    row.hidden = openOnly && note.resolved;
    row.classList.toggle("resolved", note.resolved);
    row.querySelector(".noteStatus span").textContent =
      (note.resolved ? "Resolved" : "Open") + " · Build " + note.build;
    row.querySelector(".resolveNote").textContent = note.resolved ? "Reopen" : "Resolve";
    if (row.hidden && marked?.id === note.id) showMark();
  }
  for (const obsolete of rows.values()) obsolete.remove();
  list.prepend(...added);
  if (previous && added.length) notify("New feedback from " + notes[0].device);
}

function render(next) {
  const previous = state;
  state = next;
  byId("connection").hidden = true;
  if (previous?.preview !== next.preview) {
    byId("manifest").open = false;
    byId("files").replaceChildren();
    byId("version").textContent = "PocketDeploy " + next.version;
    reload();
  }
  if (previous?.revision !== next.revision) renderProject(next.project);
  if (JSON.stringify(previous?.networks) !== JSON.stringify(next.networks)) renderNetwork(next.networks || []);
  if (!previous || previous.sharing?.url !== next.sharing?.url) renderShare(next.sharing);
  if (next.sharing) byId("visitors").textContent = next.sharing.visitors + " viewing";
  if (previous?.revision !== next.revision) renderNotes(previous?.notes);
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

function openFile(file) {
  if (!file || !/\.(html?|zip)$/i.test(file.name)) return notify("Choose an HTML file, a website folder or a ZIP containing index.html.");
  if (file.size > 64 * 1024 * 1024) return notify("Choose a file up to 64 MiB.");
  const data = new FormData();
  data.append("file", file);
  return replace("import", data);
}

function openFolder(files) {
  if (!files.length) return notify("Choose a folder containing index.html.");
  if (files.length > 2000) return notify("Choose a built website with up to 2,000 files.");
  if (files.reduce((sum, entry) => sum + entry.file.size, 0) > 64 * 1024 * 1024) {
    return notify("Choose a folder up to 64 MiB.");
  }
  const data = new FormData();
  for (const { path, file } of files) data.append(encodeURIComponent(path), file, file.name);
  return replace("folder", data);
}

byId("useSample").onclick = () => replace("sample");
byId("openFile").onclick = byId("dropHint").onclick = () => byId("importer").showModal();
byId("chooseFolder").hidden = !("webkitdirectory" in byId("directory"));
for (const [button, input] of [["chooseFolder", "directory"], ["chooseFile", "file"]]) {
  byId(button).onclick = () => {
    byId("importer").close();
    byId(input).click();
  };
}
byId("directory").onchange = event => {
  const files = Array.from(event.target.files, file => ({ file, path: file.webkitRelativePath }));
  event.target.value = "";
  openFolder(files);
};
byId("file").onchange = event => {
  const file = event.target.files[0];
  event.target.value = "";
  if (file) openFile(file);
};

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
byId("saveNotes").onclick = () => {
  // Indent user text as literal Markdown so links and HTML stay plain text.
  const literal = text => text.replace(/\r\n?/g, "\n").replace(/^/gm, "    ");
  const resolved = state.notes.filter(note => note.resolved).length;
  const lines = ["# PocketDeploy feedback", "", literal(state.project.name), "",
    "Current build: " + state.project.build + " · " + resolved + " of " + state.notes.length + " resolved", ""];
  for (const note of state.notes) {
    lines.push("## " + (note.resolved ? "Resolved" : "Open") + " · Build " + note.build +
      " · " + note.device + " · " + note.width + " × " + note.height,
      "", new Date(note.created).toISOString(), "");
    if (note.spot) lines.push("Marked position: " + note.spot.x + " px from the left, " +
      note.spot.y + " px from the top of the preview.", "");
    lines.push(literal(note.message), "");
  }
  const url = URL.createObjectURL(new Blob([lines.join("\n")], { type: "text/markdown;charset=utf-8" }));
  const a = document.createElement("a");
  a.download = state.project.name + "-feedback.md";
  a.href = url;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
};
byId("clear").onclick = async () => {
  const revision = state.revision;
  if (await confirmAction("Clear all feedback?", "This permanently removes the notes from this project.", "Clear all") === "ok") {
    await change("clear", {}, revision);
  }
};

poll();
setInterval(poll, 2000);
