# PocketDeploy · engineering and product guide

**What we ship:** one executable that opens a built website, lets another person
review it in a browser, and gives the author the files to publish. A review
ends with two separate downloads: the website ZIP for visitors and a Markdown
record of the feedback for the author.

[Try the workflow](#try-the-workflow) · [UI](#1-ui) · [UX](#2-ux) ·
[Implementation](#3-implementation) · [Verification](#4-verification) ·
[Troubleshooting](#5-troubleshooting) · [Release](#6-release) · [Roadmap](#7-roadmap)

[Vision and status](#product-vision-and-current-boundary) ·
[Remaining work](#what-must-be-built-next) ·
[Launch direction](#recommended-launch-direction) ·
[Execution brief](#product-lead-execution-brief)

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

## Product-lead execution brief

The supplied `prompt.md` is an execution process for future product work, not
a list of capabilities that PocketDeploy already provides. Use this section
with that prompt so research, implementation and claims remain grounded in the
repository.

### Before changing a feature

1. Read the repository instructions, README, roadmap, license, contribution
   guide, recent changes, relevant code and tests. Treat uncommitted work as
   part of the user's project and preserve it.
2. Follow the public quickstart as a newcomer. Complete the main task, repeat
   it as a returning user and exercise one realistic failure and recovery path.
   Record observed steps, timing or another useful baseline, and the point at
   which a person might quit.
3. Write the friction in this form:

   > When ___ happens, ___ needs to ___, but today ___ gets in the way.

4. Label internal observations, user feedback, market evidence and hypotheses
   separately. Do not invent research, reviews, metrics or novelty. If current
   public research is unavailable, say that the market conclusion is a
   hypothesis and use the local repository evidence.

### Choosing a signature improvement

Generate at least three materially different approaches before committing:

- Remove a step that users currently accept as necessary.
- Use an existing PocketDeploy strength—local sharing, marked feedback or
  build handoff—to solve a problem competitors handle poorly.
- Borrow a proven interaction from another field and adapt it to review work.

Compare each approach with simply fixing the largest current friction. Judge
pain relieved, frequency, evidence, distinctiveness, discoverability,
feasibility and long-term maintenance. Record the strongest way the preferred
idea could fail and the cheapest experiment that would disprove it. Prototype
the uncertain part first.

The decision brief must name the user, evidence, selected idea, rejected
alternative, 30-second demonstration and measurable acceptance criteria. Do
not call the idea new until the repository and relevant public sources have
been checked.

### Current decision record

**User.** A developer reviewing a built website with another person on a real
phone.

**Local evidence.** The browser checks cover local review, marked feedback,
build updates, resolve/reopen, Markdown export, portable review packets, ZIP
export and independent hosting. The inbox stays in memory until you quit.
Choose **Packet** before quitting to save a reopenable review.

**Friction statement.** When a developer returns to a review, they need to
know which site a note describes. A screenshot or copied comment alone
does not identify the files, route and viewport to check.

**Historical context (v0.2/v0.3 prototype note):** When this journal began,
review state lived only in memory. That prototype motivated versioned
`.pocketreview` packets storing the project fingerprint, build metadata,
notes (each optionally carrying sanitized `route`, `category`, and reproduction
`steps`), viewport, and marked spot. Reopen it on another machine, verify it
against the project, and export the report without keeping the original
PocketDeploy process alive.

**Why this direction.** It extends the existing marked-feedback and build
handoff strengths, gives a returning user a concrete reason to come back, and
creates a useful artifact for a future GitHub issue or pull request. Universal
full-stack packaging was deferred because it requires runtime discovery,
process supervision, database lifecycle, credentials and platform support.
A full visual-diff system was deferred because it adds screenshot, browser
engine and baseline-maintenance complexity before the review state itself is
portable.

**30-second demonstration.** Start a review of Weekend vote, have a reviewer
mark the hiking row, save `weekend-vote.pocketreview`, close PocketDeploy, open
the packet on another machine against the same build, and show the note at the
recorded viewport. Change the build, reopen the packet, and export a report
that identifies the original build and the new verification state.

**Acceptance criteria.** The first prototype must save and reopen a packet on a
clean machine, preserve the note/viewport/route/mark, verify a content
fingerprint, reject a mismatch with an actionable message, and export the same
Markdown information that the current Save action produces. It must never
include an invitation URL, cookies, credentials or site source bytes unless the
user explicitly chooses a bundled review copy.

### Build, challenge and hand off the change

Implement the smallest complete version, including empty, slow, invalid and
recovery states. Preserve user data, accessibility, compatibility and the MIT
license. Keep the core usable without a new paid dependency, account or
tracking. Test the clean-start workflow, the hardest failure case and the
existing behavior most at risk. Repeat the baseline task and report measured
differences, regressions, estimates and untested platforms separately.

Update the README and quickstart around the user outcome when the feature is
ready. Finish the change with: what changed, why it matters, how to try it,
before/after evidence, checks run, remaining risks and the next experiment.

### Neutral five-user test

Give five target users this exact task without coaching:

> You received a built website with a mobile issue. Use PocketDeploy to let a
> teammate find one problem, save the review, reopen it later and show whether
> the next build fixed the same issue.

Observe time to first useful preview, time to first QR or local review, whether
the user understands the mark and build labels, whether they can recover from
closing the app, and whether the exported report is usable without explanation.
Do not lead them toward the packet or explain the intended workflow. Reconsider
the feature if fewer than four of five users complete the task, if two or more
lose or misread review state, or if the packet does not save meaningful time
compared with the current Markdown workflow.

## Product vision and current boundary

This section records the original product conversation so that future engineers
and coding agents can recover the intent without relying on chat history. It
also separates the promises that belong to the current review product from the
larger ideas that still need design and implementation.

### The original promise

The long-term idea is to make a web application as easy to share as a PDF:
drop a compatible project into PocketDeploy, choose an output, and give the
result to another person. The recipient should be able to open it with little
or no setup.

The conversation described two related product tracks:

1. **Offline single-file application.** An application that is genuinely
   self-contained can be bundled into one `.html` file, shared by email,
   messaging or removable media, and opened in a browser without hosting,
   installation, API keys or a monthly service. Local data may be stored in the
   browser. The file can only provide the behavior and data model that fit
   inside the browser; it cannot silently create a server, a shared account
   system or a remote service.
2. **Scan & Run portable project.** A larger project can run on the author's
   computer as a supervised local application. PocketDeploy starts the
   compatible frontend, backend and local database, then creates a QR link so
   phones on the same trusted network can use it. Multiple visitors can share
   the same local service while the computer remains on. The QR link stops
   working when the host process or computer stops.

The earlier conversation also mentioned native outputs (`.exe`, `.app`,
`.AppImage`, `.apk` and an iOS app or web app). These are possible packaging
targets for compatible projects, not automatic consequences of importing any
web repository. Each target needs its own runtime, signing, permissions and
verification work.

### Product principles

- Make the first useful action obvious: choose a compatible project, preview
  it, scan the QR code when a phone is useful, and inspect the exported result.
- Give an honest compatibility report before creating an artifact. A graceful
  unsupported result is better than a package that appears to work and loses
  data or credentials.
- Keep the local-first path private and inspectable. The author owns the bytes,
  review notes and runtime process; there is no hidden relay or telemetry in
  the core workflow.
- Make the interface calm, fast and accessible on a laptop and a phone. The
  site under review should remain the primary visual surface.
- Build open-source trust into the release process: reproducible checks,
  readable documentation, explicit permissions and signed artifacts when
  native packaging begins.
- Differentiate through the complete workflow—review, instant phone access,
  compatibility feedback and packaging—rather than claiming that any web
  repository can become every platform's application.

### Promise status

| Capability | Status in this repository | Engineering meaning |
| --- | --- | --- |
| Run a built static site in a local dashboard | **Implemented** | Import a folder, HTML file or ZIP with a root `index.html`. |
| Review from a second browser on the same computer | **Implemented** | The local reviewer tab uses the same review flow as a phone. |
| Scan a QR code from a phone on trusted Wi-Fi | **Implemented for static sites** | The laptop serves the snapshot and review shell; the QR is a private local invitation, not a public URL. |
| Collect notes, viewport sizes and marked spots | **Implemented** | Notes record device, dimensions, marked spot, route, category and optional reproduction steps, and can be exported as Markdown or saved in a `.pocketreview` packet. |
| Save, reopen and verify portable review packets (`.pocketreview`) | **Implemented** | Versioned packets store project fingerprint, build metadata and feedback without live links, cookies, credentials or site source bytes; verify/report via CLI or reopen with `--packet`. |
| Route, category, reproduction steps and opt-in diagnostics | **Implemented** | The preview observes sanitized failed local HTTP paths during the session. Reviewers choose whether to attach them, iframe load timing and device pixel ratio to a note. They can also add a route, category and steps. Cross-origin JavaScript console errors are not collected. |
| Carry notes into a corrected build with before/after comparison | **Implemented** | **Update build** preserves notes, route, viewport and routing; compare builds side by side with the original viewport, route and mark intact. **Start fresh** clears the review. |
| JSON CLI reporting and reusable GitHub Action | **Implemented** | `check`, `pack`, `bundle-html`, `review verify`, `review report`, `manifest check` and `data merge` support structured `--json` output, and `.github/actions/pocketdeploy-check/action.yml` uploads reports and optional offline bundles as PR artifacts. |
| Export a clean website ZIP | **Implemented** | The ZIP contains the accepted site files and no review controls or notes. |
| Multi-project workspace | **Implemented** | Launch up to 12 independent projects in one dashboard (`pocketdeploy path1 path2 ...`) with isolated snapshots and review state. |
| Export a compatible Track A project as one self-contained HTML file | **Implemented** | `bundle-html` bundles compatible local HTML, CSS, JS, images and fonts into one HTML file alongside a compatibility report; external APIs and server routes are reported as unsupported/degraded. |
| Persist application data inside a portable file | **Implemented (opt-in helper)** | `bundle-html --portable-data` adds a versioned `pocketdeploy-data/v1` browser-storage backup helper with deterministic entry hashing; automatic server persistence is intentionally out of scope for standalone HTML files. |
| Cross-file data merge engine | **Implemented** | `pocketdeploy data merge` deterministically merges `pocketdeploy-data/v1` backups from the same app fingerprint, preserves local values on divergent edits, reports conflicts explicitly, supports `--fail-on-conflict` and `--json`, and never overwrites `-o`. |
| Track B manifest, process supervisor, SQLite migrations & single-origin proxy | **Implemented** | Opt-in `pocketdeploy-app/v1` manifest (`manifest check`, `run [--trust]`), dashboard approval gate, direct argv execution (no shell wrappers), secret redaction, SQLite WAL migration ledger reference (`examples/fullstack-board`), and single-origin `/api/*` reverse proxy. |
| Full-stack Scan & Run with shared local state | **Implemented** | Verified with the zero-dependency FieldBoard example (static frontend + Python stdlib API + SQLite); restarts preserve the database and shutdown retires the QR link. Docker/Compose/PostgreSQL emit explicit fallback notes rather than auto-launching containers. |
| Google login | **Requires OAuth config & internet** | Validated locally via `manifest check --lan-ip` (env var presence, callback path, `allowedOrigins`, LAN-IP warning), but live sign-in is not automatic and requires OAuth client configuration, exact redirect URLs, and internet access. |
| Google-managed database & Cloud Run deployment | **Validator & auth-gated MCP plan; requires live Google project & credentials** | Distinguishes Firestore, Realtime Database, and Cloud SQL locally (rules/migrations/emulators). Live provisioning or deployment requires a Google project, credentials, billing/quotas, and explicit user-approved provider CLI execution. |
| Real-time external SaaS (payments, messaging, live AI APIs) | **External services only** | Declared via `services[]` env key names in the manifest; requires reachable external services and credentials. An offline HTML file cannot provide them by itself. |
| Native `.exe`/`.app`/`.AppImage`/`.apk`/`.ipa` packaging of arbitrary user apps | **Not implemented** | Requires platform-specific toolchains, permissions, signing, and device testing. |
| Agent layer (`SKILL.md` + stdio MCP `deploy_site` gate) | **Implemented** | `pocketdeploy mcp` exposes `check_site`, `verify_packet`, `bundle_offline_html`, `validate_manifest`, and authorization-gated `deploy_site` (`awaiting_authorization` → `provider_adapter_required`, `url: ""`). Paired with `skills/pocketdeploy/SKILL.md`. |

Do not claim live Google OAuth, silent cloud deployment, offline external SaaS,
or native app-store/installer packaging of arbitrary web apps — those require
external configuration, credentials, or platform toolchains.

### What must be built next

#### Track A: Offline single-file export

This track is for applications that can run entirely in a browser without a
server. The first implementation should accept an already-built static site and
produce a deterministic, self-contained HTML artifact.

- Define an explicit compatibility profile: local assets, JavaScript, CSS,
  browser storage and client-side routing are allowed; server routes, secret
  environment variables, external APIs and server-side rendering are reported
  as unsupported or degraded.
- Bundle referenced scripts, styles, images, fonts and other permitted assets
  into one file. Preserve MIME types and fail with an actionable report when a
  resource cannot be embedded safely.
- Add an application-owned data layer for portable local state. Define export,
  import, backup and version metadata before attempting cross-file merging.
- Add a preview that runs with network access disabled so offline claims are
  tested rather than inferred from a successful local load.
- Define share and merge semantics for application data. Merging must be
  deterministic, explain conflicts and never overwrite a newer record silently.
- Produce a compatibility report alongside the HTML file and keep unsupported
  features visible to the author.

The acceptance test is an exported file copied to a clean machine, opened in a
browser with the network disabled, used to create data, closed and reopened,
and verified to retain that data without PocketDeploy running.

#### Track B: Scan & Run full-stack projects

This track is for projects that need a backend or database and therefore remain
running on the author's computer. It should be opt-in and manifest-driven; a
repository must declare how it starts instead of allowing arbitrary commands
to run merely because a folder was dropped into the UI.

- Define a versioned project manifest describing frontend build/output,
  backend start command, supported runtime versions, database type and
  migrations, required ports, health checks and safe environment variables.
- Build a process supervisor that starts dependencies in order, captures logs,
  detects crashes, assigns ports and shuts every child process down cleanly.
- Choose an embedded database strategy for supported projects, beginning with
  a file-backed database such as SQLite. Run migrations explicitly and show
  the database location and lifetime to the author.
- Keep secrets outside generated artifacts. Environment values must be
  supplied through a local secret store or an explicit prompt and must never
  be placed in a QR URL, HTML export or release archive.
- Extend Scan & Run so the QR invitation reaches the frontend and backend
  through one controlled origin. Show active visitors, stop the invitation,
  and retire old links when the project changes.
- Add a compatibility check and a clear fallback for projects that require
  Docker, native services, privileged ports or unsupported runtimes.

The acceptance test is a sample full-stack project with a frontend, backend and
local database. A fresh Windows machine runs it from the packaged application,
two phones on the same trusted Wi-Fi can create and read shared records, a
backend restart preserves the database, and stopping the host invalidates the
QR invitation.

#### Authentication and external services

Google Auth belongs to a configured full-stack deployment, not to an offline
HTML export. The implementation must require an OAuth client ID, client secret
handling, allowed origins and exact redirect URLs for each environment. Local
LAN access needs an explicit callback strategy; a phone resolving the laptop's
private IP is a different origin from `localhost`. The UI should report a
configuration error with the missing value and provider URL rather than claim
that authentication is ready.

#### Google-backed full-stack profile

The full-stack roadmap must cover the complete application path when a project
chooses Google-managed services. Treat this as a provider profile with explicit
configuration, not as a promise that any repository can be converted
automatically.

| Layer | Supported design target | Required behavior |
| --- | --- | --- |
| Frontend | Built web application served by PocketDeploy locally or by the selected Google host | Inject only public configuration; keep private keys out of browser assets. |
| Authentication | Google sign-in through Firebase Authentication or a configured Google OAuth client | Register exact origins and redirect URLs for local, preview and production environments; show configuration errors before launch. |
| Database | One declared choice: Cloud Firestore, Firebase Realtime Database or Cloud SQL | Validate the project configuration, run rules or migrations explicitly, show where data lives, and preserve data across application restarts. |
| Backend | A declared local server, Firebase Cloud Functions or a Cloud Run service | Start it after dependencies, expose health status, capture logs and stop it cleanly. Never infer arbitrary start commands from filenames. |
| Files and media | Firebase Cloud Storage or an explicitly configured object store | Apply access rules, report quota/credential failures and keep uploaded data outside portable HTML artifacts. |
| Realtime behavior | Firestore listeners, Realtime Database or an explicitly declared message service | Verify multi-client updates in the emulator or deployed environment; do not claim realtime support from a static preview. |
| Secrets | Local secret store for Scan & Run; Google Secret Manager or provider secrets for deployment | Never place secrets in a QR URL, generated HTML, ZIP, log or client bundle. |
| Local testing | [Firebase Local Emulator Suite](https://firebase.google.com/docs/emulator-suite) when the project uses Firebase services | Test Auth, database rules, storage and functions together before network deployment. |
| Hosting | A selected Google-hosted target such as Firebase Hosting/App Hosting or Cloud Run | Return the deployment URL, service identity, environment and logs; document billing and quota requirements. |

The manifest must name the database product and environment. Firestore,
Realtime Database and Cloud SQL have different data models, security rules,
migration procedures and offline behavior, so PocketDeploy must not present
them as interchangeable. Database setup must be reviewable before any data is
created or migrated.

The first Google-backed acceptance project should include a web frontend, a
small backend endpoint, Google sign-in, one protected user record, one shared
realtime record and a file upload. It must run against local emulators where
available, fail with actionable messages when credentials are absent, and
deploy only after the user approves the target project and environment. Two
clients must see the permitted shared update, a user must be unable to read
another user's protected record, and restarting the backend must leave the
database intact.

Payments, live AI calls, email, realtime relays and shared accounts follow the
same rule: they remain external services with their own credentials, network
requirements and operational ownership. A future deploy tool may configure
them for a supported provider, but the packaging layer must not copy secrets
into a portable artifact.

#### Native outputs and agent deployment

Native packaging should start only after a project manifest and runtime
supervisor exist. Each target needs a separate build and verification path:

| Target | First useful result | Required proof |
| --- | --- | --- |
| Windows | Signed `.exe` or archive that starts the supported runtime bundle | Clean-machine launch, firewall behavior, upgrade and uninstall checks |
| macOS | `.app` or notarized archive | Gatekeeper, permissions, signing and arm64/amd64 checks |
| Linux | AppImage or distribution archive | Runtime discovery, executable permissions and clean-machine launch |
| Android | Debug APK for a supported web/runtime profile | Install, permissions, offline behavior and network callback checks |
| iOS | A supported web app or signed app workflow | Apple signing, entitlement, storage and OAuth callback checks |
| Browser | Single HTML file for Track A projects | Network-disabled persistence and compatibility report |

An agent integration should be a separate layer. A `SKILL.md` can explain the
workflow, while a typed `deploy_site` tool performs validation, packaging and a
provider API call. The tool must return a structured URL, artifact paths,
warnings and logs, and must require explicit authorization for credentials and
external deployment. A skill alone does not execute a repository or make an
unsupported project deployable.

### Recommended launch direction

If this were our product, the first public release would make one promise
exceptionally well:

> Before publishing a built website, test it on a real phone, capture exactly
> what went wrong, verify the fix, and hand off a clean artifact.

That is a sharper product than a tool that claims to turn every repository into
an executable, mobile app and hosted service. The current review engine is a
credible foundation for this promise and already has a useful differentiator:
the note records a viewport and a marked position that the author can revisit
on the corrected build.

#### Keep and strengthen for the first public release

- Keep the one-executable, local-first start. The first useful review should
  take less than a minute from launch to QR scan.
- Keep the phone QR flow, local review tab, feedback inbox, marked spots,
  viewport presets, build handoff and clean ZIP export.
- Keep privacy as a product feature: no account, relay or hidden telemetry is
  needed for the core workflow.
- Make the sample and the first-run guide excellent enough that a new user can
  complete a review without reading the engineering guide.
- Resolve the product name before publishing. A searchable name matters for
  discovery, and the repository already records collisions with existing
  PocketDeploy projects.

#### Add in this order

1. **Portable review packet.** Save the project fingerprint, build metadata,
   notes, viewport, route and optional steps in a versioned `.pocketreview`
   file. Reopen it on another machine against the same build, reject a
   mismatch clearly and export a self-contained Markdown report.
2. **Route and reproduction context.** Let a reviewer record the page or route,
   short reproduction steps and whether the issue is visual, interaction,
   content or performance. Keep the current marked spot as the fast path.
3. **Build comparison.** Show the same note against Build 1 and Build 2 with a
   simple before/after view. Preserve the original viewport and route so the
   author can verify the same state.
4. **Useful diagnostics (implemented honestly).** During the preview session,
   PocketDeploy observes failed local HTTP paths and attaches them alongside
   iframe load timing and DPR only when the reviewer checks the diagnostics
   box; cross-origin JS console errors, site content, and credentials are not
   captured.
5. **Developer handoff.** Add a JSON CLI mode and a GitHub Action that uploads
   the review packet and Markdown report as a build artifact. A later GitHub
   integration can comment on a pull request after the user authorizes it.
6. **Single-file export.** Implement Track A only for projects that pass the
   offline compatibility profile. Treat the compatibility report as part of
   the product, not an edge case.
7. **Scan & Run full-stack.** Implement Track B only after the static review
   workflow has real users and a versioned project manifest is stable.
8. **Native packages and cloud deployment.** Add these as provider- and
   platform-specific adapters after the runtime and security model are proven.

#### Defer from the launch promise

Keep universal repository execution, automatic backend and database discovery,
Google Auth setup, native mobile builds, public hosting and arbitrary command
execution out of the first release claim. They introduce security, runtime,
credential, signing and support obligations that would distract from the
review workflow and make failures harder to explain.

#### Launch quality gates

Before publishing the first release, verify these user-visible outcomes:

| Moment | Target |
| --- | --- |
| Launch to first sample preview | Under 60 seconds on a clean supported machine |
| Phone scan to first page | Under 10 seconds on a normal trusted Wi-Fi network |
| Reviewer note to host inbox | Visible within two seconds under normal local conditions |
| Update build and revisit a note | The original viewport, route and mark remain identifiable |
| Exported ZIP | Serves independently after PocketDeploy exits and contains no review controls |
| Offline compatibility claim | Proven with network access disabled, not inferred from a local load |
| Release trust | Checksums, reproducible verification and clear platform instructions |

Growth should come from a short demo, a reliable first experience, useful
reports that teams can attach to code review, and users showing the QR workflow
to other developers. GitHub Trending is an outcome of that adoption loop; it
is not a feature that can be promised in the repository.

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

**Timing and bounds.** The host polls every second during a local or shared
review and every 2 seconds otherwise. It cancels outstanding polls before
a mutation. A visible guest checks in every 6 seconds. The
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

Use Go 1.26+, Node.js 24 and Python 3.10+. Static binary reviews and single-file
exports need no external runtime at runtime, whereas Node, Playwright and
Python 3.10+ are development/test tools (and Python 3.10+ runs the optional
FieldBoard full-stack example).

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
python scripts/release.py v0.4.0
python scripts/verify_release.py v0.4.0
```

| Output | Destination and contents |
| --- | --- |
| Windows | `dist/pocketdeploy-windows-{amd64,arm64}.zip` |
| macOS | `dist/pocketdeploy-macos-{amd64,arm64}.tar.gz` |
| Linux | `dist/pocketdeploy-linux-{amd64,arm64}.tar.gz` |
| Checksums | `dist/SHA256SUMS.txt` with one SHA-256 entry per archive |
| Each archive | Native executable, first-run guide, Weekend vote review and update, offline checklist, FieldBoard, MIT license, third-party notices and DM Sans license |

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

The v0.3.0 implementation includes portable `.pocketreview` packets, route/category/steps context,
before/after build comparison, opt-in diagnostics (sanitized failed local HTTP
requests, preview iframe load timing, and DPR), JSON CLI + GitHub Action, and
Track A offline single-file HTML export.

The v0.4.0 developer preview adds multi-project workspaces (up to 12 projects), deterministic
`pocketdeploy data merge`, Track B Scan & Run (`pocketdeploy-app/v1` manifest,
approval gate, process supervisor, secret redaction, SQLite WAL migration ledger
reference, single-origin `/api/*` proxy, FieldBoard example), Google profile
validation (`manifest check --lan-ip`), the stdio MCP server (`pocketdeploy mcp`)
with `skills/pocketdeploy/SKILL.md`, and docs (`docs/architecture.md`,
`docs/full-stack-manifest.md`, `docs/google-profile.md`).

Remaining work requires real hardware validation, external provider adapters, or
platform toolchains:

| Next question | First implementation to try | Acceptance check |
| --- | --- | --- |
| Does phone sharing work across real mobile browsers and networks? | Run Weekend vote and FieldBoard across physical iOS and Android browsers on home Wi-Fi and a hotspot. | Record join failures, time to first note, placement accuracy, live SQLite sync, and clean QR retirement. |
| Should cloud deployments invoke provider CLIs directly? | Build opt-in provider adapters behind explicit confirmation flags for Firebase Hosting and Cloud Run. | Never runs without user approval, uses Secret Manager for keys, and reports only the real URL returned by the provider CLI. |
| Should PocketDeploy support interactive secret prompts or OS keychains? | Add an optional runtime secret prompt / keychain backend for Track B `backend.envKeys` beyond environment variables. | Secrets never hit disk unencrypted, QR URLs, logs, or exported artifacts. |
| When should native packaging targets start? | Explore wrapper templates only for verified Track A offline bundles with explicit platform signing. | Clean-machine installs, verified code signing, permissions review, and real device testing per target OS. |
| How should public project naming collisions be avoided? | Check public GitHub/package registries and add clear ecosystem disambiguation before announcing a release. | Zero naming confusion with third-party `PocketDeploy` tools in README badges, GitHub topics, and docs. |

Start with [CONTRIBUTING.md](CONTRIBUTING.md) for a change. Keep the sample
self-contained, preserve the user's site bytes and add a regression test for
each newly discovered failure.
