#!/usr/bin/env bash
# Run the three todo due-date arms and write a todo-due-eval/1 record.
# The sandbox stays enabled. The agent CLI's existing login is used.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
eval_dir="$root/eval/todo-due"
ID=${1-}
MODEL=${2-}
if [[ -z "$ID" || -z "$MODEL" || "$ID" == *"/"* ]]; then
  echo "usage: scripts/todo-due-eval.sh <id> <model>" >&2
  exit 2
fi

KEY_ARGS=()
if [[ -n "${CURSOR_API_KEY:-${GROK_BUILD_API_KEY:-}}" ]]; then
  KEY_ARGS=(--api-key "${CURSOR_API_KEY:-$GROK_BUILD_API_KEY}")
fi
AGENT=$(command -v agent || true)
if [[ -z "$AGENT" ]]; then
  echo "harness: agent CLI is not on PATH" >&2
  exit 2
fi

python3 "$eval_dir/prepare.py" "$ID"
BASE=/tmp/archivist-eval/$ID
python3 - "$BASE/meta.json" "$ID" "$MODEL" <<'PY'
import json
import sys
from datetime import datetime, timezone

path, run_id, model = sys.argv[1:]
record = {
    "id": run_id,
    "model": model,
    "started_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
}
open(path, "w", encoding="utf-8").write(json.dumps(record, indent=2) + "\n")
PY

for arm in empty preseed; do
  ARM=$BASE/$arm
  mkdir -p "$ARM/work/.cursor"
  cat > "$ARM/work/.cursor/sandbox.json" <<EOF
{
  "additionalReadwritePaths": ["$ARM/home", "$ARM/bin", "$ARM/lib"]
}
EOF
  git -C "$ARM/work" add -A
  git -C "$ARM/work" commit -m "arm harness"
done

for arm in none empty preseed; do
  ARM=$BASE/$arm
  if [[ "$arm" == none ]]; then
    ARM_PATH=/usr/bin:/bin
  else
    ARM_PATH=$ARM/bin:/usr/bin:/bin
  fi

  date -u +%s > "$ARM/trace/wall-start"
  HOME="$ARM/home" PATH="$ARM_PATH" \
    "$AGENT" -p --trust --force --sandbox enabled \
      --workspace "$ARM/work" \
      --model "$MODEL" \
      --output-format json \
      "${KEY_ARGS[@]}" \
      "$(cat "$ARM/prompt.md")" \
      > "$ARM/trace/result.json"
  date -u +%s > "$ARM/trace/wall-end"

  python3 "$eval_dir/score.py" "$ARM"

  JUDGE=$(mktemp -d)
  HOME="$ARM/home" PATH=/usr/bin:/bin \
    "$AGENT" -p --trust --sandbox enabled --mode ask \
      --workspace "$JUDGE" \
      --model "$MODEL" \
      --output-format json \
      "${KEY_ARGS[@]}" \
      "$(cat "$ARM/trace/judge-prompt.md")" \
      > "$ARM/trace/judge.json"
  rm -rf "$JUDGE"
done

python3 "$eval_dir/record-run.py" "$BASE"
