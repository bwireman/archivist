#!/bin/bash
# Run the three todo due-date arms with the agent CLI. The sandbox stays enabled.
set -euo pipefail

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ID=${1-}
MODEL=${2-}
if [[ -z "$ID" || -z "$MODEL" || "$ID" == *"/"* ]]; then
  echo "usage: run-eval.sh <id> <model>" >&2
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

python3 "$ROOT/prepare.py" "$ID"
BASE=/tmp/archivist-eval/$ID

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

  python3 "$ROOT/score.py" "$ARM"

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

echo "eval $ID done under $BASE"
