# Example · A quote you can reply to

This is the original concept note and standalone quote demo. [Back to PocketDeploy](../../README.md) for the current app.

**Start with a freelance studio that needs a client to choose a package, not a developer who wants another way to bundle JavaScript.** A package is useful if it gets an answer back to the studio without anyone retyping the client's choices, guessing which quote they saw or setting up a service.

This folder contains a working experiment and a product recommendation. The demo is one fictional photography quote. It doesn't yet package other people's apps.

## Try both sides in one minute

Open [PocketDeploy-Reply.html](PocketDeploy-Reply.html) in a desktop browser. You can disconnect first. The file includes the source and MIT license. No account, install, API key, server or model is needed.

1. In **Client view**, choose 4 hours, 30 photos and 2 days. The estimate is **₹28,000**. Save a copy, rename it and open it in a different browser. The choices travel with the new file.
2. Choose **Try this reply in Studio view**. The studio receives `Q27-v1 / 4h / 30 photos / 2d`. It compares three choices with the base package and recalculates the total from its own rates. The client doesn't send a price.
3. Select **Simulate a new rate card**. The same job now costs **₹29,500**. The summary shows both amounts so the studio can ask before proceeding. Nothing is sent automatically.
4. Select **Clear reply and show text quote**. This is what the studio could paste into a chat if an attachment won't open. Type `Q27-v1 4/30/2` and select **Compare choices**. You get the same result. Change `v1` to `v2` to see the wrong-version check.

The key experiment is step 4. Someone can participate without running a file at all. The creator can keep working from the same original, whether the response came from the app or a phone keyboard.

## What would make people switch?

| Capability | What already exists | Product decision |
|---|---|---|
| Create one HTML file | [vite-plugin-singlefile-offline](https://github.com/Jacobinwwey/vite-plugin-singlefile-offline) bundles a Vite build. [Slingcode](https://slingcode.net/) already makes and shares apps in a browser. | Use existing bundlers where they fit. A smaller file alone is a weak reason to switch. |
| Prove an app works offline | [AppCapsule](https://github.com/carlogiovannifalocco-byte/appcapsule) replays a recorded journey offline and produces a report. Its [compatibility guide](https://github.com/carlogiovannifalocco-byte/appcapsule/blob/main/docs/compatibility.md) specifies that browser storage isn't exported. | Test a second person's copy, then bring that person's reply back to the original. Show exactly which steps passed. |
| Keep edits with the file | [Offidia](https://github.com/cr545l/offidia) stores an editable document inside its own HTML. [TiddlyWiki](https://tiddlywiki.com/static/Saving.html) offers saving methods by platform. | Let the author define which fields travel and which stay private. Make “saved on this device” visibly different from “included in the copy.” |
| Send decisions back | [Acrobat](https://helpx.adobe.com/acrobat/using/collecting-pdf-form-data.html) can import returned form data. [yaml-form](https://github.com/ncukondo/yaml-form-cli) generates offline forms with submission options including email. [Webxdc](https://webxdc.org/) supports collaboration inside compatible chats. | Use ordinary text for small replies. Show a change review before applying anything. No special chat client or hosted inbox needed. |
| Give customers choices | [Qwilr](https://qwilr.com/product/quotes/) and [Quotient](https://www.quotientapp.com/) already offer interactive pricing and optional items. | Test with freelancers who handle quotes in chat and don't need payments, tracking or CRM features. A team that needs those features is better served by an existing quoting system. |

The opportunity is combining these capabilities into one repeatable handoff for different kinds of apps. The evidence doesn't establish that nobody else does this.

## Where users get stuck

- **A file that works for me can fail for you.** [MDN](https://developer.mozilla.org/en-US/docs/Web/API/Window/localStorage#description) says storage behavior for local files is undefined. In both browsers tested here, reading a renamed copy in the same context returned our stored value, 20. Opening that very copy in a fresh context returned nothing. The exported quote carried all three choices into the fresh context.
- **The attachment may never open.** People reported trouble [sharing HTML on phones](https://news.ycombinator.com/item?id=46256532) and [running scripts in file previews](https://news.ycombinator.com/item?id=43379218). A text menu works even if a chat blocks HTML completely. A static preview alone cannot fix that.
- **The next version can strand the old work.** A [single-file app user](https://news.ycombinator.com/item?id=46353527) described the trouble of updating while keeping data. Another [described losing unsaved edits](https://news.ycombinator.com/item?id=42479232). Include a version in every reply and support a deliberate move to the new version.
- **A spreadsheet is a real competitor.** A [freelancer's account of replacing SaaS with local tools](https://news.ycombinator.com/item?id=47298161) drew [exactly that comparison](https://news.ycombinator.com/item?id=47315710). The test is whether both sides reach the right answer with fewer messages than with their current template.

These are individual reports and a browser experiment, not a customer survey. The assumption that clients will prefer this workflow is untested.

## What to build, in order

| Priority | Feature | First useful version |
|---|---|---|
| 1 | **Reply to an app** | Turn the demo's fixed options into a reusable template. A creator enters a title, options and prices, then exports the app, text menu and matching reply reader together. Both routes use the same rules. |
| 2 | **Test as recipient** | Save a copy, rename it, reopen it offline with empty storage, change a value, return the reply and verify the original can read it. On failure, name the missing field or asset. Give the creator a shareable test report listing browsers, steps and untested paths. |
| 3 | **Show what travels** | Let a creator preview the public file, the recipient's saved copy and the outgoing reply separately. For example, public prices travel; internal costs never enter the client file. Show the exact outgoing text before copying. |
| 4 | **Update without starting over** | Open a v1 response against a v2 project. Show unchanged choices, removed options and new totals side by side. Ask the recipient to reselect only what changed. Keep the old copy intact. |
| 5 | **Remix without client data** | A recipient who likes the tool can start a blank version with their own rates. Strip selections, attachments, notes and identifiers. Let contributors share the clean template with a passing handoff test. |

**The next engineering milestone:** make a second app without changing the reply reader. Try a design review: a client picks layout B, header A and a compact checkout. The designer receives a list of differences against the draft. If that requires rewriting the entire system, we have a quote maker, not a toolkit yet.

The developer supplies stable field IDs, allowed choices, defaults, an app ID and a revision. The toolkit generates the text and file formats, validates incoming choices and displays the difference. The original app owns business rules such as pricing. For larger responses use a data-only file, never an executable returned by the client. A reply expresses a preference and proves neither identity nor approval.

Keep the first release small: support a local HTML entry point and explicitly declared fields. A local calculator can work; a live payment or login system still requires its service. Skip native wrappers, cloud sync, an AI generator and arbitrary backend conversion until people reuse the basic handoff.

## The launch test

**Demo for the repository:** disconnect the network, send a quote, close the first browser, reopen the renamed copy in another browser and paste a one-line reply back. Change the rates. Show the ₹1,500 discrepancy before anyone agrees. Then repeat with only a text message.

1. Recruit 10 freelancers who regularly quote work in chat, each paired with a recipient. Use two equivalent fictional jobs. Alternate which job and method comes first: their current PDF/spreadsheet workflow or PocketDeploy.
2. Ask the recipient to make a change and send it back without coaching on their usual device. Record first-open failures, time, clarification messages, choice accuracy and whether both sides agree on the total. Include one rate change. Ask which version they would use again.
3. For one week, count voluntary second uses through interviews. Ask for counts only, never client files. Separately ask three developers to adapt the second template using only the instructions.

**Proposed decision rule:** continue if at least 8 of 10 pairs finish unaided, the median number of clarifications drops by at least one, no stale price goes unnoticed and at least 4 creators reuse it. If the current workflow already requires zero clarifications, compare completion time and repeat use instead. If most choose text only, make the menu the first thing people see. If fewer than two developers can adapt the template, simplify the authoring format before adding frameworks.

## What this prototype proves

[The recipient test](test_recipient.py) ran on Windows with Chrome 159 and Edge 159, both Chromium browsers, using offline browser contexts. All 18 calculator replies and all 18 text replies matched the script-free menu, line items and totals. Seven malformed or mismatched inputs were rejected. A renamed Chrome export reopened with the correct choices in Edge. The test saw no external requests or page errors. Layout checks covered 11 widths from 320 to 1,440 pixels. These were desktop viewport checks, not physical phone or messaging-app tests.

The demo has one fixed quote, explicit save-as-copy, text fallback, a version check and a simulated price change. The test is a script, not a general verifier or product button. The demo contains only public fictional data. It does not send messages, sign agreements or process payments.

To rerun the optional developer check, install Python, Playwright for Python, Chrome and Edge, then run `python test_recipient.py` here. The HTML file itself needs none of the test tools.

**Naming:** [pocketcontext/pocketdeploy](https://github.com/pocketcontext/pocketdeploy) and [ankit2-sudo/PocketDeploy](https://github.com/ankit2-sudo/PocketDeploy) already use this name for deployment tools. Use PocketDeploy as a working title; choose a more searchable public name before publishing.

Code: [MIT](../../LICENSE).
