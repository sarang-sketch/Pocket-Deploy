# PocketDeploy · engineering and product guide

**What we ship:** one executable that opens a built website, lets another person
review it in a browser, and gives the author the files to publish. A review
ends with two separate downloads: the website ZIP for visitors and a Markdown
record of the feedback for the author.

[Try the workflow](#try-the-workflow) · [UI](#1-ui) · [UX](#2-ux) ·
[Implementation](#3-implementation) · [Verification](#4-verification) ·
[Troubleshooting](#5-troubleshooting) · [Release](#6-release) · [Roadmap](#7-roadmap)

## Why we built it

A reviewer writes, “I can’t tell how long that hike is.” The author needs to
know which screen they saw, where they looked and whether the next version
answers the question. A screenshot alone cannot test the corrected site.

The [original photography quote](examples/quote/README.md) explored a handoff in
one HTML file. Its client chooses a package; a studio can check the reply. The
tool grew into a way to review **any supported static build**. The quote remains
an independent example. Its pricing rules never enter the review server.

| Stage | Decision | What the author can verify |
| --- | --- | --- |
| Prototype | Put the interaction in a portable HTML page. | The same three choices give the same price and reply. |
| First application | Serve a snapshot of an HTML file, ZIP or built folder. | A phone can open the site without a public deployment. |
| Local review | Give the reviewer a separate tab and preserve marked drafts. | A single computer can exercise both roles without Wi-Fi. |
| Export | Inspect assets and package the reviewed bytes. | A separate static host can serve the ZIP after PocketDeploy exits. |
| v0.2.0 | Carry feedback into a corrected build by explicit choice. | The author can check a fix, resolve or reopen it and save the result. |

**Scope.** The author supplies the built site and edits it in their own tools.
PocketDeploy runs locally. It has no account service, public relay, source
compiler, persistent inbox or hosting account. A browser preview tests layout
and behavior; it does not reproduce a different device's engine or hardware.

## Try the workflow

With a release, extract the archive and open `START-HERE.txt`. From this
repository, install Go 1.26 or newer and run `go run .`. Leave the terminal open.
The dashboard prints a loopback URL and starts with **Weekend vote**.

1. Choose **Try a review on this computer → Open reviewer tab**. For a phone,
   use the same trusted Wi-Fi, select the matching network, choose **Start
   sharing** and scan the QR code.
2. In the reviewer view, before voting, choose **Send feedback**. Enter
   “Could we add the walking distance below Forest hike?” Choose **Mark a
   spot**, tap the hike row, then **Send note**.
3. On the dashboard, click the dimensions under the note. Find the orange ring.
   End the review. The feedback stays in the running process.
4. Copy [the sample folder](internal/web/sample) to a working folder. In its
   `index.html` change `Follow the waterfall trail` to `4 km waterfall trail`.
   Keep the other six files. Editing the original folder does not refresh a
   snapshot.
5. Choose **Open project → Website folder**, select the changed copy, then
   **Update build**. Check that **Build 2** shows the distance. Click the
   original Build 1 dimensions again. Choose **Resolve**, then **Save**.
6. Choose **Export site → View files**. Check the seven filenames, download
   the ZIP and extract it to an empty directory. Serve the extracted folder
   using [the independent check](#independent-site-check).

The finish line: the corrected label is visible, a new visitor can vote, the
report identifies the original mark and the ZIP contains only the website.

## 1. UI

Build the author's workspace first, then the smaller reviewer surface. Use
the actual website as the main visual. The host owns the controls around the
website; the website owns everything inside its frame.

![Build 2 showing the revised hike option and a Build 1 note at the original size](docs/review-build-2.png)

### Dashboard

1. **Header.** Show the current name, Sample or build label, Quick guide,
   Open project and Export site. The name opens the same project dialog as
   Export site. Truncate a long name; keep actions available.
2. **Preview.** Center the active frame on a dotted work surface. The toolbar
   exposes Phone (390 × 844), Tablet (768 × 1024), Desktop (1440 × 900),
   dimensions, rotate, reload and open in a new tab. Rotate swaps the dimensions.
   Reload requests the current snapshot. A file drop or the browse action
   opens a different input.
3. **Sharing panel.** On a suitable network, show the adapter and QR action.
   With no private IPv4 adapter, make local review the primary action.
   A local review shows a tab link. A network review shows the QR code, link,
   recent visitor count and stop action. Never display a QR for local review.
4. **Feedback.** Show newest notes first. Each row pairs the message with
   device, dimensions, local time, original build and a text action. The
   progress bar has a numeric equivalent. Hiding resolved rows only changes
   the view. Save always includes every note.
5. **Dialogs.** Keep the file picker, update choice, routing and export
   details out of the preview. A confirmed change acts on the current snapshot.
   Cancel, Escape and backdrop dismissal leave the data alone.

| Update decision | Export inspection |
| --- | --- |
| ![Update build keeps feedback and routing; Start fresh clears both](docs/update-build.png) | ![Export dialog showing the real file list, review summary and routing control](docs/export-dialog.png) |

### Reviewer

The [reviewer shell](internal/web/guest/index.html) leaves a single action,
**Send feedback**, above the site. The dialog contains a labeled message,
optional mark, visible dimensions and a submit action. While picking, the
overlay takes the next tap so the underlying site does not accidentally vote.
The reviewer never sees the host's other feedback or export controls.

<img src="docs/guest-review.png" alt="Reviewer editing a note after marking the hike row, with Move spot and Remove actions" width="310">

### Visual and accessibility rules

| Decision | Implementation |
| --- | --- |
| Typography | Embedded DM Sans on the dashboard; system text on the reviewer. Keep phone input text at 16 px. |
| Reading order | Dark ink `#182544` on white; secondary text `#56647e`. Use blue `#274fea` for host actions, orange `#dd421f` for a mark and green `#12714b` with explicit status text for resolution. |
| Layout | Above 800 px, give the right panel 31% of the width, clamped to 370–470 px. At 800 px and below, stack it after the preview. Collapse action labels before reducing the space for the project name. |
| Small screens | At 320 px, keep the toolbar in view, wrap metadata and stack the main update choice above Cancel and Start fresh. The reviewer uses dynamic viewport height and safe-area padding. |
| Keyboard | Preserve a visible focus outline. Use native dialogs, labeled icon buttons, `aria-pressed` for selected dimensions, and a live status for progress. Keep existing rows mounted when new feedback arrives. |
| Motion | Keep the marker stationary over its target while resizing. Respect reduced motion in the dashboard. Do not animate the user's site on their behalf. |

Change the host in [HTML](internal/web/static/index.html),
[CSS](internal/web/static/app.css) and [JavaScript](internal/web/static/app.js).
The guest has [its own styles](internal/web/guest/app.css) and
[interaction code](internal/web/guest/app.js). Rebuild after changes: these
files are embedded, not loaded from disk at runtime.

## 2. UX

### Review lifecycle

```mermaid
flowchart LR
    A[Private snapshot] --> B{Review mode}
    B --> C[Local reviewer tab]
    B --> D[Phone on trusted Wi-Fi]
    C --> E[Note with optional mark]
    D --> E
    E --> F[Inspect at recorded size]
    F --> G[Fix source and rebuild]
    G --> H{Open new output}
    H -->|Update build| I[Keep notes and routing]
    H -->|Start fresh| J[Reset review]
    H -->|Rejected| F
    I --> K[Recheck and resolve]
    K -->|Reopen| F
    K --> L[Save report and export site]
```

This is the recommended journey. Export is available before every note is
resolved. The export dialog reports outstanding work; it does not claim
that a site is ready just because a counter reaches zero.

### Interaction contract

| When the person… | PocketDeploy must… |
| --- | --- |
| Opens a bad ZIP or an invalid folder | Explain the first actionable error. Keep the old preview, live invitation and notes. |
| Opens a feedback draft, marks a spot and rotates the device | Retain the text, point and original viewport together. Moving the mark captures the new size. Removing it records the current size. |
| Uses the keyboard to mark | Move 10 CSS pixels with an arrow, 1 with Shift + arrow. Enter confirms; Escape returns to the draft. |
| Sends a note | Disable repeated submits while waiting. Clear the draft only after acknowledgment. On a timeout, keep the text and ask the host to check receipt before retrying. |
| Stops sharing | Retire both reviewer listeners. Keep the author's current preview, notes and resolution states. |
| Reloads the dashboard | Reconstruct the review from the running Go process. Local filter choice and selected pin are temporary UI state. |
| Picks replacement files | Offer **Update build** or **Start fresh** when there are notes, an earlier update or SPA routing. Both successful choices retire the current link. |
| Picks identical files as an update | Compare paths and bytes. Report the unchanged build and leave the review running. Renaming the input ZIP alone is not a change. |
| Chooses **Update build** | Increment the build number and keep routing, messages, dimensions, original build numbers and statuses. Use a fresh preview origin. Start sharing again to invite reviewers. |
| Chooses **Start fresh** | Start Build 1 with an empty inbox and default routing. **Clear all** only clears the inbox. |
| Resolves or reopens a note | Change the host's record, update progress and reflect it in the next report. A resolution records a human decision, not an automated verdict. |

### What a mark means

The reviewer records the **visible iframe** in CSS pixels, excluding the
reviewer toolbar. The host sets the iframe to that width and height before
scaling the surrounding device to fit. The pin uses the same center and scale.

```text
dx = recordedX - recordedWidth  / 2
dy = recordedY - recordedHeight / 2
pinCenter = deviceCenter + scale × (dx, dy)
```

In the pictured review the viewport was 390 × 787 and the mark was (264, 519).
Its horizontal offset from center was +69 CSS pixels before scaling. A
26-pixel ring stays legible even when the device shrinks. The test checks
the center against the rendered iframe to within one CSS pixel per axis.

A mark carries no screenshot, DOM selector, route, form state or scroll
offset. If a note refers to another screen, include the steps in the message.
Navigate to that state before interpreting the mark. A redesigned layout can
put a different element under the same point.

## 3. Implementation

### Run and locate the code

From the directory containing [go.mod](go.mod):

```sh
go mod verify
go run . --no-open
```

Open the exact `Dashboard:` URL printed by the process. Ports are assigned
at launch. Use `go run . --no-open --port 8080` to request a fixed dashboard
port. A second process has its own project and inbox. Use Ctrl+C in the
owning terminal to quit. Closing the browser tab does not stop the process.

### Build the feature in order

1. **Define the views.** In [the dashboard markup](internal/web/static/index.html)
   keep a persistent preview frame, the sharing modes and the feedback list.
   Use native buttons and dialogs. Set the controls disabled until the first
   successful state response. Keep the [guest markup](internal/web/guest/index.html)
   separate so a reviewer sees only the controls they need.
2. **Implement the interactions.** In [app.js](internal/web/static/app.js)
   connect `resize`, `fit` and `showMark`. Let `ResizeObserver` update one
   shared scale. Connect `renderShare` and `renderNotes` to real state. In
   [the guest script](internal/web/guest/app.js), keep `message`, `viewport`
   and `spot` together until the server accepts them. Avoid recording the
   whole screen or reading the site's DOM.
3. **Create one snapshot.** [main.go](main.go) dispatches CLI actions or starts
   the dashboard. [project.go](internal/bundle/project.go) accepts disk paths,
   embedded files, HTML, ZIPs and browser folders. Normalize input to a map
   of relative paths to bytes. A standalone page becomes `index.html`. Strip
   a common ZIP wrapper only when all files share it. Require a non-empty
   root entry point.
4. **Validate before serving.** Use [policy.go](internal/bundle/policy.go)
   for path and file rules, [review.go](internal/bundle/review.go) for asset
   warnings and [serve.go](internal/bundle/serve.go) for MIME types, directory
   redirects, ranges and routing. Hard failures reject the input. Warnings
   allow preview but fail `check --strict` and `pack --strict`.
5. **Start the host.** [server.go](internal/web/server.go) embeds the UI and
   sample and opens separate listeners for controls and project files.
   [dashboard.go](internal/web/dashboard.go) returns JSON state and accepts
   file uploads. Bind the next preview before swapping the active project;
   release the old listeners after the swap.
6. **Start a review.** [web/review.go](internal/web/review.go) binds a reviewer
   shell and a site origin on loopback or the chosen private IPv4 address.
   Generate a random join path. On the LAN, render that same link as a QR
   locally. Joining sets an HTTP-only browser cookie and redirects to
   `/_pd/`. The guest shell checks in and loads its site frame.
7. **Close the feedback loop.** Validate a note on the server, assign its ID,
   timestamp and originating build, and prepend it to the inbox. When
   resolving a note, copy the slice before modifying it: another HTTP
   response can still be encoding the old slice. Use `replacement.keep` for
   an explicit update. Share only after another deliberate host action.
8. **Produce two outputs.** The host renders all notes as Markdown with
   user text indented literally. `Project.WriteZip` writes site files in
   sorted order with no source directory prefix. The dashboard and CLI call
   the same writer. The CLI refuses to overwrite an existing output file.

### Process and data boundaries

```text
Author browser ── loopback ──► dashboard ────────┐
    └─ preview iframe ──────► local site ───────┤
                                               ├─ Go process: snapshot + notes
Reviewer browser ───────────► reviewer shell ───┤
    └─ preview iframe ──────► reviewer site ────┘
                 local review: loopback only
                 phone review: selected private IPv4 adapter
```

The four listeners use distinct ports. Site content stays on a different
browser origin from its controls. The previews permit scripts, forms,
same-origin behavior within the site and downloads. They do not run a
server-side application. Only open trusted builds: their JavaScript may
still contact external services. LAN traffic uses plain HTTP. Use a trusted
network and treat a live invitation as private.

| Data | Lifetime | Included in site ZIP? |
| --- | --- | --- |
| Accepted site bytes | In memory until replacement or exit | Yes, including unreferenced accepted files |
| Notes, original dimensions, status and build numbers | Host process until clear, fresh project or exit | No; save a separate Markdown copy |
| Routing switch | Current project, including explicit updates | No; configure the static host |
| Guest draft | Current reviewer document until successful send or page unload | No |
| Votes and interactive form state | Owned by the site in each browser | No; the sample resets on reload |
| QR, invitation and visitor bookkeeping | Current review only | No |

### HTTP contract

These routes are internal to the embedded clients. POSTs must originate on
the matching controls origin and include `X-PocketDeploy: 1`. Use
`application/json` except for file uploads. The dashboard returns updated
state after a successful mutation; a rejected request returns `{"error":"…"}`.

| Origin | Method and path | Result or input |
| --- | --- | --- |
| Dashboard | `GET /api/state` | Version, revision, networks, project summary, preview URL, sharing state and notes. |
| Dashboard | `GET /api/files` | Current preview identifier and sorted `{name, bytes}` entries. Discard stale results. |
| Dashboard | `POST /api/import`, `POST /api/folder` | Multipart file or folder. Folder field names encode relative paths including the chosen root. Append `?keep=1` for an update. |
| Dashboard | `POST /api/sample`, `POST /api/settings` | Restore the sample or set `{"spa":true}` for this project. |
| Dashboard | `POST /api/solo`, `POST /api/start`, `POST /api/stop` | Open a local review, open a LAN review with an offered `ip`, or retire both guest listeners. |
| Dashboard | `GET /api/qr.png` | Current LAN invitation image; 404 for no review or a local-only review. |
| Dashboard | `POST /api/resolve`, `POST /api/clear` | Set `{"id":1,"resolved":true}` or clear all feedback. Send `false` to reopen. |
| Dashboard | `GET /api/export` | Download the current site as a ZIP. |
| Reviewer | `GET /join/{invitation}`, `GET /_pd/state` | Join, then read the project name and reviewer preview URL. |
| Reviewer | `POST /_pd/notes` | Message, width, height and optional spot; returns `{"ok":true}` when accepted. |
| Site | `GET` or `HEAD` | Snapshot file, directory index or an eligible SPA route. Missing assets return 404. |

**Concurrency.** The build number changes when files are updated. The
revision also advances when the review, routing or inbox changes. The
dashboard sends `X-PocketDeploy-Revision` on replacements, clears and
status changes. Check it under the state lock at commit time. If a note
arrives during confirmation or upload, return 409 and keep both the note
and the old project. Refresh the state and ask the host to choose again.
Use the mutation lock to serialize host changes. Never hold the state lock
while uploading a folder, serving a site response or writing a ZIP.

**Timing and bounds.** The host polls every 2 seconds and cancels outstanding
polls before a mutation. A visible guest checks in every 6 seconds. The
visitor number counts recent browsers (under 20 seconds), not individual
people. The server caps an inbox at 200 notes, each up to 1,000 Unicode
code points, and rate-limits a guest to one note per second. Dimensions
must be 1–16,384 CSS pixels per axis; marks must lie inside the viewport.
Browser text limits can be reached sooner for emoji.

**Import bounds.** Allow at most 2,000 files and 64 MiB of uploaded file
content and expanded data. Reject non-portable or conflicting paths, links,
dependency directories, source maps and unsupported files. Asset inspection
checks up to 4 MiB of HTML, CSS and JavaScript, starting at `index.html`.
It recognizes common literal references and reports up to five distinct
missing local assets. Dynamic imports, runtime API behavior and whether
a file contains private data still require human review.

## 4. Verification

### Local checks

Use Go 1.26+, Node.js 24 and Python 3.10+. Node, Playwright and Python are
development tools; none is needed to run the downloaded app.

```sh
go mod tidy -diff
go mod verify
go vet ./...
go test ./...
go test -race -count=1 ./...
go build -trimpath .
```

The race detector needs a supported native toolchain, including a C compiler.
Run it on Linux CI when unavailable locally. If Windows has the default
executable open, build a separate copy with
`go build -trimpath -o bin/review.exe .` and pass
`../../bin/review.exe` after `npm test --` below.

```sh
cd tests/browser
npm ci
npx playwright install chromium
npm test
```

On a fresh Linux machine use `npx playwright install --with-deps chromium`.
The deployment check uses `python` on Windows and `python3` elsewhere.
Return to the repository root before running packaging commands.

| Check | Source | Evidence of success |
| --- | --- | --- |
| Snapshot and static serving | [Importer tests](internal/bundle/project_test.go), [route tests](internal/bundle/serve_test.go) | Nested assets, directory redirects, range responses and SPA routes work. Invalid inputs fail without partial imports. |
| CLI | [Packaging tests](main_test.go) | Warnings are advisory by default, strict mode leaves no failed output and a second pack cannot overwrite a ZIP. |
| Real HTTP listeners | [Server tests](internal/web/server_test.go) | Local mode works with an empty adapter list. The old invitation retires on update. An intervening note prevents a stale clear or replacement. |
| Browser | [review.mjs](tests/browser/review.mjs) | A draft survives rotation. The pin matches the mark at narrow and wide sizes. Build 2 shows the changed text. Status survives dashboard reload, filtering and reopening. |
| Separate application | [Photography quote](examples/quote/PocketDeploy-Reply.html) | 4 hr, 30 photos, 2 days gives ₹28,000 and `Q27-v1 / 4h / 30 photos / 2d`. |
| Independent hosting | [serve_export.py](tests/browser/serve_export.py) | After the app exits, every exported path and byte matches the revised folder. A new browser casts two votes, reports `[0, 1, 1]` and reloads with working images. |

### Independent site check

From the repository root, after creating `bin` if needed, package a built
directory with a new output name. Replace `internal/web/sample` with your
revised folder for a real release. In Windows PowerShell use
`.\pocketdeploy.exe` instead of `./pocketdeploy` and `python` instead of `python3`.

```sh
./pocketdeploy check --strict internal/web/sample
./pocketdeploy pack --strict -o bin/site.zip internal/web/sample
python3 -m zipfile -e bin/site.zip bin/site-check
python3 -m http.server 8088 --bind 127.0.0.1 --directory bin/site-check
```

Use an empty extraction directory. For the dashboard path, substitute the
downloaded ZIP and skip the first two commands. Quit PocketDeploy. Open
[the static server](http://127.0.0.1:8088/) in a fresh browser context,
vote for Forest hike, choose **Next voter**, vote for Beach day and refresh.
Check scripts, styles and images in the browser Network panel. No review
shell or running dashboard should be necessary. Stop the server with Ctrl+C.
This basic server does not implement SPA rewrites.

### Before calling a release ready

- Test the actual download for each OS you intend to support. Check its
  SHA-256 value, extract it, read `START-HERE.txt` and run `--version`.
- On a physical phone, scan the displayed QR on trusted Wi-Fi. Scroll, rotate,
  mark near an edge and send a note. Confirm the dimensions on the host.
  Stop sharing and try the old URL in a fresh tab.
- Test a keyboard-only review, 320 px width and zoomed text. Check that
  the old project survives a rejected update and that Cancel preserves notes.
- Run a real application callback or form on its intended host. A static
  preview cannot validate production authentication, payment or API services.

Cross-compiling checks the build, and browser emulation checks interactions.
Neither substitutes for a physical device or native testing on another OS.

## 5. Troubleshooting

| Symptom | Check first | Recovery |
| --- | --- | --- |
| Changes never appear | Which executable and snapshot are open? | Restart after changing embedded UI code. For a site change, rebuild the site and import the output again. Reload alone rereads the snapshot. |
| Open project rejects a folder | Look for a non-empty `index.html` at the chosen root and inspect the named file. | Choose built output, remove excluded files or fix the incompatible filename. Retry without clearing the current review. |
| A stylesheet or font is missing | Run `check` and inspect the actual failed URL. | Include referenced assets, preserve case and fix relative paths. A lone HTML upload includes no sibling files. |
| The phone cannot join | Confirm the adapter, private network, firewall prompt and whether guest Wi-Fi isolates clients. | Try a trusted hotspot or local review. Start a new share after switching networks. |
| A tap appears in the wrong place | Compare preview dimensions, navigation, scroll and app state. | Recreate the same state; then inspect `showMark`, `fit` and the guest point. Never apply the device pixel ratio twice. |
| The host sees stale feedback | Check the running dashboard address and `/api/state` revision. | Wait for the next poll. On 409, inspect new notes before retrying. On a full inbox, save Markdown before clearing it. |
| A guest cannot send | Check the connection, length, recent submission and whether the host stopped sharing. | Preserve the draft. Confirm receipt before retrying. If the invitation ended, request a new one. |
| A route works in preview but fails on refresh in production | Check for client routing and an asset base path. | Set the host's fallback to `/index.html` for app routes; verify missing scripts still fail as assets. |
| The wrong program opens on Windows | Compare the printed URL and version with the package you extracted. | Use the executable inside the intended release folder. Close older processes from their own terminal after saving notes. |

For a report, include the OS, browser, version, steps, expected result, actual
result and a small invented reproducer. Keep private sites, notes, invitations
and network details out of public issues. Use the [issue form](.github/ISSUE_TEMPLATE/preview.yml).

## 6. Release

### Publish the reviewed website

1. Check the outstanding notes, then inspect **Export site → View files**.
   Download the site ZIP and the Markdown report separately.
2. Extract the ZIP. Upload the folder that directly contains `index.html` to
   a static host. Keep the Markdown, executable and source tree out of the
   upload. Configure routing and external services on that host.
3. Test the public HTTPS URL on cellular data, reload a deep link and try a
   real interaction. Check the [deployment guide](docs/deploy-site.md) for
   a concrete upload workflow.

### Distribute the PocketDeploy application

From a clean source checkout, run the checks above, then build and verify
an unused version. These commands write local artifacts only.

```sh
python scripts/release.py v0.2.0
python scripts/verify_release.py v0.2.0
```

| Output | Destination and contents |
| --- | --- |
| Windows | `dist/pocketdeploy-windows-{amd64,arm64}.zip` |
| macOS | `dist/pocketdeploy-macos-{amd64,arm64}.tar.gz` |
| Linux | `dist/pocketdeploy-linux-{amd64,arm64}.tar.gz` |
| Checksums | `dist/SHA256SUMS.txt` with one SHA-256 entry per archive |
| Each archive | Native executable, first-run guide, MIT license, third-party notices and DM Sans license |

[The builder](scripts/release.py) cross-compiles six targets with the version
embedded. [The verifier](scripts/verify_release.py) checks checksums, exact
archive membership, license bytes, binary platform headers and Unix mode.
It also runs the host-native executable, packs the sample and compares its
contents. The binaries are unsigned.

[CI](.github/workflows/ci.yml) runs Go checks on Windows, Linux and macOS;
Linux also runs the race detector and browser flow. For a GitHub draft,
follow [the publication steps](docs/publish.md). The
[release workflow](.github/workflows/release.yml) builds after CI. Its manual
path creates a draft, while pushing a matching version tag publishes after
checks pass. Use one path per version. A local build does not create a
repository, public URL or GitHub release.

## 7. Roadmap

These are proposed changes, not controls in v0.2.0. Prioritize them by
observing where a real author and reviewer lose time.

| Next question | First implementation to try | Acceptance check |
| --- | --- | --- |
| Can authors resume tomorrow? | Offer an explicit, versioned data-only review file with a preview before import. Keep live links and site code out of it. | Quit, restart, restore against the correct project, reject a mismatch and recover the same open notes. |
| Can a reviewer describe a multi-page issue faster? | Try an optional page and steps field. Let the reviewer inspect exactly what will be sent. | The author reproduces the issue without receiving query strings or a screenshot by default. |
| Does phone sharing work outside our development setup? | Run the same script with real iOS and Android browsers across home Wi-Fi and a hotspot. | Record join failures, time to first note, placement accuracy and whether people recheck a fix unaided. |

Start with [CONTRIBUTING.md](CONTRIBUTING.md) for a change. Keep the sample
self-contained, preserve the user's site bytes and add a regression test for
each newly discovered failure.
