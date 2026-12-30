// End-to-end checks for PocketDeploy v0.4.0 capabilities on loopback.
import assert from "node:assert/strict";
import { execFileSync, spawn, spawnSync } from "node:child_process";
import { once } from "node:events";
import { cp, mkdir, mkdtemp, readFile, rm, stat, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";

const root = fileURLToPath(new URL("../../", import.meta.url));
const exe = process.argv[2] ? resolve(process.argv[2])
  : join(root, process.platform === "win32" ? "pocketdeploy.exe" : "pocketdeploy");
const sample = join(root, "internal", "web", "sample");
const fieldBoardSrc = join(root, "examples", "fullstack-board");
const work = await mkdtemp(join(tmpdir(), "pocketdeploy-fullstack-"));
const screenshot = join(process.env.PD_UPDATE_SCREENSHOTS === "1" ? join(root, "docs") : work, "fullstack-runtime.png");

const SHA256_RE = /^sha256:[0-9a-f]{64}$/;

async function address(server, prefix) {
  const lines = createInterface({ input: server.stdout });
  const timeout = setTimeout(() => server.kill(), 15000);
  try {
    for await (const line of lines) {
      if (line.startsWith(prefix)) return line.slice(prefix.length).trim();
    }
    throw Error("Server exited before printing " + prefix);
  } finally {
    clearTimeout(timeout);
    lines.close();
  }
}

async function startServer(args = []) {
  const server = spawn(exe, ["--no-open", ...args], {
    windowsHide: true,
    stdio: ["ignore", "pipe", "inherit"],
  });
  const closed = once(server, "close");
  const url = await address(server, "Dashboard: ");
  return {
    server,
    url,
    async stop() {
      if (server.exitCode === null && !server.killed) server.kill();
      await closed;
    },
  };
}

async function newIsolatedContext(browser, errors, viewport = { width: 1280, height: 800 }) {
  const ctx = await browser.newContext({ hasTouch: true, viewport });
  ctx.setDefaultTimeout(15000);
  ctx.on("page", page => page.on("pageerror", error => errors.push(error.message)));
  await ctx.route("**/*", route => {
    const parsed = new URL(route.request().url());
    if (parsed.hostname === "127.0.0.1" || ["blob:", "data:"].includes(parsed.protocol)) {
      return route.continue();
    }
    errors.push("Unexpected external request: " + route.request().url());
    return route.abort();
  });
  return ctx;
}

async function waitRaf(page, count = 2) {
  await page.evaluate(n => new Promise(resolveRaf => {
    let left = n;
    const tick = () => (--left <= 0 ? resolveRaf() : requestAnimationFrame(tick));
    requestAnimationFrame(tick);
  }), count);
}

async function assertNoOverflow(page, widths, label) {
  for (const width of widths) {
    await page.setViewportSize({ width, height: 800 });
    await waitRaf(page);
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
    assert(overflow <= 0, `${label} overflow at width ${width}: +${overflow}px`);
  }
}

async function waitForPidExit(pid, timeoutMs = 6000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      process.kill(pid, 0);
    } catch (err) {
      if (err && err.code === "ESRCH") return true;
      return false;
    }
    await new Promise(r => setTimeout(r, 150));
  }
  return false;
}

async function waitForUnreachable(url, timeoutMs = 5000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(url, { signal: AbortSignal.timeout(1000) });
      if (res.status === 403 || res.status === 404 || res.status >= 500) return res.status;
    } catch {
      return 0;
    }
    await new Promise(r => setTimeout(r, 150));
  }
  throw Error(`Expected ${url} to become unreachable or fail, but it kept returning 2xx/3xx`);
}

function stableJSON(value) {
  if (value === null || typeof value !== "object") return JSON.stringify(value);
  if (Array.isArray(value)) return "[" + value.map(stableJSON).join(",") + "]";
  const keys = Object.keys(value).sort();
  return "{" + keys.map(k => JSON.stringify(k) + ":" + stableJSON(value[k])).join(",") + "}";
}

function recordHash(value, deleted = false) {
  const val = deleted ? null : value;
  const s = (deleted ? "D:" : "V:") + stableJSON(val);
  let h1 = 0x811c9dc5;
  let h2 = 0x9e3779b1;
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    h1 = Math.imul(h1 ^ c, 0x01000193) >>> 0;
    h2 = Math.imul(h2 ^ (c + i), 0x85ebca6b) >>> 0;
  }
  return h1.toString(16).padStart(8, "0") + h2.toString(16).padStart(8, "0");
}

function makeBackup(fingerprint, exportedAt, records) {
  const normalized = {};
  for (const [k, rec] of Object.entries(records)) {
    normalized[k] = {
      value: rec.deleted ? null : rec.value,
      rev: rec.rev,
      updatedAt: rec.updatedAt,
      deleted: !!rec.deleted,
      baseHash: rec.baseHash || "",
      hash: recordHash(rec.value, !!rec.deleted),
    };
  }
  return {
    schema: "pocketdeploy-data/v1",
    version: 1,
    fingerprint,
    exportedAt,
    records: normalized,
  };
}

async function copyFieldBoard() {
  const dst = join(work, "fullstack-board");
  await cp(fieldBoardSrc, dst, {
    recursive: true,
    filter: src => !src.includes("__pycache__") && !src.includes(".pocketdeploy-data"),
  });
  return dst;
}

async function createStaticSite(dirName, title, color) {
  const dir = join(work, dirName);
  await mkdir(dir, { recursive: true });
  await writeFile(join(dir, "index.html"),
    `<!doctype html>\n<html lang="en">\n<head>\n` +
    `  <meta charset="utf-8">\n  <meta name="viewport" content="width=device-width,initial-scale=1">\n` +
    `  <title>${title}</title>\n` +
    `  <style>body{margin:0;padding:24px;font-family:system-ui,sans-serif;background:${color};color:#10203a;}</style>\n` +
    `</head>\n<body>\n  <h1>${title}</h1>\n  <p>Workspace fixture for ${title}.</p>\n</body>\n</html>\n`);
  return dir;
}

async function createMergeFixtures() {
  const checkOut = execFileSync(exe, ["check", "--json", sample], { encoding: "utf8" });
  const checkJson = JSON.parse(checkOut);
  assert(SHA256_RE.test(checkJson.fingerprint), `Invalid sample fingerprint: ${checkJson.fingerprint}`);
  const fp = checkJson.fingerprint;

  const sameVal = { text: "Bring water" };
  const ffOld = { count: 1 };
  const ffOldHash = recordHash(ffOld, false);
  const noteLocal = { text: "Meet at north gate" };
  const noteIncoming = { text: "Meet at south trailhead" };

  const localBackup = makeBackup(fp, "2026-06-01T10:00:00.000Z", {
    same: { value: sameVal, rev: 1, updatedAt: "2026-06-01T09:00:00.000Z" },
    ff_key: { value: ffOld, rev: 1, updatedAt: "2026-06-01T09:05:00.000Z" },
    note: { value: noteLocal, rev: 1, updatedAt: "2026-06-01T09:10:00.000Z" },
  });
  const incomingBackup = makeBackup(fp, "2026-06-01T10:05:00.000Z", {
    same: { value: sameVal, rev: 1, updatedAt: "2026-06-01T09:00:00.000Z" },
    added_key: { value: { extra: true }, rev: 1, updatedAt: "2026-06-01T09:02:00.000Z" },
    ff_key: { value: { count: 2 }, rev: 2, updatedAt: "2026-06-01T09:20:00.000Z", baseHash: ffOldHash },
    note: { value: noteIncoming, rev: 1, updatedAt: "2026-06-01T09:15:00.000Z" },
  });

  const localPath = join(work, "backup-local.json");
  const incomingPath = join(work, "backup-incoming.json");
  await writeFile(localPath, JSON.stringify(localBackup, null, 2) + "\n");
  await writeFile(incomingPath, JSON.stringify(incomingBackup, null, 2) + "\n");
  return { fp, localPath, incomingPath, noteIncoming };
}

async function getLiveMetaValue(page, label) {
  return page.evaluate(target => {
    const dl = document.getElementById("runtimeLiveMeta");
    if (!dl) return "";
    const dts = Array.from(dl.querySelectorAll("dt"));
    for (const dt of dts) {
      if (dt.textContent.trim() === target) {
        return dt.nextElementSibling?.textContent?.trim() || "";
      }
    }
    return "";
  }, label);
}

const uiFindings = [];

async function testFullStackScanAndRun(browser) {
  const boardDir = await copyFieldBoard();
  const host = await startServer([boardDir]);
  const errors = [];
  const hostCtx = await newIsolatedContext(browser, errors);
  const phoneACtx = await newIsolatedContext(browser, errors, { width: 390, height: 844 });
  const phoneBCtx = await newIsolatedContext(browser, errors, { width: 390, height: 844 });
  let backendPid = null;
  let shareLink = "";

  try {
    const page = await hostCtx.newPage();
    await page.goto(host.url);

    // Backend must NOT auto-start without --trust.
    await page.waitForSelector("#runtimeBtn:not([hidden])");
    assert.equal((await page.locator("#runtimeStateLabel").textContent()).trim(), "Stopped",
      "Expected backend to start in Stopped state without --trust");

    // Open Approval Gate dialog.
    await page.click("#runtimeBtn");
    await page.waitForSelector("#runtimeDialog[open]");
    await page.waitForSelector("#runtimeApproval:not([hidden])");

    const approvalText = await page.locator("#runtimeApprovalMeta").textContent();
    assert(approvalText.includes("server.py"), `Expected server.py in approval command metadata, got: ${approvalText}`);
    assert(!approvalText.includes("[object Object]"), `Approval metadata must not contain [object Object]: ${approvalText}`);
    assert(approvalText.includes("fieldboard.db"), `Approval metadata must display DB path fieldboard.db before first start, got: ${approvalText}`);
    assert(approvalText.includes("python"), `Approval metadata should display python runtime info, got: ${approvalText}`);
    assert.equal((await page.locator("#name").textContent()).trim(), "FieldBoard",
      "Header project name should use manifest name FieldBoard");

    const migText = await page.locator("#runtimeMigrationsList").textContent();
    assert(migText.includes("001_init.sql"), `Expected 001_init.sql in migrations list, got: ${migText}`);
    assert(/[0-9a-f]{12}/i.test(migText), `Expected short SHA-256 checksum in migrations list, got: ${migText}`);

    const boardTitleInput = page.locator('#runtimeEnvInputs input[data-env-key="BOARD_TITLE"]');
    await boardTitleInput.waitFor({ state: "visible" });
    assert.equal(await boardTitleInput.getAttribute("type"), "password",
      "Expected BOARD_TITLE input to use type=password");

    const testTitle = "Team Demo Board";
    await boardTitleInput.fill(testTitle);

    // Verify entered value is never stored in browser storage or URL.
    const leaked = await page.evaluate(val => {
      const checks = [location.href];
      for (let i = 0; i < localStorage.length; i++) {
        const k = localStorage.key(i);
        checks.push(k, localStorage.getItem(k));
      }
      for (let i = 0; i < sessionStorage.length; i++) {
        const k = sessionStorage.key(i);
        checks.push(k, sessionStorage.getItem(k));
      }
      return checks.some(s => String(s || "").includes(val));
    }, testTitle);
    assert.equal(leaked, false, "BOARD_TITLE value leaked to localStorage/sessionStorage/URL");

    // Approve & start backend.
    await page.click("#runtimeStartBtn");
    await page.waitForFunction(() => {
      const badge = document.getElementById("runtimeDialogBadge");
      return badge && badge.textContent.trim() === "Healthy";
    }, undefined, { timeout: 20000 });
    assert.equal((await page.locator("#runtimeStateLabel").textContent()).trim(), "Healthy");

    const pidText = await getLiveMetaValue(page, "PID");
    assert(/^\d+$/.test(pidText), `Expected numeric PID in #runtimeLiveMeta, got: ${pidText}`);
    backendPid = Number(pidText);
    activeBackendPid = backendPid;

    const liveDbText = await getLiveMetaValue(page, "Database");
    assert(liveDbText.includes("fieldboard.db"), `Expected fieldboard.db in live Database row, got: ${liveDbText}`);

    // Wait for migration log line.
    await page.waitForFunction(() => {
      const el = document.getElementById("runtimeLogs");
      return el && el.textContent.includes("Applied migration 001_init.sql");
    }, undefined, { timeout: 10000 });

    // Verify secret-like env value is redacted in logs (never echoed raw).
    const logsText = await page.locator("#runtimeLogs").textContent();
    assert(!logsText.includes(testTitle), `Expected BOARD_TITLE value to be redacted in logs, got: ${logsText}`);

    // Capture live runtime dialog screenshot if visible content is clean (no [object Object]).
    const liveSectionText = await page.locator("#runtimeLive").textContent();
    assert(!liveSectionText.includes("[object Object]"),
      `Unexpected [object Object] in live #runtimeLive: ${liveSectionText}`);
    await page.waitForTimeout(250);
    await page.screenshot({ path: screenshot });

    // Also verify the preview itself on host page shows our custom board title once dialog closes.
    await page.click("#runtimeDialog [data-dismiss]");
    await page.waitForSelector("#runtimeDialog", { state: "hidden" });

    // Start local review and open two independent reviewer contexts.
    await page.click("#solo");
    await page.waitForSelector("#soloPanel:not([hidden])");
    shareLink = await page.locator("#reviewer").getAttribute("href");
    assert(shareLink && shareLink.startsWith("http://127.0.0.1:"), `Invalid share link: ${shareLink}`);

    const phoneA = await phoneACtx.newPage();
    const phoneB = await phoneBCtx.newPage();
    await phoneA.goto(shareLink);
    await phoneB.goto(shareLink);

    const frameA = phoneA.frameLocator("iframe");
    const frameB = phoneB.frameLocator("iframe");
    await frameA.locator("#board-title").waitFor({ state: "visible" });
    await frameB.locator("#board-title").waitFor({ state: "visible" });
    await frameA.locator("#board-title").filter({ hasText: testTitle }).waitFor({ timeout: 10000 });
    await frameB.locator("#board-title").filter({ hasText: testTitle }).waitFor({ timeout: 10000 });

    // phoneA creates "Add dark mode" (Maya, idea).
    await frameA.locator("#item-title").fill("Add dark mode");
    await frameA.locator("#item-category").selectOption("idea");
    await frameA.locator("#item-author").fill("Maya");
    await frameA.locator("#submit-btn").click();
    await frameA.locator(".item-card", { hasText: "Add dark mode" }).waitFor({ timeout: 10000 });

    // phoneB sees "Add dark mode" via unified origin proxy (3s poll), votes +1, adds second item.
    const cardB = frameB.locator(".item-card", { hasText: "Add dark mode" });
    await cardB.waitFor({ timeout: 10000 });
    await cardB.locator(".btn-vote").click();
    await cardB.locator(".btn-vote span", { hasText: "1" }).waitFor({ timeout: 10000 });

    await frameB.locator("#item-title").fill("Test on real iPhone");
    await frameB.locator("#item-category").selectOption("bug");
    await frameB.locator("#item-author").fill("Sam");
    await frameB.locator("#submit-btn").click();
    await frameB.locator(".item-card", { hasText: "Test on real iPhone" }).waitFor({ timeout: 10000 });

    // phoneA sees "Test on real iPhone" and vote count 1 on "Add dark mode".
    await frameA.locator(".item-card", { hasText: "Test on real iPhone" }).waitFor({ timeout: 10000 });
    await frameA.locator(".item-card", { hasText: "Add dark mode" }).locator(".btn-vote span", { hasText: "1" }).waitFor({ timeout: 10000 });

    // Check real iframe load timing fix in guest reviewer diagnostics.
    await phoneA.click("#feedback");
    await phoneA.waitForSelector("dialog[open]");
    await phoneA.locator("#moreContext summary").click();
    await phoneA.check("#includeDiagnostics");
    await phoneA.waitForFunction(() => {
      const el = document.getElementById("diagPreview");
      return el && !el.hidden && /Load time: \d+ ms/.test(el.textContent || "");
    }, undefined, { timeout: 10000 });
    const diagText = await phoneA.locator("#diagPreview").textContent();
    assert(/Load time: \d+ ms/.test(diagText), `Expected real load timing in #diagPreview, got: ${diagText}`);
    await phoneA.click("#close");
    await phoneA.waitForSelector("dialog", { state: "hidden" });

    // Restart backend and verify SQLite persistence & Restarts: 1.
    await page.click("#runtimeBtn");
    await page.waitForSelector("#runtimeDialog[open]");
    await page.click("#runtimeRestartBtn");
    await page.waitForFunction(() => {
      const badge = document.getElementById("runtimeDialogBadge");
      const dl = document.getElementById("runtimeLiveMeta");
      if (!badge || badge.textContent.trim() !== "Healthy" || !dl) return false;
      const dts = Array.from(dl.querySelectorAll("dt"));
      const rDt = dts.find(dt => dt.textContent.trim() === "Restarts");
      return rDt && rDt.nextElementSibling?.textContent?.trim() === "1";
    }, undefined, { timeout: 20000 });

    const newPidText = await getLiveMetaValue(page, "PID");
    assert(/^\d+$/.test(newPidText), `Expected numeric PID after restart, got: ${newPidText}`);
    backendPid = Number(newPidText);
    activeBackendPid = backendPid;

    // Reload phoneA and verify BOTH items and vote count survived restart.
    await phoneA.reload();
    const frameAAfter = phoneA.frameLocator("iframe");
    await frameAAfter.locator(".item-card", { hasText: "Add dark mode" }).locator(".btn-vote span", { hasText: "1" }).waitFor({ timeout: 10000 });
    await frameAAfter.locator(".item-card", { hasText: "Test on real iPhone" }).waitFor({ timeout: 10000 });

    // Stop backend and verify /api/items returns 503 cleanly.
    await page.click("#runtimeStopBtn");
    await page.waitForFunction(() => {
      const badge = document.getElementById("runtimeDialogBadge");
      return badge && badge.textContent.trim() === "Stopped";
    }, undefined, { timeout: 15000 });
    assert.equal((await page.locator("#runtimeStateLabel").textContent()).trim(), "Stopped");

    const previewFrame = phoneA.frames().find(f => f !== phoneA.mainFrame());
    assert(previewFrame, "Expected guest preview iframe to be attached");
    const stoppedStatus = await previewFrame.evaluate(async () => {
      const res = await fetch("/api/items", { cache: "no-store" });
      return res.status;
    });
    assert.equal(stoppedStatus, 503, `Expected /api/items to return 503 when backend stopped, got ${stoppedStatus}`);

    assert.deepEqual(errors, [], `Unexpected page/network errors in full-stack test: ${errors.join("; ")}`);
    console.log("Passed: Track B full-stack Scan & Run (approval gate, env input hygiene, LAN dual-phone sync, diagnostics timing, SQLite restart persistence, clean stop)");
  } finally {
    await phoneACtx.close();
    await phoneBCtx.close();
    await hostCtx.close();
    await host.stop();
  }

  // Verify invitation URL is unreachable and zero orphaned server.py remains.
  if (shareLink) {
    await waitForUnreachable(shareLink);
  }
  if (backendPid) {
    const exited = await waitForPidExit(backendPid, 6000);
    assert(exited, `Orphaned backend process PID ${backendPid} is still running after host stopped`);
    activeBackendPid = null;
  }
  console.log("Passed: Track B teardown (share link unreachable, no orphaned backend PID)");
}

async function testWorkspace(browser) {
  const alpha = await createStaticSite("site-alpha", "Site Alpha", "#eef4ff");
  const beta = await createStaticSite("site-beta", "Site Beta", "#eefbf3");
  const gamma = await createStaticSite("site-gamma", "Site Gamma", "#fff7e8");

  const host = await startServer([alpha, beta, gamma, sample]);
  const errors = [];
  const ctx = await newIsolatedContext(browser, errors);
  let retiredShareLink = "";

  try {
    const page = await ctx.newPage();
    await page.goto(host.url);
    await page.waitForSelector("#workspaceBtn:not([hidden])");
    assert.equal((await page.locator("#workspaceCount").textContent()).trim(), "1 / 4");

    // Verify all 4 projects listed in #workspaceDialog.
    await page.click("#workspaceBtn");
    await page.waitForSelector("#workspaceDialog[open]");
    const items = page.locator("#workspaceList .workspaceItem");
    assert.equal(await items.count(), 4, "Expected 4 workspace projects listed");
    const listText = await page.locator("#workspaceList").textContent();
    for (const expected of ["site-alpha", "site-beta", "site-gamma", "sample"]) {
      assert(listText.includes(expected), `Expected workspace list to include ${expected}, got: ${listText}`);
    }

    // Switch to Site Beta.
    await items.filter({ hasText: "site-beta" }).locator(".workspaceSwitch").click();
    await page.waitForSelector("#workspaceDialog", { state: "hidden" });
    assert.equal((await page.locator("#workspaceCount").textContent()).trim(), "2 / 4");
    await page.frameLocator("#preview").locator("h1", { hasText: "Site Beta" }).waitFor({ timeout: 10000 });

    // Check zero horizontal overflow at required responsive widths with #workspaceBtn visible.
    await assertNoOverflow(page, [320, 390, 690, 801, 1024, 1280], "Workspace dashboard");
    await page.setViewportSize({ width: 1280, height: 800 });
    assert(await page.locator("#workspaceBtn").isVisible(), "Expected #workspaceBtn visible at 1280px");

    // Start local review on Site Beta, then switch to Site Gamma -> share link retired.
    await page.click("#solo");
    await page.waitForSelector("#soloPanel:not([hidden])");
    retiredShareLink = await page.locator("#reviewer").getAttribute("href");
    assert(retiredShareLink, "Expected active local review link on Site Beta");

    await page.click("#workspaceBtn");
    await page.waitForSelector("#workspaceDialog[open]");
    await items.filter({ hasText: "site-gamma" }).locator(".workspaceSwitch").click();
    await page.waitForSelector("#workspaceDialog", { state: "hidden" });
    await page.frameLocator("#preview").locator("h1", { hasText: "Site Gamma" }).waitFor({ timeout: 10000 });
    assert.equal(await page.locator("#soloPanel").isHidden(), true,
      "Expected local review panel to close after switching projects");
    await waitForUnreachable(retiredShareLink);

    // Remove Site Gamma -> count drops to 3 / 3.
    await page.click("#workspaceBtn");
    await page.waitForSelector("#workspaceDialog[open]");
    await items.filter({ hasText: "site-gamma" }).locator(".workspaceRemove").click();
    await page.waitForFunction(() => document.querySelectorAll("#workspaceList .workspaceItem").length === 3);
    assert.equal((await page.locator("#workspaceCount").textContent()).trim(), "3 / 3");
    await page.click("#workspaceDialog [data-dismiss]");
    assert.equal((await page.locator("#workspaceCount").textContent()).trim(), "3 / 3");

    assert.deepEqual(errors, [], `Unexpected page/network errors in workspace test: ${errors.join("; ")}`);
    console.log("Passed: Multi-project workspace (4 sites, switch, responsive widths 320-1280, retire share link on switch, remove to 3/3)");
  } finally {
    await ctx.close();
    await host.stop();
  }
}

async function testDataMergeUI(browser, mergeFixtures) {
  const host = await startServer([sample]);
  const errors = [];
  const ctx = await newIsolatedContext(browser, errors);

  try {
    const page = await ctx.newPage();
    await page.goto(host.url);
    await page.waitForSelector("#openExport:not([disabled])");
    await page.click("#openExport");
    await page.waitForSelector("#settings[open]");
    await page.click("#openMergeDialog");
    await page.waitForSelector("#mergeDialog[open]");

    await page.setInputFiles("#mergeLocalFile", mergeFixtures.localPath);
    await page.setInputFiles("#mergeIncomingFile", mergeFixtures.incomingPath);
    await page.waitForSelector("#mergeResult:not([hidden])");

    const summaryText = await page.locator("#mergeSummary").textContent();
    assert(summaryText.includes("+1 added"), `Expected +1 added in summary, got: ${summaryText}`);
    assert(summaryText.includes("~1 updated"), `Expected ~1 updated in summary, got: ${summaryText}`);
    assert(summaryText.includes("1 unchanged"), `Expected 1 unchanged in summary, got: ${summaryText}`);
    assert(summaryText.includes("1 conflict"), `Expected 1 conflict in summary, got: ${summaryText}`);

    // Download button must remain disabled until conflict is resolved.
    assert.equal(await page.locator("#downloadMergedBtn").isDisabled(), true,
      "Expected download button disabled while conflict is unresolved");

    const conflictCard = page.locator("#mergeConflicts .conflictCard", { hasText: "note" });
    await conflictCard.waitFor({ state: "visible" });
    await conflictCard.getByRole("button", { name: "Use incoming" }).click();
    assert.equal(await page.locator("#downloadMergedBtn").isDisabled(), false,
      "Expected download button enabled after resolving conflict");

    const [dl] = await Promise.all([
      page.waitForEvent("download"),
      page.click("#downloadMergedBtn"),
    ]);
    const outPath = join(work, "merged-from-ui.json");
    await dl.saveAs(outPath);
    const merged = JSON.parse(await readFile(outPath, "utf8"));
    assert.equal(merged.schema, "pocketdeploy-data/v1");
    assert.equal(merged.version, 1);
    assert.equal(merged.conflicts, undefined, "Expected merged backup JSON to have no conflicts field");
    assert.deepEqual(merged.records.note.value, mergeFixtures.noteIncoming,
      "Expected resolved conflict key 'note' to carry incoming value");
    assert.equal(merged.records.added_key.value.extra, true);
    assert.equal(merged.records.ff_key.value.count, 2);
    assert.equal(merged.records.same.value.text, "Bring water");

    // Changing either picker must immediately clear previous merge results & disable download button.
    const invalidJsonPath = join(work, "bad-backup.json");
    await writeFile(invalidJsonPath, "{not-valid-json");
    await page.setInputFiles("#mergeIncomingFile", invalidJsonPath);
    await page.locator("#mergeError:not([hidden])").waitFor();
    assert.equal(await page.locator("#downloadMergedBtn").isDisabled(), true,
      "Expected download button disabled when incoming file changes to invalid JSON");
    assert.equal(await page.locator("#mergeResult").isHidden(), true,
      "Expected stale merge result hidden on incoming file reset");

    assert.deepEqual(errors, [], `Unexpected page/network errors in merge UI test: ${errors.join("; ")}`);
    console.log("Passed: Portable data backup merge UI (+1 added, ~1 updated, 1 unchanged, 1 conflict resolved, stale reset)");
  } finally {
    await ctx.close();
    await host.stop();
  }
}

async function testWorkspaceNoteRowIsolationAndFocus(browser) {
  const siteA = await createStaticSite("iso-alpha", "Isolation Alpha", "#f4f6ff");
  const siteB = await createStaticSite("iso-beta", "Isolation Beta", "#f6fff8");
  const host = await startServer([siteA, siteB]);
  const errors = [];
  const ctx = await newIsolatedContext(browser, errors);
  try {
    const page = await ctx.newPage();
    await page.goto(host.url);
    await page.waitForSelector("#workspaceBtn:not([hidden])");

    // Collect note #1 (id=1, marked spot, 390x844) on Alpha.
    await page.click("#solo");
    await page.locator("#reviewer").waitFor();
    const [guestA] = await Promise.all([ctx.waitForEvent("page"), page.click("#reviewer")]);
    await guestA.setViewportSize({ width: 390, height: 844 });
    await guestA.tap("#feedback");
    await guestA.fill("#message", "Alpha note 1 unique text");
    await guestA.tap("#mark");
    await guestA.locator("#pick").tap({ position: { x: 80, y: 80 } });
    await guestA.keyboard.press("Escape");
    await guestA.tap("#feedback");
    await guestA.tap("#send");
    await guestA.getByText("Note sent to the host").waitFor();
    await guestA.close();
    await page.waitForFunction(() => document.getElementById("count")?.textContent === "1");

    // Switch to Beta and collect note #1 (also id=1, NO marked spot, 768x1024).
    await page.click("#workspaceBtn");
    await page.waitForSelector("#workspaceDialog[open]");
    await page.locator("#workspaceList .workspaceItem", { hasText: "iso-beta" }).locator(".workspaceSwitch").click();
    await page.waitForSelector("#workspaceDialog", { state: "hidden" });
    await page.waitForFunction(() => document.getElementById("count")?.textContent === "0");

    await page.click("#solo");
    await page.locator("#reviewer").waitFor();
    const [guestB] = await Promise.all([ctx.waitForEvent("page"), page.click("#reviewer")]);
    await guestB.setViewportSize({ width: 768, height: 1024 });
    await guestB.tap("#feedback");
    await guestB.fill("#message", "Beta note 1 unique text");
    await guestB.tap("#send");
    await guestB.getByText("Note sent to the host").waitFor();
    await guestB.close();
    await page.waitForFunction(() => document.getElementById("count")?.textContent === "1");

    // Switch back Beta -> Alpha and back again -> row text/dimensions/spot must never leak across note id=1.
    await page.click("#workspaceBtn");
    await page.locator("#workspaceList .workspaceItem", { hasText: "iso-alpha" }).locator(".workspaceSwitch").click();
    await page.waitForSelector("#workspaceDialog", { state: "hidden" });
    await page.locator("#notes p", { hasText: "Alpha note 1 unique text" }).waitFor();
    assert.equal(await page.locator("#notes button[aria-pressed]").count(), 1,
      "Expected Alpha note id=1 marked-spot button preserved");

    // Check keyboard focus survives 2s polling while #workspaceDialog is open.
    await page.click("#workspaceBtn");
    await page.waitForSelector("#workspaceDialog[open]");
    const betaSwitch = page.locator("#workspaceList .workspaceItem", { hasText: "iso-beta" }).locator(".workspaceSwitch");
    await betaSwitch.focus();
    await page.waitForTimeout(2400);
    const keptFocus = await page.evaluate(() => {
      const el = document.activeElement;
      return Boolean(el && el.classList.contains("workspaceSwitch") && el.closest("li")?.textContent?.includes("iso-beta"));
    });
    assert.equal(keptFocus, true, "Expected focused workspace Switch button to retain focus across 2s poll");
    await page.click("#workspaceDialog [data-dismiss]");

    assert.deepEqual(errors, [], `Unexpected errors in workspace note isolation test: ${errors.join("; ")}`);
    console.log("Passed: Workspace note row isolation across shared IDs + keyboard focus survival across 2s polls");
  } finally {
    await ctx.close();
    await host.stop();
  }
}

async function testGoogleAuthGateAndBoundedRestartRecovery(browser) {
  // Part A: Google OAuth profile check display + backendEnvKeys-only prompt + allowUnconfiguredAuth gate.
  const oauthDir = await copyFieldBoard();
  await rm(join(oauthDir, ".pocketdeploy-data"), { recursive: true, force: true });
  const manifestPath = join(oauthDir, "pocketdeploy.json");
  const rawManifest = JSON.parse(await readFile(manifestPath, "utf8"));
  rawManifest.name = "OAuthGateBoard";
  rawManifest.auth = {
    provider: "google-oauth",
    clientIdEnv: "PD_E2E_GOOGLE_CLIENT_ID",
    clientSecretEnv: "PD_E2E_GOOGLE_CLIENT_SECRET",
    allowedOrigins: ["http://localhost:3000"],
  };
  await writeFile(manifestPath, JSON.stringify(rawManifest, null, 2) + "\n");

  const hostA = await startServer([oauthDir]);
  const errorsA = [];
  const ctxA = await newIsolatedContext(browser, errorsA);
  try {
    const page = await ctxA.newPage();
    await page.goto(hostA.url);
    await page.waitForSelector("#runtimeBtn:not([hidden])");
    await page.click("#runtimeBtn");
    await page.waitForSelector("#runtimeDialog[open]");

    await page.waitForSelector("#runtimeGoogleBlock:not([hidden])");
    const googleText = await page.textContent("#runtimeGoogleBlock");
    assert(googleText.includes("Unconfigured"), `Expected Unconfigured badge, got: ${googleText}`);
    assert(googleText.includes("PD_E2E_GOOGLE_CLIENT_ID"), `Expected missing client ID env displayed, got: ${googleText}`);

    // Password inputs prompt ONLY backendEnvKeys (BOARD_TITLE), NOT Google OAuth client secrets.
    const envKeys = await page.locator('#runtimeEnvInputs input[data-env-key]').evaluateAll(els => els.map(e => e.dataset.envKey));
    assert.deepEqual(envKeys, ["BOARD_TITLE"], `Expected only BOARD_TITLE in runtime inputs, got ${JSON.stringify(envKeys)}`);
    const hostEnvText = await page.textContent("#runtimeHostEnvList");
    assert(hostEnvText.includes("PD_E2E_GOOGLE_CLIENT_ID"), `Expected Google OAuth key shown read-only in host env list, got: ${hostEnvText}`);

    // Starting without checking fallback must surface explicit 400 error and keep backend Stopped.
    await page.click("#runtimeStartBtn");
    await page.locator("#runtimeError:not([hidden])").waitFor();
    const gateErr = await page.textContent("#runtimeError");
    assert(/Google sign-in/i.test(gateErr), `Expected Google sign-in error, got: ${gateErr}`);
    assert.equal((await page.textContent("#runtimeDialogBadge")).trim(), "Stopped");

    // Enabling local dev fallback allows starting cleanly.
    await page.check("#runtimeAllowAuthCheckbox");
    await page.fill('#runtimeEnvInputs input[data-env-key="BOARD_TITLE"]', "Local Auth Bypass");
    await page.click("#runtimeStartBtn");
    await page.waitForFunction(() => document.getElementById("runtimeDialogBadge")?.textContent?.trim() === "Healthy", undefined, { timeout: 15000 });
    await page.click("#runtimeStopBtn");
    await page.waitForFunction(() => document.getElementById("runtimeDialogBadge")?.textContent?.trim() === "Stopped", undefined, { timeout: 10000 });
    assert.deepEqual(errorsA, [], `Unexpected errors in OAuth gate test: ${errorsA.join("; ")}`);
  } finally {
    await ctxA.close();
    await hostA.stop();
  }

  // Part B: Bounded on-failure auto-restart recovery surfaced cleanly in #runtimeLiveMeta.
  const crashDir = join(work, "crash-recovery-app");
  await mkdir(join(crashDir, "public"), { recursive: true });
  await writeFile(join(crashDir, "public", "index.html"), "<!doctype html><h1>Crash Recovery App</h1>\n");
  await writeFile(join(crashDir, "server.py"), `import http.server, os, sys, threading, time
PORT = int(os.environ.get("PORT", "0"))
MARKER = os.path.join(os.getcwd(), ".crashed_once")
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b"ok")
    def log_message(self, *args): pass
srv = http.server.ThreadingHTTPServer(("127.0.0.1", PORT), H)
def trigger_crash():
    time.sleep(0.25)
    os._exit(1)
if not os.path.exists(MARKER):
    with open(MARKER, "w") as f: f.write("1")
    threading.Thread(target=trigger_crash, daemon=True).start()
srv.serve_forever()
`);
  await writeFile(join(crashDir, "pocketdeploy.json"), JSON.stringify({
    schema: "pocketdeploy-app/v1",
    version: 1,
    name: "RecoveryApp",
    frontend: { dir: "public" },
    backend: {
      runtime: "python",
      minVersion: "3.10",
      command: ["python3", "server.py"],
      cwd: ".",
      apiPrefixes: ["/api"],
      healthPath: "/api/health",
      healthTimeoutSec: 10,
      restartPolicy: "on-failure",
    },
    database: { type: "none" },
    auth: { provider: "none" },
  }, null, 2));

  const hostB = await startServer([crashDir]);
  const errorsB = [];
  const ctxB = await newIsolatedContext(browser, errorsB);
  try {
    const page = await ctxB.newPage();
    await page.goto(hostB.url);
    await page.click("#runtimeBtn");
    await page.waitForSelector("#runtimeDialog[open]");
    await page.click("#runtimeStartBtn");
    await page.waitForFunction(() => {
      const meta = document.getElementById("runtimeLiveMeta")?.textContent || "";
      const badge = document.getElementById("runtimeDialogBadge")?.textContent?.trim();
      return badge === "Healthy" && meta.includes("1 / 3");
    }, undefined, { timeout: 15000 });
    const autoRestartsVal = await getLiveMetaValue(page, "Auto-restarts");
    assert.equal(autoRestartsVal, "1 / 3", `Expected Auto-restarts 1 / 3, got: ${autoRestartsVal}`);
    await page.click("#runtimeStopBtn");
    await page.waitForFunction(() => document.getElementById("runtimeDialogBadge")?.textContent?.trim() === "Stopped", undefined, { timeout: 10000 });
    assert.deepEqual(errorsB, [], `Unexpected errors in crash recovery test: ${errorsB.join("; ")}`);
    console.log("Passed: Google OAuth unconfigured gate + backendEnvKeys separation + bounded on-failure auto-restart recovery");
  } finally {
    await ctxB.close();
    await hostB.stop();
  }
}

async function testMcpAndCli(mergeFixtures) {
  // 1. CLI: manifest check --json examples/fullstack-board
  const manOut = execFileSync(exe, ["manifest", "check", "--json", fieldBoardSrc], { encoding: "utf8" });
  const manJson = JSON.parse(manOut);
  assert.equal(manJson.valid, true, `Expected valid manifest, got: ${manOut}`);
  assert.equal(manJson.name, "FieldBoard");

  // 2. CLI: data merge --local ... --incoming ... --json
  const mergeRes = spawnSync(exe, [
    "data", "merge",
    "--local", mergeFixtures.localPath,
    "--incoming", mergeFixtures.incomingPath,
    "--json",
  ], { encoding: "utf8" });
  assert.equal(mergeRes.status, 0, `Expected exit 0 from data merge, got ${mergeRes.status}: ${mergeRes.stderr}`);
  const mergeJson = JSON.parse(mergeRes.stdout);
  assert.equal(mergeJson.added, 1);
  assert.equal(mergeJson.updated, 1);
  assert.equal(mergeJson.unchanged, 1);
  assert.equal(mergeJson.conflicts.length, 1);
  assert.equal(mergeJson.conflicts[0].key, "note");

  // 3. MCP stdio JSON-RPC end-to-end
  const mcp = spawn(exe, ["mcp"], {
    windowsHide: true,
    stdio: ["pipe", "pipe", "pipe"],
  });
  let stderrText = "";
  mcp.stderr.on("data", chunk => { stderrText += chunk.toString(); });
  const rl = createInterface({ input: mcp.stdout });
  const pending = new Map();
  let unexpectedResponse = null;
  rl.on("line", line => {
    const trimmed = line.trim();
    if (!trimmed) return;
    const msg = JSON.parse(trimmed);
    const waiter = pending.get(msg.id);
    if (waiter) {
      pending.delete(msg.id);
      waiter(msg);
    } else {
      unexpectedResponse = msg;
    }
  });

  function sendRpc(id, method, params) {
    return new Promise((resolveRpc, rejectRpc) => {
      const timer = setTimeout(() => {
        pending.delete(id);
        rejectRpc(Error(`MCP timeout waiting for ${method} (id=${id})`));
      }, 10000);
      pending.set(id, msg => {
        clearTimeout(timer);
        resolveRpc(msg);
      });
      mcp.stdin.write(JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n");
    });
  }

  try {
    const initResp = await sendRpc(1, "initialize", {
      protocolVersion: "2024-11-05",
      capabilities: {},
      clientInfo: { name: "fullstack-e2e", version: "1.0.0" },
    });
    assert.equal(initResp.error, undefined, `initialize failed: ${JSON.stringify(initResp)}`);
    assert.equal(initResp.result.serverInfo.name, "pocketdeploy");

    // Notification must not produce a response.
    mcp.stdin.write(JSON.stringify({ jsonrpc: "2.0", method: "notifications/initialized" }) + "\n");

    const listResp = await sendRpc(2, "tools/list", {});
    assert.equal(listResp.error, undefined, `tools/list failed: ${JSON.stringify(listResp)}`);
    const toolNames = listResp.result.tools.map(t => t.name).sort();
    assert.deepEqual(toolNames, [
      "bundle_offline_html",
      "check_site",
      "deploy_site",
      "validate_manifest",
      "verify_packet",
    ], `Unexpected MCP tools: ${JSON.stringify(toolNames)}`);

    const valResp = await sendRpc(3, "tools/call", {
      name: "validate_manifest",
      arguments: { path: fieldBoardSrc },
    });
    assert.equal(valResp.error, undefined, `validate_manifest RPC error: ${JSON.stringify(valResp)}`);
    assert(!valResp.result.isError, `validate_manifest returned isError: ${JSON.stringify(valResp.result)}`);
    const valPayload = JSON.parse(valResp.result.content[0].text);
    assert.equal(valPayload.valid, true);

    const deployResp = await sendRpc(4, "tools/call", {
      name: "deploy_site",
      arguments: { sitePath: sample, target: "cloud-run" },
    });
    assert.equal(deployResp.error, undefined, `deploy_site RPC error: ${JSON.stringify(deployResp)}`);
    assert(!deployResp.result.isError, `deploy_site returned isError: ${JSON.stringify(deployResp.result)}`);
    const deployPayload = JSON.parse(deployResp.result.content[0].text);
    assert.equal(deployPayload.requiresAuthorization, true);
    assert.equal(deployPayload.status, "awaiting_authorization");
    assert.equal(deployPayload.url, "");

    assert.equal(unexpectedResponse, null, `Unexpected extra MCP response: ${JSON.stringify(unexpectedResponse)}`);
  } finally {
    rl.close();
    mcp.stdin.end();
    await once(mcp, "close").catch(() => {});
    if (mcp.exitCode === null && !mcp.killed) mcp.kill();
  }
  assert.equal(stderrText.trim(), "", `Unexpected MCP stderr: ${stderrText}`);
  console.log("Passed: CLI (manifest check, data merge) and MCP stdio JSON-RPC (initialize, tools/list, validate_manifest, deploy_site gate)");
}

let activeBackendPid = null;
let browser;
try {
  const ver = execFileSync(exe, ["--version"], { encoding: "utf8" }).trim();
  console.log(`Testing against ${ver} (${exe})`);
  assert(/^PocketDeploy \S+/.test(ver), `Expected PocketDeploy version string, got: ${ver}`);

  const mergeFixtures = await createMergeFixtures();
  browser = await chromium.launch();
  await testFullStackScanAndRun(browser);
  await testGoogleAuthGateAndBoundedRestartRecovery(browser);
  await testWorkspace(browser);
  await testWorkspaceNoteRowIsolationAndFocus(browser);
  await testDataMergeUI(browser, mergeFixtures);
  await testMcpAndCli(mergeFixtures);

  const shotInfo = await stat(screenshot);
  assert(shotInfo.size > 0, "fullstack-runtime.png is empty");

  if (uiFindings.length > 0) {
    console.warn("UI findings detected (non-fatal in this probe):");
    for (const f of uiFindings) console.warn("  - " + f);
  }
  console.log("All v0.4.0 full-stack, workspace, merge UI, CLI & MCP checks passed.");
} catch (err) {
  console.error("Test failed:", err);
  process.exitCode = 1;
} finally {
  await browser?.close();
  if (activeBackendPid) {
    try { process.kill(activeBackendPid); } catch { /* already exited */ }
    await waitForPidExit(activeBackendPid, 3000);
  }
  await rm(work, { recursive: true, force: true, maxRetries: 5, retryDelay: 250 }).catch(err => {
    console.warn("Temp cleanup warning:", err.message);
  });
}
