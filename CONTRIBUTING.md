# Contributing to PocketDeploy

Start with [the contribution guide](contribution.md) for first issues, device
reports, and how to propose a change.

Try the built-in Weekend vote example first. It gives everyone the same starting
point for reproducing a preview or sharing problem.
See [project.md](project.md) for the UI, review lifecycle, HTTP contract,
implementation order and release checklist.

## Run a local build

Install Go 1.26 or newer. From the repository root:

```sh
go run .
```

The dashboard opens on this computer. Sharing starts only when you choose
**Start sharing**. To test an existing site, use `go run . path/to/dist`.
Press Ctrl+C to stop. Restart after changing HTML, CSS or JavaScript: Go embeds
those files in the executable.

- `internal/bundle` imports, checks, serves, fingerprints, diffs, exports single-file HTML bundles, merges `pocketdeploy-data/v1` backups, and exports deterministic ZIPs.
- `internal/packet` reads, verifies, sanitizes, and renders portable `.pocketreview` packets and Markdown reports.
- `internal/manifest` validates `pocketdeploy-app/v1` full-stack manifests, SQLite migrations, runtime binaries, and Google profile configurations.
- `internal/runtime` supervises opt-in backend processes with secret redaction, health checks, process-tree cleanup, and a single-origin reverse proxy.
- `internal/mcp` implements the zero-dependency stdio JSON-RPC 2.0 MCP server (`pocketdeploy mcp`).
- `internal/web` runs the dashboard, multi-project workspace, isolated previews, full-stack runtime endpoints, and guest review session.
- `internal/web/static`, `guest` and `sample` contain the browser interfaces and the Weekend vote example. Keep these usable without an internet connection.
- `examples/fullstack-board` contains the zero-dependency FieldBoard full-stack example (Python stdlib + SQLite + migrations).

## Before opening a pull request

Describe one problem, what changed for the person using the app, and how to
verify it. Add a regression test when fixing an import, routing or session bug.
Format changed Go files with `gofmt`, then run:

```sh
go vet ./...
go test ./...
go build .
```

For the automated browser check, build as above and install Node.js 24 and
Python 3.10+ (`python` on Windows or `python3` on macOS/Linux).
From the repository root:

```sh
cd tests/browser
npm ci
npx playwright install chromium
npm test
```

On Linux, use `npx playwright install --with-deps chromium` if browser
dependencies are missing. `npm test` runs four desktop suites (`review.mjs`,
`features.mjs`, `fullstack.mjs` and `recheck.mjs --audit`) against the real executable on loopback:
marked phone/local feedback, build updates & comparison, `.pocketreview`
packet save/verify/mismatch handling, offline `file://` single-file HTML export
with portable data merge conflict detection, Track B FieldBoard scan & run
with SQLite restart persistence, multi-project workspace switching, CLI flags,
and stdio MCP JSON-RPC tools. Node, Python and Chromium are test/example tools,
not dependencies of the static review binary. The fifth suite, `web.mjs`,
tests the browser edition, including approval of changed GitHub files.

To work on the browser edition only, run `python scripts/build_web.py dist/web`
from the repository root with an empty target directory, then
`python -m http.server 8000 --bind 127.0.0.1 --directory dist/web`.
Open http://127.0.0.1:8000/. Rebuild into an empty directory after edits.
Run `node tests/browser/web.mjs` for local coverage or add `--live` to
check GitHub Pages. Use `node tests/browser/web.mjs --mirror` to verify
the pinned browser build linked in the README, including a first-time
recipient opening a shared HTML link.

For a packaged build, use `npm test -- <path-to-extracted-executable>`.
Run `node recheck.mjs --capacity` separately for 1, 5 and 10 local reviewers
and `node recheck.mjs --workspace` for 12 larger sites with repeated updates
and removals. Both accept a final executable path. These runs measure local
behavior; repeat QR sharing on actual phones before making network claims.
Browser tests write screenshots to temporary storage. Set
`PD_UPDATE_SCREENSHOTS=1` only when refreshing the FieldBoard image in docs.

For interface changes, try the affected flow with a keyboard and at a narrow
phone width. Use **Try a review on this computer** to test feedback without
a network. Mark a spot, close the draft, resize the reviewer window, then
reopen and send the note. The dashboard should show the original position
and dimensions. For sharing changes, join from a second browser on a trusted
network, send a note, stop sharing, then check that the old link no longer
loads the preview. Say which steps you tried and which devices you used.

Use a small, invented example in public reports. Crop or hide QR codes,
addresses, invitations and personal project details in screenshots. Never
include credentials, browser cookies or private source files.

## Check release packages locally

With Go on your PATH and Python 3.10 or newer, run this from the repository
root (use `python3` if needed):

```sh
python scripts/release.py v0.4.0
python scripts/verify_release.py v0.4.0
```

This builds six archives in `dist/` (Windows, macOS and Linux for amd64 and
arm64) and writes `SHA256SUMS.txt`. It does not create a tag or upload files.
Extract your platform's archive into an empty folder, follow `START-HERE.txt`
and check that `pocketdeploy --version` reports the version you supplied.
The verifier checks all six archives and runs the executable for your platform.
See [Publish PocketDeploy](docs/publish.md) for the manual draft workflow
and automatic tag releases.
