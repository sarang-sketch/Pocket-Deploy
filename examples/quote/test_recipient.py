"""Run with Python, Playwright, desktop Chrome and Edge. No server required."""

import itertools
import re
from pathlib import Path
from tempfile import TemporaryDirectory

from playwright.sync_api import sync_playwright


DEMO = Path(__file__).with_name("PocketDeploy-Reply.html").resolve()


def run(pw, tmp):
    chrome = pw.chromium.launch(channel="chrome")
    edge = pw.chromium.launch(channel="msedge")
    print(f"Chrome {chrome.version}, Edge {edge.version}")
    failures = []

    def open_copy(browser, path, scripts=True):
        context = browser.new_context(offline=True, java_script_enabled=scripts)
        page = context.new_page()
        page.set_default_timeout(5000)
        page.on("pageerror", lambda error: failures.append(str(error)))
        page.on("request", lambda r: failures.append(r.url) if not r.url.startswith("file:") else None)
        page.goto(path.as_uri())
        return page

    # Control: a different file in the same profile is not an independent recipient.
    original, renamed = tmp / "original.html", tmp / "moved.html"
    for path in (original, renamed):
        path.write_text("<!doctype html><title>Storage control</title>", encoding="utf-8")
    for browser in (chrome, edge):
        user = open_copy(browser, original)
        user.evaluate("localStorage.setItem('photos', '20')")
        user.goto(renamed.as_uri())
        seen = user.evaluate("localStorage.getItem('photos')")
        other = open_copy(browser, renamed)
        fresh = other.evaluate("localStorage.getItem('photos')")
        print(f"Storage only: renamed in same context = {seen}; fresh context = {fresh}")
        assert fresh is None

    studio = open_copy(chrome, DEMO)
    studio.click("#reset")
    assert studio.inner_text("#price") == "₹12,000"
    for key, option in enumerate([4, 30, 2]):
        studio.click(f'[data-key="{key}"] [data-v="{option}"]')
    assert studio.inner_text("#price") == "₹28,000"
    studio.click("#preview")
    studio.check("#newRate")
    assert "₹29,500" in studio.input_value("#recap")
    studio.click("#clientTab")
    with studio.expect_download() as download:
        studio.click("#save")
    saved = tmp / "renamed by recipient.html"
    download.value.save_as(saved)
    assert "SPDX-License-Identifier: MIT" in saved.read_text(encoding="utf-8")
    recipient = open_copy(edge, saved)
    assert recipient.input_value("#reply") == "Q27-v1 / 4h / 30 photos / 2d"
    assert recipient.input_value("#incoming") == ""
    assert recipient.inner_text("#price") == "₹28,000"
    assert not recipient.is_checked("#newRate")

    preview = open_copy(edge, saved, scripts=False)
    assert preview.is_visible("#paper") and not preview.is_visible("#interactive")
    menu = preview.input_value("#priceList")
    studio.click("#studioTab")
    studio.click("#showText")
    assert menu == studio.input_value("#priceList")
    rows = re.findall(r"(\d)h · (\d+) photos +([₹,\d]+) / ([₹,\d]+)", menu)
    assert len(rows) == 9
    prices = {(int(h), int(n), d): price for h, n, a, b in rows
              for d, price in [(7, a), (2, b)]}

    def submit(line):
        studio.fill("#incoming", line)
        studio.click("#review [type=submit]")

    for h, n, days in itertools.product([2, 3, 4], [10, 20, 30], [7, 2]):
        for key, val in enumerate([h, n, days]):
            recipient.click(f'[data-key="{key}"] [data-v="{val}"]')
        price = prices[h, n, days]
        assert recipient.inner_text("#price") == price
        for reply in [recipient.input_value("#reply"), f"Q27-v1 {h}/{n}/{days}"]:
            submit(reply)
            assert studio.is_visible("#reviewed") and studio.inner_text("#oldPrice") == price
            assert studio.locator("#diff td:last-child").all_text_contents() == [
                f"{h} hours", f"{n} photos", f"{days} days"]
            assert price in studio.input_value("#recap")
    for bad in ["Q27-v2 4/30/2", "Q28-v1 4/30/2", "Q27-v1 4/30/5", "Q27-v1 4/30/2 ₹1",
                "Q27-v1 / 8h / 10 photos / 7d", "Q27-v1 4/30", "almost a reply"]:
        submit(bad)
        assert studio.is_visible("#invalid") and not studio.is_visible("#reviewed")

    for width in [1440, 1081, 1030, 930, 890, 810, 751, 600, 390, 375, 320]:
        for page in (recipient, studio, preview):
            page.set_viewport_size({"width": width, "height": 844})
            assert page.evaluate("document.documentElement.scrollWidth") <= width, width
            field = "#reply" if page == recipient else "#priceList"
            assert page.locator(field).evaluate(
                "e => e.scrollWidth <= e.clientWidth + 1 && e.scrollHeight <= e.clientHeight + 2"
            ), (field, width)
    assert not failures, failures
    print("PASS: 18 interactive + 18 text replies, 7 rejected inputs, repricing, saved copy,")
    print("script-free price list, 11 viewport widths. No external requests or page errors.")
    edge.close()
    chrome.close()


if __name__ == "__main__":
    with TemporaryDirectory() as temp, sync_playwright() as playwright:
        run(playwright, Path(temp))
