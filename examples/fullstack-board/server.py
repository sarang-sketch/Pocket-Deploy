#!/usr/bin/env python3
"""FieldBoard backend server using only the Python 3.10+ standard library."""

from __future__ import annotations

import datetime as dt
import hashlib
import json
import mimetypes
import os
import re
import signal
import sqlite3
import sys
import threading
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any
from urllib.parse import unquote, urlsplit

BASE_DIR = Path(__file__).resolve().parent
DEFAULT_DB_PATH = BASE_DIR / ".pocketdeploy-data" / "fieldboard.db"
DEFAULT_MIGRATIONS_DIR = BASE_DIR / "migrations"
DEFAULT_FRONTEND_DIR = BASE_DIR / "frontend"

MAX_BODY_BYTES = 32 * 1024
ALLOWED_CATEGORIES = frozenset({"idea", "bug", "question", "win"})
VOTE_ROUTE_RE = re.compile(r"^/api/items/([1-9][0-9]*)/vote$")
ITEM_ROUTE_RE = re.compile(r"^/api/items/([1-9][0-9]*)$")

STATIC_MIME_TYPES = {
    ".html": "text/html; charset=utf-8",
    ".css": "text/css; charset=utf-8",
    ".js": "text/javascript; charset=utf-8",
    ".json": "application/json; charset=utf-8",
    ".svg": "image/svg+xml",
    ".png": "image/png",
    ".ico": "image/x-icon",
    ".webmanifest": "application/manifest+json",
}


def utc_now_iso() -> str:
    return dt.datetime.now(dt.timezone.utc).isoformat(timespec="milliseconds").replace("+00:00", "Z")


def log(msg: str) -> None:
    print(f"[fieldboard] {msg}", flush=True)


def normalize_board_title(raw: str | None) -> str:
    title = (raw or "").strip()
    if not title:
        return "FieldBoard"
    return title[:60]


def validate_new_item(payload: Any) -> dict[str, str]:
    if not isinstance(payload, dict):
        raise ValueError("Request body must be a JSON object.")

    raw_title = payload.get("title")
    if not isinstance(raw_title, str):
        raise ValueError("Title is required and must be text.")
    title = raw_title.strip()
    if not (1 <= len(title) <= 120):
        raise ValueError("Title must be between 1 and 120 characters.")

    raw_note = payload.get("note", "")
    if raw_note is None:
        raw_note = ""
    if not isinstance(raw_note, str):
        raise ValueError("Note must be text.")
    note = raw_note.strip()
    if len(note) > 400:
        raise ValueError("Note must be 400 characters or fewer.")

    raw_category = payload.get("category", "idea")
    if raw_category is None:
        raw_category = "idea"
    if not isinstance(raw_category, str):
        raise ValueError("Category must be text.")
    category = raw_category.strip().lower() or "idea"
    if category not in ALLOWED_CATEGORIES:
        raise ValueError("Category must be one of: idea, bug, question, win.")

    raw_author = payload.get("author", "Phone")
    if raw_author is None:
        raw_author = "Phone"
    if not isinstance(raw_author, str):
        raise ValueError("Author must be text.")
    author = raw_author.strip() or "Phone"
    if len(author) > 40:
        raise ValueError("Author must be 40 characters or fewer.")

    return {
        "title": title,
        "note": note,
        "category": category,
        "author": author,
    }


def row_to_item(row: sqlite3.Row) -> dict[str, Any]:
    return {
        "id": int(row["id"]),
        "title": str(row["title"]),
        "note": str(row["note"]),
        "category": str(row["category"]),
        "author": str(row["author"]),
        "votes": int(row["votes"]),
        "createdAt": str(row["created_at"]),
    }


class FieldBoardStore:
    def __init__(self, db_path: Path, migrations_dir: Path) -> None:
        self.db_path = db_path
        self.migrations_dir = migrations_dir
        self._lock = threading.Lock()
        self.db_path.parent.mkdir(parents=True, exist_ok=True)
        self._conn = sqlite3.connect(str(self.db_path), check_same_thread=False)
        self._conn.row_factory = sqlite3.Row
        with self._lock:
            self._conn.execute("PRAGMA journal_mode=WAL;")
            self._conn.execute("PRAGMA foreign_keys=ON;")
            self._conn.execute("PRAGMA busy_timeout=5000;")
            self._apply_migrations_locked()

    def _apply_migrations_locked(self) -> None:
        self._conn.execute(
            """
            CREATE TABLE IF NOT EXISTS schema_migrations (
              name TEXT PRIMARY KEY,
              sha256 TEXT NOT NULL,
              applied_at TEXT NOT NULL
            )
            """
        )
        self._conn.commit()

        if not self.migrations_dir.is_dir():
            raise RuntimeError(f"Migrations directory not found: {self.migrations_dir}")

        migration_files = sorted(
            p for p in self.migrations_dir.iterdir() if p.is_file() and p.suffix.lower() == ".sql"
        )
        existing_rows = self._conn.execute("SELECT name, sha256 FROM schema_migrations").fetchall()
        applied = {str(r["name"]): str(r["sha256"]) for r in existing_rows}

        for path in migration_files:
            raw_bytes = path.read_bytes().replace(b"\r\n", b"\n")
            digest = hashlib.sha256(raw_bytes).hexdigest()
            prev_digest = applied.get(path.name)
            if prev_digest is not None:
                if prev_digest != digest:
                    raise RuntimeError(
                        f"Migration {path.name!r} was modified after being applied "
                        f"(recorded sha256={prev_digest}, current sha256={digest})."
                    )
                continue

            sql_text = raw_bytes.decode("utf-8")
            self._conn.executescript(sql_text)
            self._conn.execute(
                "INSERT INTO schema_migrations (name, sha256, applied_at) VALUES (?, ?, ?)",
                (path.name, digest, utc_now_iso()),
            )
            self._conn.commit()
            log(f"Applied migration {path.name}")

    def health(self, board_title: str) -> dict[str, Any]:
        with self._lock:
            item_count = int(self._conn.execute("SELECT COUNT(*) FROM items").fetchone()[0])
            mig_count = int(self._conn.execute("SELECT COUNT(*) FROM schema_migrations").fetchone()[0])
        return {
            "ok": True,
            "board": board_title,
            "db": "sqlite",
            "items": item_count,
            "migrations": mig_count,
        }

    def list_items(self) -> list[dict[str, Any]]:
        with self._lock:
            rows = self._conn.execute(
                """
                SELECT id, title, note, category, author, votes, created_at
                FROM items
                ORDER BY votes DESC, id DESC
                """
            ).fetchall()
        return [row_to_item(r) for r in rows]

    def create_item(self, item: dict[str, str]) -> dict[str, Any]:
        created_at = utc_now_iso()
        with self._lock:
            cur = self._conn.execute(
                """
                INSERT INTO items (title, note, category, author, votes, created_at)
                VALUES (?, ?, ?, ?, 0, ?)
                """,
                (item["title"], item["note"], item["category"], item["author"], created_at),
            )
            self._conn.commit()
            item_id = int(cur.lastrowid)
            row = self._conn.execute(
                "SELECT id, title, note, category, author, votes, created_at FROM items WHERE id = ?",
                (item_id,),
            ).fetchone()
        return row_to_item(row)

    def vote_item(self, item_id: int) -> dict[str, Any] | None:
        with self._lock:
            cur = self._conn.execute("UPDATE items SET votes = votes + 1 WHERE id = ?", (item_id,))
            if cur.rowcount == 0:
                self._conn.rollback()
                return None
            self._conn.commit()
            row = self._conn.execute(
                "SELECT id, title, note, category, author, votes, created_at FROM items WHERE id = ?",
                (item_id,),
            ).fetchone()
        return row_to_item(row) if row is not None else None

    def delete_item(self, item_id: int) -> bool:
        with self._lock:
            cur = self._conn.execute("DELETE FROM items WHERE id = ?", (item_id,))
            self._conn.commit()
            return cur.rowcount > 0

    def close(self) -> None:
        with self._lock:
            self._conn.close()


class FieldBoardServer(ThreadingHTTPServer):
    allow_reuse_address = True
    daemon_threads = True

    def __init__(
        self,
        server_address: tuple[str, int],
        store: FieldBoardStore,
        board_title: str,
        frontend_dir: Path | None = None,
    ) -> None:
        self.store = store
        self.board_title = board_title
        self.frontend_dir = frontend_dir.resolve() if frontend_dir else None
        super().__init__(server_address, FieldBoardHandler)


class FieldBoardHandler(BaseHTTPRequestHandler):
    server: FieldBoardServer

    def log_message(self, format: str, *args: Any) -> None:  # noqa: A002
        log(f"{self.client_address[0]} {format % args}")

    def _send_json(
        self,
        status: int,
        payload: dict[str, Any],
        extra_headers: dict[str, str] | None = None,
    ) -> None:
        body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        if extra_headers:
            for k, v in extra_headers.items():
                self.send_header(k, v)
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def _send_error_json(
        self,
        status: int,
        message: str,
        extra_headers: dict[str, str] | None = None,
    ) -> None:
        self._send_json(status, {"error": message}, extra_headers=extra_headers)

    def _read_json_body(self) -> Any:
        raw_len = self.headers.get("Content-Length")
        if raw_len is None:
            raise _HTTPError(HTTPStatus.BAD_REQUEST, "Missing Content-Length header.")
        try:
            content_len = int(raw_len.strip())
        except ValueError:
            raise _HTTPError(HTTPStatus.BAD_REQUEST, "Invalid Content-Length header.")
        if content_len < 0:
            raise _HTTPError(HTTPStatus.BAD_REQUEST, "Invalid Content-Length header.")
        if content_len > MAX_BODY_BYTES:
            raise _HTTPError(
                HTTPStatus.REQUEST_ENTITY_TOO_LARGE,
                f"Request body exceeds {MAX_BODY_BYTES // 1024} KiB limit.",
            )
        raw = self.rfile.read(content_len)
        if not raw.strip():
            raise _HTTPError(HTTPStatus.BAD_REQUEST, "Request body is empty.")
        try:
            return json.loads(raw.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError):
            raise _HTTPError(HTTPStatus.BAD_REQUEST, "Request body must be valid JSON.")

    def _serve_static(self, req_path: str) -> None:
        frontend_dir = self.server.frontend_dir
        if frontend_dir is None or not frontend_dir.is_dir():
            self._send_error_json(HTTPStatus.NOT_FOUND, "Not found.")
            return

        rel = unquote(req_path).lstrip("/")
        if not rel:
            rel = "index.html"
        if "\x00" in rel:
            self._send_error_json(HTTPStatus.NOT_FOUND, "Not found.")
            return

        target = (frontend_dir / rel).resolve()
        if not target.is_relative_to(frontend_dir) or not target.is_file():
            self._send_error_json(HTTPStatus.NOT_FOUND, "Not found.")
            return

        data = target.read_bytes()
        mime = STATIC_MIME_TYPES.get(target.suffix.lower()) or mimetypes.guess_type(target.name)[0] or "application/octet-stream"
        self.send_response(HTTPStatus.OK)
        self.send_header("Content-Type", mime)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", "no-cache")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(data)

    def _route_request(self) -> None:
        path = urlsplit(self.path).path
        method = self.command

        try:
            if path == "/api/health":
                if method not in ("GET", "HEAD"):
                    self._send_error_json(HTTPStatus.METHOD_NOT_ALLOWED, "Method not allowed.", {"Allow": "GET, HEAD"})
                    return
                self._send_json(HTTPStatus.OK, self.server.store.health(self.server.board_title))
                return

            if path == "/api/items":
                if method in ("GET", "HEAD"):
                    items = self.server.store.list_items()
                    self._send_json(
                        HTTPStatus.OK,
                        {
                            "board": self.server.board_title,
                            "items": items,
                            "updatedAt": utc_now_iso(),
                        },
                    )
                    return
                if method == "POST":
                    payload = self._read_json_body()
                    cleaned = validate_new_item(payload)
                    created = self.server.store.create_item(cleaned)
                    self._send_json(HTTPStatus.CREATED, created)
                    return
                self._send_error_json(HTTPStatus.METHOD_NOT_ALLOWED, "Method not allowed.", {"Allow": "GET, HEAD, POST"})
                return

            vote_match = VOTE_ROUTE_RE.match(path)
            if vote_match:
                if method != "POST":
                    self._send_error_json(HTTPStatus.METHOD_NOT_ALLOWED, "Method not allowed.", {"Allow": "POST"})
                    return
                item_id = int(vote_match.group(1))
                updated = self.server.store.vote_item(item_id)
                if updated is None:
                    self._send_error_json(HTTPStatus.NOT_FOUND, f"Item {item_id} not found.")
                    return
                self._send_json(HTTPStatus.OK, updated)
                return

            item_match = ITEM_ROUTE_RE.match(path)
            if item_match:
                if method != "DELETE":
                    self._send_error_json(HTTPStatus.METHOD_NOT_ALLOWED, "Method not allowed.", {"Allow": "DELETE"})
                    return
                item_id = int(item_match.group(1))
                deleted = self.server.store.delete_item(item_id)
                if not deleted:
                    self._send_error_json(HTTPStatus.NOT_FOUND, f"Item {item_id} not found.")
                    return
                self._send_json(HTTPStatus.OK, {"deleted": item_id})
                return

            if path.startswith("/api/"):
                self._send_error_json(HTTPStatus.NOT_FOUND, "API route not found.")
                return

            if method not in ("GET", "HEAD"):
                self._send_error_json(HTTPStatus.METHOD_NOT_ALLOWED, "Method not allowed.", {"Allow": "GET, HEAD"})
                return
            self._serve_static(path)
        except _HTTPError as err:
            self._send_error_json(err.status, err.message)
        except ValueError as err:
            self._send_error_json(HTTPStatus.BAD_REQUEST, str(err))
        except Exception as err:  # pragma: no cover - defensive fallback
            log(f"Unhandled error: {err!r}")
            self._send_error_json(HTTPStatus.INTERNAL_SERVER_ERROR, "Internal server error.")

    do_GET = _route_request
    do_HEAD = _route_request
    do_POST = _route_request
    do_PUT = _route_request
    do_PATCH = _route_request
    do_DELETE = _route_request


class _HTTPError(Exception):
    def __init__(self, status: int, message: str) -> None:
        super().__init__(message)
        self.status = int(status)
        self.message = message


def create_server(
    host: str,
    port: int,
    db_path: Path,
    migrations_dir: Path,
    board_title: str = "FieldBoard",
    frontend_dir: Path | None = DEFAULT_FRONTEND_DIR,
) -> FieldBoardServer:
    store = FieldBoardStore(db_path=db_path, migrations_dir=migrations_dir)
    try:
        return FieldBoardServer(
            (host, port),
            store=store,
            board_title=normalize_board_title(board_title),
            frontend_dir=frontend_dir,
        )
    except Exception:
        store.close()
        raise


def main() -> int:
    host = (os.environ.get("HOST") or "127.0.0.1").strip()
    raw_port = (os.environ.get("PORT") or "8081").strip()
    try:
        port = int(raw_port)
        if not (0 <= port <= 65535):
            raise ValueError
    except ValueError:
        log(f"Invalid PORT value: {raw_port!r}")
        return 2

    db_env = os.environ.get("DATABASE_PATH")
    db_path = Path(db_env) if db_env else DEFAULT_DB_PATH
    mig_env = os.environ.get("MIGRATIONS_DIR")
    migrations_dir = Path(mig_env) if mig_env else DEFAULT_MIGRATIONS_DIR
    board_title = normalize_board_title(os.environ.get("BOARD_TITLE"))

    try:
        server = create_server(
            host=host,
            port=port,
            db_path=db_path,
            migrations_dir=migrations_dir,
            board_title=board_title,
            frontend_dir=DEFAULT_FRONTEND_DIR,
        )
    except Exception as err:
        log(f"Startup failed: {err}")
        return 1

    stop_event = threading.Event()

    def _handle_signal(signum: int, _frame: Any) -> None:
        log(f"Received signal {signum}, shutting down...")
        stop_event.set()

    for sig in (signal.SIGINT, signal.SIGTERM):
        try:
            signal.signal(sig, _handle_signal)
        except (ValueError, OSError):
            pass

    serve_thread = threading.Thread(target=server.serve_forever, kwargs={"poll_interval": 0.2}, daemon=True)
    serve_thread.start()

    bound_host, bound_port = server.server_address[:2]
    log(f"{board_title} listening on http://{bound_host}:{bound_port} (db: {db_path})")

    try:
        while not stop_event.is_set():
            stop_event.wait(0.25)
    except KeyboardInterrupt:
        pass
    finally:
        server.shutdown()
        serve_thread.join(timeout=5.0)
        server.server_close()
        server.store.close()
        log("Stopped cleanly.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
