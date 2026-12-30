// Exercise the shipped executable on loopback; no Wi-Fi interface is needed.
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { cp, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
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

async function address(server, prefix) {
  const lines = createInterface({ input: server.stdout });
  const timeout = setTimeout(() => server.kill(), 15000);
  try {
    for await (const line of lines) {
      if (line.startsWith(prefix)) return line.slice(prefix.length);
    }
    throw Error("Server exited before printing " + prefix);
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

  const spot = host.getByRole("button", { name: /Show marked spot at/ });
  await spot.click();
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
  // Rebuild the actual HTML, then recheck the original note against it.
  const revised = join(work, "revised");
  await cp(sample, revised, { recursive: true });
  const entry = join(revised, "index.html");
  await writeFile(entry, (await readFile(entry, "utf8")).replace("Follow the waterfall trail", "4 km waterfall trail"));
  await host.setInputFiles("#directory", revised);
  await host.locator("#updateBuild").click();
  await app.getByText("4 km waterfall trail").waitFor();
  assert.equal(await host.textContent("#build"), "Build 2");
  await spot.click();
  await host.locator("#pin").waitFor();
  await host.getByRole("button", { name: "Resolve", exact: true }).click();
  await host.getByText("1 of 1 resolved").waitFor();
  await host.reload();
  await host.getByText("Resolved · Build 1").waitFor();
  await host.click("#filterNotes");
  assert(await host.locator("#caughtUp").isVisible());
  await host.click("#filterNotes");
  await host.getByRole("button", { name: "Reopen" }).click();
  await host.getByText("0 of 1 resolved").waitFor();
  await host.getByRole("button", { name: "Resolve", exact: true }).click();
  await host.getByText("1 of 1 resolved").waitFor();
  const notes = await readFile(await download(host, "#saveNotes", "notes.md"), "utf8");
  assert(notes.includes(message) && notes.includes(x + " px") && notes.includes(y + " px"));
  assert(notes.includes("Current build: 2") && notes.includes("Resolved · Build 1"));
  assert(!notes.includes("/join/"));

  await host.click("#openExport");
  await host.click("#manifest summary");
  await host.locator("#files li").filter({ hasText: "vote.js" }).waitFor();
  const site = await download(host, "#export", "site.zip");
  const reference = join(work, "reference.zip");
  execFileSync(exe, ["pack", "--strict", "-o", reference, revised]);
  assert.deepEqual(await readFile(site), await readFile(reference), "ZIP differs from revised site");
  await host.keyboard.press("Escape");
  await host.setInputFiles("#file", site);
  await host.click("#proceed");
  await host.locator("#name").getByText("site", { exact: true }).waitFor();
  await host.locator("#noNotes").waitFor();
  await app.getByText("4 km waterfall trail").waitFor();
  await app.getByText("Cast vote").click();
  await app.getByText("The votes so far").waitFor();
  assert.deepEqual(errors, []);
  await host.setInputFiles("#file", join(root, "examples", "quote", "PocketDeploy-Reply.html"));
  await app.getByText("4 hr", { exact: true }).click();
  await app.getByText("30", { exact: true }).click();
  await app.getByText("2 days", { exact: true }).click();
  assert.equal(await app.locator("#price").textContent(), "₹28,000");
  assert.equal(await app.locator("#reply").inputValue(), "Q27-v1 / 4h / 30 photos / 2d");
  assert.deepEqual(errors, []);
  await ctx.close();
  console.log("Passed: review → mark → update → resolve/reopen → Markdown → ZIP → vote → standalone quote");
  return site;
}

async function deployedSite(browser, zip) {
  const python = process.platform === "win32" ? "python" : "python3";
  const server = spawn(python, [join(root, "tests/browser/serve_export.py"), zip],
    { windowsHide: true, stdio: ["ignore", "pipe", "inherit"] });
  const closed = once(server, "close");
  try {
    const url = await address(server, "Static: ");
    const page = await browser.newPage({ isMobile: true, hasTouch: true, viewport: { width: 360, height: 780 } });
    page.setDefaultTimeout(8000);
    const failures = [];
    page.on("pageerror", error => failures.push(error.message));
    page.on("requestfailed", req => failures.push(req.url()));
    page.on("response", response => { if (!response.ok()) failures.push(response.url()); });
    await page.route("**/*", route => route.request().url().startsWith(url) ? route.continue() : route.abort());
    await page.goto(url);
    await page.getByText("4 km waterfall trail").tap();
    await page.getByText("Cast vote").tap();
    await page.getByText("Next voter").tap();
    await page.getByRole("radio", { name: /Beach day/ }).tap();
    await page.getByText("Cast vote").tap();
    await page.getByText("2 votes on this device").waitFor();
    assert.deepEqual(await page.locator("progress").evaluateAll(bars => bars.map(bar => bar.value)), [0, 1, 1]);
    await page.reload();
    await page.getByText("Cast vote").waitFor();
    assert(await page.evaluate(() => [...document.images].every(image => image.naturalWidth > 0)));
    assert.deepEqual(failures, []);
    console.log("Passed: PocketDeploy stopped → extracted site → two votes → reload");
  } finally {
    server.kill();
    await closed;
  }
}

let browser;
const server = spawn(exe, ["--no-open"], { windowsHide: true, stdio: ["ignore", "pipe", "inherit"] });
const closed = once(server, "close");
try {
  const url = await address(server, "Dashboard: ");
  browser = await chromium.launch();
  const zip = await review(browser, url);
  server.kill();
  await closed;
  await deployedSite(browser, zip);
} finally {
  server.kill();
  await browser?.close();
  await closed;
  await rm(work, { recursive: true, force: true });
}
