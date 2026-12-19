#!/usr/bin/env python3
"""Dry-run a local Cursor agent for one arm. A live run is opt-in."""

import json
import os
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent


def project_source(values) -> str | None:
    names = []
    for value in values:
        raw = getattr(value, "value", value)
        name = str(raw).strip().lower()
        if "." in name:
            name = name.rsplit(".", 1)[-1]
        names.append(name)
    if "project" in names:
        return "project"
    return None


def launch_payload(work: Path, source: str) -> dict:
    if source != "project":
        raise ValueError("not project-only")
    return {
        "runtime": "local",
        "cwd": str(work),
        "mcp": [],
        "setting_source": source,
    }


def token_fields(result: dict) -> dict:
    found = {}

    def walk(node, path: tuple[str, ...]) -> None:
        if isinstance(node, dict):
            for key, value in node.items():
                walk(value, path + (str(key),))
            return
        if isinstance(node, list):
            for index, value in enumerate(node):
                walk(value, path + (str(index),))
            return
        if isinstance(node, bool) or not isinstance(node, (int, float)):
            return
        if any("token" in part.lower() for part in path):
            found[".".join(path)] = node

    walk(result, ())
    if not found:
        return {"tokens": "unavailable", "keys": list(result)}
    return {"tokens": found}


def main() -> None:
    import argparse

    parser = argparse.ArgumentParser(description="Launch or dry-run one eval arm")
    parser.add_argument("arm")
    parser.add_argument("--run", action="store_true")
    parser.add_argument("--model", default="")
    args = parser.parse_args()
    arm = Path(args.arm).resolve()
    work = arm / "work"
    trace = arm / "trace"
    if not work.is_dir():
        sys.exit(f"harness: missing {work}")
    trace.mkdir(parents=True, exist_ok=True)
    if not args.run:
        dry_run(work, trace)
        return
    live(arm, work, trace, args.model)


def dry_run(work: Path, trace: Path) -> None:
    try:
        from cursor_sdk.types import SettingSource
    except Exception:
        sys.exit("harness: sdk enum unread")
    try:
        values = list(SettingSource)
    except TypeError:
        sys.exit("harness: sdk enum unread")
    source = project_source(values)
    if source != "project":
        sys.exit("harness: no project-only setting source")
    payload = launch_payload(work, source)
    if payload["setting_source"] == "all" or payload["mcp"]:
        sys.exit("harness: refused ambient settings")
    (trace / "launch.json").write_text(json.dumps(payload, indent=2) + "\n")
    print(json.dumps(payload))


def live(arm: Path, work: Path, trace: Path, model: str) -> None:
    key = os.environ.get("CURSOR_API_KEY", "")
    if not key or not model:
        sys.exit("harness: live run requires CURSOR_API_KEY and a model id")
    info = json.loads((arm / "arm.json").read_text())
    os.environ["HOME"] = info["home"]
    wrapper = info.get("wrapper")
    if wrapper:
        os.environ["PATH"] = str(Path(wrapper).parent) + os.pathsep + "/usr/bin" + os.pathsep + "/bin"
    else:
        os.environ["PATH"] = "/usr/bin" + os.pathsep + "/bin"
    try:
        from cursor_sdk import Agent, AgentOptions, LocalAgentOptions
        from cursor_sdk.types import SettingSource
    except Exception:
        sys.exit("harness: sdk enum unread")
    member = None
    for value in list(SettingSource):
        if project_source([value]) == "project":
            member = value
            break
    if member is None:
        sys.exit("harness: no project-only setting source")
    prompt = (arm / "prompt.md").read_text()
    (trace / "wall-start").write_text(str(time.time()) + "\n")
    result = Agent.prompt(
        prompt,
        AgentOptions(
            api_key=key,
            model=model,
            local=LocalAgentOptions(cwd=work, setting_sources=[member]),
        ),
    )
    (trace / "wall-end").write_text(str(time.time()) + "\n")
    payload = jsonable(result)
    (trace / "result.json").write_text(json.dumps(payload, indent=2) + "\n")
    (trace / "tokens.json").write_text(json.dumps(token_fields(payload), indent=2) + "\n")


def jsonable(value):
    if hasattr(value, "model_dump"):
        return jsonable(value.model_dump())
    if hasattr(value, "__dict__") and not isinstance(value, type):
        data = {key: item for key, item in vars(value).items() if not key.startswith("_")}
        if data:
            return jsonable(data)
    if isinstance(value, dict):
        return {str(key): jsonable(item) for key, item in value.items()}
    if isinstance(value, (list, tuple)):
        return [jsonable(item) for item in value]
    if isinstance(value, (str, int, float, bool)) or value is None:
        return value
    return str(value)


if __name__ == "__main__":
    main()
