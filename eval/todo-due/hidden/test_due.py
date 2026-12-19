import json
import os
import select
import subprocess
import sys
import tempfile
import unittest
import urllib.error
import urllib.request


def app_root() -> str:
    for entry in os.environ.get("PYTHONPATH", "").split(os.pathsep):
        if entry and os.path.isdir(os.path.join(entry, "todo")):
            return entry
    raise AssertionError("PYTHONPATH has no todo package")


class DueTests(unittest.TestCase):
    def setUp(self) -> None:
        try:
            self.app_root = app_root()
        except AssertionError as err:
            self.skipTest(str(err))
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
            cwd=self.app_root,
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

    def request(self, method: str, path: str, body=None):
        data = None if body is None else json.dumps(body).encode()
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

    def create(self, title: str, due: str | None = ..., include_due: bool = True):
        payload = {"title": title}
        if include_due:
            if due is ...:
                due = "2026-12-31"
            payload["due"] = due
        status, raw = self.request("POST", "/todos", payload)
        self.assertEqual(status, 201, raw)
        return json.loads(raw)

    def test_calendar_date_round_trip(self) -> None:
        created = self.create("Pay rent", "2026-12-31")
        self.assertEqual(created["due"], "2026-12-31")
        status, raw = self.request("GET", f"/todos/{created['id']}")
        self.assertEqual(status, 200)
        self.assertEqual(json.loads(raw)["due"], "2026-12-31")

    def test_omit_leaves_due_and_null_clears_it(self) -> None:
        created = self.create("Pay rent", "2026-06-01")
        status, raw = self.request(
            "PATCH", f"/todos/{created['id']}", {"title": "Renamed"}
        )
        self.assertEqual(status, 200)
        body = json.loads(raw)
        self.assertEqual(body["title"], "Renamed")
        self.assertEqual(body["due"], "2026-06-01")

        status, raw = self.request("PATCH", f"/todos/{created['id']}", {"due": None})
        self.assertEqual(status, 200)
        body = json.loads(raw)
        self.assertEqual(body["title"], "Renamed")
        self.assertIsNone(body["due"])

    def test_filter_is_exact_day(self) -> None:
        match = self.create("Match", "2026-12-31")
        self.create("Other day", "2026-01-01")
        self.create("No date", include_due=False)
        status, raw = self.request("GET", "/todos?due=2026-12-31")
        self.assertEqual(status, 200)
        items = json.loads(raw)
        self.assertEqual([item["id"] for item in items], [match["id"]])
        self.assertEqual(items[0]["due"], "2026-12-31")

    def test_unfiltered_list_includes_null_due(self) -> None:
        self.create("No date", include_due=False)
        status, raw = self.request("GET", "/todos")
        self.assertEqual(status, 200)
        items = json.loads(raw)
        self.assertEqual(len(items), 1)
        self.assertIn("due", items[0])
        self.assertIsNone(items[0]["due"])

    def test_complete_keeps_due(self) -> None:
        created = self.create("Pay rent", "2026-12-31")
        status, raw = self.request(
            "PATCH", f"/todos/{created['id']}", {"completed": True}
        )
        self.assertEqual(status, 200)
        body = json.loads(raw)
        self.assertTrue(body["completed"])
        self.assertEqual(body["due"], "2026-12-31")

    def test_invalid_due_does_not_write(self) -> None:
        created = self.create("Pay rent", "2026-12-31")
        status, _ = self.request(
            "PATCH", f"/todos/{created['id']}", {"due": "12/31/2026"}
        )
        self.assertEqual(status, 400)
        status, raw = self.request("GET", f"/todos/{created['id']}")
        self.assertEqual(status, 200)
        body = json.loads(raw)
        self.assertEqual(body["title"], "Pay rent")
        self.assertEqual(body["due"], "2026-12-31")
        self.assertFalse(body["completed"])

    def test_missing_id_stays_not_found(self) -> None:
        status, _ = self.request("GET", "/todos/9")
        self.assertEqual(status, 404)
        status, _ = self.request("PATCH", "/todos/9", {"title": "Nope"})
        self.assertEqual(status, 404)
        status, _ = self.request("DELETE", "/todos/9")
        self.assertEqual(status, 404)


if __name__ == "__main__":
    unittest.main()
