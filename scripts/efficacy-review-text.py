#!/usr/bin/env python3
"""Write review.md from an agent --output-format json file.

The verdict is the last top-level result string. Nested text and content
fields are the prompt and tool chatter. The run fails unless with, plan,
and control each have a reasonable or not-reasonable line.
"""
import json, pathlib, re, sys

if len(sys.argv) != 3:
    sys.exit("usage: efficacy-review-text.py <agent.json> <review.md>")

src, dest = sys.argv[1:]
raw = pathlib.Path(src).read_text(errors="replace")

def result_text(obj):
    if isinstance(obj, dict):
        val = obj.get("result")
        if isinstance(val, str) and val.strip():
            return val
    return ""

texts = []
try:
    obj = json.loads(raw)
except ValueError:
    obj = None
if isinstance(obj, dict):
    if result_text(obj):
        texts.append(result_text(obj))
elif isinstance(obj, list):
    for item in obj:
        if result_text(item):
            texts.append(result_text(item))
if not texts:
    for line in raw.splitlines():
        line = line.strip()
        if not line:
            continue
        try:
            item = json.loads(line)
        except ValueError:
            continue
        if result_text(item):
            texts.append(result_text(item))

text = texts[-1] if texts else ""
if not text.strip():
    sys.exit("review: agent output has no result text")

missing = []
for label in ("with", "plan", "control"):
    if not re.search(rf"(?im)^[ \t]*(?:[-*][ \t]*)?{label}:[ \t]+(?:not[ \t]+)?reasonable\b", text):
        missing.append(label)
if missing:
    sys.exit("review: missing judgment for " + ", ".join(missing))

pathlib.Path(dest).write_text(text if text.endswith("\n") else text + "\n")
