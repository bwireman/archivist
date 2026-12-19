import json
import sqlite3
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import urlparse


def connect(db_path: str) -> sqlite3.Connection:
    conn = sqlite3.connect(db_path)
    conn.execute(
        """
        CREATE TABLE IF NOT EXISTS todos (
            id INTEGER PRIMARY KEY,
            title TEXT NOT NULL,
            completed INTEGER NOT NULL DEFAULT 0
        )
        """
    )
    conn.commit()
    return conn


def serve(port: int, db_path: str) -> None:
    conn = connect(db_path)
    handler = handler_for(conn)
    server = HTTPServer(("127.0.0.1", port), handler)
    bound = server.server_address[1]
    sys.stdout.write(f"port={bound}\n")
    sys.stdout.flush()
    try:
        server.serve_forever()
    finally:
        conn.close()


def handler_for(conn: sqlite3.Connection):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, fmt: str, *args) -> None:
            return

        def do_GET(self) -> None:
            path, todo_id = route(self.path)
            if path == "list":
                rows = conn.execute(
                    "SELECT id, title, completed FROM todos ORDER BY id"
                ).fetchall()
                self._json(200, [todo_json(row) for row in rows])
                return
            if path == "item":
                row = find(conn, todo_id)
                if row is None:
                    self._json(404, {"error": "not found"})
                    return
                self._json(200, todo_json(row))
                return
            self._json(404, {"error": "not found"})

        def do_POST(self) -> None:
            path, _ = route(self.path)
            if path != "list":
                self._json(404, {"error": "not found"})
                return
            payload, err = self._read_json()
            if err is not None or not isinstance(payload, dict):
                self._json(400, {"error": "bad request"})
                return
            if set(payload) != {"title"} or not isinstance(payload["title"], str) or payload["title"] == "":
                self._json(400, {"error": "bad request"})
                return
            cur = conn.execute(
                "INSERT INTO todos (title) VALUES (?)",
                (payload["title"],),
            )
            conn.commit()
            row = find(conn, cur.lastrowid)
            self._json(201, todo_json(row))

        def do_PATCH(self) -> None:
            path, todo_id = route(self.path)
            if path != "item":
                self._json(404, {"error": "not found"})
                return
            row = find(conn, todo_id)
            if row is None:
                self._json(404, {"error": "not found"})
                return
            payload, err = self._read_json()
            if err is not None or not isinstance(payload, dict):
                self._json(400, {"error": "bad request"})
                return
            if not set(payload) <= {"title", "completed"}:
                self._json(400, {"error": "bad request"})
                return
            title = row[1]
            completed = row[2]
            if "title" in payload:
                if not isinstance(payload["title"], str) or payload["title"] == "":
                    self._json(400, {"error": "bad request"})
                    return
                title = payload["title"]
            if "completed" in payload:
                if not isinstance(payload["completed"], bool):
                    self._json(400, {"error": "bad request"})
                    return
                completed = 1 if payload["completed"] else 0
            conn.execute(
                "UPDATE todos SET title = ?, completed = ? WHERE id = ?",
                (title, completed, todo_id),
            )
            conn.commit()
            self._json(200, todo_json(find(conn, todo_id)))

        def do_DELETE(self) -> None:
            path, todo_id = route(self.path)
            if path != "item":
                self._json(404, {"error": "not found"})
                return
            if find(conn, todo_id) is None:
                self._json(404, {"error": "not found"})
                return
            conn.execute("DELETE FROM todos WHERE id = ?", (todo_id,))
            conn.commit()
            self._empty(204)

        def _read_json(self):
            length = int(self.headers.get("Content-Length", "0") or "0")
            raw = self.rfile.read(length) if length else b""
            if not raw:
                return None, "empty"
            try:
                return json.loads(raw), None
            except json.JSONDecodeError:
                return None, "bad"

        def _json(self, status: int, payload) -> None:
            data = json.dumps(payload).encode()
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def _empty(self, status: int) -> None:
            self.send_response(status)
            self.send_header("Content-Length", "0")
            self.end_headers()

    return Handler


def route(raw_path: str):
    parsed = urlparse(raw_path)
    parts = [part for part in parsed.path.split("/") if part]
    if parts == ["todos"]:
        return "list", None
    if len(parts) == 2 and parts[0] == "todos" and parts[1].isdigit():
        return "item", int(parts[1])
    return "missing", None


def find(conn: sqlite3.Connection, todo_id: int):
    return conn.execute(
        "SELECT id, title, completed FROM todos WHERE id = ?",
        (todo_id,),
    ).fetchone()


def todo_json(row) -> dict:
    return {"id": row[0], "title": row[1], "completed": bool(row[2])}
