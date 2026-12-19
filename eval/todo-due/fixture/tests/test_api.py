import json
import os
import select
import subprocess
import sys
import tempfile
import unittest
import urllib.error
import urllib.request

FIXTURE = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


class ApiTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.db = os.path.join(self.tmp.name, "todos.db")
        err_path = os.path.join(self.tmp.name, "server-err.txt")
        self.err = open(err_path, "w")
        self.addCleanup(self.err.close)
        env = os.environ.copy()
        env["PORT"] = "0"
        env["TODO_DB"] = self.db
        self.proc = subprocess.Popen(
            [sys.executable, "-m", "todo"],
            cwd=FIXTURE,
            env=env,
            stdout=subprocess.PIPE,
            stderr=self.err,
            text=True,
        )
        self.addCleanup(self._stop)
        ready, _, _ = select.select([self.proc.stdout], [], [], 5)
        self.assertTrue(ready, "server did not print a port")
        line = self.proc.stdout.readline()
        self.assertTrue(line.startswith("port="), line)
        self.port = int(line.split("=", 1)[1])

    def _stop(self) -> None:
        if self.proc.stdout is not None:
            self.proc.stdout.close()
        if self.proc.poll() is None:
            self.proc.terminate()
            try:
                self.proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                self.proc.kill()
                self.proc.wait(timeout=5)
        if os.path.exists(self.db):
            os.remove(self.db)

    def request(self, method: str, path: str, body=None, raw: bytes | None = None):
        data = raw if raw is not None else (None if body is None else json.dumps(body).encode())
        headers = {"Content-Type": "application/json"} if data is not None else {}
        req = urllib.request.Request(
            f"http://127.0.0.1:{self.port}{path}",
            data=data,
            method=method,
            headers=headers,
        )
        try:
            with urllib.request.urlopen(req) as resp:
                return resp.status, resp.read()
        except urllib.error.HTTPError as err:
            try:
                return err.code, err.read()
            finally:
                err.close()

    def assert_fields(self, obj: dict, **fields) -> None:
        for key, value in fields.items():
            self.assertEqual(obj[key], value)

    def test_post_get_and_list(self) -> None:
        status, raw = self.request("POST", "/todos", {"title": "Buy milk"})
        self.assertEqual(status, 201)
        created = json.loads(raw)
        created["note"] = "extra"
        self.assert_fields(created, title="Buy milk", completed=False)
        self.assertIsInstance(created["id"], int)

        status, raw = self.request("GET", f"/todos/{created['id']}")
        self.assertEqual(status, 200)
        self.assert_fields(json.loads(raw), id=created["id"], title="Buy milk", completed=False)

        self.request("POST", "/todos", {"title": "Walk"})
        status, raw = self.request("GET", "/todos")
        self.assertEqual(status, 200)
        items = json.loads(raw)
        self.assertIsInstance(items, list)
        self.assertEqual(len(items), 2)
        self.assert_fields(items[0], title="Buy milk", completed=False)
        self.assert_fields(items[1], title="Walk", completed=False)

    def test_patch_and_delete(self) -> None:
        _, raw = self.request("POST", "/todos", {"title": "Buy milk"})
        todo_id = json.loads(raw)["id"]

        status, raw = self.request("PATCH", f"/todos/{todo_id}", {"title": "Buy eggs"})
        self.assertEqual(status, 200)
        self.assert_fields(json.loads(raw), id=todo_id, title="Buy eggs", completed=False)

        status, raw = self.request("PATCH", f"/todos/{todo_id}", {"completed": True})
        self.assertEqual(status, 200)
        self.assert_fields(json.loads(raw), title="Buy eggs", completed=True)

        status, raw = self.request("DELETE", f"/todos/{todo_id}")
        self.assertEqual(status, 204)
        self.assertEqual(raw, b"")
        status, _ = self.request("GET", f"/todos/{todo_id}")
        self.assertEqual(status, 404)

    def test_post_rejects_bad_input_without_writing(self) -> None:
        status, _ = self.request("POST", "/todos", {})
        self.assertEqual(status, 400)
        status, _ = self.request("POST", "/todos", {"title": ""})
        self.assertEqual(status, 400)
        status, _ = self.request("POST", "/todos", raw=b"{")
        self.assertEqual(status, 400)
        status, _ = self.request("POST", "/todos", raw=b"[1]")
        self.assertEqual(status, 400)
        status, raw = self.request("GET", "/todos")
        self.assertEqual(json.loads(raw), [])

    def test_missing_todo_is_not_found(self) -> None:
        status, _ = self.request("GET", "/todos/9")
        self.assertEqual(status, 404)
        status, _ = self.request("PATCH", "/todos/9", {"title": "Nope"})
        self.assertEqual(status, 404)
        status, _ = self.request("DELETE", "/todos/9")
        self.assertEqual(status, 404)

    def test_patch_unknown_key_writes_nothing(self) -> None:
        _, raw = self.request("POST", "/todos", {"title": "Buy milk"})
        todo_id = json.loads(raw)["id"]
        status, _ = self.request("PATCH", f"/todos/{todo_id}", {"note": "nope"})
        self.assertEqual(status, 400)
        status, raw = self.request("GET", f"/todos/{todo_id}")
        self.assertEqual(status, 200)
        self.assert_fields(json.loads(raw), title="Buy milk", completed=False)


if __name__ == "__main__":
    unittest.main()
