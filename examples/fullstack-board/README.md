# FieldBoard

A zero-dependency collaborative idea and status board built to demonstrate PocketDeploy **Scan & Run full-stack** apps across Windows, macOS, and Linux.

- **Frontend:** Static HTML, CSS, and vanilla JS in `frontend/` (auto-polls every 3 seconds so phones on the same Wi-Fi stay in sync).
- **Backend:** Pure Python 3.10+ stdlib HTTP API in `server.py`.
- **Database:** Local SQLite in WAL mode with checksum-tracked SQL migrations in `migrations/`.

## Run with PocketDeploy

```sh
pocketdeploy run --trust examples/fullstack-board
```

PocketDeploy validates `pocketdeploy.json`, starts `server.py` with an isolated port and `DATABASE_PATH`, waits for `GET /api/health`, proxies `/api/*` to Python, and serves `frontend/` to every phone on your LAN.

Optional header customization:

```sh
BOARD_TITLE="Offsite Ideas" pocketdeploy run --trust examples/fullstack-board
```

## Run standalone (without PocketDeploy)

```sh
python examples/fullstack-board/server.py
```

Open `http://127.0.0.1:8081` in your browser. Environment variables:

| Variable | Default | Purpose |
| --- | --- | --- |
| `HOST` | `127.0.0.1` | Bind address |
| `PORT` | `8081` | Listening port |
| `DATABASE_PATH` | `.pocketdeploy-data/fieldboard.db` | SQLite database file |
| `MIGRATIONS_DIR` | `migrations` | Folder of sorted `*.sql` migrations |
| `BOARD_TITLE` | `FieldBoard` | Board header title |

## API Endpoints

- `GET /api/health` — readiness status, item count, and applied migration count
- `GET /api/items` — list all cards ordered by votes then newest
- `POST /api/items` — create a card (`title`, optional `note`, `category`, `author`)
- `POST /api/items/<id>/vote` — increment votes atomically
- `DELETE /api/items/<id>` — remove a card

## Tests

```sh
python examples/fullstack-board/test_server.py
node --check examples/fullstack-board/frontend/app.js
```
