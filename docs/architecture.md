# PocketDeploy Architecture

PocketDeploy is a single Go executable with zero external runtime dependencies
for static site review, Track A offline bundling, and `.pocketreview` handoff.
Track B Scan & Run extends the same origin-isolated server with a manifest-driven
backend supervisor and reverse proxy.

## System overview

```mermaid
flowchart LR
    subgraph Host["Author Computer (127.0.0.1)"]
        Dash["Dashboard Server\n(loopback port A)"]
        Prev["Local Preview Server\n(loopback port B)"]
        PrevOld["Previous Build Preview\n(optional port B2)"]
    end

    subgraph Guest["Reviewer Session (loopback or private LAN IP)"]
        Shell["Reviewer Shell\n/_pd/ & /join/{token}\n(port C)"]
        Site["Reviewer Site Origin\n(port D)"]
    end

    subgraph Core["Go Process (internal/)"]
        Snap["Immutable Project Snapshot\n(internal/bundle)"]
        Notes["Review Inbox & .pocketreview\n(internal/packet)"]
        Sup["Process Supervisor & Redactor\n(internal/runtime)"]
        MCP["MCP stdio Server\n(internal/mcp)"]
    end

    Backend["Declared Backend\n(127.0.0.1:ephemeral)\n+ SQLite file"]

    Dash --> Notes
    Dash --> Snap
    Prev --> Snap
    PrevOld --> Snap
    Shell --> Notes
    Site --> Snap
    Site -- "apiPrefixes (/api/*)" --> Sup
    Sup -- "reverse proxy" --> Backend
    MCP --> Snap
    MCP --> Notes
```

## Process and origin isolation boundaries

Every browser surface runs on its own HTTP listener and distinct origin so
untrusted project JavaScript can never read dashboard controls, invitations,
review notes, or sibling cookies.

| Listener | Bind address | Purpose |
| --- | --- | --- |
| Dashboard (`host`) | `127.0.0.1:<port>` | Author UI, workspace switcher, runtime approval gate, ZIP export, QR image |
| Local preview (`local`) | `127.0.0.1:0` | Isolated origin for the author's preview iframe (plus `prev.local` during build comparison) |
| Reviewer shell (`shell`) | `127.0.0.1:0` or chosen private IPv4 | Redeems `/join/{token}` for an `HttpOnly` cookie and serves `/_pd/` |
| Reviewer site (`site`) | Same IP as `shell`, separate port | Serves the snapshot (and proxies declared `apiPrefixes` in Track B) |

Security headers enforced across listeners:

- `Cache-Control: no-store`, `Referrer-Policy: no-referrer`, and `X-Content-Type-Options: nosniff`.
- Strict `Host` validation: requests whose `Host` does not match `"http://" + r.Host == e.url` are rejected with HTTP 403.
- `Content-Security-Policy: frame-ancestors <parent>` ensures previews can only be embedded by their owning dashboard or reviewer shell.
- Requests carrying a `Service-Worker` header are rejected with HTTP 403 so preview service workers cannot persist on reused local ports.
- State-mutating POSTs on control origins require the matching origin and `X-PocketDeploy: 1`.

## Lock discipline and concurrency

- **`web.Server.changes` (`sync.Mutex`)**: serializes dashboard mutations (file uploads, project swaps, updates) so slow uploads never stall reviewer reads or static asset serving.
- **`web.Server.mu` (`sync.Mutex`)**: guards short critical sections over `project`, `revision`, `build`, `notes`, `active`, and `guests`. It is never held while reading multipart uploads, comparing large file maps (`bundle.Diff`), writing ZIP exports, or serving project responses.
- **Optimistic concurrency (`revision`)**: dashboard mutations send `X-PocketDeploy-Revision`. If a reviewer note arrives mid-upload or mid-clear, the commit returns HTTP 409, preserving both the new note and the previous build.
- **Copy-before-mutate**: note updates copy slices before modifying them so concurrent HTTP encoders remain race-free.
- **`runtime.Supervisor.opMu` vs `mu`**: `opMu` serializes `Start`, `Restart`, and `Stop` lifecycle transitions; `mu` protects status fields, log ring buffer, and the active reverse proxy pointer. `onChange` callbacks are invoked only after releasing `mu`.

## Track A offline bundler and data merge pipeline

Implemented in `internal/bundle/singlefile.go` and `internal/bundle/data.go`:

1. **Snapshot analysis**: reads the immutable `bundle.Project` map (capped at 2,000 files and 64 MiB), computes a deterministic SHA-256 content fingerprint, and scans literal references for external hosts, `/api` calls, `localhost` URLs, and dynamic runtime APIs.
2. **Deterministic inlining**: embeds referenced local HTML, CSS, JavaScript/ES modules, images, fonts, and media with MIME types preserved up to `maxEmbedDepth = 32` and `MaxSingleFileBytes = 96 MiB`. Unembeddable local assets are recorded in `SingleFileReport.UnembeddedAssets` and fail under `--strict`.
3. **Optional portable data helper (`--portable-data`)**: injects a versioned `pocketdeploy-data/v1` browser-storage backup helper that exports and imports JSON records keyed by deterministic 16-hex-character hashes over UTF-16 key-sorted JSON (`RecordHash`).
4. **Conflict-aware backup merge (`pocketdeploy data merge`)**: parses local and incoming backups (bounded at `MaxDataBackupBytes = 16 MiB`), requires matching app fingerprints, auto-merges new keys and unambiguous descendant edits (`baseHash` match with non-older timestamp), preserves local values on divergent concurrent edits, and reports every conflict explicitly. Passing `--fail-on-conflict` exits non-zero when conflicts remain.

## Track B supervisor, redactor, and proxy lifecycle

Implemented in `internal/runtime/supervisor.go`, `proc_windows.go`, and `proc_unix.go`:

1. **Explicit opt-in gate**: passing a directory containing `pocketdeploy.json` to the CLI (`pocketdeploy run [DIR]` or `pocketdeploy [DIR]`) attaches the manifest **without** executing any backend command. By contrast, choosing a folder through the dashboard **browser folder picker** imports an immutable static snapshot only (browsers do not expose host directory paths or server execution). The backend starts only after explicit dashboard approval or `pocketdeploy run --trust` (and requires `--allow-unconfigured-auth` or configured credentials when Google sign-in is enabled).
2. **Direct argv execution & version floor**: `manifest.ResolveCommand` returns an explicit executable + argument slice with no shell invocation, rejects shell wrappers (`sh -c`, `bash -c`, `cmd /c`, `powershell -Command`), and enforces `backend.minVersion` (e.g., `3.10` for FieldBoard).
3. **Minimal child environment**: passes only a small OS allowlist (`PATH`, `SYSTEMROOT`, `TEMP`, `TMP`, `TMPDIR`, `HOME`, `USERPROFILE`, `PATHEXT`, `COMSPEC`, `LOCALAPPDATA`, `APPDATA`, `LANG`), `PYTHONUNBUFFERED=1`, declared `backend.envKeys`, and runtime bindings (`PORT`, `HOST=127.0.0.1`, `POCKETDEPLOY_MANAGED=1`, plus `DATABASE_PATH`, `DATABASE_URL=file:...`, and `MIGRATIONS_DIR` when configured).
4. **Secret redaction**: `secretRedactor` replaces every declared secret env value (length ≥ 4, longest-first) with `[REDACTED]` across captured stdout/stderr lines (ring buffer capped at 500 lines, 64 KiB max line length), startup error messages, and reverse-proxy error responses.
5. **Health readiness & bounded auto-restart**: allocates an ephemeral loopback port (or `preferredBackendPort` in 1024..65535 when available), probes `GET http://127.0.0.1:<port><healthPath>` every 150 ms without following redirects, and activates the reverse proxy only after a 2xx/3xx response. When `restartPolicy` is `"on-failure"`, unexpected exits trigger bounded automatic restarts capped at `MaxAutoRestarts = 3` (`AutoRestarts` in status) before transitioning cleanly to `crashed`.
6. **Single-origin reverse proxy**: `httputil.ReverseProxy` forwards requests matching `backend.apiPrefixes` (default `["/api"]`) from the preview origin to `127.0.0.1:<port>` with `X-Forwarded-Host` and `X-Forwarded-Proto: http`, so phones on LAN Wi-Fi interact with both frontend and backend through one QR URL.
7. **Graceful process-tree teardown**: on Windows uses `CREATE_NEW_PROCESS_GROUP` and `taskkill /T /F /PID`; on Unix/macOS uses `Setpgid` with `SIGTERM` followed by `SIGKILL` after 3 seconds. Restarting or stopping preserves file-backed SQLite databases while retiring active invitations on shutdown.

## Security invariants

- **Path containment and symlink checks**: `internal/manifest` rejects absolute paths, `..` traversal, control characters, and symlinks (including dangling links) that escape the project root.
- **Exclusive artifact writes**: `pack`, `bundle-html`, `review report`, `data merge -o`, and MCP output tools use `O_WRONLY|O_CREATE|O_EXCL`, never overwriting existing files and deleting partial output on error.
- **Packet size & compact fallback**: `.pocketreview` packets are bounded at `MaxPacketBytes = 8 MiB` with automatic compact JSON encoding fallback when indented serialization nears the cap.
- **No secrets in artifacts**: `.pocketreview` packets, QR URLs, single-file HTML bundles, site ZIPs, manifests, and MCP tool responses never include environment variable values, invitation links, cookies, or credentials.
- **Honest opt-in diagnostics**: during the preview session, PocketDeploy observes only sanitized failed local HTTP requests (`path`, `status`, `count` — no query strings, headers, cookies, or bodies). Reviewers decide per note whether to attach those diagnostics alongside preview iframe load timing (`loadTimeMs`) and device pixel ratio (`pixelRatio`). Cross-origin JavaScript console errors are **not** captured.
- **Authorization-gated MCP server**: `pocketdeploy mcp` speaks newline-delimited JSON-RPC 2.0 on stdio (`2024-11-05`). `deploy_site` returns `status: "awaiting_authorization"` (`requiresAuthorization: true`) for cloud targets unless `authorized: true`, and even then returns `status: "provider_adapter_required"` with `url: ""` and validated CLI steps — zero silent cloud deploys and zero fabricated URLs.
