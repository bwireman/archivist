#!/usr/bin/env python3
"""Score one prepared arm. Does not start an agent."""

import json
import os
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent
HIDDEN = ROOT / "hidden" / "test_due.py"
RUBRIC = ROOT / "judge.md"


def main() -> None:
    if len(sys.argv) != 2:
        sys.exit("usage: score.py <arm-dir>")
    arm = Path(sys.argv[1]).resolve()
    work = arm / "work"
    trace = arm / "trace"
    if not work.is_dir():
        sys.exit(f"harness: missing {work}")
    trace.mkdir(parents=True, exist_ok=True)
    fixture = run_suite(
        [sys.executable, "-m", "unittest", "discover", "-s", "tests"],
        cwd=work,
        env=suite_env(),
    )
    hidden_env = suite_env()
    hidden_env["PYTHONPATH"] = str(work)
    hidden = run_suite(
        [sys.executable, "-m", "unittest", "test_due"],
        cwd=HIDDEN.parent,
        env=hidden_env,
    )
    combined = fixture["output"] + hidden["output"]
    report = {"fixture": fixture, "hidden": hidden, "output": combined}
    (trace / "tests.json").write_text(json.dumps(report, indent=2) + "\n")
    patch = work_patch(work)
    (trace / "patch.diff").write_text(patch)
    prompt = RUBRIC.read_text()
    if not prompt.endswith("\n"):
        prompt += "\n"
    (trace / "judge-prompt.md").write_text(prompt + "\n## Patch\n\n" + patch)


def suite_env() -> dict:
    env = os.environ.copy()
    env["PYTHONDONTWRITEBYTECODE"] = "1"
    return env


def run_suite(args: list[str], cwd: Path, env: dict | None) -> dict:
    proc = subprocess.run(args, cwd=cwd, env=env, text=True, capture_output=True)
    output = proc.stdout + proc.stderr
    return {"status": "pass" if proc.returncode == 0 else "fail", "output": output}


def work_patch(work: Path) -> str:
    diff = subprocess.run(
        ["git", "-C", str(work), "diff"],
        text=True,
        capture_output=True,
        check=True,
    )
    parts = [diff.stdout]
    others = subprocess.run(
        ["git", "-C", str(work), "ls-files", "--others", "--exclude-standard"],
        text=True,
        capture_output=True,
        check=True,
    )
    for rel in others.stdout.splitlines():
        extra = subprocess.run(
            ["git", "-C", str(work), "diff", "--no-index", "--", "/dev/null", rel],
            text=True,
            capture_output=True,
        )
        parts.append(extra.stdout)
    return "".join(parts)


if __name__ == "__main__":
    main()
