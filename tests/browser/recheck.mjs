// Independent follow-up to more.md. From tests/browser:
// node recheck.mjs [--capacity|--workspace|--audit] [path-to-pocketdeploy]
// --audit adds candidate-specific reproductions to the default regression cases.
// --workspace exercises larger projects separately from reviewer delivery timing.
// Runs against disposable local sites and browser profiles; no Wi-Fi or provider needed.
import assert from "node:assert/strict";
import { execFileSync, spawn, spawnSync } from "node:child_process";
import { once } from "node:events";
import { mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { fileURLToPath, pathToFileURL } from "node:url";
import { chromium } from "playwright";

const root = fileURLToPath(new URL("../../", import.meta.url));
const capacity = process.argv[2] === "--capacity";
const audit = process.argv[2] === "--audit";
const workspace = process.argv[2] === "--workspace";
const executable = process.argv[capacity || audit || workspace ? 3 : 2];
const exe = executable ? resolve(executable)
  : join(root, process.platform === "win32" ? "pocketdeploy.exe" : "pocketdeploy");
console.log(execFileSync(exe, ["--version"], { encoding: "utf8" }).trim());
const browser = await chromium.launch();
const work = await mkdtemp(join(tmpdir(), "pocketdeploy-recheck-"));
const failures = [];
let total = 0;

async function check(name, run) {
  total++;
  try {
    await run();
    console.log("PASS:", name);
  } catch (error) {
    failures.push(name);
    console.error("FAIL:", name, "\n ", error.message);
  }
}

async function site(name, files) {
  const dir = join(work, name);
  await mkdir(dir);
  for (const [file, body] of Object.entries(files)) await writeFile(join(dir, file), body);
  return dir;
}

async function withHost(paths, run) {
  const server = spawn(exe, ["--no-open", ...paths], {
    cwd: work, windowsHide: true, stdio: ["ignore", "pipe", "inherit"],
  });
  const closed = once(server, "close");
  const lines = createInterface({ input: server.stdout });
  const timer = setTimeout(() => server.kill(), 15000);
  const context = await browser.newContext();
  context.setDefaultTimeout(8000);
  try {
    for await (const line of lines) {
      if (!line.startsWith("Dashboard: ")) continue;
      clearTimeout(timer);
      const host = await context.newPage();
      await host.goto(line.slice("Dashboard: ".length).trim());
      await host.locator("#solo:enabled").waitFor();
      return await run(host, context, server.pid);
    }
    throw Error("Dashboard did not start");
  } finally {
    clearTimeout(timer);
    lines.close();
    if (server.exitCode === null) server.kill();
    await closed;
    await context.close();
  }
}

async function openGuest(host, context, visitCheckout = false) {
  await host.click("#solo");
  const [guest] = await Promise.all([context.waitForEvent("page"), host.click("#reviewer")]);
  if (visitCheckout) {
    const frame = guest.frameLocator("iframe");
    await frame.getByText("Go to checkout").click();
    await frame.getByText("Checkout 1").waitFor();
  }
  await guest.click("#feedback");
  return guest;
}

async function download(page, selector, filename) {
  const [file] = await Promise.all([page.waitForEvent("download"), page.click(selector)]);
  const path = join(work, filename);
  await file.saveAs(path);
  return path;
}

async function editedRetry() {
  await withHost([], async (host, context) => {
    const guest = await openGuest(host, context);
    await guest.route("**/_pd/notes", async route => {
      const accepted = await route.fetch();
      assert.equal(accepted.status(), 200);
      await route.abort("failed");
    }, { times: 1 });
    await guest.fill("#message", "Initial note");
    await guest.click("#send");
    await guest.locator("#error").waitFor();
    await guest.keyboard.press("Escape");
    await guest.click("#feedback");
    assert(await guest.locator("#error").isVisible(), "Missing delivery warning");
    const message = guest.locator("#message");
    // A frozen retry payload is an acceptable design. The normal retry is covered by features.mjs.
    if (!await message.isEditable()) return;
    await message.press("End");
    await guest.keyboard.type(" with crucial follow-up");
    const edited = await message.inputValue();
    assert(edited.includes("follow-up"));
    await host.locator("#notes li").first().waitFor();
    // An edited submission must not get mistaken for the original after the posting cooldown.
    await guest.waitForTimeout(1100);
    await guest.click("#send");
    await guest.waitForFunction(() => document.querySelector("#toast").textContent ||
      (!document.querySelector("#error").hidden && !document.querySelector("#send").disabled));
    const received = await host.evaluate(async () =>
      (await (await fetch("/api/state")).json()).notes.map(n => n.message));
    const kept = await message.inputValue() === edited && await guest.locator("#error").isVisible();
    assert(received.includes(edited) || kept,
      "Edited draft was cleared without delivery. Host received: " + JSON.stringify(received));
  });
}

async function keepLocal() {
  const output = join(work, "checklist.html");
  execFileSync(exe, ["bundle-html", "--strict", "--portable-data", "-o", output,
    join(root, "examples", "offline-checklist")]);
  const local = await browser.newContext({ offline: true });
  const other = await browser.newContext({ offline: true });
  try {
    const page = await local.newPage();
    const peer = await other.newPage();
    for (const p of [page, peer]) {
      p.setDefaultTimeout(6000);
      await p.goto(pathToFileURL(output).href);
    }
    await peer.click('[data-quick="Rain jacket"]');
    await peer.click("#pd-toggle");
    const backup = await download(peer, "#pd-export", "jacket.json");
    await page.click('[data-quick="Passport"]');
    await page.click("#pd-toggle");
    await page.setInputFiles("#pd-import", backup);
    await page.getByText("Keep local").waitFor();
    await page.click("#pd-toggle");
    await page.click('[data-quick="Phone charger"]');
    await page.reload();
    const expected = ["Passport", "Phone charger"];
    assert.deepEqual(await page.locator(".item-text").allTextContents(), expected);
    await page.click("#pd-toggle");
    await page.getByText("Keep local").click();
    await page.reload();
    assert.deepEqual(await page.locator(".item-text").allTextContents(), expected,
      "Keep local must preserve the list as edited after the conflict");
  } finally {
    await local.close();
    await other.close();
  }
}

async function offlineDependency(name, html, asset, body, verify) {
  const dir = await site(name, { "index.html": "<!doctype html>" + html, [asset]: body });
  // The exported file must not be able to reach the original assets by relative path.
  const output = join(work, name + ".html");
  const run = spawnSync(exe, ["bundle-html", "--strict", "--json", "-o", output, dir], { encoding: "utf8" });
  if (run.error) throw run.error;
  const report = JSON.parse(run.stdout);
  if (run.status !== 0) {
    assert(["degraded", "unsupported"].includes(report.status));
    assert(JSON.stringify(report).includes(asset), "Report must identify " + asset);
    await assert.rejects(readFile(output), { code: "ENOENT" });
    return;
  }
  assert.equal(report.status, "ready");
  const context = await browser.newContext({ offline: true });
  try {
    const page = await context.newPage();
    page.setDefaultTimeout(3000);
    const failed = [];
    page.on("requestfailed", req => failed.push(req.failure()?.errorText));
    await page.goto(pathToFileURL(output).href);
    await verify(page).catch(error => {
      throw Error("Strict status ready; " + asset + " failed offline. " +
        failed.join(", ") + " " + error.message);
    });
  } finally {
    await context.close();
  }
}

async function offlineChecks() {
  for (const [kind, html] of [
    ["form", '<form action="thanks.html"><button>Continue</button></form>'],
    ["formaction", '<form><button formaction="thanks.html">Continue</button></form>'],
  ]) {
    await check("Strict export handles " + kind, () =>
      offlineDependency(kind, html, "thanks.html", "<!doctype html><h1>Thanks</h1>", async page => {
        await page.click("button");
        await page.getByText("Thanks", { exact: true }).waitFor();
      }));
  }
  await check("Strict export handles external SVG sprites", () => offlineDependency("sprite",
    '<svg width="80" height="80"><use href="icons.svg#logo"/></svg>', "icons.svg",
    '<svg xmlns="http://www.w3.org/2000/svg"><g id="logo"><rect width="40" height="40"/></g></svg>',
    async page => {
      const width = await page.locator("svg").first().evaluate(svg => svg.getBBox().width);
      assert.equal(width, 40, "Logo must have visible geometry");
    }));
  await check("Strict export handles subtitle tracks", () => offlineDependency("track",
    '<video controls><track src="captions.vtt" kind="subtitles" default></video>', "captions.vtt",
    "WEBVTT\n\n00:00.000 --> 00:10.000\nHello\n\n", async page => {
      await page.waitForFunction(() => document.querySelector("track").readyState >= 2);
      const cue = await page.locator("track").evaluate(el => el.track.cues?.[0]?.text);
      assert.equal(cue, "Hello", "Subtitle cue is missing");
    }));
}

async function reviewBuilds() {
  const builds = [];
  for (const n of [1, 2]) {
    builds.push(await site("site-" + n, {
      "index.html": "<!doctype html><h1>Home " + n + '</h1><a href="checkout.html">Go to checkout</a>',
      "checkout.html": "<!doctype html><h1>Checkout " + n + '</h1><a href="index.html">Go home</a>',
    }));
  }
  const zip = join(work, "build2.zip");
  execFileSync(exe, ["pack", "-o", zip, builds[1]]);
  await withHost([builds[0]], async (host, context) => {
    const guest = await openGuest(host, context, true);
    await guest.fill("#message", "Checkout button clipped");
    await guest.click("#moreContext summary");
    await guest.fill("#route", "/checkout.html");
    await guest.click("#mark");
    await guest.click("#pick", { position: { x: 100, y: 90 } });
    await guest.click("#send");
    await host.locator("#notes li").first().waitFor();
    const first = await download(host, "#savePacket", "build1.pocketreview");
    await host.setInputFiles("#file", zip);
    await host.click("#updateBuild");
    await host.locator("#compareToggle").waitFor();
    await check("Recheck, then Compare, opens the same page on both sides", async () => {
      await host.click(".recheckNoteBtn");
      await host.frameLocator("#preview").getByText("Checkout 2").waitFor();
      if (await host.getAttribute("#compareToggle", "aria-pressed") !== "true") {
        await host.click("#compareToggle");
      }
      const before = host.frameLocator("#prevPreview").locator("h1");
      await before.waitFor();
      assert.equal(await before.textContent(), "Checkout 1", "Previous pane opened the wrong page");
    });

    if (audit) await checkCompareAfterNavigation(host);
    let saved;
    await check("Attaching to another build preserves the reviewed fingerprint on save", async () => {
      const original = JSON.parse(await readFile(first, "utf8"));
      await host.setInputFiles("#packetFile", first);
      await host.locator("#packetVerifyStatus.verifyWarn").waitFor();
      await host.click("#packetAttach");
      await host.locator("#packetBanner.mismatch").waitFor();
      saved = await download(host, "#savePacket", "attached.pocketreview");
      const packet = JSON.parse(await readFile(saved, "utf8"));
      assert.equal(packet.notes[0].message, original.notes[0].message);
      assert(JSON.stringify(packet).includes(original.project.fingerprint),
        "Resaving removed the original fingerprint and attached the old note to a different site");
    });
    if (audit && saved) await checkRestoredReport(host, saved, builds[1]);
  });
}

async function undoRetry() {
  await withHost([], async (host, context) => {
    const guest = await openGuest(host, context);
    const note = "The footer is clipped";
    await guest.route("**/_pd/notes", async route => {
      const accepted = await route.fetch();
      assert.equal(accepted.status(), 200);
      await route.abort("failed");
    }, { times: 1 });
    const message = guest.locator("#message");
    await message.fill(note);
    await guest.click("#send");
    await guest.locator("#error").waitFor();
    await host.locator("#notes li").first().waitFor();
    if (!await message.isEditable()) return;
    const mod = process.platform === "darwin" ? "Meta" : "Control";
    await message.press(mod + "+a");
    await message.press("Backspace");
    await message.press(mod + "+z");
    assert.equal(await message.inputValue(), note, "Undo did not restore the same draft");
    const warned = await guest.locator("#error").isVisible();
    await guest.waitForTimeout(1100); // Let the server's posting cooldown expire.
    await guest.click("#send");
    await guest.getByText("Note sent to the host").waitFor();
    const received = await host.evaluate(async () =>
      (await (await fetch("/api/state")).json()).notes.map(n => n.message));
    assert.deepEqual(received, [note], "Undo + retry duplicated an already delivered note");
    assert(warned, "Undo lost the warning for an unconfirmed note");
  });
}

async function staleIncoming() {
  const output = join(work, "two-tabs.html");
  execFileSync(exe, ["bundle-html", "--strict", "--portable-data", "-o", output,
    join(root, "examples", "offline-checklist")]);
  const local = await browser.newContext({ offline: true });
  const other = await browser.newContext({ offline: true });
  try {
    const url = pathToFileURL(output).href;
    const a = await local.newPage();
    const b = await local.newPage();
    const peer = await other.newPage();
    for (const p of [a, b, peer]) p.setDefaultTimeout(6000);
    await peer.goto(url);
    await peer.click('[data-quick="Rain jacket"]');
    await peer.click("#pd-toggle");
    const rain = await download(peer, "#pd-export", "two-tabs-rain.json");
    await peer.click("#pd-toggle");
    await peer.click(".delete-btn");
    await peer.click('[data-quick="Phone charger"]');
    await peer.click("#pd-toggle");
    const phone = await download(peer, "#pd-export", "two-tabs-phone.json");

    await a.goto(url);
    await a.click('[data-quick="Passport"]');
    await a.click("#pd-toggle");
    await a.setInputFiles("#pd-import", rain);
    const oldPreview = a.getByText(/Incoming: .*Rain jacket/);
    await oldPreview.waitFor();

    // A and B share storage. B replaces the conflict while A is still deciding.
    await b.goto(url);
    await b.click("#pd-toggle");
    await b.setInputFiles("#pd-import", phone);
    await b.getByText(/Incoming: .*Phone charger/).waitFor();
    const useIncoming = a.getByText("Use incoming", { exact: true });
    if (await oldPreview.isVisible() && await useIncoming.isEnabled()) {
      await useIncoming.click();
    }
    await a.reload();
    assert.deepEqual(await a.locator(".item-text").allTextContents(), ["Passport"],
      "An out-of-date conflict applied a backup different from the preview");
    await a.click("#pd-toggle");
    await a.getByText(/Incoming: .*Phone charger/).waitFor();
    await useIncoming.click();
    await a.reload();
    assert.deepEqual(await a.locator(".item-text").allTextContents(), ["Phone charger"],
      "A fresh choice must apply the reviewed backup");
  } finally {
    await local.close();
    await other.close();
  }
}

async function checkCompareAfterNavigation(host) {
  await check("Compare reopens the marked route after in-preview navigation", async () => {
    const toggle = host.locator("#compareToggle");
    if (await toggle.getAttribute("aria-pressed") === "true") await toggle.click();
    await host.click(".recheckNoteBtn");
    const after = host.frameLocator("#preview");
    await after.getByText("Go home").click();
    await after.getByText("Home 2").waitFor();
    await toggle.click();
    await host.frameLocator("#prevPreview").getByText("Checkout 1").waitFor();
    const returned = await after.getByText("Checkout 2").waitFor({ timeout: 3000 })
      .then(() => true, () => false);
    assert(returned, "Before showed Checkout 1, but " + await host.textContent("#currLabel") +
      " displayed " + await after.locator("h1").textContent());
  });
}

async function checkRestoredReport(host, saved, currentSite) {
  await check("Restored dashboard Markdown distinguishes saved target from reviewed origin", async () => {
    const verified = JSON.parse(execFileSync(exe, ["review", "verify", "--json", "--packet", saved, currentSite],
      { encoding: "utf8" }));
    assert(verified.matched && verified.sourceBuild === 1 && verified.packetBuild === 2);
    assert.notEqual(verified.packetFingerprint, verified.sourceFingerprint);
    await host.setInputFiles("#packetFile", saved);
    await host.locator("#packetDialog[open]").waitFor();
    await host.click("#packetRestore");
    await host.locator("#packetDialog").waitFor({ state: "hidden" });
    const path = await download(host, "#saveNotes", "restored-report.md");
    const md = await readFile(path, "utf8");
    const verification = md.split("\n").find(line => line.startsWith("Verification:")) || "";
    assert(md.includes(verified.sourceFingerprint), "Report lost the original fingerprint");
    assert(verification.includes("packet saved for Build 2, " + verified.packetFingerprint.slice(0, 19)),
      "Expected saved target Build 2 (" + verified.packetFingerprint.slice(0, 19) + "); got " + verification);
  });
}

// Local page redirects require the site ZIP. Every other fixture must render
// offline, so refusing all exports cannot accidentally satisfy this check.
async function offlineAudit() {
  const hero = '<svg xmlns="http://www.w3.org/2000/svg" width="80" height="80"><rect width="80" height="80" fill="red"/></svg>';
  const rows = [
    ["redirect", '<meta http-equiv="refresh" content="0;url=home.html">', { "home.html": "<h1>Home</h1>" }],
    ["sprite-image", '<svg width="100" height="100"><use href="icons.svg#logo"/></svg>', {
      "icons.svg": '<svg xmlns="http://www.w3.org/2000/svg"><g id="logo"><image href="hero.svg" width="80" height="80"/></g></svg>',
      "hero.svg": hero,
    }],
    ["image-set", '<style>body {background-image: image-set("hero.svg" 1x, "hero2.svg" 2x)}</style><h1>Hero</h1>',
      { "hero.svg": hero, "hero2.svg": hero }],
    ["srcdoc", `<iframe srcdoc='&lt;img src="hero.svg"&gt;'></iframe>`, { "hero.svg": hero }],
    ["module-url", '<script type="module" src="app.js"></script><img id="logo">', {
      "app.js": 'document.querySelector("#logo").src = new URL("./hero.svg", import.meta.url).href;',
      "hero.svg": hero,
    }],
    ["doctype", '<style>body {margin:0} main {height:100%;background:red}</style><main>Content</main>', {}],
  ];
  for (const [name, html, assets] of rows) {
    await check("Offline export: " + name, async () => {
      const dir = await site(name, { "index.html": "<!doctype html>" + html, ...assets });
      const output = join(work, name + ".html");
      const run = spawnSync(exe, ["bundle-html", "--strict", "--json", "-o", output, dir], { encoding: "utf8" });
      if (run.error) throw run.error;
      const report = JSON.parse(run.stdout);
      if (name === "redirect") {
        assert.notEqual(run.status, 0);
        assert.equal(report.status, "degraded");
        assert(report.localLinks.includes("home.html"), "Identify the missing redirect destination");
        await assert.rejects(readFile(output), { code: "ENOENT" });
        return;
      }
      assert.equal(run.status, 0, run.stdout);
      assert.equal(report.status, "ready");
      const context = await browser.newContext({ offline: true, viewport: { width: 480, height: 320 } });
      try {
        const render = async original => {
          const page = await context.newPage();
          page.setDefaultTimeout(3000);
          const errors = [];
          page.on("requestfailed", req => errors.push(req.failure()?.errorText));
          page.on("pageerror", error => errors.push(error.message));
          if (original) await page.route("http://local.test/**", route => {
            const file = new URL(route.request().url()).pathname.slice(1);
            if (file !== "index.html" && !Object.hasOwn(assets, file)) return route.abort();
            return route.fulfill({ path: join(dir, file) });
          });
          await page.goto(original ? "http://local.test/index.html" : pathToFileURL(output).href);
          const pixels = await page.screenshot({ clip: { x: 0, y: 0, width: 120, height: 110 } });
          assert.deepEqual(errors, [], (original ? "Source" : "Strict export") + ": " + errors.join(", "));
          if (name === "doctype") assert.equal(await page.evaluate(() => document.compatMode), "CSS1Compat");
          return pixels;
        };
        const expected = await render(true);
        assert(expected.equals(await render(false)), "Standalone rendering differs from source");
      } finally {
        await context.close();
      }
    });
  }
}

// Measure the real reviewer click through insertion in the dashboard, including
// the normal poll. Vary send spacing to sample different phases of the poll.
async function capacityRun(paths, count) {
  await withHost(paths, async host => {
    await host.click("#solo");
    await host.locator("#reviewer[href]").waitFor();
    const url = await host.getAttribute("#reviewer", "href");
    const state = () => host.evaluate(async () => (await fetch("/api/state")).json());
    assert.equal((await state()).workspace.length, paths.length);
    await host.evaluate(() => {
      window.arrivals = {};
      new MutationObserver(records => {
        const now = Date.now();
        for (const record of records) {
          for (const row of record.addedNodes) {
            window.arrivals[row.querySelector("p").textContent] ??= now;
          }
        }
      }).observe(document.querySelector("#notes"), { childList: true });
    });
    const contexts = [];
    try {
      const guests = await Promise.all(Array.from({ length: count }, async () => {
        const ctx = await browser.newContext();
        contexts.push(ctx);
        ctx.setDefaultTimeout(8000);
        const guest = await ctx.newPage();
        await guest.goto(url);
        await guest.frameLocator("iframe").locator("h1").waitFor();
        await guest.evaluate(() => {
          document.querySelector("#send").addEventListener("click", () => {
            window.sentAt = Date.now();
          }, true);
        });
        return guest;
      }));
      const sent = new Map();
      for (let round = 0; round < 20; round++) {
        if (round) await host.waitForTimeout(1100 + ((round * 173) % 630));
        await Promise.all(guests.map(async (guest, i) => {
          const message = "Review " + i + " / " + round;
          await guest.click("#feedback");
          await guest.fill("#message", message);
          await guest.click("#send");
          await guest.locator("dialog").waitFor({ state: "hidden" });
          sent.set(message, await guest.evaluate(() => window.sentAt));
        }));
      }
      await host.waitForFunction(n => document.querySelectorAll("#notes li").length >= n, sent.size);
      const arrivals = await host.evaluate(() => window.arrivals);
      const { notes } = await state();
      assert.equal(notes.length, sent.size);
      assert.equal(new Set(notes.map(n => n.id)).size, sent.size);
      assert.deepEqual(new Set(notes.map(n => n.message)), new Set(sent.keys()));
      const times = [...sent].map(([name, start]) => arrivals[name] - start).sort((a, b) => a - b);
      assert(times.every(t => t >= 0), "Missing or invalid arrival timestamp");
      const percentile = p => times[Math.ceil(times.length * p) - 1];
      console.log({ reviewers: count, notes: sent.size, p50ms: percentile(0.5),
        p95ms: percentile(0.95), maxMs: times.at(-1), over2s: times.filter(t => t > 2000).length });
      if (sent.size === 200) {
        const guest = guests[0];
        await guest.waitForTimeout(1100);
        await guest.click("#feedback");
        await guest.fill("#message", "Note 201");
        await guest.click("#send");
        await guest.getByText(/inbox is full/i).waitFor();
        assert.equal(await guest.inputValue("#message"), "Note 201");
        assert.deepEqual((await state()).notes, notes);
        console.log("Full inbox: existing notes unchanged; unsent draft retained.");
      }
    } finally {
      await Promise.all(contexts.map(ctx => ctx.close()));
    }
  });
}

// Working set is for the PocketDeploy process only. Sample it for comparison,
// not as a pass/fail threshold: the OS and runtime determine when to reclaim it.
function sampleHost(pid, phase) {
  if (process.platform !== "win32") return;
  const info = execFileSync("powershell.exe", ["-NoProfile", "-NonInteractive", "-Command",
    "$p = Get-Process -Id " + pid + " -ErrorAction Stop\n" +
    "@{workingMiB=[math]::Round($p.WorkingSet64 / 1MB,1); peakMiB=[math]::Round($p.PeakWorkingSet64 / 1MB,1); " +
    "cpuSec=$p.CPU; at=[DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()} | ConvertTo-Json -Compress"
  ], { encoding: "utf8", windowsHide: true });
  const sample = JSON.parse(info);
  console.log(phase, { workingMiB: sample.workingMiB, peakMiB: sample.peakMiB });
  return sample;
}

async function sampleIdle(host, pid, phase) {
  const first = sampleHost(pid, phase);
  if (!first) return;
  await host.waitForTimeout(5000);
  const last = sampleHost(pid, phase + " after 5s");
  const cpu = (last.cpuSec - first.cpuSec) * 100000 / (last.at - first.at);
  console.log("Idle CPU (% of one core):", cpu.toFixed(2));
}

async function workspaceRun() {
  const paths = [], updates = [];
  const dir = await site("input", {});
  // 16 MiB uncompressed per project. Repeated bytes keep the on-disk ZIPs small.
  const filler = Buffer.alloc(256 * 1024, 65);
  for (let i = 0; i < 64; i++) await writeFile(join(dir, "file-" + i + ".txt"), filler);
  for (let i = 0; i < 18; i++) {
    const zip = join(work, "site-" + i + ".zip");
    await writeFile(join(dir, "index.html"), "<!doctype html><h1>Large project " + i + "</h1>");
    execFileSync(exe, ["pack", "-o", zip, dir]);
    (i < 12 ? paths : updates).push(zip);
  }
  const started = Date.now();
  await withHost(paths, async (host, context, pid) => {
    const preview = host.frameLocator("#preview");
    const state = () => host.evaluate(async () => (await fetch("/api/state")).json());
    await preview.getByText("Large project 0", { exact: true }).waitFor();
    assert.equal((await state()).workspace.length, paths.length);
    console.log("Launch ms:", Date.now() - started);
    await sampleIdle(host, pid, "12 projects");
    const guest = await openGuest(host, context);
    const note = "Persist through update";
    await guest.fill("#message", note);
    await guest.click("#send");
    await host.locator("#notes li").first().waitFor();
    await guest.close();
    for (const [i, zip] of updates.entries()) {
      const then = Date.now();
      await host.setInputFiles("#file", zip);
      await host.click("#updateBuild");
      await preview.getByText("Large project " + (12 + i), { exact: true }).waitFor();
      const live = await state();
      assert.equal(live.project.build, i + 2);
      assert.deepEqual(live.notes.map(n => n.message), [note]);
      console.log("Build", live.project.build, "ready ms:", Date.now() - then);
    }
    sampleHost(pid, "After six updates");
    await host.click("#workspaceBtn");
    const rows = host.locator("#workspaceList .workspaceItem");
    const waitCount = n => host.waitForFunction(count =>
      document.querySelectorAll("#workspaceList .workspaceItem").length === count, n);
    for (let pass = 1; pass <= 4; pass++) {
      if (pass > 1) {
        for (let n = 1; n < paths.length; n++) {
          await host.setInputFiles("#workspaceFile", paths[n]);
          await waitCount(n + 1);
        }
        sampleHost(pid, "Refill " + pass);
      }
      for (let n = paths.length; n > 1; n--) {
        await rows.last().locator(".workspaceRemove").click();
        await waitCount(n - 1);
      }
      const live = await state();
      assert.equal(live.workspace.length, 1);
      assert.equal(live.project.build, 7);
      assert.deepEqual(live.notes.map(n => n.message), [note]);
      sampleHost(pid, "Removal " + pass);
    }
    await host.click("#workspaceDialog [data-dismiss]");
    await sampleIdle(host, pid, "One project remaining");
  });
}

try {
  if (workspace) {
    await check("12 large projects, six updates and four removal cycles", workspaceRun);
  } else if (capacity) {
    const paths = await Promise.all(Array.from({ length: 12 }, (_, i) => site("workspace-" + i, {
      "index.html": "<!doctype html><h1>Site " + i + "</h1>",
    })));
    for (const count of [1, 5, 10]) {
      await check(count + " concurrent reviewer(s), 20 rounds", () => capacityRun(paths, count));
    }
  } else {
    await check("Retrying a changed note cannot silently discard the edit", editedRetry);
    await check("Keep local preserves post-conflict edits after reload", keepLocal);
    await offlineChecks();
    await reviewBuilds();
    if (audit) {
      await check("Undo preserves uncertain delivery", undoRetry);
      await check("A stale choice cannot apply another backup", staleIncoming);
      await offlineAudit();
    }
  }
  console.log((total - failures.length) + "/" + total + " follow-up checks passed.");
  if (failures.length) process.exitCode = 1;
} finally {
  await browser.close();
  await rm(work, { recursive: true, force: true });
}
