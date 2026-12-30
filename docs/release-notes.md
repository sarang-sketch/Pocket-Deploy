# PocketDeploy v0.4.0

Review a local website on your phone, mark a problem, then open the same
page in two builds to check the fix. This developer preview also includes
offline HTML export and the optional FieldBoard full-stack example.

### What's new in v0.4.0

- **[Try PocketDeploy in your browser](https://sarang-sketch.github.io/Pocket-Deploy/).**
  Compare two builds, mark a spot or open a self-contained HTML page without
  installing anything. [Send this guide to an agent](https://sarang-sketch.github.io/Pocket-Deploy/llms.txt)
  for direct preview links. Watch a public GitHub file and inspect changes
  before running them.

- **Try a saved review.** Open the sample packet in `examples/review` on
  Weekend vote, then update with the ZIP in that folder. Compare the marked
  hiking row and check that only Build 2 shows the distance. See `START-HERE.txt`.
- **Review accuracy.** Undoing an edit after a lost confirmation keeps the
  original retry ID. Compare reopens the marked route in both panes. Restored
  reports distinguish the build a packet was saved for from the reviewed build.
- **Offline files.** Portable backups check both sides of a conflict before
  applying a choice. Offline export preserves document mode and embeds nested
  sprite images, inline frame assets, CSS image sets and literal module-relative
  asset URLs. Strict mode rejects redirects to separate pages.
- **CI sharing.** Review notes and packets require separate opt-ins and a
  matching fingerprint. Set `include-report: 'true'` to request Markdown.
- **Track B Scan & Run (`pocketdeploy run`, `manifest check`).** Strictly opt-in
  `pocketdeploy-app/v1` manifest validation and local runtime orchestration:
  explicit argv execution (shell wrappers rejected), minimal env allowlist with
  declared `backend.envKeys`, `[REDACTED]` secret scrubbing in logs/errors,
  health probing, clean cross-platform process-tree teardown, and single-origin
  reverse proxying of `apiPrefixes` (`/api/*`) so phones on Wi-Fi reach both
  frontend and backend through one QR URL.
- **Approval gate by default.** Opening a directory containing
  `pocketdeploy.json` (or running `pocketdeploy run` without `--trust`) never
  starts a backend automatically — approve and start it in the dashboard or pass
  `--trust` explicitly.
- **FieldBoard example (`examples/fullstack-board`).** Zero-dependency static
  frontend + Python stdlib API + SQLite WAL database with checksum-tracked
  `schema_migrations` ledger demonstrating live LAN sync across phones.
- **Multi-project workspace.** Launch up to 12 independent projects in one
  dashboard (`pocketdeploy ./site-a ./site-b ...`). `--spa` and `--packet`
  cannot be combined with multiple paths.
- **Deterministic cross-file data merge (`pocketdeploy data merge`).** Safely
  merge `pocketdeploy-data/v1` JSON backups exported via
  `bundle-html --portable-data`. Matching fingerprints auto-merge additions and
  unambiguous descendant edits, preserve local values on divergent edits, report
  explicit conflicts, refuse to overwrite `-o`, and support
  `--fail-on-conflict` and `--json`.
- **Google profile validator (`manifest check --lan-ip IP`).** Distinguishes
  Cloud Firestore, Realtime Database, and Cloud SQL, verifies rules/migration
  files and Firebase Local Emulator Suite configuration, checks env var presence
  without reading values into output, and warns when `allowedOrigins` only
  covers loopback hosts while previewing over a LAN IP.
- **Agent layer (`pocketdeploy mcp` + `skills/pocketdeploy/SKILL.md`).**
  Zero-dependency stdio JSON-RPC 2.0 MCP server (`2024-11-05`) exposing
  `check_site`, `verify_packet`, `bundle_offline_html`, `validate_manifest`, and
  authorization-gated `deploy_site` (never deploys silently or fabricates URLs).
- **Documentation & accuracy updates.** Added `docs/architecture.md`,
  `docs/full-stack-manifest.md`, and `docs/google-profile.md`. Clarified
  opt-in diagnostics honestly: they record sanitized failed local HTTP requests,
  preview iframe load timing, and device pixel ratio (not cross-origin JS
  console errors).

### Previous highlights (v0.3.0)

- Portable `.pocketreview` packets (`--packet`, `--allow-mismatch`,
  `review verify`, `review report`), route/category/reproduction steps context,
  before/after build comparison, Track A `bundle-html`, JSON CLI modes, and
  `.github/actions/pocketdeploy-check/action.yml`.

### Still out of scope / requires external setup

- Live Google OAuth sign-in requires OAuth client configuration, exact redirect
  URLs, and internet access.
- Cloud Firestore, Realtime Database, Cloud SQL, Firebase Hosting, and Cloud Run
  deployments require a live Google project, credentials, billing/quotas, and
  explicitly approved provider CLI execution.
- Live external SaaS (payments, messaging, live AI APIs) cannot run offline
  inside a single HTML file.
- Native `.exe`, `.app`, `.AppImage`, `.apk`, and `.ipa` packaging of arbitrary
  user web apps is not implemented.

| Computer | Download |
| --- | --- |
| Windows on Intel or AMD | `pocketdeploy-windows-amd64.zip` |
| Windows on ARM | `pocketdeploy-windows-arm64.zip` |
| Mac with Apple silicon | `pocketdeploy-macos-arm64.tar.gz` |
| Intel Mac | `pocketdeploy-macos-amd64.tar.gz` |
| Linux on Intel or AMD | `pocketdeploy-linux-amd64.tar.gz` |
| Linux on ARM64 | `pocketdeploy-linux-arm64.tar.gz` |

Extract the archive and open **START-HERE.txt**. Double-click
`pocketdeploy.exe` on Windows or run `./pocketdeploy` in a terminal on
macOS and Linux. The binaries are unsigned. SHA-256 checksums are in
`SHA256SUMS.txt`.

**Try the FieldBoard example:** Run
`pocketdeploy run --trust examples/fullstack-board` (requires Python 3.10+),
start sharing on trusted Wi-Fi, scan the QR code from two phones, and watch
ideas sync over SQLite. Press **Ctrl+C** to stop the backend and retire the
QR link.
