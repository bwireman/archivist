#!/usr/bin/env python3
"""Prepare isolated none, empty, and preseed arms under /tmp/archivist-eval."""

import hashlib
import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent
FIXTURE = ROOT / "fixture"
SEED = ROOT / "seed"
PROMPT = ROOT / "prompt.md"
WRAPPER = ROOT / "bin" / "archivist-wrap"
ARMS = ("none", "empty", "preseed")


def main() -> None:
    if len(sys.argv) != 2:
        sys.exit("usage: prepare.py <id>")
    run_id = sys.argv[1]
    if not run_id or run_id in {".", ".."} or "/" in run_id or run_id != Path(run_id).name:
        sys.exit("harness: id must be a single path segment")
    dest = Path("/tmp/archivist-eval") / run_id
    if dest.exists():
        sys.exit(f"harness: {dest} already exists")
    binary = shutil.which("archivist")
    if not binary:
        sys.exit("harness: archivist is not on PATH")
    real_home = Path.home() / ".archivist"
    before = stat_sig(real_home)

    dest.mkdir(parents=True)
    try:
        for name in ARMS:
            prepare_arm(dest / name, name, Path(binary))
    except Exception:
        shutil.rmtree(dest, ignore_errors=True)
        raise
    after = stat_sig(real_home)
    if before != after:
        sys.exit("harness: real ~/.archivist changed")


def prepare_arm(arm: Path, name: str, binary: Path) -> None:
    work = arm / "work"
    home = arm / "home"
    trace = arm / "trace"
    home.mkdir(parents=True)
    trace.mkdir()
    shutil.copytree(FIXTURE, work, ignore=shutil.ignore_patterns("__pycache__", "*.pyc"))
    commit_fixture(work)
    shutil.copyfile(PROMPT, arm / "prompt.md")
    wrapper = arm / "bin" / "archivist"
    if name == "none":
        write_arm_json(arm, name, home, work, None)
        return
    wrapper.parent.mkdir()
    shutil.copyfile(WRAPPER, wrapper)
    wrapper.chmod(0o755)
    lib = arm / "lib" / "archivist"
    lib.parent.mkdir()
    shutil.copy2(binary, lib)
    lib.chmod(0o755)
    run_real(home, work, lib, "init")
    run_real(
        home,
        work,
        lib,
        "skills",
        "install",
        "--target",
        "cursor",
        "--cli",
        str(wrapper),
    )
    set_private_config(home, work, import_drop=(arm / "import-drop") if name == "preseed" else None)
    if name == "preseed":
        stage_seed(arm / "import-drop")
        run_real(home, work, lib, "import")
    write_arm_json(arm, name, home, work, wrapper)


def commit_fixture(work: Path) -> None:
    git = ["git", "-C", str(work)]
    subprocess.run([*git, "init", "-b", "main"], check=True)
    subprocess.run([*git, "config", "user.email", "archivist-eval@localhost"], check=True)
    subprocess.run([*git, "config", "user.name", "archivist-eval"], check=True)
    subprocess.run([*git, "add", "-A"], check=True)
    subprocess.run([*git, "commit", "-m", "fixture"], check=True)


def run_real(home: Path, work: Path, binary: Path, *args: str) -> None:
    env = os.environ.copy()
    env["HOME"] = str(home)
    subprocess.run([str(binary), "--path", str(work), *args], cwd=work, env=env, check=True)


def set_private_config(home: Path, work: Path, import_drop: Path | None) -> None:
    paths = [home / ".archivist" / "config.json"]
    paths.extend((home / ".archivist" / "checkouts").glob("*/config.json"))
    for path in paths:
        if not path.is_file():
            continue
        cfg = json.loads(path.read_text())
        cfg["log_commands"] = True
        if import_drop is not None:
            cfg.setdefault("records", {})
            cfg["records"]["repo"] = os.path.relpath(import_drop, work)
        path.write_text(json.dumps(cfg, indent=2) + "\n")


def stage_seed(drop: Path) -> None:
    drop.mkdir()
    for src in sorted(SEED.glob("*.md")):
        text = src.read_text()
        rec_id = "rec_" + hashlib.sha256(src.stem.encode()).hexdigest()[:16]
        lines = text.splitlines()
        if not lines or lines[0].strip() != "---":
            sys.exit(f"harness: {src.name} missing front matter")
        lines.insert(1, f"id: {rec_id}")
        (drop / src.name).write_text("\n".join(lines) + "\n")


def write_arm_json(arm: Path, name: str, home: Path, work: Path, wrapper: Path | None) -> None:
    payload = {
        "arm": name,
        "home": str(home),
        "work": str(work),
        "wrapper": None if wrapper is None else str(wrapper),
    }
    (arm / "arm.json").write_text(json.dumps(payload, indent=2) + "\n")


def stat_sig(path: Path):
    if not path.exists():
        return None
    st = path.stat()
    return (st.st_mtime_ns, st.st_size)


if __name__ == "__main__":
    try:
        main()
    except subprocess.CalledProcessError as err:
        sys.exit(f"harness: command failed: {err.cmd}")
