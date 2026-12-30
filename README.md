# PocketDeploy

**[Try it in your browser](https://rawcdn.githack.com/sarang-sketch/Pocket-Deploy/85fb8136483d973d256728ac6289f9c40fe7d10d/)** · [Download desktop](#get-pocketdeploy) · [Link for coding agents](https://raw.githubusercontent.com/sarang-sketch/Pocket-Deploy/main/web/llms.txt) · [Contribute](contribution.md)

**Scan a QR code, mark a problem on your phone, and check the fix side by side.**

When someone says “the checkout button is cut off on my phone,” PocketDeploy
shows you where they tapped. Click the dimensions under their note to see the
mark at the same screen size. Open the next build to compare the change, or
save a `.pocketreview` file to pick up later.

No account, public URL, or phone app required for local workflows. MIT licensed.

## Try it without installing anything

Open [Weekend vote](https://rawcdn.githack.com/sarang-sketch/Pocket-Deploy/85fb8136483d973d256728ac6289f9c40fe7d10d/). This mirror serves the
[published build](https://github.com/sarang-sketch/Pocket-Deploy/tree/85fb8136483d973d256728ac6289f9c40fe7d10d)
through GitHack. On the first visit, choose **Open the page**. Then select
**Mark a spot**, tap Forest hike and type “How long is this hike?” Choose
**Copy for agent** to review the note and coordinates. Switch to
[After](https://rawcdn.githack.com/sarang-sketch/Pocket-Deploy/85fb8136483d973d256728ac6289f9c40fe7d10d/#after) to see the distance.

Give Codex, Claude or another coding agent this prompt:

> Read https://raw.githubusercontent.com/sarang-sketch/Pocket-Deploy/main/web/llms.txt and give me a
> clickable preview URL for a small, self-contained HTML page with a working
> counter. I want to open it in my browser without installing anything.

The browser edition also accepts [a public GitHub HTML file](https://rawcdn.githack.com/sarang-sketch/Pocket-Deploy/85fb8136483d973d256728ac6289f9c40fe7d10d/#github=sarang-sketch/Pocket-Deploy/main/examples/quote/PocketDeploy-Reply.html).
Inspect the source and choose **Run preview**. Select **Watch GitHub file**
to check the branch every 15 seconds while the tab is visible. When an agent
pushes a change, choose **Review update**. GitHub caching can delay updates.
You decide when to run new code and what feedback to paste back into chat.

**Paste HTML** works for a single page with inline assets. A shared HTML link
contains the entire source, so keep private data out of it. Use desktop for
folders, ZIPs, a local backend or live QR reviews.

## Review a local site

**v0.4.0 developer preview.** Try **Weekend vote** on one computer with
`go run .` → **Try a review on this computer** → **Open reviewer tab**.
For a phone, choose **Start sharing** on a trusted Wi-Fi network. Save your
review before exiting. Real-device testing across networks and native checks
of every platform are still in progress.

[Get started](#get-pocketdeploy) · [Architecture](docs/architecture.md) · [Full-stack manifest](docs/full-stack-manifest.md) · [Google profile](docs/google-profile.md) · [CI & GitHub Action](docs/ci-integration.md) · [Agent skill](skills/pocketdeploy/SKILL.md)

![30-second local demo: mark the Forest hike row, update the site, compare the new distance and resolve the note](docs/weekend-review.gif)

**Replay the demo.** Start with a fresh **Weekend vote** session. Under
**Feedback → Open**, choose [the sample review](examples/review/weekend-vote.pocketreview)
and **Restore review**. Click the dimensions under the note to see its mark.
Use **Open project → HTML or ZIP file** to open [the revised ZIP](examples/review/weekend-vote-v2.zip),
then choose **Update build → Recheck this page → Compare**. Only Build 2 should
say “4 km waterfall trail”. Both files are in `examples/review` in the extracted
app. [Static dashboard screenshot](docs/dashboard.png)

| Before / After build comparison | Track B Full-Stack Scan & Run (FieldBoard) |
| --- | --- |
| ![Build 2 showing the revised hike option and a Build 1 note at the original size](docs/review-build-2.png) | ![PocketDeploy Backend Runtime modal running FieldBoard with SQLite persistence and redacted logs](docs/fullstack-runtime.png) |

## How it fits together

```mermaid
flowchart LR
    Src["Built static site\n(folder / HTML / ZIP)"] --> Dash["PocketDeploy Dashboard\n(127.0.0.1)"]
    Man["pocketdeploy.json\n(opt-in Track B)"] --> Gate["Approval Gate\n(no auto-run)"]
    Gate --> Sup["Process Supervisor\n+ Secret Redactor"]
    Sup --> Proxy["Single-Origin Proxy\n(/api/* → 127.0.0.1:port)"]
    Dash --> QR["Phone QR Review\n(isolated LAN origins)"]
    Dash --> Zip["Clean Site ZIP\n(O_CREATE|O_EXCL)"]
    Dash --> HTML["Track A Single-File HTML\n+ data merge"]
    Dash --> Packet[".pocketreview Packet\n+ CI Action"]
    Dash -.-> MCP["stdio MCP Server\n(auth-gated deploy_site)"]
    Proxy --> QR
```

See [`docs/architecture.md`](docs/architecture.md) for process/origin isolation,
locking, secret redaction, and security invariants.

## Get PocketDeploy

**[v0.4.0 desktop preview](https://github.com/sarang-sketch/Pocket-Deploy/tree/downloads-v0.4.0)** · [Matching checksums](https://raw.githubusercontent.com/sarang-sketch/Pocket-Deploy/downloads-v0.4.0/SHA256SUMS.txt) · [Verify your download](docs/publish.md#verify-a-download) · [Release history](https://github.com/sarang-sketch/Pocket-Deploy/releases)

Choose your processor below, extract the archive and open **START-HERE.txt**.
These verified downloads are built from the [v0.4.0 tag](https://github.com/sarang-sketch/Pocket-Deploy/tree/v0.4.0).
Use the checksum file from the same location as the archive.
**Code → Download ZIP** contains the source.

| Computer | Intel or AMD | ARM64 | After extracting |
| --- | --- | --- | --- |
| Windows | [x64 ZIP](https://raw.githubusercontent.com/sarang-sketch/Pocket-Deploy/downloads-v0.4.0/pocketdeploy-windows-amd64.zip) | [ARM64 ZIP](https://raw.githubusercontent.com/sarang-sketch/Pocket-Deploy/downloads-v0.4.0/pocketdeploy-windows-arm64.zip) | Double-click `pocketdeploy.exe` |
| macOS | [Intel](https://raw.githubusercontent.com/sarang-sketch/Pocket-Deploy/downloads-v0.4.0/pocketdeploy-macos-amd64.tar.gz) | [Apple silicon](https://raw.githubusercontent.com/sarang-sketch/Pocket-Deploy/downloads-v0.4.0/pocketdeploy-macos-arm64.tar.gz) | Run `./pocketdeploy` in Terminal |
| Linux | [x64](https://raw.githubusercontent.com/sarang-sketch/Pocket-Deploy/downloads-v0.4.0/pocketdeploy-linux-amd64.tar.gz) | [ARM64](https://raw.githubusercontent.com/sarang-sketch/Pocket-Deploy/downloads-v0.4.0/pocketdeploy-linux-arm64.tar.gz) | Run `./pocketdeploy` in a terminal |

**From source:** With Go 1.26 or newer, run `go run .` from the repository
root. To build all six archives in `dist/`, see the
[release guide](CONTRIBUTING.md#check-release-packages-locally). In PowerShell,
replace `./pocketdeploy` with `.\pocketdeploy.exe`. Keep the terminal open while
reviewing or running a backend.

## Quickstarts

### 1. Phone QR review (static sites)

Run `pocketdeploy` with no arguments to try [Weekend vote](internal/web/sample),
or point it at a built website folder, standalone HTML file, or ZIP:

```sh
./pocketdeploy ./my-site
```

- **On a phone:** Connect both devices to the same trusted Wi-Fi, choose the
  network in the dashboard, click **Start sharing**, and scan the QR code.
- **On one computer:** Click **Try a review on this computer**, then
  **Open reviewer tab**. Works without Wi-Fi.

Reviewers tap **Send feedback**, optionally choose **Mark a spot**, and add
route, category, and reproduction steps. PocketDeploy observes failed local HTTP
paths during the preview session and attaches them (alongside preview iframe
load timing and device pixel ratio) only when the reviewer checks the diagnostics
box — cross-origin JavaScript console errors, site content, and credentials are
never collected.

Click the dimensions under a note to match the reviewer's viewport and see the
marked ring. Use **Update build** to keep notes across rebuilds and compare
**Build 1** vs **Build 2** side by side. Choose **Export site → Download site
ZIP** for a clean deployable bundle ([deployment guide](docs/deploy-site.md)),
or try [the standalone photography quote](examples/quote/PocketDeploy-Reply.html).

### 2. Track A offline single-file HTML & data merge

Use this preview feature for sites that work as one page. Strict mode rejects
separate page redirects and other detected dependencies it cannot embed.
Runtime-generated URLs and live services still need testing: move the HTML
away from the original folder, disconnect, and try the main workflow. Use the
site ZIP for multi-page sites. Keep a separate backup before merging data.

Bundle compatible local HTML, CSS, JavaScript, images, and fonts into one
deterministic offline `.html` file alongside a JSON compatibility report. Add
`--portable-data` to include a versioned `pocketdeploy-data/v1` browser-storage
backup helper:

```sh
./pocketdeploy bundle-html -o app.html --report bundle-report.json ./my-site
./pocketdeploy bundle-html --strict --portable-data -o app-portable.html ./my-site
```

Deterministically merge two exported JSON backups from the same app fingerprint
without silently overwriting concurrent edits:

```sh
./pocketdeploy data merge --local a.json --incoming b.json -o merged.json
./pocketdeploy data merge --local a.json --incoming b.json --fail-on-conflict --json
```

Clean additions and unambiguous descendant edits merge automatically; divergent
edits preserve local values and report explicit conflicts. Output files are
never overwritten.

### 3. Track B Scan & Run full-stack apps (FieldBoard)

Full-stack execution is strictly opt-in via a `pocketdeploy.json` manifest
(`pocketdeploy-app/v1`). Static site reviews require no extra runtime, while the
included [**FieldBoard**](examples/fullstack-board/README.md) example app
requires Python 3.10+ (static frontend, Python stdlib backend, SQLite WAL
database with checksum-tracked migrations):

```sh
# Validate schema, runtime availability, migrations, and fallback notes
./pocketdeploy manifest check examples/fullstack-board
./pocketdeploy manifest check --lan-ip 192.168.1.25 --json examples/fullstack-board

# Open dashboard with approval gate (backend does NOT start automatically)
./pocketdeploy run examples/fullstack-board

# Approve and start immediately (forwards only declared backend.envKeys)
BOARD_TITLE="Offsite Ideas" ./pocketdeploy run --trust examples/fullstack-board
```

Opening a folder containing `pocketdeploy.json` directly with
`./pocketdeploy examples/fullstack-board` also shows the **Full-Stack Runtime
approval gate** without executing anything automatically. Pressing **Ctrl+C**
stops the backend process tree, preserves the SQLite file, and invalidates any
active QR link. See [`docs/full-stack-manifest.md`](docs/full-stack-manifest.md)
and [`docs/google-profile.md`](docs/google-profile.md).

### 4. Multi-project workspace

Load up to 12 independent built projects into one PocketDeploy dashboard (do
not combine multiple paths with `--spa` or `--packet`):

```sh
./pocketdeploy ./marketing ./docs-site ./prototype ./admin-dist
```

Each project retains its own snapshot, routing setting, and review state inside
the workspace.

### 5. `.pocketreview` packets, CI Action & MCP server

A `.pocketreview` packet stores the project fingerprint, build metadata, notes,
viewports, routes, categories, reproduction steps, and marked spots — without
live invitation URLs, cookies, credentials, or site source bytes.

```sh
./pocketdeploy --packet review.pocketreview ./my-site
./pocketdeploy --packet review.pocketreview --allow-mismatch ./my-site-v2
./pocketdeploy review verify --packet review.pocketreview --json ./my-site
./pocketdeploy review report --packet review.pocketreview --site ./my-site -o review.md
```

For pull-request automation, use the composite GitHub Action at
`.github/actions/pocketdeploy-check/action.yml`
([CI integration guide](docs/ci-integration.md)). Packet verification excludes
reviewer notes from artifacts by default. For coding agents, run the
zero-dependency stdio JSON-RPC 2.0 MCP server (`2024-11-05`) and pair it with
[`skills/pocketdeploy/SKILL.md`](skills/pocketdeploy/SKILL.md):

```sh
./pocketdeploy mcp
```

Exposed MCP tools: `check_site`, `verify_packet`, `bundle_offline_html`,
`validate_manifest`, and authorization-gated `deploy_site` (never deploys
silently or fabricates URLs).

## CLI reference

```sh
./pocketdeploy [options] [path1 path2 ...]              # Preview 1 site, manifest dir, or up to 12 projects
./pocketdeploy --no-open --port 8080                    # Print dashboard URL without opening a browser
./pocketdeploy --spa site.zip                           # Enable SPA routing for a single project
./pocketdeploy --packet review.pocketreview ./my-site   # Reopen a saved review packet
./pocketdeploy check [--strict] [--json] PATH           # Compatibility report
./pocketdeploy pack [--strict] [--json] -o site.zip PATH
./pocketdeploy bundle-html [--strict] [--portable-data] [--report report.json] [--json] -o app.html PATH
./pocketdeploy review verify --packet file.pocketreview [--json] PATH
./pocketdeploy review report --packet file.pocketreview [--site PATH] [--json] -o report.md
./pocketdeploy manifest check [--lan-ip IP] [--json] PATH
./pocketdeploy run [--trust] [--allow-unconfigured-auth] [--port 0] [--no-open] [DIR | pocketdeploy.json]
./pocketdeploy data merge --local a.json --incoming b.json [-o merged.json] [--fail-on-conflict] [--json]
./pocketdeploy mcp                                      # stdio JSON-RPC 2.0 MCP server
```

Output-writing commands (`pack`, `bundle-html`, `review report`, and
`data merge -o`) use exclusive file creation (`O_CREATE|O_EXCL`) and never
overwrite an existing file. Add `--strict` to `check`, `pack`, or `bundle-html`
to fail on warnings.

## Capability matrix

| Capability | Status | Notes |
| --- | --- | --- |
| Static site review, QR sharing, marked feedback & build diff | **Implemented** | Isolated loopback/LAN origins; up to 2,000 files and 64 MiB |
| Multi-project workspace | **Implemented** | Up to 12 independent projects in one dashboard |
| `.pocketreview` packets, JSON CLI & GitHub Action | **Implemented** | Fingerprint-verified; excludes links, cookies, credentials & source bytes |
| Track A offline single-file HTML + `data merge` | **Implemented** | `bundle-html --portable-data` + deterministic conflict-aware JSON merge |
| Track B Scan & Run (`pocketdeploy.json` + supervisor + proxy) | **Implemented** | Opt-in approval gate, secret redaction, SQLite migrations, FieldBoard example |
| Agent layer (`SKILL.md` + `pocketdeploy mcp`) | **Implemented** | 5 strictly typed tools; explicit authorization gate on `deploy_site` |
| Google OAuth / Firebase Auth | **Validator only** | Checked locally via `--lan-ip`; live sign-in requires OAuth setup & internet |
| Firestore / Realtime DB / Cloud SQL / Cloud Run deploy | **Validator & gated plan** | No silent deploys; requires live Google project, credentials & provider CLI |
| Live external SaaS (payments, messaging, live AI) | **External services only** | Cannot run offline inside a single HTML file |
| Native `.exe`/`.app`/`.AppImage`/`.apk`/`.ipa` packaging of user apps | **Not implemented** | Requires platform toolchains, permissions, signing, and device testing |

## Security and limits

- **Trusted networks and projects.** The dashboard stays on `127.0.0.1`. LAN
  sharing uses unencrypted HTTP on the private IPv4 address you choose. Treat
  live QR links as private and stop sharing when finished.
- **Explicit backend trust.** Manifest backends never start without dashboard
  approval or `--trust`, run via direct argv (no shell wrappers), and receive
  only the minimal OS allowlist plus declared `backend.envKeys`. Values ≥ 4
  chars are redacted as `[REDACTED]` in logs and error responses.
- **Static upload limits.** Up to 2,000 files and 64 MiB per snapshot. Exclude
  `node_modules`, source maps, and `.env` files.

## Troubleshooting

| Symptom | What to try |
| --- | --- |
| The phone can’t connect | Keep the computer awake. Check the selected network and firewall prompt. Guest Wi-Fi may isolate devices; try a personal hotspot. |
| The page loads without styles or images | Open the whole build folder or ZIP, then run `check` for missing files. |
| It works on the laptop but the phone can’t load data | On the phone, `localhost` means the phone itself. For Track B apps, route calls through `apiPrefixes` (`/api`); for static apps, point at a reachable API. |
| Google OAuth fails on the phone | Run `pocketdeploy manifest check --lan-ip <IP>` — a LAN IP is a different origin from `localhost`. See [`docs/google-profile.md`](docs/google-profile.md). |
| Refreshing a route gives a 404 | Enable **Single-page app routing** in project settings or `"spa": true` in `pocketdeploy.json`. |

## Contributing

If a preview behaves differently on your device, try reproducing it with
Weekend vote or FieldBoard and include the browser, device, and steps in your
issue. Keep QR codes, private URLs, `.env` files, and project data out of
public reports.

[Contributor guide](CONTRIBUTING.md) · [MIT license](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES.md) · [Publish PocketDeploy](docs/publish.md)
