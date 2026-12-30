# Full-Stack Manifest Reference (`pocketdeploy-app/v1`)

Track B Scan & Run is strictly opt-in. A repository only exposes a local
backend when it contains a valid `pocketdeploy.json` manifest using schema
`pocketdeploy-app/v1`. PocketDeploy never guesses or executes arbitrary build
or server commands from folder contents alone.

See [`examples/fullstack-board/`](../examples/fullstack-board/README.md) for a
complete zero-dependency working example (**FieldBoard**).

## Validate and run from the CLI

```sh
# Validate schema, paths, runtime availability, migrations, and fallback notes
pocketdeploy manifest check examples/fullstack-board

# Emit structured JSON (always printed on stdout, even when invalid)
pocketdeploy manifest check --json examples/fullstack-board

# Check Google OAuth allowedOrigins against a private LAN IP
pocketdeploy manifest check --lan-ip 192.168.1.25 examples/fullstack-board

# Open dashboard with approval gate (backend does NOT start automatically)
pocketdeploy run examples/fullstack-board

# Approve and start the declared backend immediately
pocketdeploy run --trust examples/fullstack-board
```

Passing a single folder containing `pocketdeploy.json` directly to
`pocketdeploy ./my-app` loads its `frontend.dir` snapshot and attaches the
manifest with the **Full-Stack Runtime approval gate** enabled — nothing runs
until you approve it in the dashboard or pass `--trust` to `pocketdeploy run`.

## Top-level schema

Manifest files are strictly decoded (`DisallowUnknownFields`) and capped at
256 KiB (`MaxManifestBytes`).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `schema` | string | Yes | Must be `"pocketdeploy-app/v1"`. |
| `version` | int | Yes | Must be `1`. |
| `name` | string | Yes | Non-empty display name without control characters (warning if > 120 characters). |
| `description` | string | No | Short human-readable summary. |
| `frontend` | object | Yes | Static frontend build output configuration. |
| `backend` | object | No | Local backend command, runtime, health check, and proxy prefixes. |
| `database` | object | No | Defaults to `{ "type": "none" }`. |
| `auth` | object | No | Defaults to `{ "provider": "none" }`. |
| `services` | array | No | Declared external service dependencies (env key names only). |
| `deploy` | object | No | Defaults to `{ "target": "none" }`. |
| `ports` | object | No | Optional preferred local backend port. |

### `frontend`

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `dir` | string | Yes | Relative path inside the project root containing a non-empty `index.html`. |
| `spa` | bool | No | Enable SPA fallback to `index.html` for client-side routes (default `false`). |

### `backend`

| Field | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `runtime` | string | Yes | — | One of `"node"`, `"python"`, `"go"`, `"binary"`. |
| `minVersion` | string | No | — | Optional minimum runtime version checked during `manifest check` and dashboard validation (e.g. `"3.10"`). |
| `command` | string[] | Yes | — | Explicit executable and initial argv elements (no shell wrappers). |
| `args` | string[] | No | `[]` | Additional arguments appended to `command`. |
| `cwd` | string | No | `.` | Relative working directory inside the project root. |
| `envKeys` | string[] | No | `[]` | Allowlisted env var **names** forwarded from the host environment when approved. |
| `apiPrefixes` | string[] | No | `["/api"]` | URL path prefixes proxied from the preview origin to the backend. Must start with `/` and contain no `..`, `?`, or `#`. |
| `healthPath` | string | No | `"/api/health"` | HTTP readiness probe path returning 2xx or 3xx (no redirects followed). |
| `healthTimeoutSec` | int | No | `20` | Startup probe timeout in seconds (`1..300`). |
| `restartPolicy` | string | No | `"never"` | `"never"` or `"on-failure"` (bounded to `MaxAutoRestarts = 3` unexpected exits before marking crashed). |

**Shell wrapper rejection:** `command` + `args` are executed directly with no
shell. Invocations such as `sh -c`, `bash -c`, `dash -c`, `zsh -c`, `cmd /c`,
`cmd /k`, `powershell -Command`, or `pwsh -EncodedCommand` are rejected.

**Runtime probing:** During `manifest check`:
- `python` skips Windows App Execution Alias stubs that redirect to the Microsoft Store by verifying `python3`/`python --version`.
- `node` checks `node --version`; `go` checks `go version`.
- `binary` checks existence only — PocketDeploy **never** executes an arbitrary user binary during validation.

### `database`

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `type` | string | Yes | One of `"none"`, `"sqlite"`, `"firestore"`, `"rtdb"`, `"cloudsql"`. |
| `path` | string | Required for `sqlite` | Relative path inside the project root (for example `".pocketdeploy-data/app.db"`). Ignored with a warning for cloud databases. |
| `migrationsDir` | string | No | Relative directory of sorted `*.sql` migration files (checked for `sqlite` and `cloudsql`). |
| `emulator` | bool | No | Signals Firebase Local Emulator Suite usage during Google profile checks. |

### `auth`

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `provider` | string | Yes | One of `"none"`, `"google-oauth"`, `"firebase-auth"`. |
| `clientIdEnv` | string | No | Env var name holding the OAuth/web client ID. |
| `clientSecretEnv` | string | No | Env var name holding the OAuth/server client secret (required for `google-oauth`). |
| `callbackPath` | string | No | Exact redirect path starting with `/` (e.g. `"/auth/google/callback"`). |
| `allowedOrigins` | string[] | No | Exact `http://` or `https://` origins (scheme + host/port only; no credentials, path, query, or fragment). |

### `services[]`

Each entry declares an external service dependency without embedding secrets:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | Yes | Descriptive service name (e.g. `"Stripe"`). |
| `kind` | string | Yes | One of `"payments"`, `"email"`, `"ai"`, `"storage"`, `"realtime"`, `"other"`. |
| `envKeys` | string[] | No | Env var names required by the service. |
| `required` | bool | No | Marks `envKeys` as required in `ValidationReport.RequiredEnvKeys`. |

### `deploy` and `ports`

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `deploy.target` | string | `"none"` | One of `"none"`, `"firebase-hosting"`, `"cloud-run"`. |
| `deploy.projectIdEnv` | string | — | Env var name holding the target cloud project ID. |
| `deploy.region` | string | — | Target region (recommended for `cloud-run`). |
| `deploy.serviceName` | string | — | Optional service name for `cloud-run`. |
| `ports.preferredBackendPort` | int | `0` | `0` for automatic loopback port assignment, or an unprivileged port (`1024..65535`). Privileged ports (`1..1023`) are rejected. |

## Annotated example (`examples/fullstack-board/pocketdeploy.json`)

```json
{
  "schema": "pocketdeploy-app/v1",
  "version": 1,
  "name": "FieldBoard",
  "description": "Shared team idea board with SQLite persistence and live LAN phone sync.",
  "frontend": {
    "dir": "frontend",
    "spa": false
  },
  "backend": {
    "runtime": "python",
    "command": ["python3", "server.py"],
    "cwd": ".",
    "envKeys": ["BOARD_TITLE"],
    "apiPrefixes": ["/api"],
    "healthPath": "/api/health",
    "healthTimeoutSec": 15,
    "restartPolicy": "on-failure"
  },
  "database": {
    "type": "sqlite",
    "path": ".pocketdeploy-data/fieldboard.db",
    "migrationsDir": "migrations"
  },
  "auth": {
    "provider": "none"
  },
  "ports": {
    "preferredBackendPort": 0
  }
}
```

When PocketDeploy launches this backend, it injects `HOST=127.0.0.1`, `PORT=<ephemeral>`,
`POCKETDEPLOY_MANAGED=1`, `DATABASE_PATH=<abs path>`, `DATABASE_URL=file:<slash path>`,
`MIGRATIONS_DIR=<abs path>`, and `BOARD_TITLE` (only if set in the host environment).

## SQLite migration ledger contract

`pocketdeploy manifest check` scans `database.migrationsDir` for sorted
`*.sql` files, verifies every file stays inside the project root (rejecting
escaping symlinks), and records `{ name, sha256, bytes }` in the report.

PocketDeploy does not mutate your schema behind your back; your backend applies
migrations explicitly at startup. The reference contract implemented by
[`examples/fullstack-board/server.py`](../examples/fullstack-board/server.py):

1. Open SQLite with WAL mode, foreign keys enabled, and a busy timeout:
   `PRAGMA journal_mode=WAL;`, `PRAGMA foreign_keys=ON;`, `PRAGMA busy_timeout=5000;`.
2. Ensure the migration ledger table exists:

   ```sql
   CREATE TABLE IF NOT EXISTS schema_migrations (
     name TEXT PRIMARY KEY,
     sha256 TEXT NOT NULL,
     applied_at TEXT NOT NULL
   );
   ```

3. Sort `*.sql` files by filename. Normalize CRLF line endings to LF before hashing
   with SHA-256 so checksums match across Windows, macOS, and Linux.
4. If a migration name is already recorded in `schema_migrations`, verify its
   SHA-256 matches and fail fast if the file was modified after being applied.
5. Otherwise execute the SQL script, record `(name, sha256, applied_at)` in
   `schema_migrations`, and commit.

Database files persist across backend restarts so phone testers keep their
shared state.

## Secret handling rules

- Never place secret values in `pocketdeploy.json`. Every entry in `envKeys`,
  `clientIdEnv`, `clientSecretEnv`, and `projectIdEnv` must match
  `^[A-Z_][A-Z0-9_]*$`. Entries containing `=` or known token prefixes (`AIza`,
  `sk-`, `GOCSPX-`, `-----BEGIN`, `ghp_`, `github_pat_`, `xoxb-`) are rejected.
- If `.env` or `.env.local` exists in the project directory, `manifest check`
  emits a warning and fallback note reminding you never to bundle, commit, or
  share `.env` contents.
- When starting a backend, PocketDeploy forwards **only** the minimal OS allowlist
  plus the explicitly declared `backend.envKeys` (and only after dashboard
  approval or `--trust`).
- Any declared env value of 4 or more characters is automatically replaced with
  `[REDACTED]` in captured stdout/stderr logs, startup error summaries, and
  reverse-proxy error responses.
- Secrets are never placed in QR URLs, `.pocketreview` packets, offline HTML
  exports, site ZIPs, or MCP responses.

## Docker and PostgreSQL fallback behavior

PocketDeploy Scan & Run does **not** build Docker images, start Compose stacks,
or provision a local PostgreSQL daemon. During validation, PocketDeploy inspects
the project root and populates `fallbackNotes` when it detects:

- `Dockerfile`, `dockerfile`, or `Containerfile`: recommends declaring a native
  `backend.command` for local Scan & Run or deploying via Cloud Run.
- `docker-compose.yml`, `docker-compose.yaml`, `compose.yml`, or `compose.yaml`:
  notes that multi-container stacks require Docker Desktop or external hosting.
- PostgreSQL drivers (`psycopg`, `psycopg2`, `asyncpg`, `pg8000` in
  `requirements.txt`; `pg`, `postgres`, `pg-promise` in `package.json`):
  recommends SQLite for embedded local development or explicit Cloud SQL /
  external database configuration.
