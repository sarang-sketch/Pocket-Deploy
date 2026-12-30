---
name: pocketdeploy
description: Validate, review-verify, bundle, and preflight-check built web applications with PocketDeploy CLI and MCP tools before handing off or deploying them. Use when checking a static build, verifying .pocketreview feedback packets, exporting a single-file offline HTML bundle, validating a PocketDeploy manifest, or gating cloud deployments with explicit user authorization.
---

# PocketDeploy

PocketDeploy previews built websites locally, captures phone-verified feedback
as portable `.pocketreview` packets, packages clean static ZIPs and offline
single-file HTML bundles, and validates deployment manifests before any cloud
upload.

## When to use PocketDeploy vs cloud hosting

Use **PocketDeploy** when you want to:
- Validate a **built** static site folder, HTML file, or ZIP snapshot (never a raw source repository with unbuilt `.ts`/`.tsx`/`.vue`/`.svelte` references).
- Check offline compatibility, missing assets, external hosts, `/api` references, `localhost` references, and dynamic runtime warnings (`fetch`, `WebSocket`, `EventSource`, `serviceWorker`).
- Verify a `.pocketreview` feedback packet matches the exact SHA-256 content fingerprint of the current build.
- Export a clean static ZIP (`O_CREATE|O_EXCL`, never overwrites) or a deterministic self-contained offline HTML artifact.
- Run local preflight validation on a project manifest (`pocketdeploy.json`) and its Google-managed profile readiness before deploying.

Use **cloud hosting** (Firebase Hosting / App Hosting, Cloud Run, Netlify, or another configured host) when the app requires:
- A public HTTPS URL reachable on cellular networks after the laptop closes.
- Server-side compute, databases (Cloud Firestore, Realtime Database, Cloud SQL), file storage, authentication/OAuth callbacks, realtime relays, payments, live AI calls, or email.

PocketDeploy does **not** magically convert an arbitrary repository into a hosted backend, executable, or mobile app.

## CLI commands

All output-writing commands create files exclusively (`O_CREATE|O_EXCL`) and refuse to overwrite an existing file. Use `--strict` to fail on any compatibility warning.

```sh
# Check a built site (returns deterministic fingerprint and compatibility report)
pocketdeploy check [--strict] [--json] PATH

# Package a clean static ZIP (no reviewer controls, QR links, or secrets)
pocketdeploy pack [--strict] [--json] -o site.zip PATH

# Export a deterministic single-file offline HTML bundle
pocketdeploy bundle-html [--strict] [--portable-data] [--report report.json] [--json] -o app.html PATH

# Verify a .pocketreview packet against the current build fingerprint
pocketdeploy review verify --packet file.pocketreview [--json] PATH

# Render a Markdown review report from a .pocketreview packet
pocketdeploy review report --packet file.pocketreview [--site PATH] [--json] -o report.md
```

## MCP tools (stdio JSON-RPC 2.0)

PocketDeploy's MCP server (`internal/mcp`, protocol `2024-11-05`) exposes five
strictly typed tools with `additionalProperties: false`:

| Tool | Required arguments | Optional arguments | Purpose |
| --- | --- | --- | --- |
| `check_site` | `sitePath` | `strict` | Runs snapshot import + `Analyze()`, returns fingerprint and compatibility report (`isError: true` if `strict` fails). |
| `verify_packet` | `packetPath`, `sitePath` | — | Parses `.pocketreview` (capped at 2 MiB) and verifies its fingerprint matches `sitePath` (`isError: true` on mismatch). |
| `bundle_offline_html` | `sitePath`, `outputPath` | `strict`, `portableData` | Builds a self-contained HTML file and writes it exclusively (never overwrites). Returns `SingleFileReport` fields + `outputPath`. |
| `validate_manifest` | `path` | `lanIP` | Loads and validates the manifest and Google profile readiness via `os.LookupEnv` without ever returning environment variable values. |
| `deploy_site` | `sitePath` | `manifestPath`, `outputZip`, `target` (`static-zip` \| `offline-html` \| `firebase-hosting` \| `cloud-run`), `authorized` | Runs preflight validation, optionally writes a clean static ZIP exclusively, and enforces an explicit authorization gate for cloud targets. |

## Standard workflow

1. **Build first**: ensure the project is built and point `sitePath` at the publishable output directory (for example `dist/`) containing `index.html`.
2. **Inspect**: call `check_site` (or `pocketdeploy check --json`) and resolve missing assets, unbuilt source references, and accidental `localhost` URLs.
3. **Verify feedback**: if a `.pocketreview` packet exists, run `verify_packet` before acting on its notes so feedback applies to the exact build fingerprint.
4. **Validate manifest (if full-stack)**: call `validate_manifest` and fix any missing configuration or emulator/OAuth origin errors before packaging or cloud steps.
5. **Package or gate deployment**:
   - For local static handoff, use `deploy_site` with `target: "static-zip"` and a new `outputZip`, or `bundle_offline_html` for `offline-html`.
   - For `firebase-hosting` or `cloud-run`, expect `status: "awaiting_authorization"` and `requiresAuthorization: true` until the user explicitly approves the target project, environment, billing/quota impact, and secrets setup.
   - Even when `authorized: true` is passed for a cloud target, `deploy_site` honestly returns `status: "provider_adapter_required"` with `url: ""` and validated CLI steps — execute cloud CLI commands only after explicit user confirmation.

## Security and authorization rules

- **Never auto-execute untrusted backends**: never infer or run arbitrary start commands from filenames or repository contents without explicit user consent.
- **Never deploy externally without explicit user authorization**: always ask the user to confirm the target project, environment, billing/quota impact, and database/rules migrations before running `firebase deploy`, `gcloud run deploy`, or similar commands.
- **Never print, log, or commit secrets**: keep private keys, tokens, cookies, and `.env` values out of QR URLs, generated HTML, ZIP archives, logs, tool outputs, and client bundles. Use local secret stores for development and Google Secret Manager (or provider secrets) for deployment.
- **Never fabricate a deployment URL**: only report a URL actually returned by a real local server or live provider CLI. PocketDeploy's `deploy_site` returns `url: ""` whenever no live deployment happened.
- **Never overwrite existing artifacts**: choose a fresh output path for `outputPath` and `outputZip`; exclusive creation (`O_CREATE|O_EXCL`) protects prior builds.
