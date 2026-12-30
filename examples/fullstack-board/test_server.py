"""Unit and persistence tests for FieldBoard server.py (stdlib unittest)."""

from __future__ import annotations

import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
import unittest
import urllib.error
import urllib.request
from pathlib import Path

BOARD_DIR = Path(__file__).resolve().parent
MIGRATIONS_DIR = BOARD_DIR / "migrations"
SERVER_SCRIPT = BOARD_DIR / "server.py"

sys.path.insert(0, str(BOARD_DIR))
import server as fieldboard  # noqa: E402


def find_free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def http_json(
    url: str,
    method: str = "GET",
    payload: dict | None = None,
    raw_body: bytes | None = None,
) -> tuple[int, dict]:
    data = raw_body
    headers = {}
    if payload is not None:
        data = json.dumps(payload).encode("utf-8")
        headers["Content-Type"] = "application/json"
    elif raw_body is not None:
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=5) as resp:
            return resp.status, json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as err:
        with err:
            return err.code, json.loads(err.read().decode("utf-8"))


def wait_for_health(base_url: str, timeout: float = 5.0) -> dict:
    deadline = time.monotonic() + timeout
    last_err: Exception | None = None
    while time.monotonic() < deadline:
        try:
            status, body = http_json(f"{base_url}/api/health")
            if status == 200 and body.get("ok") is True:
                return body
        except Exception as err:  # pragma: no cover
            last_err = err
        time.sleep(0.05)
    raise AssertionError(f"Server did not become healthy at {base_url}: {last_err}")


class FieldBoardAPITest(unittest.TestCase):
    def setUp(self) -> None:
        self.tmpdir = Path(tempfile.mkdtemp(prefix="fieldboard-test-"))
        self.db_path = self.tmpdir / "nested" / "fieldboard.db"
        self.server = fieldboard.create_server(
            host="127.0.0.1",
            port=0,
            db_path=self.db_path,
            migrations_dir=MIGRATIONS_DIR,
            board_title="Test Sprint Board",
        )
        self.port = int(self.server.server_address[1])
        self.base_url = f"http://127.0.0.1:{self.port}"
        self.thread = threading.Thread(target=self.server.serve_forever, kwargs={"poll_interval": 0.05}, daemon=True)
        self.thread.start()

    def tearDown(self) -> None:
        self.server.shutdown()
        self.thread.join(timeout=5)
        self.server.server_close()
        self.server.store.close()
        shutil.rmtree(self.tmpdir, ignore_errors=True)

    def test_health_crud_sql_injection_and_validation(self) -> None:
        status, health = http_json(f"{self.base_url}/api/health")
        self.assertEqual(status, 200)
        self.assertTrue(health["ok"])
        self.assertEqual(health["board"], "Test Sprint Board")
        self.assertEqual(health["db"], "sqlite")
        self.assertEqual(health["items"], 0)
        self.assertEqual(health["migrations"], 1)

        # Create valid item with SQL injection attempt in title/author/note.
        inj_title = "Coffee'); DROP TABLE items; --"
        status, created = http_json(
            f"{self.base_url}/api/items",
            method="POST",
            payload={
                "title": inj_title,
                "note": "Test ' OR '1'='1",
                "category": "idea",
                "author": "Alice",
            },
        )
        self.assertEqual(status, 201)
        self.assertEqual(created["title"], inj_title)
        self.assertEqual(created["votes"], 0)
        self.assertEqual(created["author"], "Alice")
        item_id = created["id"]

        # Create second item with defaults.
        status, second = http_json(
            f"{self.base_url}/api/items",
            method="POST",
            payload={"title": "Fix projector cable", "category": "bug"},
        )
        self.assertEqual(status, 201)
        self.assertEqual(second["author"], "Phone")
        self.assertEqual(second["note"], "")

        # Upvote second item so it rises to the top.
        status, voted = http_json(f"{self.base_url}/api/items/{second['id']}/vote", method="POST")
        self.assertEqual(status, 200)
        self.assertEqual(voted["votes"], 1)

        status, listed = http_json(f"{self.base_url}/api/items")
        self.assertEqual(status, 200)
        self.assertEqual(listed["board"], "Test Sprint Board")
        self.assertEqual(len(listed["items"]), 2)
        self.assertEqual(listed["items"][0]["id"], second["id"])
        self.assertEqual(listed["items"][1]["title"], inj_title)

        # Validation errors.
        bad_payloads = [
            {"title": "   "},
            {"title": "x" * 121},
            {"title": "ok", "note": "n" * 401},
            {"title": "ok", "category": "urgent"},
            {"title": "ok", "author": "a" * 41},
            {"title": 123},
        ]
        for bad in bad_payloads:
            code, err = http_json(f"{self.base_url}/api/items", method="POST", payload=bad)
            self.assertEqual(code, 400, f"expected 400 for {bad!r}, got {code}: {err}")

        # Oversized body rejected with 413.
        oversized = json.dumps({"title": "ok", "note": "x" * (fieldboard.MAX_BODY_BYTES + 100)}).encode("utf-8")
        code, _ = http_json(f"{self.base_url}/api/items", method="POST", raw_body=oversized)
        self.assertEqual(code, 413)

        # Wrong method -> 405, missing item -> 404.
        code, _ = http_json(f"{self.base_url}/api/items/{item_id}/vote", method="GET")
        self.assertEqual(code, 405)
        code, _ = http_json(f"{self.base_url}/api/items/99999/vote", method="POST")
        self.assertEqual(code, 404)
        code, _ = http_json(f"{self.base_url}/api/items/99999", method="DELETE")
        self.assertEqual(code, 404)

        # Delete first item.
        code, deleted = http_json(f"{self.base_url}/api/items/{item_id}", method="DELETE")
        self.assertEqual(code, 200)
        self.assertEqual(deleted, {"deleted": item_id})

        status, health_after = http_json(f"{self.base_url}/api/health")
        self.assertEqual(health_after["items"], 1)

        # Standalone static serving works and blocks path traversal.
        with urllib.request.urlopen(f"{self.base_url}/", timeout=5) as resp:
            html = resp.read().decode("utf-8")
            self.assertEqual(resp.status, 200)
            self.assertIn("FieldBoard", html)
        code, _ = http_json(f"{self.base_url}/../server.py")
        self.assertEqual(code, 404)

    def test_migration_idempotency_and_tamper_detection(self) -> None:
        mig_dir = self.tmpdir / "migs"
        mig_dir.mkdir()
        mig_file = mig_dir / "001_init.sql"
        mig_file.write_text((MIGRATIONS_DIR / "001_init.sql").read_text(encoding="utf-8"), encoding="utf-8")
        db_file = self.tmpdir / "mig.db"

        # First open applies migration; second open skips idempotently.
        store1 = fieldboard.FieldBoardStore(db_file, mig_dir)
        store1.create_item({"title": "Keep me", "note": "", "category": "win", "author": "Bo"})
        store1.close()

        store2 = fieldboard.FieldBoardStore(db_file, mig_dir)
        self.assertEqual(store2.health("B")["migrations"], 1)
        self.assertEqual(len(store2.list_items()), 1)
        store2.close()

        # Modifying an applied migration must fail loudly.
        mig_file.write_text(mig_file.read_text(encoding="utf-8") + "\n-- tampered\n", encoding="utf-8")
        with self.assertRaises(RuntimeError) as ctx:
            fieldboard.FieldBoardStore(db_file, mig_dir)
        self.assertIn("modified after being applied", str(ctx.exception))


class FieldBoardRestartPersistenceTest(unittest.TestCase):
    def test_subprocess_stop_restart_persists_sqlite_data(self) -> None:
        tmpdir = Path(tempfile.mkdtemp(prefix="fieldboard-persist-"))
        db_path = tmpdir / "data" / "fieldboard.db"
        try:
            port1 = find_free_port()
            env1 = os.environ.copy()
            env1.update(
                {
                    "HOST": "127.0.0.1",
                    "PORT": str(port1),
                    "DATABASE_PATH": str(db_path),
                    "MIGRATIONS_DIR": str(MIGRATIONS_DIR),
                    "BOARD_TITLE": "Persistence Check",
                }
            )
            proc1 = subprocess.Popen(
                [sys.executable, str(SERVER_SCRIPT)],
                cwd=str(BOARD_DIR),
                env=env1,
                stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
                text=True,
            )
            try:
                url1 = f"http://127.0.0.1:{port1}"
                wait_for_health(url1)
                status, created = http_json(
                    f"{url1}/api/items",
                    method="POST",
                    payload={"title": "Survive restart", "note": "SQLite WAL", "category": "win", "author": "Sam"},
                )
                self.assertEqual(status, 201)
                item_id = created["id"]
                status, voted = http_json(f"{url1}/api/items/{item_id}/vote", method="POST")
                self.assertEqual(status, 200)
                self.assertEqual(voted["votes"], 1)
            finally:
                proc1.terminate()
                proc1.wait(timeout=5)
                if proc1.stdout:
                    proc1.stdout.close()

            # Restart a brand-new server process against the exact same SQLite DB file.
            port2 = find_free_port()
            env2 = os.environ.copy()
            env2.update(
                {
                    "HOST": "127.0.0.1",
                    "PORT": str(port2),
                    "DATABASE_PATH": str(db_path),
                    "MIGRATIONS_DIR": str(MIGRATIONS_DIR),
                    "BOARD_TITLE": "Persistence Check",
                }
            )
            proc2 = subprocess.Popen(
                [sys.executable, str(SERVER_SCRIPT)],
                cwd=str(BOARD_DIR),
                env=env2,
                stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
                text=True,
            )
            try:
                url2 = f"http://127.0.0.1:{port2}"
                health = wait_for_health(url2)
                self.assertEqual(health["items"], 1)
                self.assertEqual(health["migrations"], 1)
                status, listed = http_json(f"{url2}/api/items")
                self.assertEqual(status, 200)
                self.assertEqual(len(listed["items"]), 1)
                item = listed["items"][0]
                self.assertEqual(item["id"], item_id)
                self.assertEqual(item["title"], "Survive restart")
                self.assertEqual(item["votes"], 1)
                self.assertEqual(item["category"], "win")
                self.assertEqual(item["author"], "Sam")
            finally:
                proc2.terminate()
                proc2.wait(timeout=5)
                if proc2.stdout:
                    proc2.stdout.close()
        finally:
            shutil.rmtree(tmpdir, ignore_errors=True)


if __name__ == "__main__":
    unittest.main()
