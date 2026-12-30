// End-to-end checks for PocketDeploy v0.3.0 features on loopback.
import assert from "node:assert/strict";
import { execFileSync, spawn, spawnSync } from "node:child_process";
import { once } from "node:events";
import { createServer } from "node:http";
import { cp, mkdir, mkdtemp, readFile, rm, stat, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { fileURLToPath, pathToFileURL } from "node:url";
import { chromium } from "playwright";

const root = fileURLToPath(new URL("../../", import.meta.url));
const exe = process.argv[2] ? resolve(process.argv[2])
  : join(root, process.platform === "win32" ? "pocketdeploy.exe" : "pocketdeploy");
const sample = join(root, "internal", "web", "sample");
const work = await mkdtemp(join(tmpdir(), "pocketdeploy-features-"));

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

async function newIsolatedContext(browser, errors) {
  const ctx = await browser.newContext({ hasTouch: true, viewport: { width: 1280, height: 800 } });
  ctx.setDefaultTimeout(10000);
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

async function download(page, selector, filename) {
  const [file] = await Promise.all([page.waitForEvent("download"), page.click(selector)]);
  const path = join(work, filename);
  await file.saveAs(path);
  return path;
}

async function waitRaf(page, count = 2) {
  await page.evaluate(n => new Promise(resolve => {
    let left = n;
    const tick = () => (--left <= 0 ? resolve() : requestAnimationFrame(tick));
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

async function createFixtures() {
  const build1 = join(work, "fixture-b1");
  await mkdir(build1, { recursive: true });
  await writeFile(join(build1, "logo.svg"),
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32" width="32" height="32">` +
    `<rect width="32" height="32" rx="8" fill="#274fea"/><circle cx="16" cy="16" r="8" fill="#fff"/></svg>\n`);
  await writeFile(join(build1, "style.css"),
    `body { margin: 0; font-family: system-ui, sans-serif; background: #f4f7fb; color: #182544; padding: 20px; }\n` +
    `.card { background: #fff; border: 1px solid #d5dceb; border-radius: 12px; padding: 16px; }\n` +
    `#priceBtn { margin-top: 12px; padding: 10px 16px; border: 0; border-radius: 8px; background: #274fea; color: #fff; font-weight: 600; }\n`);
  await writeFile(join(build1, "app.js"),
    `const status = document.getElementById("probeStatus");\n` +
    `fetch("/missing-asset.png").catch(() => {});\n` +
    `document.getElementById("probeBtn").addEventListener("click", async () => {\n` +
    `  try {\n` +
    `    const res = await fetch("/missing-probe.png?secret=token999");\n` +
    `    status.textContent = "Probe status: " + res.status;\n` +
    `  } catch {\n` +
    `    status.textContent = "Probe failed";\n` +
    `  }\n` +
    `});\n`);
  await writeFile(join(build1, "index.html"),
    `<!doctype html>\n<html lang="en">\n<head>\n  <meta charset="utf-8">\n` +
    `  <meta name="viewport" content="width=device-width, initial-scale=1">\n` +
    `  <title>Hike Fixture</title>\n` +
    `  <link rel="stylesheet" href="style.css">\n` +
    `  <script src="app.js" defer></script>\n</head>\n<body>\n` +
    `  <main class="card">\n    <img src="logo.svg" alt="Fixture logo" width="32" height="32">\n` +
    `    <h1 id="headline">Hike Planner v1</h1>\n` +
    `    <p>Check route context and diagnostics.</p>\n` +
    `    <button id="priceBtn" type="button">Check price</button>\n` +
    `    <button id="probeBtn" type="button">Trigger missing probe</button>\n` +
    `    <p id="probeStatus">Idle</p>\n  </main>\n</body>\n</html>\n`);

  const build2 = join(work, "fixture-b2");
  await cp(build1, build2, { recursive: true });
  await writeFile(join(build2, "trail-map.svg"),
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 80 40" width="80" height="40">` +
    `<path d="M5 30 Q 40 5 75 25" stroke="#12714b" stroke-width="4" fill="none"/></svg>\n`);
  const updatedHtml = (await readFile(join(build2, "index.html"), "utf8"))
    .replace("Hike Planner v1", "Hike Planner v2")
    .replace("</main>", `  <img src="trail-map.svg" alt="Trail map" width="80" height="40">\n  </main>`);
  await writeFile(join(build2, "index.html"), updatedHtml);

  const unrelatedDir = join(work, "unrelated");
  await mkdir(unrelatedDir, { recursive: true });
  await writeFile(join(unrelatedDir, "different.html"),
    `<!doctype html>\n<html lang="en"><head><meta charset="utf-8"><title>Different Site</title></head>` +
    `<body><h1>Completely Different Project</h1><p>Unrelated fingerprint.</p></body></html>\n`);

  return { build1, build2, unrelatedDir, differentHtml: join(unrelatedDir, "different.html") };
}

async function testGuestCompareAndPacket(browser, fixtures) {
  const srv = await startServer([fixtures.build1]);
  const errors = [];
  const ctx = await newIsolatedContext(browser, errors);
  try {
    const host = await ctx.newPage();
    const app = host.frameLocator("#preview");
    await host.goto(srv.url);
    await app.locator("#headline").getByText("Hike Planner v1").waitFor();

    // Section 1: Guest route, category, steps & opt-in diagnostics.
    await host.locator("#solo").press("Enter");
    await host.locator("#reviewer").waitFor();
    const [guest] = await Promise.all([ctx.waitForEvent("page"), host.locator("#reviewer").press("Enter")]);
    await guest.setViewportSize({ width: 390, height: 844 });
    const priceBtn = guest.frameLocator("iframe").locator("#priceBtn");
    await priceBtn.waitFor();
    // Wait briefly so the initial /missing-asset.png 404 is recorded before note 1.
    await guest.waitForTimeout(300);

    await guest.tap("#feedback");
    await guest.locator("#moreContext summary").tap();

    const note1Message = "Price button clips on hike route";
    const note1RouteRaw = "https://evil.example.com/hike?secret=token123#section";
    const note1Steps = "1. Open hike\n2. Scroll down";

    await guest.fill("#message", note1Message);
    await guest.fill("#route", note1RouteRaw);
    const routePreviewText = await guest.textContent("#routePreview");
    assert(routePreviewText.includes("/hike"), `Expected /hike in route preview, got: ${routePreviewText}`);
    assert(!routePreviewText.includes("secret=token123"), "Route preview leaked query string");
    assert(!routePreviewText.includes("#section"), "Route preview leaked fragment");
    assert(!routePreviewText.includes("evil.example.com"), "Route preview leaked origin");

    await guest.selectOption("#category", "visual");
    await guest.fill("#steps", note1Steps);
    assert.equal(await guest.isChecked("#includeDiagnostics"), false);

    // Mark a spot on #pick, rotate to 844x390, verify all draft fields survive.
    await guest.tap("#mark");
    const frame = await guest.locator("iframe").boundingBox();
    const btnBox = await priceBtn.boundingBox();
    const markX = Math.round(btnBox.x + btnBox.width * 0.5 - frame.x);
    const markY = Math.round(btnBox.y + btnBox.height * 0.5 - frame.y);
    await guest.locator("#pick").tap({ position: { x: markX, y: markY } });
    await guest.getByText("Move spot").waitFor();
    await guest.keyboard.press("Escape");

    await guest.setViewportSize({ width: 844, height: 390 });
    await guest.tap("#feedback");
    assert.equal(await guest.inputValue("#message"), note1Message);
    assert.equal(await guest.inputValue("#route"), note1RouteRaw);
    assert.equal(await guest.inputValue("#category"), "visual");
    assert.equal(await guest.inputValue("#steps"), note1Steps);
    assert(await guest.getByText("Move spot").isVisible(), "Move spot did not survive rotation");
    assert.equal(await guest.isChecked("#includeDiagnostics"), false);

    // Send note 1 with diagnostics unchecked.
    await guest.tap("#send");
    await guest.getByText("Note sent to the host").waitFor();

    // Verify note 1 on host API omits diagnostics even though /missing-asset.png 404'd.
    const stateAfter1 = await host.evaluate(() => fetch("/api/state").then(r => r.json()));
    assert.equal(stateAfter1.notes.length, 1);
    const apiNote1 = stateAfter1.notes[0];
    assert.equal(apiNote1.message, note1Message);
    assert.equal(apiNote1.route, "/hike");
    assert.equal(apiNote1.category, "visual");
    assert.equal(apiNote1.steps, note1Steps);
    assert.equal(apiNote1.width, frame.width);
    assert.equal(apiNote1.height, frame.height);
    assert.deepEqual(apiNote1.spot, { x: markX, y: markY });
    assert(!("diagnostics" in apiNote1) && apiNote1.diagnostics === undefined,
      "Note 1 unexpectedly included diagnostics when checkbox was unchecked");

    // Draft fields cleared and #moreContext collapsed after send.
    await guest.tap("#feedback");
    assert.equal(await guest.inputValue("#message"), "");
    assert.equal(await guest.inputValue("#route"), "");
    assert.equal(await guest.inputValue("#category"), "");
    assert.equal(await guest.inputValue("#steps"), "");
    assert.equal(await guest.evaluate(() => document.getElementById("moreContext").open), false);
    assert.equal(await guest.isChecked("#includeDiagnostics"), false);
    await guest.keyboard.press("Escape");

    // Trigger a live 404 with a query string and send note 2 with opt-in diagnostics + XSS payload.
    await guest.frameLocator("iframe").locator("#probeBtn").click();
    await guest.frameLocator("iframe").locator("#probeStatus").getByText("Probe status: 404").waitFor();
    await guest.waitForTimeout(1100); // Respect server's 1s note cooldown.

    const note2Message = 'Missing probe asset <img src=x onerror="window.__xss=1">';
    await guest.tap("#feedback");
    await guest.locator("#moreContext summary").tap();
    await guest.fill("#message", note2Message);
    await guest.check("#includeDiagnostics");
    await guest.locator("#diagPreview").getByText("/missing-probe.png").waitFor();
    const diagPreviewText = await guest.textContent("#diagPreview");
    assert(diagPreviewText.includes("404 /missing-probe.png"), `Unexpected diag preview: ${diagPreviewText}`);
    assert(!diagPreviewText.includes("secret=token999"), "Diagnostics preview leaked query string");
    assert(!diagPreviewText.includes("?"), "Diagnostics preview contained query delimiter");

    await guest.tap("#send");
    await guest.getByText("Note sent to the host").waitFor();
    await guest.close();

    // Verify host renders note metadata cleanly with zero XSS.
    const noteRows = host.locator("#notes > li");
    await noteRows.nth(1).waitFor();
    assert.equal(await host.evaluate(() => window.__xss), undefined, "XSS executed on host dashboard");
    assert.equal(await host.locator("#notes img").count(), 0, "Unexpected injected <img> inside #notes");

    const visualTag = host.locator("#notes .noteTag.cat-visual");
    assert.equal(await visualTag.textContent(), "Visual");
    assert.equal(await host.locator("#notes .noteRoute").textContent(), "/hike");
    assert((await host.locator("#notes .noteSteps").textContent()).includes("Steps"));
    assert((await host.locator("#notes .stepsText").textContent()).includes("1. Open hike"));

    const diagDetails = host.locator("#notes details.noteDiag");
    assert.equal(await diagDetails.count(), 1, "Only note 2 should render diagnostics");
    await diagDetails.locator("summary").click();
    assert.equal(await diagDetails.evaluate(el => el.open), true);
    const diagBodyText = await diagDetails.locator(".diagBody").textContent();
    assert(diagBodyText.includes("404 /missing-probe.png"), `Missing probe path in host diagnostics: ${diagBodyText}`);
    assert(!diagBodyText.includes("secret=token999"), "Host diagnostics leaked query string");

    // Verify <details> stays open across at least 3s (surviving 2s poll).
    await host.waitForTimeout(3200);
    assert.equal(await diagDetails.evaluate(el => el.open), true, "Open diagnostics <details> collapsed on poll");

    // Responsive overflow checks with rich notes rendered.
    await assertNoOverflow(host, [320, 390, 690, 801, 1024, 1280], "Dashboard with notes");
    await host.click("#end");
    await host.locator("#solo").waitFor();

    // Verify note 2 diagnostics persisted accurately in API.
    const stateAfter2 = await host.evaluate(() => fetch("/api/state").then(r => r.json()));
    const apiNote2 = stateAfter2.notes.find(n => n.message === note2Message);
    assert(apiNote2 && apiNote2.diagnostics, "Note 2 missing diagnostics on host API");
    assert(apiNote2.diagnostics.failedRequests.some(r => r.path === "/missing-probe.png" && r.status === 404));
    assert(apiNote2.diagnostics.failedRequests.every(r => !r.path.includes("?")));
    console.log("Passed: guest route, category, steps, opt-in diagnostics, XSS safety, and poll-stable <details>");

    // Section 2: Build comparison (Before / After).
    await host.setViewportSize({ width: 1280, height: 800 });
    await host.setInputFiles("#directory", fixtures.build2);
    await host.locator("#updateBuild").click();
    await app.locator("#headline").getByText("Hike Planner v2").waitFor();
    assert.equal(await host.textContent("#build"), "Build 2");

    const compareToggle = host.locator("#compareToggle");
    assert(await compareToggle.isVisible(), "#compareToggle should be visible after Update build");
    await compareToggle.click();

    const diffSummaryText = await host.textContent("#diffSummary");
    assert(diffSummaryText.includes("Build 1 → Build 2"), `Unexpected diff summary: ${diffSummaryText}`);
    const matchCounts = /\+(\d+)\s+~(\d+)\s+-(\d+)/.exec(diffSummaryText);
    assert(matchCounts && Number(matchCounts[1]) > 0 && Number(matchCounts[2]) > 0,
      `Expected non-zero + and ~ counts in diff summary: ${diffSummaryText}`);

    const prevApp = host.frameLocator("#prevPreview");
    await prevApp.locator("#headline").getByText("Hike Planner v1").waitFor();
    await app.locator("#headline").getByText("Hike Planner v2").waitFor();

    // Click marked note button and verify BOTH #pin and #prevPin align within 1.5px.
    const spotBtn = host.getByRole("button", { name: /Show marked spot at/ });
    await spotBtn.click();
    await host.locator("#pin").waitFor({ state: "visible" });
    await host.locator("#prevPin").waitFor({ state: "visible" });
    await waitRaf(host, 4);

    const alignment = await host.evaluate(() => {
      const read = (pinId, frameId) => {
        const pin = document.getElementById(pinId).getBoundingClientRect();
        const frm = document.getElementById(frameId).getBoundingClientRect();
        return {
          px: pin.x + pin.width / 2,
          py: pin.y + pin.height / 2,
          fx: frm.x,
          fy: frm.y,
          fw: frm.width,
          fh: frm.height,
        };
      };
      return {
        curr: read("pin", "preview"),
        prev: read("prevPin", "prevPreview"),
      };
    });
    for (const [label, m] of [["curr", alignment.curr], ["prev", alignment.prev]]) {
      const expectedX = m.fx + (markX * m.fw) / frame.width;
      const expectedY = m.fy + (markY * m.fh) / frame.height;
      assert(Math.abs(m.px - expectedX) < 1.5, `${label} pin X off by ${(m.px - expectedX).toFixed(2)}px`);
      assert(Math.abs(m.py - expectedY) < 1.5, `${label} pin Y off by ${(m.py - expectedY).toFixed(2)}px`);
    }

    // Narrow viewport Compare tabs (390px and 320px).
    for (const width of [390, 320]) {
      await host.setViewportSize({ width, height: 800 });
      await waitRaf(host);
      const overflow = await host.evaluate(() => document.documentElement.scrollWidth - innerWidth);
      assert(overflow <= 0, `Compare overflow at width ${width}: +${overflow}px`);
      assert(await host.locator("#tabBefore").isVisible(), `#tabBefore hidden at ${width}px`);
      assert(await host.locator("#tabAfter").isVisible(), `#tabAfter hidden at ${width}px`);
      assert(await host.locator("#currSlot").isVisible());
      assert.equal(await host.locator("#prevSlot").isVisible(), false);
      await host.click("#tabBefore");
      await waitRaf(host);
      assert(await host.locator("#prevSlot").isVisible());
      assert.equal(await host.locator("#currSlot").isVisible(), false);
      await host.click("#tabAfter");
      await waitRaf(host);
      assert(await host.locator("#currSlot").isVisible());
      assert.equal(await host.locator("#prevSlot").isVisible(), false);
    }

    // Diff summary chip opens #settings with #diffDetails open listing changed/added files.
    await host.setViewportSize({ width: 1280, height: 800 });
    await host.click("#diffSummary");
    await host.locator("#settings").waitFor({ state: "visible" });
    assert.equal(await host.evaluate(() => document.getElementById("diffDetails").open), true);
    const diffContentText = await host.textContent("#diffContent");
    assert(diffContentText.includes("index.html"), "Diff details missing changed index.html");
    assert(diffContentText.includes("trail-map.svg"), "Diff details missing added trail-map.svg");
    await host.keyboard.press("Escape");
    console.log("Passed: build comparison (Before/After, diff summary, dual pin alignment, mobile tabs)");

    // Section 3 (Part A): Save .pocketreview packet & Markdown report.
    const packetPath = await download(host, "#savePacket", "review.pocketreview");
    const rawPacket = await readFile(packetPath, "utf8");
    const packet = JSON.parse(rawPacket);

    assert.equal(packet.schema, "pocketreview/v1");
    assert.equal(packet.version, 1);
    assert(SHA256_RE.test(packet.project.fingerprint), `Invalid fingerprint: ${packet.project.fingerprint}`);
    for (const forbidden of ["/join/", "pd_", "cookies", "secret=token123", "secret=token999", "Hike Planner", "<!doctype"]) {
      assert(!rawPacket.includes(forbidden), `Packet leaked forbidden content: ${forbidden}`);
    }
    assert.equal(packet.notes.length, 2);
    const pNote1 = packet.notes.find(n => n.message === note1Message);
    const pNote2 = packet.notes.find(n => n.message === note2Message);
    assert(pNote1, "Packet missing note 1");
    assert.equal(pNote1.route, "/hike");
    assert.equal(pNote1.category, "visual");
    assert.equal(pNote1.steps, note1Steps);
    assert.deepEqual(pNote1.spot, { x: markX, y: markY });
    assert.equal(pNote1.diagnostics, undefined, "Note 1 must not include diagnostics in packet");
    assert(pNote2 && pNote2.diagnostics, "Note 2 missing diagnostics in packet");
    assert(pNote2.diagnostics.failedRequests.some(r => r.path === "/missing-probe.png" && r.status === 404));

    const mdPath = await download(host, "#saveNotes", "report.md");
    const md = await readFile(mdPath, "utf8");
    assert(md.includes(packet.project.fingerprint), "Markdown missing fingerprint");
    assert(md.includes("/hike"), "Markdown missing route");
    assert(md.includes("Visual"), "Markdown missing category");
    assert(md.includes("1. Open hike"), "Markdown missing steps");
    assert(md.includes("/missing-probe.png"), "Markdown missing diagnostics");
    assert(!md.includes("/join/"), "Markdown leaked /join/");
    assert(!md.includes("secret=token123"), "Markdown leaked query string from route");
    assert(!md.includes("secret=token999"), "Markdown leaked query string from diagnostics");

    assert.deepEqual(errors, []);
    return { packetPath, packet, note1Message, note2Message, note1Steps, markX, markY };
  } finally {
    await ctx.close();
    await srv.stop();
  }
}

async function testPacketRestoreAndMismatch(browser, fixtures, saved) {
  // Exact match restore on a fresh process serving the matching build snapshot (Build 2).
  const matchSrv = await startServer([fixtures.build2]);
  const errors1 = [];
  const ctx1 = await newIsolatedContext(browser, errors1);
  try {
    const host = await ctx1.newPage();
    await host.goto(matchSrv.url);
    await host.locator("#noNotes").waitFor();
    await host.setInputFiles("#packetFile", saved.packetPath);
    await host.locator("#packetDialog").waitFor({ state: "visible" });
    assert(await host.locator("#packetVerifyStatus.verifyOk").isVisible(), "Expected green match notice");
    assert(await host.locator("#packetRestore").isVisible(), "Expected Restore review button");
    assert.equal(await host.locator("#packetAttach").isVisible(), false);

    await host.click("#packetRestore");
    await host.locator("#packetDialog").waitFor({ state: "hidden" });
    await host.locator("#packetBanner").waitFor({ state: "visible" });
    const bannerClass = await host.locator("#packetBanner").getAttribute("class");
    assert(!bannerClass.includes("mismatch"), `Expected match banner, got class: ${bannerClass}`);
    assert.equal(await host.textContent("#count"), "2");
    assert.equal(await host.locator("#notes .noteTag.cat-visual").textContent(), "Visual");
    assert.equal(await host.locator("#notes .noteRoute").textContent(), "/hike");
    assert((await host.locator("#notes .stepsText").textContent()).includes("1. Open hike"));
    assert(await host.getByRole("button", { name: /Show marked spot at/ }).isVisible());
    assert.deepEqual(errors1, []);
  } finally {
    await ctx1.close();
    await matchSrv.stop();
  }

  // Mismatch detection, Cancel leaves inbox untouched, Attach restores with amber banner.
  const otherSrv = await startServer([fixtures.differentHtml]);
  const errors2 = [];
  const ctx2 = await newIsolatedContext(browser, errors2);
  try {
    const host = await ctx2.newPage();
    await host.goto(otherSrv.url);
    await host.locator("#noNotes").waitFor();

    await host.setInputFiles("#packetFile", saved.packetPath);
    await host.locator("#packetDialog").waitFor({ state: "visible" });
    assert(await host.locator("#packetVerifyStatus.verifyWarn").isVisible(), "Expected mismatch warning");
    assert(await host.locator("#packetAttach").isVisible(), "Expected Attach button on mismatch");
    assert.equal(await host.locator("#packetRestore").isVisible(), false);

    await host.locator("#packetDialog").getByRole("button", { name: "Cancel" }).click();
    await host.locator("#packetDialog").waitFor({ state: "hidden" });
    assert(await host.locator("#noNotes").isVisible(), "Cancel should leave inbox empty");
    assert.equal(await host.textContent("#count"), "0");

    await host.setInputFiles("#packetFile", saved.packetPath);
    await host.locator("#packetDialog").waitFor({ state: "visible" });
    await host.click("#packetAttach");
    await host.locator("#packetDialog").waitFor({ state: "hidden" });
    await host.locator("#packetBanner.mismatch").waitFor({ state: "visible" });
    assert.equal(await host.textContent("#count"), "2");
    assert.deepEqual(errors2, []);
    console.log("Passed: .pocketreview save, privacy check, Markdown report, exact restore, mismatch cancel & attach");
  } finally {
    await ctx2.close();
    await otherSrv.stop();
  }
}

async function testOfflineSingleFileExport(browser) {
  const srv = await startServer([sample]);
  const errors = [];
  const ctx = await newIsolatedContext(browser, errors);
  let defaultHtmlPath;
  let portableHtmlPath;
  try {
    const host = await ctx.newPage();
    await host.goto(srv.url);
    await host.locator("#openExport").waitFor();
    await host.waitForFunction(() => !document.getElementById("openExport").disabled);
    await host.click("#openExport");
    await host.locator("#settings").waitFor({ state: "visible" });

    await host.locator("#compatDetails summary").click();
    assert.equal((await host.textContent("#compatBadge")).trim(), "Ready");
    await host.locator("#compatBody .breakdownGrid").waitFor();

    await host.click("#previewHtmlReport");
    await host.locator("#htmlReportBox").getByText("Status: ready").waitFor();
    const reportText = await host.textContent("#htmlReportBox");
    assert(/\d+ embedded/.test(reportText) && !reportText.includes("0 embedded"),
      `Expected embedded assets in HTML report: ${reportText}`);

    defaultHtmlPath = await download(host, "#exportHtml", "weekend-vote-offline.html");
    await host.check("#portableData");
    const exportHref = await host.locator("#exportHtml").getAttribute("href");
    assert(exportHref.includes("portable=1"), `Expected portable=1 in href, got: ${exportHref}`);
    portableHtmlPath = await download(host, "#exportHtml", "weekend-vote-portable.html");
    assert.deepEqual(errors, []);
  } finally {
    await ctx.close();
    await srv.stop();
  }

  // Test default single-file HTML via file:// with network completely disabled.
  const offlineCtx = await browser.newContext({ hasTouch: true, viewport: { width: 390, height: 844 } });
  await offlineCtx.setOffline(true);
  const offlineErrors = [];
  const offlinePage = await offlineCtx.newPage();
  offlinePage.setDefaultTimeout(8000);
  offlinePage.on("pageerror", e => offlineErrors.push(e.message));
  offlinePage.on("requestfailed", req => offlineErrors.push("failed: " + req.url()));
  await offlinePage.route("**/*", route => {
    const protocol = new URL(route.request().url()).protocol;
    if (protocol === "http:" || protocol === "https:") {
      offlineErrors.push("Blocked network request: " + route.request().url());
      return route.abort();
    }
    return route.continue();
  });
  try {
    await offlinePage.goto(pathToFileURL(defaultHtmlPath).href);
    await offlinePage.getByRole("heading", { name: "Weekend vote" }).waitFor();
    assert(await offlinePage.evaluate(() => document.images.length > 0 &&
      [...document.images].every(img => img.complete && img.naturalWidth > 0)),
      "Offline single-file HTML has broken <img>");
    assert(await offlinePage.evaluate(() => {
      const style = document.querySelector('style[data-pd-src="vote.css"]');
      return Boolean(style) &&
        getComputedStyle(document.documentElement).backgroundColor === "rgb(255, 254, 250)" &&
        getComputedStyle(document.querySelector('button[type="submit"]')).backgroundColor === "rgb(40, 78, 219)";
    }), "Offline single-file HTML did not apply embedded CSS");

    await offlinePage.getByRole("radio", { name: /Forest hike/ }).tap();
    await offlinePage.getByText("Cast vote").tap();
    await offlinePage.getByText("Next voter").tap();
    await offlinePage.getByRole("radio", { name: /Beach day/ }).tap();
    await offlinePage.getByText("Cast vote").tap();
    await offlinePage.getByText("2 votes on this device").waitFor();
    assert.deepEqual(await offlinePage.locator("progress").evaluateAll(bars => bars.map(bar => bar.value)), [0, 1, 1]);

    // Also verify portable HTML retains data over file:// offline after closing and reopening the tab.
    await offlinePage.goto(pathToFileURL(portableHtmlPath).href);
    await offlinePage.evaluate(() => window.PocketDeployData.setRecord("offline_note", { packed: true }));
    await offlinePage.close();
    const reopenedOffline = await offlineCtx.newPage();
    reopenedOffline.setDefaultTimeout(8000);
    reopenedOffline.on("pageerror", e => offlineErrors.push(e.message));
    await reopenedOffline.goto(pathToFileURL(portableHtmlPath).href);
    const retained = await reopenedOffline.evaluate(() => window.PocketDeployData.getRecord("offline_note"));
    assert.equal(retained?.value?.packed, true, "Expected portable data to persist over file:// across tab close/reopen");
    await reopenedOffline.close();

    assert.deepEqual(offlineErrors, []);
  } finally {
    await offlineCtx.close();
  }

  // Test portable single-file HTML served alone on loopback (404 for every other path).
  const htmlBytes = await readFile(portableHtmlPath);
  const requests = [];
  const staticServer = createServer((req, res) => {
    requests.push(req.url);
    if (req.url === "/") {
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
      res.end(htmlBytes);
      return;
    }
    res.writeHead(404);
    res.end("Not found");
  });
  await new Promise(resolveListen => staticServer.listen(0, "127.0.0.1", resolveListen));
  const { port } = staticServer.address();
  const portableUrl = `http://127.0.0.1:${port}/`;

  const portCtx = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const portErrors = [];
  const portPage = await portCtx.newPage();
  portPage.setDefaultTimeout(8000);
  portPage.on("pageerror", e => portErrors.push(e.message));
  portPage.on("requestfailed", req => portErrors.push("failed: " + req.url()));
  await portPage.route("**/*", route => {
    const reqUrl = route.request().url();
    const protocol = new URL(reqUrl).protocol;
    if (reqUrl === portableUrl || protocol === "data:" || protocol === "blob:") {
      return route.continue();
    }
    portErrors.push("Unexpected subresource request: " + reqUrl);
    return route.abort();
  });
  try {
    await portPage.goto(portableUrl);
    const hasShadowToggle = await portPage.evaluate(() => {
      const host = document.getElementById("pd-portable-root");
      const toggle = host?.shadowRoot?.getElementById("pd-toggle");
      if (!toggle) return false;
      toggle.click();
      return !host.shadowRoot.getElementById("pd-panel").hidden;
    });
    assert(hasShadowToggle, "Shadow DOM Data backup control missing or did not open");

    const backup = await portPage.evaluate(() => {
      const api = window.PocketDeployData;
      if (!api) return null;
      api.setRecord("vote_note", { text: "Bring sunscreen" });
      return api.exportBackup();
    });
    assert(backup && backup.schema === "pocketdeploy-data/v1" && backup.version === 1);
    assert(SHA256_RE.test(backup.fingerprint));
    assert.equal(backup.records.vote_note.value.text, "Bring sunscreen");

    await portPage.reload();
    const afterReload = await portPage.evaluate(() => {
      const api = window.PocketDeployData;
      const saved = api.getRecord("vote_note");
      const conflictRes = api.mergeBackups(
        { k: { value: { a: 1 }, rev: 1, updatedAt: "2026-01-01T00:00:00.000Z", deleted: false, baseHash: "" } },
        { k: { value: { a: 2 }, rev: 1, updatedAt: "2026-01-01T00:00:01.000Z", deleted: false, baseHash: "" } },
      );
      const localRec = api.setRecord("ff", { v: 1 });
      const ffRes = api.mergeBackups(
        { ff: localRec },
        { ff: { value: { v: 2 }, rev: 2, updatedAt: new Date(Date.now() + 5000).toISOString(), deleted: false, baseHash: localRec.hash } },
      );
      return {
        savedText: saved?.value?.text,
        conflictCount: conflictRes.conflicts.length,
        conflictKey: conflictRes.conflicts[0]?.key,
        ffConflicts: ffRes.conflicts.length,
        ffValue: ffRes.records.ff?.value?.v,
      };
    });
    assert.equal(afterReload.savedText, "Bring sunscreen", "Portable record did not persist across reload");
    assert.equal(afterReload.conflictCount, 1, "mergeBackups should detect conflict");
    assert.equal(afterReload.conflictKey, "k");
    assert.equal(afterReload.ffConflicts, 0, "Fast-forward merge should have zero conflicts");
    assert.equal(afterReload.ffValue, 2);

    assert.deepEqual(requests, ["/", "/"], `Unexpected subresource requests: ${JSON.stringify(requests)}`);
    assert.deepEqual(portErrors, []);
    console.log("Passed: offline single-file HTML export (file:// offline voting + portable data helper & conflict detection)");
  } finally {
    await portCtx.close();
    await new Promise(resolveClose => staticServer.close(resolveClose));
  }
}

async function testRecheckThisPageAndGuestUncertainRetry(browser, fixtures) {
  const recheckSite = join(work, "recheck-site");
  await cp(fixtures.build1, recheckSite, { recursive: true });
  await writeFile(join(recheckSite, "about.html"),
    `<!doctype html>\n<html lang="en"><head><meta charset="utf-8"><title>About Hike</title></head>` +
    `<body><main><h1 id="aboutTitle">About Hike</h1><p>Route verification page.</p></main></body></html>\n`);

  const srv = await startServer([recheckSite]);
  const errors = [];
  const ctx = await newIsolatedContext(browser, errors);
  try {
    const host = await ctx.newPage();
    await host.goto(srv.url);
    await host.click("#solo");
    await host.locator("#reviewer").waitFor();
    const [guest] = await Promise.all([ctx.waitForEvent("page"), host.click("#reviewer")]);
    await guest.setViewportSize({ width: 390, height: 844 });
    await guest.locator("#feedback").waitFor();

    // Simulate response dropped after server saved the note (flaky Wi-Fi).
    await guest.route("**/_pd/notes", async route => {
      await route.fetch();
      await route.abort("failed");
    }, { times: 1 });

    const noteMsg = "Check uncertain retry note";
    await guest.tap("#feedback");
    await guest.locator("#moreContext summary").tap();
    await guest.fill("#message", noteMsg);
    await guest.fill("#route", "/about.html");
    await guest.tap("#send");

    // Warning & "Retry sending note" remain visible across closing & reopening #feedback.
    await guest.locator("#error").getByText(/Couldn’t confirm delivery/i).waitFor();
    assert.equal((await guest.textContent("#send")).trim(), "Retry sending note");
    await guest.keyboard.press("Escape");
    await guest.tap("#feedback");
    assert(await guest.locator("#error").isVisible(), "Expected uncertain warning to stay visible on reopen");
    assert.equal((await guest.textContent("#send")).trim(), "Retry sending note");

    // Retry with same clientId must deduplicate (host stays at 1 note).
    await guest.waitForTimeout(1100);
    await guest.tap("#send");
    await guest.getByText("Note sent to the host").waitFor();
    await host.waitForFunction(() => document.getElementById("count")?.textContent === "1");

    // Fresh note with the exact same text must create note #2 (idempotency reset after HTTP 200).
    await guest.waitForTimeout(1100);
    await guest.tap("#feedback");
    await guest.fill("#message", noteMsg);
    const [freshResp] = await Promise.all([
      guest.waitForResponse(r => r.url().includes("/_pd/notes") && r.request().method() === "POST"),
      guest.tap("#send"),
    ]);
    const freshText = await freshResp.text();
    assert.equal(freshResp.status(), 200, `Expected 200 for fresh note #2, got ${freshResp.status()} ${freshText}`);
    const freshJson = JSON.parse(freshText);
    assert.equal(freshJson.duplicate, undefined, `Expected fresh note #2 not to be marked duplicate: ${freshText}`);
    const hostState2 = await host.evaluate(() => fetch("/api/state").then(r => r.json()));
    assert.equal(hostState2.notes.length, 2, `Expected server state 2 notes, got ${hostState2.notes.length}; errors=${JSON.stringify(errors)}`);
    await host.waitForFunction(() => document.getElementById("count")?.textContent === "2");
    await guest.close();

    // Click "Recheck this page" on the host note with /about.html route.
    const recheckBtn = host.locator("#notes .recheckNoteBtn").first();
    await recheckBtn.waitFor({ state: "visible" });
    await recheckBtn.click();
    await host.locator("#recheckBanner:not([hidden])").waitFor();
    await host.waitForFunction(() => (document.getElementById("recheckText")?.textContent || "").includes("HTTP 200"));
    const bannerText = await host.textContent("#recheckText");
    assert(bannerText.includes("/about.html"), `Expected route in recheck banner, got: ${bannerText}`);
    assert(bannerText.includes("manual verification"), `Expected honest caveat in recheck banner, got: ${bannerText}`);
    await host.frameLocator("#preview").locator("#aboutTitle").getByText("About Hike").waitFor();
    await host.click("#recheckDismiss");
    await host.locator("#recheckBanner").waitFor({ state: "hidden" });

    assert.deepEqual(errors, [], `Unexpected errors in recheck/retry test: ${errors.join("; ")}`);
    console.log("Passed: guest uncertain delivery sticky warning + clientId retry dedupe + 'Recheck this page'");
  } finally {
    await ctx.close();
    await srv.stop();
  }
}

async function testLiveInboxPacketProtectionAndCliResume(browser, fixtures, saved) {
  const srv = await startServer([fixtures.build2]);
  const errors = [];
  const ctx = await newIsolatedContext(browser, errors);
  try {
    const host = await ctx.newPage();
    await host.goto(srv.url);
    await host.click("#solo");
    await host.locator("#reviewer").waitFor();
    const [guest] = await Promise.all([ctx.waitForEvent("page"), host.click("#reviewer")]);
    await guest.locator("#feedback").waitFor();

    for (const msg of ["Live note 1", "Live note 2"]) {
      await guest.tap("#feedback");
      await guest.fill("#message", msg);
      await guest.tap("#send");
      await guest.getByText("Note sent to the host").waitFor();
      await guest.waitForTimeout(1100);
    }
    await host.waitForFunction(() => document.getElementById("count")?.textContent === "2");

    // Inspect matching packet while live inbox has 2 notes -> shows Save current + Merge + Replace.
    await host.setInputFiles("#packetFile", saved.packetPath);
    await host.locator("#packetDialog[open]").waitFor();
    assert(await host.locator("#packetSaveCurrent").isVisible(), "Expected Save current review button");
    assert(await host.locator("#packetMerge").isVisible(), "Expected Merge with current button");
    assert((await host.textContent("#packetMeta")).includes("2 total"), "Expected Current inbox count in packet dialog");

    // Send 3rd live note while #packetDialog is still open -> dialog invalidates restore/merge actions cleanly.
    await guest.tap("#feedback");
    await guest.fill("#message", "Live note 3 while dialog open");
    await guest.tap("#send");
    await guest.getByText("Note sent to the host").waitFor();
    await host.waitForFunction(() => !document.getElementById("packetError").hidden, undefined, { timeout: 6000 });
    assert.equal(await host.locator("#packetRestore").isDisabled(), true, "Expected Restore disabled after live inbox change");
    assert.equal(await host.locator("#packetMerge").isDisabled(), true, "Expected Merge disabled after live inbox change");
    assert.equal(await host.locator("#packetSaveCurrent").isDisabled(), false, "Expected Save current still enabled");

    // Save current 3-note packet, close dialog, re-inspect & merge with incoming packet (3 + 2 = 5 unique IDs).
    const rescuedPath = await download(host, "#packetSaveCurrent", "rescued-live.pocketreview");
    const rescuedPacket = JSON.parse(await readFile(rescuedPath, "utf8"));
    assert.equal(rescuedPacket.notes.length, 3, "Expected saved packet to include all 3 live notes");

    await host.locator("#packetDialog").getByRole("button", { name: "Cancel" }).click();
    await host.locator("#packetDialog").waitFor({ state: "hidden" });

    await host.setInputFiles("#packetFile", saved.packetPath);
    await host.locator("#packetDialog[open]").waitFor();
    await host.click("#packetMerge");
    await host.locator("#packetDialog").waitFor({ state: "hidden" });
    await host.waitForFunction(() => document.getElementById("count")?.textContent === "5");

    const mergedState = await host.evaluate(() => fetch("/api/state").then(r => r.json()));
    assert.equal(mergedState.notes.length, 5);
    assert.equal(new Set(mergedState.notes.map(n => n.id)).size, 5, "Merged inbox notes must have unique IDs");
    await guest.close();

    assert.deepEqual(errors, [], `Unexpected errors in live inbox packet test: ${errors.join("; ")}`);
  } finally {
    await ctx.close();
    await srv.stop();
  }

  // Verify exact Build 2 + --spa --packet CLI resume restores Build 2 & SPA=true, and Build 3 updates cleanly.
  const build3 = join(work, "fixture-b3");
  await cp(fixtures.build2, build3, { recursive: true });
  await writeFile(join(build3, "index.html"),
    (await readFile(join(fixtures.build2, "index.html"), "utf8")).replace("Hike Planner v2", "Hike Planner v3"));
  const cliZip = join(work, "b3-update.zip");
  execFileSync(exe, ["pack", "-o", cliZip, build3]);
  const srv2 = await startServer(["--spa", "--packet", saved.packetPath, fixtures.build2]);
  const errors2 = [];
  const ctx2 = await newIsolatedContext(browser, errors2);
  try {
    const host2 = await ctx2.newPage();
    await host2.goto(srv2.url);
    await host2.locator("#packetBanner").waitFor({ state: "visible" });
    assert(!(await host2.locator("#packetBanner").getAttribute("class")).includes("mismatch"), "Expected exact match on --packet resume");
    const initState = await host2.evaluate(() => fetch("/api/state").then(r => r.json()));
    assert.equal(initState.project.build, 2, `Expected Build 2 restored from packet, got ${initState.project.build}`);
    assert.equal(initState.project.spa, true, "Expected SPA=true preserved on --packet startup");

    // Upload updated build via #openFile with Update build -> advances to Build 3 cleanly.
    await host2.setInputFiles("#file", cliZip);
    await host2.locator("#confirm[open]").waitFor();
    await host2.click("#updateBuild");
    await host2.locator("#confirm").waitFor({ state: "hidden" });
    await host2.waitForFunction(() => document.getElementById("build")?.textContent === "Build 3");
    const b3State = await host2.evaluate(() => fetch("/api/state").then(r => r.json()));
    assert.equal(b3State.notes.length, 2, "Expected notes preserved on Build 3");
    assert.equal(b3State.project.spa, true, "Expected SPA preserved on Build 3");
    assert.deepEqual(errors2, []);
    console.log("Passed: live inbox packet staleness protection + merge + Build 2/SPA --packet resume + Build 3 update");
  } finally {
    await ctx2.close();
    await srv2.stop();
  }
}

async function testOfflineSandboxAndChecklistFilePersistence(browser) {
  const checklistDir = join(root, "examples", "offline-checklist");
  const srv = await startServer([checklistDir]);
  const errors = [];
  const ctx = await newIsolatedContext(browser, errors);
  let checklistHtml;
  try {
    const host = await ctx.newPage();
    await host.goto(srv.url);
    await host.waitForFunction(() => !document.getElementById("openExport").disabled);
    await host.click("#openExport");
    await host.locator("#settings[open]").waitFor();
    await host.click("#previewHtmlReport");
    await host.locator("#htmlReportBox").getByText("Status: ready").waitFor();

    await host.click("#testOfflineBtn");
    await host.locator("#offlineSandboxDialog[open]").waitFor();
    const sandboxSrc = await host.locator("#offlineSandboxFrame").getAttribute("src");
    assert(sandboxSrc && new URL(sandboxSrc).origin !== new URL(srv.url).origin,
      `Expected sandbox to run on isolated origin, got ${sandboxSrc}`);
    await host.frameLocator("#offlineSandboxFrame").getByText("Trip Checklist").waitFor();
    const blockedNetwork = await host.frameLocator("#offlineSandboxFrame").locator("body").evaluate(async () => {
      try {
        await fetch("https://example.com/");
        return false;
      } catch {
        return true;
      }
    });
    assert.equal(blockedNetwork, true, "Expected CSP connect-src 'none' to block external fetch inside sandbox");
    await host.click("#offlineSandboxDialog [data-dismiss]");

    await host.check("#portableData");
    checklistHtml = await download(host, "#exportHtml", "offline-checklist.html");
    assert.deepEqual(errors, []);
  } finally {
    await ctx.close();
    await srv.stop();
  }

  // Open downloaded checklist offline via file:// and verify localStorage item persists across close & reopen.
  const offlineCtx = await browser.newContext({ viewport: { width: 390, height: 844 } });
  await offlineCtx.setOffline(true);
  try {
    const p1 = await offlineCtx.newPage();
    await p1.goto(pathToFileURL(checklistHtml).href);
    await p1.fill("#item-input", "Packing cubes check");
    await p1.click("#add-btn");
    await p1.getByText("Packing cubes check", { exact: true }).waitFor();
    await p1.close();

    const p2 = await offlineCtx.newPage();
    await p2.goto(pathToFileURL(checklistHtml).href);
    await p2.getByText("Packing cubes check", { exact: true }).waitFor();
    await p2.close();
    console.log("Passed: offline sandbox isolation (connect-src 'none') + offline-checklist file:// close/reopen persistence");
  } finally {
    await offlineCtx.close();
  }
}

async function testCliSmoke(fixtures, packetPath) {
  const checkOut = execFileSync(exe, ["check", "--json", sample], { encoding: "utf8" });
  const checkJson = JSON.parse(checkOut);
  assert.equal(checkJson.status, "ready", `Expected ready status from check, got: ${checkJson.status}`);
  assert(SHA256_RE.test(checkJson.fingerprint), `Invalid fingerprint from check: ${checkJson.fingerprint}`);

  const verifyMatch = spawnSync(exe, ["review", "verify", "--packet", packetPath, fixtures.build2], { encoding: "utf8" });
  assert.equal(verifyMatch.status, 0, `Expected exit 0 for matching build, got ${verifyMatch.status}: ${verifyMatch.stderr}`);

  const verifyMismatch = spawnSync(exe, ["review", "verify", "--packet", packetPath, fixtures.differentHtml], { encoding: "utf8" });
  assert.notEqual(verifyMismatch.status, 0, "Expected non-zero exit for mismatched site");
  assert(/mismatch|different/i.test(verifyMismatch.stdout + verifyMismatch.stderr),
    `Expected mismatch error message, got stdout=${verifyMismatch.stdout} stderr=${verifyMismatch.stderr}`);

  const cliReport = join(work, "cli-report.md");
  execFileSync(exe, ["review", "report", "--packet", packetPath, "--site", fixtures.build2, "-o", cliReport]);
  const cliMd = await readFile(cliReport, "utf8");
  assert(cliMd.includes("Match"), `Expected Match in CLI report: ${cliMd}`);

  const cliHtml = join(work, "cli-bundle.html");
  execFileSync(exe, ["bundle-html", "--strict", "-o", cliHtml, sample]);
  const htmlInfo = await stat(cliHtml);
  assert(htmlInfo.size > 0, "CLI bundle-html output is empty");
  console.log("Passed: CLI smoke tests (check, review verify, review report, bundle-html --strict)");
}

async function testEdgeCasesFromMoreAudit(browser) {
  const b1 = join(work, "audit-b1");
  const b2 = join(work, "audit-b2");
  const b3 = join(work, "audit-b3");
  await mkdir(b1, { recursive: true });
  await writeFile(join(b1, "index.html"), "<!doctype html><h1>Home 1</h1>");
  await writeFile(join(b1, "shared.html"), "<!doctype html><h1>Shared 1</h1>");
  await cp(b1, b2, { recursive: true });
  await writeFile(join(b2, "index.html"), "<!doctype html><h1>Home 2</h1>");
  await writeFile(join(b2, "shared.html"), "<!doctype html><h1>Shared 2</h1>");
  await writeFile(join(b2, "only-b2.html"), "<!doctype html><h1>Only in B2</h1>");
  await cp(b2, b3, { recursive: true });
  await writeFile(join(b3, "index.html"), "<!doctype html><h1>Home 3</h1>");

  const zip2 = join(work, "audit-b2.zip");
  const zip3 = join(work, "audit-b3.zip");
  execFileSync(exe, ["pack", "-o", zip2, b2]);
  execFileSync(exe, ["pack", "-o", zip3, b3]);

  const srv = await startServer([b1]);
  const errors = [];
  const ctx = await newIsolatedContext(browser, errors);
  let pkt1Path, pkt2Path;
  try {
    const host = await ctx.newPage();
    await host.goto(srv.url);
    await host.click("#solo");
    const [guest] = await Promise.all([ctx.waitForEvent("page"), host.click("#reviewer")]);
    await guest.setViewportSize({ width: 390, height: 844 });

    // 1. Edited route/steps after lost response offers "Send edited note separately" and sends cleanly.
    await guest.route("**/_pd/notes", async route => {
      await route.fetch();
      await route.abort("failed");
    }, { times: 1 });
    await guest.tap("#feedback");
    await guest.locator("#moreContext summary").tap();
    await guest.fill("#message", "Check missing route");
    await guest.fill("#route", "/shared.html");
    await guest.fill("#steps", "Step A");
    await guest.tap("#send");
    await guest.locator("#error").waitFor();
    await guest.keyboard.press("Escape");
    await guest.tap("#feedback");
    await guest.fill("#route", "/only-b2.html");
    await guest.fill("#steps", "Step B");
    assert.equal((await guest.textContent("#send")).trim(), "Send edited note separately");
    await guest.waitForTimeout(1100);
    await guest.tap("#send");
    await guest.getByText("Note sent to the host").waitFor();
    await host.waitForFunction(() => document.getElementById("count")?.textContent === "2");
    await guest.close();

    // Save Build 1 packet, update to Build 2.
    pkt1Path = await download(host, "#savePacket", "audit-b1.pocketreview");
    await host.setInputFiles("#file", zip2);
    await host.click("#updateBuild");
    await host.waitForFunction(() => document.getElementById("build")?.textContent === "Build 2");

    // Order A: Turn Compare ON first, then Recheck note targeting /only-b2.html (missing in Build 1!).
    await host.click("#compareToggle");
    const onlyB2Recheck = host.locator("#notes li", { hasText: "/only-b2.html" }).locator(".recheckNoteBtn");
    await onlyB2Recheck.click();
    await host.locator("#recheckBanner:not([hidden])").waitFor();
    await host.waitForFunction(() => (document.getElementById("recheckText")?.textContent || "").includes("HTTP 404"));
    const b2Banner = await host.textContent("#recheckText");
    assert(b2Banner.includes("After · Build 2: HTTP 200") && b2Banner.includes("Before · Build 1: HTTP 404"),
      `Expected distinct Before/After HTTP status outcomes, got: ${b2Banner}`);

    // Update Build 2 -> Build 3 so Build 1 notes are older than Before · Build 2, then toggle Compare Off/On -> same route /shared.html!
    await host.setInputFiles("#file", zip3);
    await host.click("#updateBuild");
    await host.waitForFunction(() => document.getElementById("build")?.textContent === "Build 3");
    const sharedRecheck = host.locator("#notes li", { hasText: "/shared.html" }).locator(".recheckNoteBtn");
    await sharedRecheck.click();
    await host.waitForFunction(() => (document.getElementById("recheckText")?.textContent || "").includes("older than comparison"));
    await host.click("#compareToggle");
    assert.equal(await host.getAttribute("#compareToggle", "aria-pressed"), "false");
    await host.click("#compareToggle");
    await host.frameLocator("#prevPreview").getByText("Shared 2").waitFor();

    // Attach Build 1 packet onto Build 3, save P2, reopen P2 cleanly.
    await host.setInputFiles("#packetFile", pkt1Path);
    await host.click("#packetAttach");
    await host.locator("#packetBanner.mismatch").waitFor();
    pkt2Path = await download(host, "#savePacket", "audit-b3-attached.pocketreview");
    assert.deepEqual(errors, []);
  } finally {
    await ctx.close();
    await srv.stop();
  }

  // Reopen P2 on a fresh Build 3 server (2nd cycle): verify dashboard preserves Build 1 identity & warning banner!
  const srv2 = await startServer([b3]);
  const errors2 = [];
  const ctx2 = await newIsolatedContext(browser, errors2);
  try {
    const host2 = await ctx2.newPage();
    await host2.goto(srv2.url);
    await host2.setInputFiles("#packetFile", pkt2Path);
    await host2.locator("#packetDialog[open]").waitFor();
    const metaText = await host2.textContent("#packetMeta");
    assert(metaText.includes("Original reviewed build") && metaText.includes("Build 1"),
      `Expected original Build 1 identity in packet dialog metadata, got: ${metaText}`);
    await host2.click("#packetRestore");
    await host2.locator("#packetBanner.mismatch").waitFor();
    const liveBanner = await host2.textContent("#packetBanner");
    assert(liveBanner.includes("Build 1") && liveBanner.includes("Verify fixes manually"),
      `Expected 2-cycle banner preserving Build 1 origin and manual check caveat, got: ${liveBanner}`);
    assert.deepEqual(errors2, []);
    console.log("Passed: more.md edge cases (edited route/steps retry, Before 404/older note Compare sync, 2-cycle packet origin provenance)");
  } finally {
    await ctx2.close();
    await srv2.stop();
  }
}

let browser;
try {
  const fixtures = await createFixtures();
  browser = await chromium.launch();
  const saved = await testGuestCompareAndPacket(browser, fixtures);
  await testPacketRestoreAndMismatch(browser, fixtures, saved);
  await testRecheckThisPageAndGuestUncertainRetry(browser, fixtures);
  await testLiveInboxPacketProtectionAndCliResume(browser, fixtures, saved);
  await testOfflineSingleFileExport(browser);
  await testOfflineSandboxAndChecklistFilePersistence(browser);
  await testCliSmoke(fixtures, saved.packetPath);
  await testEdgeCasesFromMoreAudit(browser);
  console.log("All v0.3.0 browser & CLI feature checks passed.");
} finally {
  await browser?.close();
  await rm(work, { recursive: true, force: true });
}
