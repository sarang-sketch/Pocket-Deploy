// Exercise the shipped executable on loopback; no Wi-Fi interface is needed.
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";

const root = fileURLToPath(new URL("../../", import.meta.url));
const exe = process.argv[2] ? resolve(process.argv[2])
  : join(root, process.platform === "win32" ? "pocketdeploy.exe" : "pocketdeploy");
const sample = join(root, "internal", "web", "sample");
const work = await mkdtemp(join(tmpdir(), "pocketdeploy-"));

async function dashboard(server) {
  const lines = createInterface({ input: server.stdout });
  const timeout = setTimeout(() => server.kill(), 15000);
  try {
    for await (const line of lines) {
      if (line.startsWith("Dashboard: ")) return line.slice("Dashboard: ".length);
    }
    throw Error("PocketDeploy exited before opening the dashboard");
  } finally {
    clearTimeout(timeout);
    lines.close();
  }
}

async function download(page, selector, filename) {
  const [file] = await Promise.all([page.waitForEvent("download"), page.click(selector)]);
  const path = join(work, filename);
  await file.saveAs(path);
  return path;
}

async function review(browser, url) {
  const ctx = await browser.newContext({ hasTouch: true, viewport: { width: 1280, height: 800 } });
  ctx.setDefaultTimeout(10000);
  const errors = [];
  ctx.on("page", page => page.on("pageerror", error => errors.push(error.message)));
  await ctx.route("**/*", route => {
    const address = new URL(route.request().url());
    if (address.hostname === "127.0.0.1" || ["blob:", "data:"].includes(address.protocol)) {
      return route.continue();
    }
    errors.push("Unexpected external request: " + address.hostname);
    return route.abort();
  });
  const host = await ctx.newPage();
  const app = host.frameLocator("#preview");
  await host.goto(url);
  await app.locator("form").waitFor();
  for (const width of [320, 390, 690, 801, 1024, 1280]) {
    await host.setViewportSize({ width, height: 800 });
    assert(await host.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      "Dashboard overflow at width " + width);
  }
  await host.click("#openFile");
  const [chooser] = await Promise.all([host.waitForEvent("filechooser"), host.click("#chooseFolder")]);
  await chooser.setFiles(sample);
  await host.locator("#name").getByText("sample", { exact: true }).waitFor();
  await app.locator("form").waitFor();

  await host.locator("#solo").press("Enter");
  await host.locator("#reviewer").waitFor();
  const [guest] = await Promise.all([ctx.waitForEvent("page"), host.locator("#reviewer").press("Enter")]);
  await guest.setViewportSize({ width: 390, height: 844 });
  const hike = guest.frameLocator("iframe").locator("label").filter({ hasText: "Forest hike" });
  await hike.waitFor();
  await guest.tap("#feedback");
  const message = "Could we add the walking distance below Forest hike?";
  await guest.fill("#message", message);
  await guest.tap("#mark");
  const frame = await guest.locator("iframe").boundingBox();
  const row = await hike.boundingBox();
  const x = Math.round(row.x + row.width * 0.7 - frame.x);
  const y = Math.round(row.y + row.height * 0.65 - frame.y);
  await guest.locator("#pick").tap({ position: { x, y } });
  await guest.getByText("Move spot").waitFor();
  await guest.keyboard.press("Escape");
  await guest.setViewportSize({ width: 844, height: 390 });
  await guest.tap("#feedback");
  assert.equal(await guest.inputValue("#message"), message);
  await guest.tap("#send");
  await guest.getByText("Note sent to the host").waitFor();
  await guest.tap("#feedback");
  assert.equal(await guest.inputValue("#message"), "");
  await guest.getByText("Mark a spot").waitFor();
  await guest.close();

  await host.locator("#notes button").click();
  await host.locator("#pin").waitFor();
  assert.equal(await host.textContent("#dimensions"), frame.width + " × " + frame.height);
  await host.click("#end");
  await host.locator("#solo").waitFor();
  for (const width of [320, 1280]) {
    await host.setViewportSize({ width, height: 735 });
    // The old marker position could briefly extend the page past its new width.
    const { overflow, preview, mark } = await host.evaluate(() => ({
      overflow: document.documentElement.scrollWidth - innerWidth,
      preview: document.querySelector("#preview").getBoundingClientRect().toJSON(),
      mark: document.querySelector("#pin").getBoundingClientRect().toJSON(),
    }));
    assert(overflow <= 0, "Marked dashboard overflow at width " + width);
    assert(Math.abs(mark.x + mark.width / 2 - preview.x - x * preview.width / frame.width) < 1);
    assert(Math.abs(mark.y + mark.height / 2 - preview.y - y * preview.height / frame.height) < 1);
  }
  const notes = await readFile(await download(host, "#saveNotes", "notes.md"), "utf8");
  assert(notes.includes(message) && notes.includes(x + " px") && notes.includes(y + " px"));
  assert(!notes.includes("/join/"));

  await host.click("#openExport");
  await host.click("#manifest summary");
  await host.locator("#files li").filter({ hasText: "vote.js" }).waitFor();
  const site = await download(host, "#export", "site.zip");
  const reference = join(work, "reference.zip");
  execFileSync(exe, ["pack", "--strict", "-o", reference, sample]);
  assert.deepEqual(await readFile(site), await readFile(reference), "ZIP differs from original site");
  await host.keyboard.press("Escape");
  await host.setInputFiles("#file", site);
  await host.click("#proceed");
  await host.locator("#name").getByText("site", { exact: true }).waitFor();
  await app.getByText("Cast vote").click();
  await app.getByText("The votes so far").waitFor();
  assert.deepEqual(errors, []);
  console.log("Passed: folder import → review → draft → mark → Markdown → site ZIP → reopen → vote");
}

let browser;
const server = spawn(exe, ["--no-open"], { windowsHide: true, stdio: ["ignore", "pipe", "inherit"] });
const closed = once(server, "close");
try {
  const url = await dashboard(server);
  browser = await chromium.launch();
  await review(browser, url);
} finally {
  server.kill();
  await browser?.close();
  await closed;
  await rm(work, { recursive: true, force: true });
}
