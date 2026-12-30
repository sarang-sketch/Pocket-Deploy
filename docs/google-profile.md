# Google Profile Validation & Cloud Readiness

PocketDeploy does **not** silently provision Google Cloud projects, configure
OAuth consent screens, modify Firebase rules, or run cloud deployments. Instead,
`internal/manifest/google.go` validates Google-backed configuration locally by
checking environment variable **presence** (via `os.LookupEnv` — values are
never stored, echoed, or returned), rules/migration files, Firebase emulator
setup, and LAN callback compatibility.

Run the validator explicitly (pass `--lan-ip` to check phone-preview origins):

```sh
pocketdeploy manifest check --lan-ip 192.168.1.25 ./my-google-app
pocketdeploy manifest check --lan-ip 192.168.1.25 --json ./my-google-app
```

The same check is exposed over MCP via `validate_manifest` (`{ "path": "...", "lanIP": "192.168.1.25" }`).

## Database products are not interchangeable

PocketDeploy validates each Google-managed database product distinctly because
their data models, rules, migrations, and lifecycles differ completely:

| `database.type` | Data model | Local readiness check | Required before live launch |
| --- | --- | --- | --- |
| `firestore` | Document database (Cloud Firestore) | Checks for `firestore.rules` in the project root | Security rules, composite indexes, billing/quotas |
| `rtdb` | JSON tree database (Firebase Realtime Database) | Checks for `database.rules.json` in the project root | Security rules, data shape validation, billing/quotas |
| `cloudsql` | Managed relational SQL (Cloud SQL) | Checks `database.migrationsDir` and hashes `*.sql` files | Explicit SQL migrations, IAM / Auth Proxy access, instance lifecycle |

None of these three products substitutes automatically for another, and none is
replaced by SQLite during validation.

## Google OAuth and Firebase Authentication

PocketDeploy supports validating two `auth.provider` modes:

- **`google-oauth`**: requires both `auth.clientIdEnv` and `auth.clientSecretEnv`
  to be declared and present in the runtime environment.
- **`firebase-auth`**: checks `auth.clientIdEnv` (warning if undeclared, error
  if declared and missing) and optionally `auth.clientSecretEnv` if a server
  secret is declared.

In both modes, PocketDeploy checks `auth.callbackPath` and `auth.allowedOrigins`
and warns when either is missing.

### LAN-IP vs `localhost` callback strategy

When testing on a phone over Wi-Fi, the phone opens
`http://<LAN-IP>:<port>` (for example `http://192.168.1.25:51432`), **not**
`http://localhost:<port>`. To a browser and to Google OAuth, a private IPv4
address is a completely different origin from `localhost`.

When you pass `--lan-ip 192.168.1.25` to `pocketdeploy manifest check` (or
`lanIP` to the `validate_manifest` MCP tool), PocketDeploy flags
`lanCallbackWarning: true` if `auth.allowedOrigins` is empty or contains only
loopback hosts (`localhost`, `127.0.0.1`, `::1`).

Practical ways to handle Google sign-in during review:

1. **Localhost desktop testing:** register your exact loopback origin and
   callback URL (e.g. `http://127.0.0.1:8080/auth/google/callback`) in the
   Google Cloud OAuth client or Firebase Auth console.
2. **Firebase Auth Emulator (recommended for offline/local iteration):** run
   Firebase Auth locally via the Local Emulator Suite instead of calling live
   Google OAuth endpoints from a temporary LAN port.
3. **Preview / staging HTTPS deploy:** Google OAuth restricts many production
   redirect URIs to HTTPS domains (not ephemeral LAN IPs). For end-to-end phone
   sign-in tests, deploy to a dedicated preview HTTPS origin and register that
   exact callback URL.

## Firebase Local Emulator Suite pre-flight

When a project uses `firestore`, `rtdb`, `firebase-auth`, `firebase-hosting`,
`database.emulator: true`, or contains a `firebase.json` file, PocketDeploy
inspects:

1. Whether `firebase.json` contains a non-empty `"emulators"` object
   (`emulatorConfigFound`).
2. Whether the `firebase` CLI executable is available on `PATH`
   (`emulatorAvailable`).

To run Auth, Firestore/RTDB rules, Storage, and Functions locally before touching
live cloud resources:

```sh
firebase emulators:start
```

See the [Firebase Local Emulator Suite docs](https://firebase.google.com/docs/emulator-suite).

## Cloud Run and Firebase Hosting deployment notes

Setting `deploy.target` to `"firebase-hosting"` or `"cloud-run"` enables
pre-flight checks for:

- `deploy.projectIdEnv` (reports an error if declared and unset, or a warning if
  undeclared so you remember to verify billing, quotas, and project identity).
- `deploy.region` (warns if omitted for `cloud-run`).

### Explicit authorization gate (MCP `deploy_site`)

PocketDeploy never deploys to Google Cloud silently and never fabricates a
deployment URL:

1. Calling `deploy_site` with `target: "firebase-hosting"` or `"cloud-run"` and
   without `authorized: true` returns:
   - `status: "awaiting_authorization"`
   - `requiresAuthorization: true`
   - `url: ""`
   - Exact CLI steps to run after approval.
2. Even when `authorized: true` is passed, PocketDeploy's MCP server does **not**
   execute cloud CLI commands or transmit credentials. It returns:
   - `status: "provider_adapter_required"`
   - `url: ""`
   - Validated checklist commands (`firebase deploy --only hosting` or
     `gcloud run deploy <service-name> --source <dir> --region <region>`) for
     you or your explicitly authorized agent to execute.

Keep private server keys in Google Secret Manager (or your provider's secret
store) — never in client bundles, `.pocketreview` packets, offline HTML files,
or QR links.

## Useful provider references

- [Google Cloud OAuth Credentials](https://console.cloud.google.com/apis/credentials)
- [Firebase Console](https://console.firebase.google.com/)
- [Firebase Local Emulator Suite](https://firebase.google.com/docs/emulator-suite)
- [Cloud Run Console](https://console.cloud.google.com/run)
- [Cloud SQL Console](https://console.cloud.google.com/sql)
