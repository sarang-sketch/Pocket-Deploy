# PocketDeploy v0.4.0 — developer preview

**All 18 regression checks pass, including the ten failures in the last review.**
The Windows x64 package is ready for a small pilot. A stable release still needs
physical phones, native checks on the other platforms and a hosted CI run.

[30-second demo](docs/weekend-review.gif) · [Replay the review](README.md) · [Run the checks](CONTRIBUTING.md#before-opening-a-pull-request) · [Release steps](docs/publish.md)

## What changed

| Earlier failure | Verified result |
| --- | --- |
| A stale choice applied the wrong backup | The resolver checks both versions shown. A change in a second tab requires a fresh decision. Local edits and deletions survive. |
| Delete, Undo and Retry duplicated a note | Restoring the same draft preserves the unconfirmed submission ID. The inbox gets one note. An edited message can still be sent separately. |
| Compare showed the homepage under a checkout label | Starting Compare after navigating away reopens the recorded route in both panes. Missing pages are identified. Scroll, form and login state still need manual checks. |
| A restored report confused the reviewed build with the saved build | The dashboard and CLI distinguish the original Build 1 from the saved Build 2, including their fingerprints. |
| Strict export approved six broken offline pages | Five fixtures render like the originals offline: nested sprite images, CSS image sets, inline frame assets, module-relative asset URLs and implicit HTML with a doctype. A separate-page redirect is rejected with its destination and no output file. Use a site ZIP for multiple pages. |

The [standard browser run](tests/browser/run-all.mjs) includes the [18 regressions](tests/browser/recheck.mjs).
The [Action](.github/actions/pocketdeploy-check/action.yml) now requires separate
opt-ins for Markdown and packet sharing and a matching review. On Windows it
checks for a working Python interpreter instead of accepting a Store shortcut.

## Evidence for the candidate

- **Source:** `c667b24`. The application and tests are unchanged from `85eca63`.
  A clean checkout built the same Windows x64 executable byte for byte. A fresh
  checkout of the packaging commit verified all six final archives.
- **Automated:** formatting, module checks, vet, uncached Go and race tests
  across seven packages, three FieldBoard tests and four browser suites passed.
  The browser suites used the packaged Windows x64 app. Only that platform
  ran natively.
- **Local workflows:** restored the included sample packet,
  applied the revised ZIP, compared the marked row and resolved the note.
  A keyboard-only review sent a mark at (319, 582) in a 320 × 583 preview;
  the host located and resolved it.
- **CI:** workflow lint passed. All five local report cases passed. Only the
  explicitly shared match contained the example note. The default match,
  absent packet, mismatch and invalid packet did not. GitHub upload and
  download remain unverified; this checkout has no configured remote.

| Local Windows x64 artifact | SHA-256 |
| --- | --- |
| `dist/pocketdeploy-windows-amd64.zip` | `fad46e11b710433b2a2ab5255008c616eb8d4067f826a589a2782822d30bba01` |
| `pocketdeploy.exe` | `2eeab674d99a51578c0cefa6844220d38728570f27f93aba58328876d8283d10` |

These checksums identify this local build. Use the accompanying
`dist/SHA256SUMS.txt` for all six archives. Rebuilt archives can differ.

## Local capacity

The active dashboard now polls every second and the idle dashboard every two.
One send previously took 2,001 ms. In the final run, **320/320 notes arrived
exactly once**. The timing includes dashboard polling, from Send to inbox.

| Concurrent reviewers | Received / sent | Median | 95th percentile | Slowest | Over 2 s |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 20 / 20 | 508 ms | 888 ms | 944 ms | 0 |
| 5 | 100 / 100 | 450 ms | 925 ms | 960 ms | 0 |
| 10 | 200 / 200 | 629 ms | 935 ms | 959 ms | 0 |

The full inbox kept all 200 notes and left note 201 in the sender's draft.
These were separate Chromium profiles on one PC, with one active inbox among
12 small sites. They do not measure phone or Wi-Fi performance.

The larger workspace test loaded 12 sites of about 16 MiB each, applied six
updates and removed 11 projects in four rounds, refilling between rounds.
Build 7 kept its note. First preview took 815 ms, updates took 144–168 ms
and the app's working set went from 259 MiB to a 438 MiB peak and 318 MiB
afterwards. Idle CPU sampled 0.29% and 0.59% of one core before and after.
The sites used compressible test files and measurements exclude the browser.

To reproduce after [installing the test dependencies](CONTRIBUTING.md#before-opening-a-pull-request),
run from `tests/browser` with an extracted executable. On Windows, for example:

```powershell
npm test -- C:\path\to\pocketdeploy.exe
node recheck.mjs --capacity C:\path\to\pocketdeploy.exe
node recheck.mjs --workspace C:\path\to\pocketdeploy.exe
```

## Before a stable release

1. Run [manual CI](docs/ci-integration.md#action-outputs) from a GitHub repository.
   Confirm all three OS jobs and the downloaded artifact checks pass.
2. Run the [device checklist](project.md#before-calling-a-release-ready) on clean
   installations. Check real iOS Safari and Android Chrome over Wi-Fi and a hotspot:
   QR to first page under 10 seconds, inbox within two seconds, rotation, edge
   marks, enlarged text and link retirement after Stop. Check FieldBoard sync
   through restart and open a saved review and offline file on a second machine.
3. Repeat with realistic sites and active reviewers for an hour. Run the
   [five-person trial](project.md#neutral-five-user-test) before broad promotion.

## Earlier audits

<details>
<summary>Third audit — superseded by the fixes and measurements above</summary>

### PocketDeploy v0.4.0 — release decision after the five fixes

**All five original problems passed their reproductions (8/8). Hold the stable release.** Ten additional cases failed on the packaged Windows app. The most serious lets a user approve one backup and unknowingly apply a different one. The other failures affect offline exports, duplicate feedback and the accuracy of build comparisons and reports.

| Decision | Recommendation |
| --- | --- |
| Open the source | **Yes, as a developer preview** once the complete candidate is committed, its limitations are visible in the README, and a clean checkout builds and passes the standard tests. The current Git commit omits essential files. |
| Invite pilot teams | **Start small.** Use disposable projects for now. Fix the backup and review issues before teams rely on the app for real work. Keep offline export experimental until all six new cases pass. |
| Promote as stable or ready to scale | **No.** All 320 ordinary local sends arrived exactly once. The largest group was ten browser profiles on one PC. Physical phones, real Wi-Fi, sustained use and clean installs across platforms still need evidence. |

[Reproduce the failures](#run-the-checks) · [Capacity measurements](#capacity-measurements) · [Publication checklist](#before-publishing) · [Previous reviews](#previous-reviews)

## What the engineer fixed

| Previous finding | Verified behavior on this candidate |
| --- | --- |
| Edited retry | The edited note was no longer silently discarded after a lost confirmation. |
| Keep local | Passport and Phone charger both survived a conflict, reload and **Keep local**. |
| Four strict-export examples | Form action, button override, simple SVG sprite and subtitle track each worked offline or were explicitly refused without writing a broken file. |
| Recheck → Compare | Both panes showed checkout when Compare was opened immediately after Recheck. |
| Saved review identity | The resaved packet retained the original fingerprint. CLI verification distinguished the original Build 1 from the saved Build 2. |

The [standard runner](tests/browser/run-all.mjs#L9) now includes all eight cases. The follow-up cases below exercise different sequences. A green standard run alone will miss them.

## Remaining failures

### 1. A stale tab can apply the wrong backup — fix first

**Reproduce:** Open the same portable checklist in tabs A and B sharing storage. Start with **Passport**. Import a **Rain jacket** backup in A and leave its conflict open. Import **Phone charger** in B. In A, click **Use incoming** while it still shows Rain jacket. Reload: the list contains only **Phone charger**. Passport was replaced by a backup the user did not select.

**Acceptance:** Both buttons must act on the exact local and incoming versions shown. If either version changed or the conflict disappeared, leave the data intact, refresh the comparison and require another decision. Verify Passport survives the stale click, then a fresh confirmation applies Phone charger. Cover both choices and deletion as well as edits.

[Reproduction](tests/browser/recheck.mjs#L305) · [Buttons pass only the key and choice](internal/bundle/singlefile.go#L2596) · [Resolver reads the latest conflict by key](internal/bundle/singlefile.go#L2435)

### 2. Strict export approves six broken standalone pages

Each source fixture worked with its files available. Each `bundle-html --strict --json` run returned success and `ready`. With the exported file alone in offline Chromium, the results were:

| Input | Observed after export |
| --- | --- |
| Meta refresh to `home.html` | The destination never appeared within the three-second check. |
| `icons.svg#logo` containing an image reference to `hero.svg` | The nested image requested a missing file. |
| CSS `image-set("hero.svg" 1x, "hero2.svg" 2x)` | The selected background image was missing. |
| Inline iframe `srcdoc` containing an image | The frame requested a missing file. |
| Module using `new URL("./hero.svg", import.meta.url)` | The URL constructor threw “Invalid URL.” |
| Valid `<!doctype html>` with implicit HTML and head elements | Inserting metadata before the doctype switched standards mode (`CSS1Compat`) to quirks mode (`BackCompat`). This can change layout even with no external assets. |

**Acceptance:** For the first five, either preserve behavior offline or identify the unsupported dependency, return a nonzero strict result and leave no HTML file. Preserve the doctype and layout for the sixth. Check the isolated export against the original and keep the four earlier cases green. Until then, recommend the site ZIP when a user needs the complete set of files.

[Fixtures and checks](tests/browser/recheck.mjs#L396) · [HTML](internal/bundle/singlefile.go#L767) · [SVG](internal/bundle/singlefile.go#L577) · [CSS](internal/bundle/singlefile.go#L351) · [Modules](internal/bundle/singlefile.go#L414) · [Metadata insertion](internal/bundle/singlefile.go#L2077)

### 3. Undo after a lost confirmation duplicates a note

**Reproduce:** Let the host receive “The footer is clipped” but drop the response. Select all, delete, undo and retry after the posting cooldown. The inbox now has **two identical notes**. A momentarily empty draft clears the pending submission ID and warning.

**Acceptance:** Preserve the last unconfirmed payload, ID and warning until confirmation or explicit discard. Undoing back to that payload must reuse its ID and leave exactly one host note. A deliberate edit must still be deliverable separately. Also try cutting and pasting the text back.

[Reproduction](tests/browser/recheck.mjs#L274) · [Draft reset](internal/web/guest/app.js#L421) · [Retry ID selection](internal/web/guest/app.js#L464)

### 4. Compare can label the homepage as checkout

**Reproduce:** Mark `/checkout.html` on Build 1, update the site and choose **Recheck this page**. Follow **Go home** inside the Build 2 preview, then enable **Compare**. Before shows Checkout 1. After shows **Home 2** under **After · Build 2 · /checkout.html**. This can lead to a wrong decision about a fix.

**Acceptance:** Reopen the selected route in both panes on comparison, or explicitly show when a pane has left it. The iframe's original `src` attribute does not establish which page it currently displays. Test navigation inside either pane, toggling Compare and a missing route. Do not claim to restore login, scroll or form state.

[Reproduction](tests/browser/recheck.mjs#L358) · [Recheck](internal/web/static/app.js#L380) · [Compare](internal/web/static/app.js#L440)

### 5. A restored report identifies the wrong saved build

**Reproduce:** Attach a Build 1 packet to Build 2, save, restore the new packet on Build 2 and download Markdown. The CLI correctly reported a match with `packetBuild: 2` and `sourceBuild: 1`. The dashboard report instead said **Match (packet saved for Build 1)** and used the original fingerprint for both roles. The saved file itself retained both identities.

**Acceptance:** Keep the saved target and reviewed origin separate on import. The report, dashboard and CLI must agree on both build numbers and fingerprints after two save/restore cycles. Check a mixed-origin merge too. A file match does not prove that a person verified a fix.

[Reproduction](tests/browser/recheck.mjs#L375) · [Origin selection](internal/web/server.go#L336) · [Restored metadata](internal/web/server.go#L434) · [Report](internal/web/dashboard.go#L342)

## Run the checks

From the repository root, use the [contributor setup](CONTRIBUTING.md#before-opening-a-pull-request) to install the browser dependencies. Build the development executable for the standard suite. Run each follow-up command independently; the audit should exit nonzero on this candidate. Append an extracted executable path after the flag to test a release package, e.g. `node recheck.mjs --audit "C:\path\to\pocketdeploy.exe"`. The workspace test reports memory and CPU on Windows.

```sh
go build -trimpath .
cd tests/browser
npm test
node recheck.mjs --audit
node recheck.mjs --capacity
node recheck.mjs --workspace
```

| Check | Evidence for this candidate |
| --- | --- |
| Formatting, modules, vet, Go tests and race detector | Passed, including uncached and race runs across all seven Go packages. |
| FieldBoard sample | 3/3 Python tests passed. |
| Standard browser suite on the development build | 4/4 suites passed, including the eight original regression cases. |
| Extended audit on the extracted Windows x64 executable | **8/18 passed.** All original cases passed; the ten new cases failed. This command includes the original eight. |
| Release package verification | 6/6 archives passed checksum and structure checks. Only Windows x64 was run natively. A fresh release build matched the extracted executable byte for byte. |
| CLI quickstarts | The offline and review commands tested in sequence now use distinct output names and completed successfully. |

**Tested copy:** Working tree based on `0a61726`, Windows x64, Go 1.26.12, Chromium. The application source and six archives matched the isolated test copy. At the time of comparison, only the generated Full-Stack screenshot and the expanded test script differed. Windows x64 executable SHA-256: `fe0410e1f8f38da7e73f61a4f697d742378248601ac098796177b2fa61e75249`.

**Return with the fixes:** candidate commit, link to hosted checks, **18/18** audit output, both capacity runs, and device results. Once green, include the ten cases in the standard runner so a future change cannot silently reintroduce them. Keep timing and larger workspace runs separate.

## Capacity measurements

**Ordinary delivery:** The [reviewer test](tests/browser/recheck.mjs#L458) used 12 tiny sites, one active inbox and 20 rounds per group. Each reviewer used a separate Chromium profile on the same PC. Times include the dashboard poll, measured from clicking Send to insertion in the inbox.

| Reviewers | Unique notes / sent | Median | 95th percentile | Slowest | Over 2 s |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 20 / 20 | 1,207 ms | 1,876 ms | 1,927 ms | 0 |
| 5 | 100 / 100 | 701 ms | 1,757 ms | 1,776 ms | 0 |
| 10 | 200 / 200 | 805 ms | 1,787 ms | 1,824 ms | 0 |

All 320 messages and unique IDs matched within their runs. The full inbox preserved the original 200 and kept note 201 as an unsent draft. The slowest delivery had only 73 ms of margin against the [two-second target](project.md#L444). These figures exclude the lost-confirmation case above.

**Larger projects:** The separate [workspace test](tests/browser/recheck.mjs#L555) loaded 12 ZIPs, each with about 16 MiB of highly compressible content, applied six updates and removed 11 projects four times, refilling between rounds. Build 7 and its note survived. On the packaged app, first preview took 754 ms and updates took 149–157 ms. The app's working set was 257 MiB initially, peaked at 466 MiB and was 371 MiB five seconds after the last removal. Idle CPU sampled about 0.6% of one core before and 0.3% after. Measurements exclude Chromium.

Memory did not rise every round. Four rounds cannot establish long-term memory behavior. Repeat for an hour with realistic photos, scripts and fonts, active reviewers, and lower-memory hardware. Measure failures and delivery latency during updates. The 12-project and 64 MiB per-site limits are input bounds, not a performance guarantee.

## Before publishing

- [ ] **Prepare the actual source.** This checkout had 23 modified and 48 untracked files, no configured remote and no tags. The new packages, examples, test runner and local Action are among the untracked files. Review and commit the intended source, tests, licenses and docs together. Verify a clean clone before following [the push instructions](docs/publish.md#L8). Pushing the existing commit alone would publish the older app.
- [ ] **Make the preview scope visible.** Lead with a short QR → mark → update → compare demo. State the known limitations near the [offline quickstart](README.md#L88). Replace [“shipped”](project.md#L893) until there is a release link, correct [three suites](CONTRIBUTING.md#L54) to four, and match the selected version to the [release notes](docs/release-notes.md#L1) used by the [workflow](.github/workflows/release.yml#L54).
- [ ] **Choose explicitly whether to share notes in CI.** A local run of the [Action's report step](.github/actions/pocketdeploy-check/action.yml#L133) with synthetic data returned exit 1 for a mismatch but still wrote the note to Markdown. The [upload step](.github/actions/pocketdeploy-check/action.yml#L182) runs even on failure. For verification only, set **both** `include-report: 'false'` and `include-packet: 'false'`. That kept the marker out locally. Recommend opt-in report text, especially on mismatches. Check actual downloaded artifacts in hosted CI with matching, mismatched, absent and invalid packets. The local test did not upload anything.
- [ ] **Before stable release, verify real devices.** Follow the [device checklist](project.md#L808) on clean installations. Test a physical iPhone and Android phone over Wi-Fi and a hotspot, QR to page under 10 seconds, delivery within two seconds, rotation and edge marks, then the old QR after Stop. Test FieldBoard persistence across restart and move a saved review and offline file to a second machine. Run each package natively before claiming support for that platform.

**Launch focus:** The local app can serve a small pilot on the tested PC. More downloads do not put every user on a shared server. Before broad promotion, run the [five-person trial](project.md#L143), watch for wrong-build decisions or lost work, and see whether teams return for a second review. The earlier GitHub positioning ideas remain in the history below.

</details>

<details>
<summary>Second review — historical failures and measurements, superseded by the results above</summary>

### PocketDeploy v0.4.0 — second release review

**Decision: hold the stable release.** All three existing browser suites now pass. On the packaged Windows app, eight targeted checks exposed five problems. Two can silently lose edits. Fix retry and backup handling first, then correct offline export, comparison and saved review history.

**Scale:** 320 of 320 notes arrived exactly once in [local tests with 1, 5 and 10 reviewers](#local-capacity-test). The app can serve a small review group on this PC. Real Wi-Fi performance and repeat use by independent teams remain unproven. For GitHub, [lead with the phone review demo](#github-launch-recommendation).

**What to send back:** the candidate commit, [test results](#how-to-retest), a link to the hosted CI run and the device results in [Release evidence](#release-evidence). The [first audit](#first-audit) is retained for reference. Its findings are not a current to-do list.

## Five failures to fix

### 1. A changed retry can be acknowledged and discarded — P0

**Observed:** Send “Initial note.” Let the host accept it but lose the response. Close and reopen the draft. Append “ with crucial follow-up” and retry. The server returned `{duplicate: true, ok: true}`. The reviewer saw **Note sent to the host** and an empty draft. The host had only “Initial note.”

**Fix:** Reuse a submission ID only for the same content. Either freeze the pending version and offer **Send edited note separately**, or detect changed content and ask how to proceed. A duplicate receipt must never clear different text, steps, route or mark. Verify unchanged retries still produce exactly one note and edits either reach the host or stay visibly unsent.

[Draft handling](internal/web/guest/app.js#L408) · [Receipt handling](internal/web/review.go#L344) · [Reproduction](tests/browser/recheck.mjs#L90)

### 2. “Keep local” can delete newer checklist items — P0

**Observed:** Open the packaged offline checklist in two fresh browser profiles. Add **Passport** locally and **Rain jacket** in the other profile. Import the other backup to create a conflict. Leave it unresolved, add **Phone charger** locally, reload and choose **Keep local**. Only Passport remained, even after another reload.

**Fix:** Re-read the current value before applying either choice. If it has changed since the conflict was recorded, refresh the comparison and require a new decision. Show enough of both lists for a person to choose. Test edits and deletions between import and resolution, with and without reload. **Keep local** must leave the current local list intact.

[Conflict resolution](internal/bundle/singlefile.go#L2194) · [Conflict controls](internal/bundle/singlefile.go#L2292) · [Reproduction](tests/browser/recheck.mjs#L125)

### 3. Strict export still approves broken offline files — P0 for offline distribution

**Observed:** Each case was packaged separately with `bundle-html --strict --json`, with its referenced file present. Each returned exit 0, status `ready` and no warnings. Opened alone in offline Chromium:

| Input in index.html | What failed |
| --- | --- |
| `<form action="thanks.html"><button>Continue</button></form>` | Continue failed with `ERR_FILE_NOT_FOUND`. |
| `<form><button formaction="thanks.html">Continue</button></form>` | The button's destination also failed with `ERR_FILE_NOT_FOUND`. |
| `<svg><use href="icons.svg#logo"/></svg>` | The icon did not render; its measured width was zero. |
| `<video controls><track src="captions.vtt" kind="subtitles" default></video>` | The browser could not load the captions. |

**Fix:** Embed a dependency when supported or identify the element and file, mark the export degraded and fail strict mode without writing HTML. Check `formaction` overrides, SVG sprites and captions in the exported file. Preserve the hosted ZIP option. For the positive control, a nested iframe with its own script and image did work offline.

[Scanner](internal/bundle/fingerprint.go#L496) · [HTML rewriting](internal/bundle/singlefile.go#L490) · [All four offline cases](tests/browser/recheck.mjs#L191)

### 4. Recheck and Compare can show different pages — P1

**Observed:** Navigate to checkout in Build 1, enter `/checkout.html` as the route and mark a spot. Update to Build 2, select **Recheck this page**, then **Compare**. Before showed **Home 1** while After showed **Checkout 2**. A reviewer cannot check the same control on those two pages.

**Fix:** Keep the selected route with the active note, regardless of the order in which the controls are used. Test both orders, toggling Compare off/on, a missing page in just one build and a note older than the available comparison. Show separate outcomes for each pane and never imply the user’s form or scroll state was recreated.

[Recheck](internal/web/static/app.js#L323) · [Compare](internal/web/static/app.js#L389) · [Reproduction](tests/browser/recheck.mjs#L241)

### 5. Resaving an attached packet loses the reviewed build’s identity — P1

**Observed:** Save a Build 1 review, update the site, reopen the old packet in Build 2 and choose **Replace anyway**. After the mismatch banner appears, save another packet. The original fingerprint is absent from the entire new file. The live mismatch banner cannot be reconstructed from it. A build number alone cannot distinguish projects.

**Fix:** Preserve the source fingerprint and build separately from the current export target. For merges involving multiple sites, associate each note with its origin. Keep older packets readable. After two save/reopen cycles, show the original and current identities in the dashboard, CLI and Markdown. Distinguish a file match from a human verification of the fix.

[Packet export](internal/web/dashboard.go#L257) · [Saved metadata](internal/packet/packet.go#L83) · [Reproduction](tests/browser/recheck.mjs#L252)

## How to retest

From the repository root, after the [documented setup](CONTRIBUTING.md#before-opening-a-pull-request):

```sh
go build -trimpath .
cd tests/browser
npm test
node recheck.mjs
node recheck.mjs --capacity
```

| Command | Result | What it covers |
| --- | --- | --- |
| `npm test` | 3/3 suites passed | Existing review, feature and full-stack suites on the development build. |
| `node recheck.mjs` | 0/8 cases passed | Five issues above on the packaged Windows build. Issue 3 accounts for four cases. |
| `node recheck.mjs --capacity` | 3/3 scenarios passed | Delivery, unique IDs and full-inbox behavior on the packaged Windows build. Timing is reported separately. |

Append a path to either follow-up command to test an extracted executable, e.g. `node recheck.mjs --capacity "C:\path\to\pocketdeploy.exe"`. The eight checks target known gaps and return a nonzero exit code on failure. Run the capacity command separately even if the first command fails. Once fixed, add the eight regression cases to [the standard runner](tests/browser/run-all.mjs#L9).

## Progress since the first audit

| Original item | Current evidence |
| --- | --- |
| 1–2. Inbox and workspace | Passed stale dialog protection, saving live notes, merging with fresh IDs, project switching with reused note IDs, and keyboard focus across polls. |
| 3. Review packets | Build 2/SPA resume and Build 3 update passed. A 200-note packet resaved at 2,404,843 bytes verified successfully. Cross-build origin is still open (#5). |
| 4. Backups | The earlier blue → red case stayed red after export and old-backup import. Delaying A+B and changing B to C downloaded A+C. Resolving an older conflict remains unsafe (#2). |
| 5. Offline export | The old link and fetch cases now fail strict mode, and the embedded iframe works. The checklist persists across tab reopen. See #3 for missed dependencies. |
| 6. Release | Default build now passes all three suites. FieldBoard and the checklist are packaged. From an extracted Windows archive, FieldBoard went Stopped → Healthy after approval → Stopped. |
| 7–9. Retry, keyboard, Google and runtime | Unchanged retry, focus, missing Google configuration, explicit fallback, minimum version checks and bounded restart tests passed. Editing while retrying still fails (#1). No live Google sign-in was tested. |
| 10–11. Automation and documentation | Missing-input JSON checks passed. MCP distinguishes readiness from creation. The Action now conditionally copies a matching packet. Hosted artifact behavior and public release claims still need proof. |
| Optional recheck | The current page opens at the requested route. See #4 for the comparison gap. |

## Local capacity test

The [repeatable test](tests/browser/recheck.mjs#L269) starts a fresh packaged app for each row with 12 distinct, tiny sites. Each reviewer uses a separate Chromium profile on the same Windows PC. All reviewers send to one project for 20 rounds, with varying pauses between rounds. Timings measure the click on **Send** to the note appearing in the dashboard's page structure, including the normal two-second poll. Notes sent together may appear in the same poll.

| Reviewers | Unique notes received / sent | Median | 95th percentile | Slowest | Over 2 s |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 20 / 20 | 726 ms | 1,715 ms | 1,935 ms | 0 |
| 5 | 100 / 100 | 743 ms | 1,753 ms | 1,762 ms | 0 |
| 10 | 200 / 200 | 799 ms | 1,813 ms | 1,860 ms | 0 |

All 320 messages and IDs matched within their respective runs, with no loss or duplication. At the 200-note limit, the app refused note 201, kept it in the draft and left the other notes unchanged. This measures ordinary sends. It does not cover the lost confirmation in issue 1. The [two-second target](project.md#L444) held here, with little margin for network delay. These timings are one local run, not a Wi-Fi guarantee.

## Release evidence

**Verified locally:** Working copy based on `0a61726`, Windows x64, Go 1.26.12, Chromium. Module, formatting and vet checks, uncached Go tests and race tests across seven packages, three FieldBoard tests, and all three existing browser suites passed in a temporary copy. All six archives passed checksum and structure verification. Only Windows x64 was executed natively. Its packaged executable matched a fresh release build byte for byte (SHA-256 `49fa935424c7fe37011278c97287b169513e1ce3f9145f199e465508ffee966a`).

**First use:** One run took 220 ms to sample preview and 1.854 s to the local reviewer. In a separate 10-reviewer check, the old invitation stopped working after **Stop**.

- [ ] **Make a reproducible candidate.** Before this recheck there were 22 modified files and 47 untracked files including the earlier report. No Git remote or tag was configured in this checkout. Commit the intended source, examples, tests and Action together; verify from a fresh clone. Following the push instructions now without committing would send the older project. Replace “shipped” with “candidate” until a release exists and link the exact commit and assets.
- [ ] **Use real devices.** Follow the [launch targets](project.md#L436) and [device checks](project.md#L808). Test the downloaded build on clean Windows, iOS Safari and Android Chrome over home Wi-Fi and a hotspot. Record times, rotate and mark near an edge, verify two-way FieldBoard edits across restart and try the old QR after Stop. Run the native packages on each platform claimed as tested. Copy an offline file and review packet to a second machine and verify both after restart.
- [ ] **Make sharing review text explicit.** With an invented mismatched packet, local `review verify` exited 1 but `review report` exited 0 and wrote the note into Markdown. [The Action](.github/actions/pocketdeploy-check/action.yml#L137) runs both and requests upload even on failure. Clarify in [the guide](docs/ci-integration.md#L62) that `include-packet: false` omits only the raw file. Offer verification without exporting note text. Try matching, mismatched and absent packets on a real pull request and inspect the downloaded artifacts.
- [ ] **Make the quickstarts work when pasted.** In a fresh directory the second [README export](README.md#L96) failed with “The file exists.” The [CI examples](docs/ci-integration.md#L99) reuse both `app.html` and [`review.md`](docs/ci-integration.md#L107). Keep the no-overwrite protection. Give the second commands new filenames or label them as alternatives.
- [ ] **Align the draft version.** [Publishing instructions](docs/publish.md#L25) still suggest v0.2.0. The [release workflow](.github/workflows/release.yml#L54) attaches [v0.4.0 notes](docs/release-notes.md#L1) regardless of the supplied version. Verify the tag, draft title, notes and executable version agree.
- [ ] **Extend the capacity test.** Repeat with large sites, real devices, repeated build updates and project removal. Record memory and idle CPU before and after, plus lost or duplicate notes and delivery times. The limits of 12 projects, 2,000 files and 64 MiB per site are not performance results.

## GitHub launch recommendation

**Start with developers and small agencies checking mobile layouts before shipping.** Each user runs their own copy, so additional downloads do not put all reviews on one central service. The open questions are whether people discover the right repo, finish the first review, trust their saved work and come back. There is no verified usage or retention data for this candidate.

1. **Resolve the name before promotion.** A [public GitHub name search](https://github.com/search?q=PocketDeploy+in%3Aname&type=repositories) returned five results during this review; four had the exact name ignoring case. Two describe related deployment tools: [an Android platform](https://github.com/ankit2-sudo/PocketDeploy) and [Python deployment workflows](https://github.com/pocketcontext/pocketdeploy). Choose a distinct searchable name or a consistent qualifier such as “PocketDeploy — local website review.” Recheck availability before a rename.
2. **Show one outcome above the architecture diagram.** Suggested first line: “Scan a QR code, mark a problem on your phone, and check the fix side by side. No account or public upload.” Put a direct release link, a one-computer demo and a 30-second recording next to it. Demonstrate a clipped checkout button, the marked note, the corrected build and a clean ZIP. Put offline packaging, Full-Stack and MCP below the core workflow. Avoid promising cloud deployment or native app generation.
3. **Make the first contribution small.** Keep the MIT license, existing contributor guide and issue form. Add a sample review packet with artificial data, a paired before/after site, and three scoped starter issues with acceptance checks. A new contributor should reproduce the sample and run the relevant test without provider accounts.
4. **Validate demand before adding more features.** Run the [uncoached five-user task](project.md#L143). Require at least four completions, zero lost edits or wrong-build decisions, and a real follow-up review on a second project from at least two users within a week. These are proposed pilot targets. Track repeat use, downloads and independently submitted issues alongside stars; stars alone do not establish that people use the product.

**One add-on after the fixes:** offer **Copy issue** on a note. Preview a Markdown snippet containing the issue, route, viewport, mark, steps and original/current build labels. Let the author remove fields before copying. No account, automatic posting or live invitation is needed. Test whether a teammate can reproduce three sample issues without asking for more context.

</details>

<details>
<summary>First audit — historical findings before the engineer’s changes. Line numbers refer to the earlier source.</summary>

### PocketDeploy — engineering handoff for the first v0.4.0 candidate

**Hold the release.** The main static review workflow works, including exporting a ZIP that still runs after PocketDeploy exits. The candidate can also discard new feedback, resolve the wrong note, overwrite edited app data, and produce files that cannot be reopened. Fix the release blockers below before adding features.

**Scope:** I reviewed the working copy of [project.md](project.md), including its acceptance tests, against the working tree based on `0a61726`. Before this report, 20 files were modified and 42 were untracked, including the new packages, examples, tests and Action. The last commit alone does not contain this candidate. No release tags or Git remote were configured here. Treat “shipped” in the guide as a claim until there is a release link and a matching commit.

**Order of work:** Fix review integrity (1–3) and backup integrity (4) first. Correct offline export (5) and the release process (6) before distributing the candidate. Then close the remaining gaps below or narrow the advertised scope. Live Google services and native app packaging can wait until after the website review release.

## P0 — release blockers reproduced locally

For each fix, add a regression test that fails on this candidate. Keep the original files and review data intact on failure or cancellation.

### 1. Protect the live inbox when opening a saved review

**Reproduce:** Save two notes. Open that packet, leave the confirmation dialog open, send a third note from the reviewer, wait for the dashboard to refresh, then choose **Restore review**. The inbox went from three notes back to two. The dialog showed the incoming count without explaining what would be lost. **Attach to this build anyway** uses the same replacement logic.

**Fix and verify:** Show both counts and offer **Save current review**, **Replace notes** and **Cancel**. If “Attach” means merge, give incoming notes distinct IDs and preserve existing notes; otherwise call it replacement. Bind confirmation to the project and revision at inspection time. A new note, status change or project change must cancel the pending replacement and ask again. Apply the same revision check to workspace removal.

**Where:** [packet dialog](internal/web/static/index.html#L235), [inspection and submission](internal/web/static/app.js#L2172), [replacement](internal/web/server.go#L270), [workspace removal](internal/web/static/app.js#L1140). See the concurrency contract in [project.md](project.md#L713).

### 2. Keep feedback and actions attached to the same project

**Reproduce:** Open A and B in one workspace. Send A’s first marked note, “Alpha” at 390 × 715, then B’s first, “Beta” at 500 × 743. Switch back to A. The server returned Alpha, but the dashboard still showed Beta and its size. Clicking **Resolve** and refreshing revealed that Alpha had been resolved.

**Fix and verify:** The dashboard reuses rows by numeric ID, which restarts in each project. Reset the row cache and selected mark on project or inbox replacement, or key by project, inbox generation and ID. Keep keyboard focus on ordinary polls. Test A → B → A, plus restoring a different packet with the same IDs. Text, size, mark, status and downloaded report must all match the active review without a refresh.

**Where:** [row and click handlers](internal/web/static/app.js#L902), [row reuse](internal/web/static/app.js#L980), [project switch](internal/web/static/app.js#L1847).

### 3. Make every saved review reopenable and preserve its build

- **Exact match:** Save a Build 2 review with single-page routing on and notes from both builds. Restart with `--packet` against the identical Build 2 files. The new session and next packet reported Build 1 and routing off, while the notes still referenced Build 2. A new note was assigned Build 1. Restore the saved metadata on exact resume, handle any intentional routing override explicitly, and verify the next update becomes Build 3. For a different build, preserve the original review’s identity separately from the current one. Check Markdown, CLI and dashboard after saving twice.
- **Size limit:** A valid compact test packet with 200 notes, each with 30 long diagnostic paths, opened at 1,999,172 bytes. **Save packet** produced 2,404,843 bytes. `review verify` rejected it above 2,097,152 bytes. Use compatible writer, reader and picker limits; the picker currently says 64 MiB. Guarantee every successful download can be read back. If too large, explain before download and offer a way to save all notes without silently dropping details.

**Where:** [restore](internal/web/server.go#L270), [export](internal/web/dashboard.go#L249), [encoder and decoder](internal/packet/packet.go#L393), [existing restore test](tests/browser/features.mjs#L413).

### 4. Stop portable backups from reverting edits or mixing files

- **Stale storage:** Export an offline app with `--portable-data`. Save a backup with `localStorage.theme = "blue"`, import it, change the theme through the app to red and reload. The live app showed red, but the next backup contained blue. Reimporting the old backup changed red to blue with **zero conflicts and zero updates reported**. Reconcile current values and deletions with the saved baseline before export or merge. Verify edits, deletions and divergent copies after a restart, including a round trip through the CLI. [Storage snapshot and merge](internal/bundle/singlefile.go#L1916)
- **Wrong download:** Delay the response to merge A + B. While it is pending, replace B with C. The dialog showed `C.json` but the downloaded file contained A + B. Bind the result and conflict choices to the input pair, discard late responses and disable download until the latest pair finishes. Test the downloaded records, not just the filenames. Align the 64 MiB picker with the CLI’s 16 MiB per file and the server’s combined limit. [Merge request](internal/web/static/app.js#L1793) · [file selection](internal/web/static/app.js#L1984) · [server limits](internal/web/runtime_api.go#L507)

### 5. Do not certify broken offline files

Run `pocketdeploy bundle-html --strict --json -o out.html SITE` with each example below in its own folder. Place the output alone in a separate directory and open it with networking disabled. All three commands exited **0**.

| Contents of index.html, with the referenced file present in SITE | Report | Result in offline Chromium |
| --- | --- | --- |
| `<a href="about.html">About</a>` | Ready, no warnings | Click failed: file not found |
| `<iframe src="details.html"></iframe>` | Ready, no warnings | Frame failed: file not found |
| `<script>fetch("./data.json")</script>` | Degraded, fetch warning | Data failed to load |

**Fix and verify:** Embed supported dependencies or name the file and explain the limitation. Strict mode must return nonzero and leave no HTML for unresolved requirements or warnings, while still emitting the report. On the fetch example, `check --strict` exited 0 but adding `--json` changed it to 1. Use one decision for both output formats. Keep the clean hosted ZIP available when it is the right alternative.

The dashboard’s **Check offline export** only displays a report. It does not run the requested [network-disabled preview](project.md#L243). Give authors a way to test the actual exported file offline and distinguish static analysis from a verified run. Until then, label it clearly and require an explicit choice for degraded output. Prove a real app can create a record, close, reopen and retain it on a clean machine without PocketDeploy.

**Where:** [scanner](internal/bundle/fingerprint.go#L388), [strict export](internal/bundle/singlefile.go#L784), [CLI](main.go#L561), [dashboard](internal/web/static/app.js#L655).

### 6. Repair the release path and the downloaded quickstart

- **The documented build fails its browser gate.** After `go build -trimpath .`, run `npm test` in `tests/browser`. The first two suites passed; [fullstack.mjs:679](tests/browser/fullstack.mjs#L679) stopped at “Expected PocketDeploy v0.4.0, got: PocketDeploy dev”. The same suite passed with a v0.4.0 stamp. [CI](.github/workflows/ci.yml#L49) builds the development binary and [release](.github/workflows/release.yml#L18) depends on CI. Test behavior on dev and future versions; verify the requested version separately in the archive verifier. Ensure an alternate executable reaches all three suites; the current [chained test script](tests/browser/package.json#L5) passes trailing arguments only to the last one.
- **The extracted Windows quickstart fails.** In a clean extraction, the exact `START-HERE.txt` command `.\pocketdeploy.exe run examples/fullstack-board` failed with “The system cannot find the path specified.” The archive contains the executable, guide and notices only. Supply the matching example with the download or give a working, versioned retrieval step. State the Python 3.10+ prerequisite for FieldBoard. Test the guide from an empty directory with no checkout, including the missing-runtime recovery path. Update [builder](scripts/release.py#L35), [verifier](scripts/verify_release.py#L21) and [release notes](docs/release-notes.md#L76) together.

## P1 — remaining product and handoff gaps

### 7. Keep an uncertain delivery visible and prevent duplicate feedback

**Reproduced on the Windows release binary:** Send a note. Let the host accept it (HTTP 200), press Escape while the response is pending, then simulate losing the reply. Reopen **Send feedback**. The draft is intact, but the “Check with the host” warning is hidden and **Send note** is enabled. Retrying after the one-second rate limit put two identical notes in the host inbox.

**Acceptance:** Keep the warning with the draft across dismissal and reopening. Give each submission a stable ID so retrying the same submission returns its original receipt without creating another note. A deliberately new note with the same text must still work. Test both a lost response and a request that never arrived. [Reviewer dialog](internal/web/guest/app.js#L284) · [submission](internal/web/guest/app.js#L377) · [host receipt](internal/web/review.go#L276) · [requirement](project.md#L573)

**Keyboard regression, also reproduced:** Focus **Switch** in the workspace dialog and wait for a poll. Focus moved to the page body when the [list was rebuilt](internal/web/static/app.js#L1073). Update existing rows by project ID. Verify that Switch and Remove retain focus across two polls and an incoming note; after removal, move focus to a sensible remaining control.

### 8. Show Google configuration failures before launch

**Reproduced:** In a copy of FieldBoard, configure Google OAuth with two missing environment variable names, callback `/auth/callback` and only `https://preview.example.org` as an allowed origin. Run `manifest check --lan-ip 192.168.1.25 --json`. It exited 0 with `valid: true`, two auth errors inside `googleProfile.checks` and no LAN warning. The dashboard hid the Google section, displayed no provider links and left Start enabled.

**Fix and verify:** Distinguish “manifest valid” from “sign-in configured” across the dashboard, CLI and agent. Render each check’s status, message and provider link. A preview domain alone does not establish a callback plan for the phone. Show what is missing before launch and allow an explicit local-only fallback where appropriate. The form also asks for every required key, but the runtime only takes `backend.envKeys`. Prompt only for settings the runtime can use and explain where the others belong. Test missing, corrected and preview-only configurations using dummy names.

**Where:** [Google checks](internal/manifest/google.go#L27) · [origin check](internal/manifest/google.go#L284) · [dashboard](internal/web/static/app.js#L1320) · [input list](internal/web/static/app.js#L1584) · [runtime selection](internal/web/runtime_api.go#L44) · [requirement](project.md#L299)

### 9. Make Scan & Run match its manifest

**Source review:** [FieldBoard](examples/fullstack-board/pocketdeploy.json#L18) requests `restartPolicy: "on-failure"`. The [validator](internal/manifest/manifest.go#L522) accepts it, but the [supervisor](internal/runtime/supervisor.go#L688) records a crash and only supports a [manual restart](internal/runtime/supervisor.go#L501). It also [detects a runtime version](internal/manifest/manifest.go#L700) without enforcing a supported range.

**Acceptance:** Either implement limited retries with a clear stop condition or reject the unsupported policy and update the example. Exercise one crash, repeated crashes, intentional Stop, and recovery with SQLite records intact. Declare and check the minimum runtime version before launch. Give a fix for a missing or too-old interpreter. Clarify that the [dashboard folder picker](internal/web/static/app.js#L2089) imports a static snapshot; [the architecture guide](docs/architecture.md#L86) currently promises manifest attachment there. Show the working local-folder launch command for full-stack projects.

### 10. Give developers the artifacts and failure reports they expect

| Finding | Acceptance |
| --- | --- |
| [The Action](.github/actions/pocketdeploy-check/action.yml#L112) reads a packet and writes JSON and Markdown. Its uploaded folder never receives the [requested review packet](project.md#L413). Source review only; no hosted run verified. | Offer explicit inclusion of a verified packet, explain who can read the notes, and verify the downloaded packet and report against the same build in CI. Test matching, mismatched, absent and malformed inputs. Never label a mismatch as verified. |
| With a missing input, [check](main.go#L571), [review verify](main.go#L747) and [manifest check](main.go#L343) exited 1 with only a text error despite `--json`. The Action can upload an empty report. | Return one parseable error object on stdout and a nonzero exit code on input failure. Verify the uploaded reports are readable even when the job fails. |
| On the sample, [deploy_site](internal/mcp/server.go#L480) returned `ready_local_artifact` with an empty `artifactPaths` list for both `static-zip` without an output and `offline-html`. Both calls only gave next steps. | Distinguish “ready to package” from “file created.” Require a real, readable output of the requested type before reporting creation. For HTML, direct the caller to `bundle_offline_html` or produce the file explicitly. |

### 11. Align the guide and the product

- [Diagnostics](project.md#L410): the implemented summary includes failed local HTTP requests, load time and pixel ratio. Console errors are outside the current scope. [Failed paths are tracked in memory](internal/web/server.go#L143) as the reviewer browses; the checkbox controls [attachment to the note](internal/web/review.go#L298). Clarify that distinction in the [README](README.md#L75), or change when tracking starts. Verify exactly what a reviewer sees and sends with the option off and on.
- Mark the [original packet proposal](project.md#L91) as historical, correct the [statement that a mark has no route](project.md#L599) to explain the optional note field, and separate the static app’s prerequisites from FieldBoard’s. Make the [release examples](project.md#L854), [workflow notes](.github/workflows/release.yml#L54) and actual version agree. Resolve the [documented name collision](project.md#L394) before public promotion.

## What passed and what still needs proof

The audit used Windows x64, Go 1.26.12, Node 24.14.0, Python 3.14.3 and Chromium. Of 101 files compared with the audit copy, 100 matched exactly. Only a regenerated runtime screenshot differed. These results apply to the candidate before fixes.

| Local check | Result |
| --- | --- |
| Module tidy/verify, formatting, vet, normal and race tests, default build | Passed across all seven Go packages. All three FieldBoard Python tests passed. |
| Static review and feature browser suites | Passed mark, rotate, update, compare, resolve/reopen, report, basic packet and offline voting flows. After shutdown, the extracted ZIP served independently, counted two votes correctly and reloaded with working images. |
| Full-stack browser suite | Failed on the default version check. Passed with a v0.4.0 build: approval, two local clients, SQLite restart, stop, workspace, basic merge, CLI and MCP. [Both clients were simulated on loopback](tests/browser/fullstack.mjs#L54). |
| Release verification | All six local archives passed checksum and structural checks. Windows x64 ran the native smoke check; its executable matched a fresh release build byte for byte. The verifier missed the broken guide in item 6. |
| One automated sample run with the extracted Windows executable | Preview in 162 ms, local reviewer in 1,583 ms from launch, note visible 861 ms after Send. The browser was already open. These are single local observations, not clean-machine or phone timings. |

**Evidence to return before sign-off** ([launch targets](project.md#L432), [device checklist](project.md#L802)). Record the commit, archive checksum, OS/browser, steps and actual results. Mark any unrun target unverified.

- [ ] From a clean checkout containing the new packages and tests, pass the documented commands, all three browser suites and the new regressions. Run the Action and inspect its downloaded artifacts. Check the actual package and guide on each OS and architecture claimed as tested.
- [ ] On a clean Windows machine, launch the sample in under 60 seconds. On physical iOS and Android phones, scan the QR on trusted Wi-Fi and repeat on a hotspot. Target under 10 seconds to first page and at most two seconds from Send to inbox. Rotate, scroll, mark near an edge and verify placement. Stop sharing and retry the old invitation in a fresh tab.
- [ ] Run the packaged FieldBoard workflow on that machine. Both phones must create and read shared records, retain them after a backend restart, and lose access when the host exits.
- [ ] Reopen a saved review on a second machine, check a mismatch, then update and verify the original note. Complete a keyboard-only review, check 320 px and zoomed text, cancel a replacement and reject a bad upload with the old invitation and notes intact.
- [ ] Complete the clean-machine offline persistence test in item 5. For a hosted site, refresh a deep link and exercise a real form or callback on its intended host.

## Scope for the next release

Lead with **review a built website on a phone, verify the fix and export the clean site**. Keep offline HTML and Scan & Run labeled experimental until their respective checks pass. Two larger goals in the guide are explicitly deferred:

- **Live Google services and publishing.** Local profile checks and an authorization gate exist. Even with authorization, [the cloud tool](internal/mcp/server.go#L499) returns `provider_adapter_required` and an empty URL. The [Google acceptance app](project.md#L334) still needs sign-in, a protected record, shared updates between two clients, an upload and restart persistence. Verify these together in emulators where supported, then test an approved provider deployment and record its actual URL.
- **Native packages for the user’s app.** The six archives distribute PocketDeploy itself. They do not turn an imported repository into a Windows or Mac app, AppImage, APK or iOS package. Treat each as its own [platform project](project.md#L349). External services such as payments and live APIs still need their own setup.

## One optional improvement: Recheck this page

**Hypothesis:** When a developer reopens a marked note about a page deep in a site, they need to find the same page in both builds. Today [the route is shown as text](internal/web/static/app.js#L832); [clicking the dimensions](internal/web/static/app.js#L925) restores the viewport and mark, leaving navigation to the author. Measure the benefit after the review fixes above.

**30-second demo:** Mark a clipped button on `/checkout` at phone width, update the build, then choose **Recheck this page**. Open that local path in both available previews, show the recorded dimensions, mark and steps, and let the author resolve or reopen the note. Keep the original build number visible. If that build is unavailable, the route is missing or the page needs manual interaction, say so. Never imply the pin restores scroll, login or form state, or proves a fix.

**Why try this first:** A copy-route button still requires two manual navigations. Screenshot comparison adds capture and storage work before we know that users need it. Reusing the existing route and mark is the smallest experiment that tests the entire recheck.

**Decision rule:** Run the [five-person task](project.md#L141) without coaching, comparing the corrected baseline with a prototype on equivalent issues. Include a moved page to test false confidence. Proceed only if at least four of five finish unaided, median time to recheck falls by at least 30%, and nobody resolves the wrong page or build. These are proposed targets; no user study has been run as part of this audit.

</details>
