# Contributing to PocketDeploy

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

- `internal/bundle` imports, checks, serves and exports a snapshot of the site.
- `internal/web` runs the dashboard, the preview and the guest review session.
- `internal/web/static`, `guest` and `sample` contain the browser interfaces
  and the example. Keep these usable without an internet connection.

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
dependencies are missing. This runs the real executable, imports a folder,
sends a marked draft after rotating the view and verifies the fix on a second
build. It also exercises a standalone quote, stops PocketDeploy and serves the
extracted export from an independent Python server. A fresh browser votes and
reloads the site. These checks only use loopback. Node, Python and Chromium
are test tools, not app dependencies.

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
python scripts/release.py v0.2.0
python scripts/verify_release.py v0.2.0
```

This builds six archives in `dist/` (Windows, macOS and Linux for amd64 and
arm64) and writes `SHA256SUMS.txt`. It does not create a tag or upload files.
Extract your platform's archive into an empty folder, follow `START-HERE.txt`
and check that `pocketdeploy --version` reports the version you supplied.
The verifier checks all six archives and runs the executable for your platform.
See [Publish PocketDeploy](docs/publish.md) for the manual draft workflow
and automatic tag releases.
