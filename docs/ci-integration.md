# CI integration and developer handoff

PocketDeploy includes structured CLI output, review-packet verification,
single-file offline export, and a reusable composite GitHub Action so teams can
check built sites on pull requests and preserve review artifacts alongside code
changes.

## Composite GitHub Action

The composite action lives at `.github/actions/pocketdeploy-check/action.yml`.
It builds PocketDeploy directly from the repository (no external binary
downloads), checks your built website folder, optionally verifies a
`.pocketreview` packet and renders a Markdown report, optionally exports a
Track A single-file HTML bundle, and uploads the generated files as a workflow
artifact.

### Example pull request workflow

```yaml
name: Site review check

on:
  pull_request:

permissions:
  contents: read

jobs:
  pocketdeploy:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - name: Build site
        run: npm ci && npm run build
      - name: Check build with PocketDeploy
        id: pd
        uses: ./.github/actions/pocketdeploy-check
        with:
          site-path: ./dist
          packet-path: ./reviews/mobile.pocketreview # optional
          include-packet: 'false' # opt in only to share a matching packet
          include-report: 'false' # opt in only to share notes in Markdown
          strict: 'false'
          bundle-html: 'true'
          portable-data: 'false'
          artifact-name: pocketdeploy-report
      - name: Summary
        run: |
          echo "Status: ${{ steps.pd.outputs.status }}"
          echo "Fingerprint: ${{ steps.pd.outputs.fingerprint }}"
```

If you consume the action from another repository, reference it as
`<owner>/<repo>/.github/actions/pocketdeploy-check@<ref>` (prefer a pinned
commit SHA or release tag).

### Action inputs

| Input | Required | Default | Description |
| --- | --- | --- | --- |
| `site-path` | Yes | — | Path to a built website folder, HTML file, or ZIP. |
| `packet-path` | No | `''` | Optional `.pocketreview` packet to verify against `site-path`. |
| `include-packet` | No | `'false'` | Opt-in copy of the `.pocketreview` packet into the artifact (only copied when `'true'` and `review verify` matched; setting `'false'` omits only the raw packet file). |
| `include-report` | No | `'false'` | Set to `'true'` to include reviewer notes in `review-report.md` only when the packet matches. Independent of `include-packet`. |
| `strict` | No | `'false'` | Fail the step when `check --strict` or `bundle-html --strict` reports warnings. |
| `bundle-html` | No | `'false'` | Export a Track A offline single-file HTML bundle and its JSON report. |
| `portable-data` | No | `'false'` | Include the optional local browser-storage backup/restore helper in the single-file HTML export. |
| `artifact-name` | No | `'pocketdeploy-report'` | Name of the uploaded GitHub Actions artifact. |
| `go-version` | No | `'1.26.x'` | Go version passed to `setup-go`. |

### Action outputs

| Output | Description |
| --- | --- |
| `status` | Preflight compatibility status reported by `check --json`. |
| `fingerprint` | Deterministic content fingerprint for `site-path`. |
| `packet-verified` | `'true'` when `packet-path` matched `site-path`, `'false'` otherwise (or empty when omitted). |
| `packet-artifact-path` | Path to the copied `.pocketreview` inside the artifact (only set when `include-packet` is `'true'` and verification matched). |
| `report-path` | Path to `review-report.md`, empty unless the report was requested and the packet matched. |
| `html-path` | Path to the generated `site-offline.html` (empty if `bundle-html` was `'false'`). |

The action uploads diagnostic reports even on a failed check. By default,
packet verification writes `verify-report.json` without reviewer note text.
Only enable either sharing option if everyone who can download the artifact
may read those notes. A mismatched or invalid packet produces neither a raw
packet nor Markdown, even with both options enabled.

To check the uploaded files on GitHub, run **Actions → CI → Run workflow**.
The `review-artifacts` job uses the bundled Weekend vote example. It downloads
five artifacts and checks that only `weekend-shared` contains the sample note.
The mismatched and invalid cases must return errors and still provide JSON
diagnostics. The same check runs before creating a draft or publishing a tag.

## Local CLI workflows

Replace `./pocketdeploy` with `.\pocketdeploy.exe` in PowerShell.

```sh
# Structured preflight report (every --json command emits valid JSON, including {"error":...} on failures)
./pocketdeploy check --json ./dist
./pocketdeploy check --strict --json ./dist

# Deterministic site ZIP (refuses to overwrite existing files)
./pocketdeploy pack --strict --json -o site.zip ./dist

# Track A offline single-file HTML export + compatibility report
./pocketdeploy bundle-html -o app.html --report bundle-report.json ./dist
./pocketdeploy bundle-html --strict --portable-data --json -o app-portable.html ./dist

# Verify a saved .pocketreview packet against a build
./pocketdeploy review verify --packet mobile.pocketreview ./dist
./pocketdeploy review verify --packet mobile.pocketreview --json ./dist

# Render a self-contained Markdown report (use distinct output paths because PocketDeploy refuses to overwrite)
./pocketdeploy review report --packet mobile.pocketreview -o review.md
./pocketdeploy review report --packet mobile.pocketreview --site ./dist --json -o review-verified.md

# Reopen a saved packet in the dashboard (use --allow-mismatch to attach across builds)
./pocketdeploy --packet mobile.pocketreview ./dist
./pocketdeploy --packet mobile.pocketreview --allow-mismatch ./dist-v2

# Full-stack Track B dashboard / trusted launch (pass --allow-unconfigured-auth if testing locally without OAuth env keys)
./pocketdeploy run --trust ./my-fullstack-app
./pocketdeploy run --trust --allow-unconfigured-auth ./my-google-app
```

All output-writing commands (`pack`, `bundle-html`, `review report`) open new
files with exclusive creation (`O_CREATE|O_EXCL`) and never overwrite an
existing file. If a command fails mid-write, partial output files are removed.

## What CI checks vs what still needs a real phone

| Checked in CI | Still needs a real phone or live host |
| --- | --- |
| Missing local assets, unbuilt source references, `/api` and `localhost` warnings | Real mobile Safari / Chrome rendering, touch scrolling, safe areas, and virtual keyboards |
| Deterministic content fingerprint and `.pocketreview` build match/mismatch | Network latency, cellular connections, and LAN/hotspot connectivity |
| Markdown handoff report generation and open-note counts | Human confirmation that a visual or interaction fix actually resolved the issue |
| Track A asset bundling and static offline compatibility profile | External APIs, authentication callbacks, backend services, and real-time behavior |
| Non-destructive packaging and clean ZIP export | Production HTTPS headers, SPA rewrite rules, and CDN caching |
