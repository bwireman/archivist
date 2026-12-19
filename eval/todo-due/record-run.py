#!/usr/bin/env python3
"""Write a todo-due-eval/1 record from a prepared run directory."""

import json
import sys
from datetime import datetime, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parent
ARMS = ("none", "empty", "preseed")
SCHEMA = "todo-due-eval/1"


def main() -> None:
    args = sys.argv[1:]
    model = ""
    out = None
    positional = []
    i = 0
    while i < len(args):
        if args[i] == "--model":
            model = args[i + 1]
            i += 2
            continue
        if args[i] == "--out":
            out = Path(args[i + 1])
            i += 2
            continue
        positional.append(args[i])
        i += 1
    if len(positional) != 1:
        sys.exit("usage: record-run.py <run-dir> [--model NAME] [--out path]")
    source = Path(positional[0]).resolve()
    meta_path = source / "meta.json"
    meta = json.loads(meta_path.read_text()) if meta_path.is_file() else {}
    model = model or meta.get("model") or ""
    if not model:
        sys.exit("harness: pass --model or record it in meta.json")
    run_id = meta.get("id") or source.name
    record = {
        "schema": SCHEMA,
        "id": run_id,
        "model": model,
        "recorded_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "source": str(source),
        "notes": meta.get("notes") or "",
        "arms": {name: arm_record(source / name) for name in ARMS},
    }
    dest = out or (ROOT / "runs" / f"{run_id}.json")
    dest.parent.mkdir(parents=True, exist_ok=True)
    dest.write_text(json.dumps(record, indent=2) + "\n")
    print(dest)


def arm_record(arm: Path) -> dict:
    trace = arm / "trace"
    tests = load_json(trace / "tests.json")
    result = load_json(trace / "result.json")
    judge = load_json(trace / "judge.json")
    usage = result.get("usage") if isinstance(result, dict) else None
    usage = usage or {}
    hidden_out = suite_output(tests, "hidden")
    failed, errors = hidden_cases(hidden_out)
    return {
        "tests": {
            "fixture": suite_status(tests, "fixture"),
            "hidden": suite_status(tests, "hidden"),
            "hidden_failed": failed,
            "hidden_errors": errors,
        },
        "duration": {
            "wall_s": wall_seconds(trace),
            "agent_ms": number(result, "duration_ms"),
            "api_ms": number(result, "duration_api_ms"),
        },
        "tokens": {
            "input": number(usage, "inputTokens"),
            "output": number(usage, "outputTokens"),
            "cache_read": number(usage, "cacheReadTokens"),
            "cache_write": number(usage, "cacheWriteTokens"),
            "reasoning": number(usage, "reasoningTokens"),
        },
        "agent": {
            "ok": agent_ok(result),
            "subtype": text(result, "subtype"),
            "session_id": text(result, "session_id"),
            "request_id": text(result, "request_id"),
        },
        "archivist": archivist(trace / "cli.jsonl"),
        "judge": text(judge, "result"),
        "patch_bytes": (trace / "patch.diff").stat().st_size if (trace / "patch.diff").is_file() else 0,
    }


def load_json(path: Path):
    if not path.is_file():
        return None
    return json.loads(path.read_text())


def suite_status(tests, name: str) -> str:
    if not isinstance(tests, dict) or name not in tests:
        return "missing"
    status = tests[name].get("status")
    if status in {"pass", "fail"}:
        return status
    return "missing"


def suite_output(tests, name: str) -> str:
    if not isinstance(tests, dict) or not isinstance(tests.get(name), dict):
        return ""
    return tests[name].get("output") or ""


def hidden_cases(output: str) -> tuple[list[str], list[str]]:
    failed = []
    errors = []
    for line in output.splitlines():
        if line.startswith("FAIL:"):
            failed.append(line.split()[1])
        elif line.startswith("ERROR:"):
            errors.append(line.split(" ", 1)[1].strip())
    return failed, errors


def wall_seconds(trace: Path):
    start = trace / "wall-start"
    end = trace / "wall-end"
    if not start.is_file() or not end.is_file():
        return None
    return int(end.read_text().strip()) - int(start.read_text().strip())


def number(obj, key: str):
    if not isinstance(obj, dict) or key not in obj or obj[key] is None:
        return None
    return int(obj[key])


def text(obj, key: str):
    if not isinstance(obj, dict):
        return None
    value = obj.get(key)
    if value is None:
        return None
    return str(value)


def agent_ok(result):
    if not isinstance(result, dict) or "is_error" not in result:
        return None
    return result.get("is_error") is False and result.get("subtype") == "success"


def archivist(path: Path) -> dict:
    counts = {"read": 0, "write": 0, "refused": 0, "other": 0}
    commands = []
    if path.is_file():
        for line in path.read_text().splitlines():
            if not line.strip():
                continue
            row = json.loads(line)
            kind = row.get("class") or "other"
            if kind not in counts:
                kind = "other"
            counts[kind] += 1
            argv = row.get("argv") or []
            commands.append(" ".join(str(part) for part in argv))
    return {"calls": sum(counts.values()), **counts, "commands": commands}


if __name__ == "__main__":
    main()
