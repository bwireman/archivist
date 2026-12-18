import json
import unittest
from pathlib import Path

from launch import launch_payload, project_source, token_fields

ROOT = Path(__file__).resolve().parent
DATA = ROOT / "testdata"


class TokenTests(unittest.TestCase):
    def test_missing_usage_is_unavailable(self) -> None:
        result = json.loads((DATA / "run-result-no-usage.json").read_text())
        report = token_fields(result)
        self.assertEqual(report["tokens"], "unavailable")
        self.assertEqual(report["keys"], list(result))

    def test_usage_token_counts_are_copied(self) -> None:
        result = json.loads((DATA / "run-result-with-usage.json").read_text())
        report = token_fields(result)
        self.assertEqual(report["tokens"]["usage.input_tokens"], 12)
        self.assertEqual(report["tokens"]["usage.output_tokens"], 34)

    def test_project_source_rejects_all(self) -> None:
        self.assertIsNone(project_source(["all", "user", "team"]))
        self.assertEqual(project_source(["all", "project"]), "project")
        payload = launch_payload(Path("/tmp/work"), "project")
        self.assertEqual(payload["mcp"], [])
        self.assertEqual(payload["setting_source"], "project")
        self.assertEqual(payload["runtime"], "local")


if __name__ == "__main__":
    unittest.main()
