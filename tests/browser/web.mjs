// Exercise the browser-only edition on its project subpath, or test the live site.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";

const root = fileURLToPath(new URL("../../", import.meta.url));
const mirror = process.argv.includes("--mirror");
const live = process.argv.includes("--live") || mirror;
const base = mirror
  ? "https://rawcdn.githack.com/sarang-sketch/Pocket-Deploy/cd3d49466de435df49f8003e43497483f1468743/"
  : "https://sarang-sketch.github.io/Pocket-Deploy/";
const folder = await mkdtemp(join(tmpdir(), "pd-web-"));
const browser = await chromium.launch();
try {
  const context = await browser.newContext();
  // Keep test feedback off the contributor's real clipboard.
  await context.addInitScript(() => {
    Object.defineProperty(navigator, "clipboard", {value:{
      writeText: async value => { window.copied = value; }
    }});
  });
  if (!live) {
    execFileSync(process.platform === "win32" ? "python" : "python3",
      [join(root,"scripts/build_web.py"),folder]);
    await context.route(base + "**", route => {
      const rel = new URL(route.request().url()).pathname.slice("/Pocket-Deploy/".length);
      return route.fulfill({ path:join(folder, rel.endsWith("/") || !rel ? rel + "index.html" : rel) });
    });
    await context.route("https://raw.githubusercontent.com/**", route =>
      route.fulfill({path:join(root,"examples/quote/PocketDeploy-Reply.html"),
        headers:{"access-control-allow-origin":"*"}}));
  }
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));
  context.setDefaultTimeout(10000);
  const frame = page.frameLocator("iframe");
  async function openPreview(tab, url) {
    await tab.goto(url);
    if (mirror && (await tab.title()) === "External Content Notice | rawgit.hack") {
      await tab.getByRole("button", {name:"Open the page", exact:true}).click();
    }
  }
  await openPreview(page,base);
  await frame.getByText("Follow the waterfall trail").waitFor();
  for (const width of [320, 390, 768, 920, 1280]) {
    await page.setViewportSize({width,height:820});
    assert(await page.evaluate(()=>document.documentElement.scrollWidth <= innerWidth), "Overflow: " + width);
  }
  await page.click("#mark");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("Enter");
  await page.fill("#note","How long is this hike?");
  await page.click("#after");
  await frame.getByText("4 km waterfall trail").waitFor();
  await page.click("#copy");
  const text = await page.inputValue("#output");
  assert(text.includes("before") && text.includes("How long is this hike?") && text.includes("CSS px"));
  assert(text.includes("https://raw.githubusercontent.com/sarang-sketch/Pocket-Deploy/bd3c57601697407e3de4e44e83229feb468f8bbe/web/llms.txt"));
  await page.click("#confirmCopy");
  assert.equal(await page.evaluate(()=>window.copied),text);
  await page.keyboard.press("Escape");
  await page.click("#clear");
  await page.click("#desktop");
  const urls = await page.locator("#platforms a").evaluateAll(items => items.map(el => el.href));
  assert.equal(new Set(urls).size,6);
  assert(urls.every(url => url.startsWith("https://raw.githubusercontent.com/sarang-sketch/Pocket-Deploy/downloads-v0.4.0/")));
  await page.keyboard.press("Escape");
  const html = '<button onclick="this.textContent=123">Café + #1 ☀</button>';
  await page.click("#open");
  await page.fill("#code",html);
  await page.click("#run");
  await frame.getByText("Café + #1 ☀").click();
  await frame.getByText("123").waitFor();
  await page.click("#link");
  const url = await page.inputValue("#output");
  assert.equal(url,base + "#html=" + encodeURIComponent(html));
  const recipient = mirror ? await browser.newPage() : await context.newPage();
  recipient.setDefaultTimeout(15000);
  await openPreview(recipient,url);
  await recipient.locator("#editor[open]").waitFor();
  assert.equal(await recipient.inputValue("#code"),html);
  assert.equal(await recipient.locator("iframe").getAttribute("srcdoc"),null);
  await recipient.click("#run");
  await recipient.frameLocator("iframe").getByText("Café + #1 ☀").waitFor();
  await recipient.fill("#note","Adjust text");
  await recipient.click("#copy");
  assert(!(await recipient.inputValue("#output")).includes("Café"));
  const remote = await context.newPage();
  const githubURL = base + "#github=sarang-sketch/Pocket-Deploy/main/examples/quote/PocketDeploy-Reply.html";
  await openPreview(remote,githubURL);
  await remote.waitForFunction(()=>document.querySelector("#code").value.includes("SPDX-License-Identifier"));
  await remote.click("#run");
  await remote.frameLocator("iframe").locator("h1:visible").first().waitFor();
  await remote.fill("#note", "Keep this feedback");
  await remote.click("#copy");
  assert((await remote.inputValue("#output")).includes(githubURL));
  await remote.keyboard.press("Escape");
  await remote.click("#link");
  assert.equal(await remote.inputValue("#output"),githubURL);
  await remote.keyboard.press("Escape");
  if (!live) {
    const revised = "<h1>Updated by agent</h1>";
    await remote.route("https://raw.githubusercontent.com/**", route =>
      route.fulfill({body:revised, headers:{"access-control-allow-origin":"*"}}));
    await remote.clock.install();
    await remote.click("#watch");
    await remote.clock.fastForward(16000);
    await remote.click("#review");
    assert.equal(await remote.inputValue("#code"),revised);
    assert(!(await remote.locator("iframe").getAttribute("srcdoc")).includes(revised));
    remote.once("dialog", dialog => dialog.dismiss());
    await remote.click("#run");
    assert.equal(await remote.inputValue("#note"), "Keep this feedback");
    remote.once("dialog", dialog => dialog.accept());
    await remote.click("#run");
    await remote.frameLocator("iframe").getByText("Updated by agent").waitFor();
    await remote.click("#watch");
    await remote.click("#open");
    await remote.fill("#code", "<h1>Local edits</h1>");
    await remote.click("#run");
    assert(await remote.locator("#updates").isHidden());
    await remote.click("#link");
    assert((await remote.inputValue("#output")).startsWith(base + "#html="));
    await remote.keyboard.press("Escape");
    await remote.goto(base + "#html=%3Ch1%3ESame%20tab%3C%2Fh1%3E");
    await remote.locator("#editor[open]").waitFor();
    assert.equal(await remote.inputValue("#code"), "<h1>Same tab</h1>");
  }
  assert.deepEqual(errors,[]);
  console.log("Passed: mobile widths, build comparison, keyboard mark, agent handoff, six downloads, Unicode links, GitHub HTML");
} finally {
  await browser.close();
  await rm(folder,{recursive:true,force:true});
}
