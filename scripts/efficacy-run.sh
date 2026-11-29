#!/usr/bin/env bash
# Run efficacy arms with the Cursor agent CLI and ./bin/archivist.
# Usage: efficacy-run.sh <run-dir> [seed|with|plan|control]...
# Default arms are seed, with, plan, control. EFFICACY_MODEL is optional.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=efficacy-paths.sh
source "$root/scripts/efficacy-paths.sh"
src="$root/testdata/efficacy-fixture"

usage() {
  echo "usage: efficacy-run.sh <run-dir> [seed|with|plan|control]..." >&2
  exit 2
}

[ "$#" -ge 1 ] || usage
run_dir=$1
shift
arms=("$@")
if [ "${#arms[@]}" -eq 0 ]; then
  arms=(seed with plan control)
fi
for arm in "${arms[@]}"; do
  case "$arm" in
  seed | with | plan | control) ;;
  *) usage ;;
  esac
done
if ! command -v agent >/dev/null 2>&1; then
  echo "efficacy-run.sh: agent is not on PATH" >&2
  exit 1
fi
if [ ! -d "$run_dir" ] || [ -z "$(ls -A "$run_dir")" ]; then
  "$root/scripts/efficacy-preflight.sh" "$run_dir"
fi
R=$(realpath "$run_dir")

disable_mcp() {
  local project=$1 slug
  slug=$(efficacy_agent_slug "$project")
  python3 - "$HOME/.cursor/mcp.json" "$HOME/.cursor/projects/$slug/mcp-disabled.json" <<'PY'
import json, os, sys
user, dest = sys.argv[1:]
want = []
if os.path.isfile(user):
    cfg = json.load(open(user))
    servers = cfg.get("mcpServers") or {}
    if isinstance(servers, dict):
        want = list(servers)
have = []
if os.path.isfile(dest):
    try:
        raw = json.load(open(dest))
    except ValueError:
        raw = []
    if isinstance(raw, list):
        have = [x for x in raw if isinstance(x, str)]
names = list(have)
for name in want:
    if name not in names:
        names.append(name)
if not names:
    sys.exit(0)
os.makedirs(os.path.dirname(dest), exist_ok=True)
with open(dest, "w") as f:
    json.dump(names, f)
    f.write("\n")
PY
}

session_of() {
  python3 - "$1" <<'PY'
import json, sys
raw = open(sys.argv[1], errors="replace").read()
found = []

def take(obj):
    if isinstance(obj, dict):
        for key in ("session_id", "sessionId"):
            val = obj.get(key)
            if isinstance(val, str) and val:
                found.append(val)
        for val in obj.values():
            take(val)
    elif isinstance(obj, list):
        for val in obj:
            take(val)

try:
    take(json.loads(raw))
except ValueError:
    for line in raw.splitlines():
        line = line.strip()
        if not line:
            continue
        try:
            take(json.loads(line))
        except ValueError:
            pass
print(found[-1] if found else "")
PY
}

collect_ids() {
  local project=$1 session=$2 slug
  slug=$(efficacy_agent_slug "$project")
  python3 - "$HOME" "$slug" "$session" <<'PY'
import os, pathlib, sys
home, slug, session = sys.argv[1:]
ids = []
if session:
    ids.append(session)
root = pathlib.Path(home) / ".cursor" / "projects" / slug
if session and root.is_dir():
    for dirpath, _, filenames in os.walk(root):
        if session not in dirpath:
            continue
        for name in filenames:
            if name.endswith(".jsonl"):
                stem = name[:-6]
                if stem not in ids:
                    ids.append(stem)
print("\n".join(ids))
PY
}

plan_pending() {
  local project=$1 home hex
  home=$(efficacy_home)
  hex=$(efficacy_hex)
  python3 - "$home/.archivist/checkouts/$hex/plans" "$project/.archivist/plans" <<'PY'
import pathlib, sys
pending = False
for root in sys.argv[1:]:
    path = pathlib.Path(root)
    if not path.is_dir():
        continue
    for plan in path.glob("*.md"):
        for line in plan.read_text(errors="replace").splitlines():
            if line.strip() == "Status: pending":
                pending = True
print("yes" if pending else "no")
PY
}

run_turn() {
  local name=$1 prompt=$2 project=$3
  local out="$R/$name.json"
  local -a cmd
  cmd=(agent --print --force --trust --sandbox disabled --workspace "$project" --output-format json)
  if [ -n "${EFFICACY_MODEL:-}" ]; then
    cmd+=(--model "$EFFICACY_MODEL")
  fi
  if [ -n "${session:-}" ]; then
    cmd+=(--resume "$session")
  fi
  echo "agent $name" >&2
  set +e
  if [ -x "$project/bin/archivist" ]; then
    PATH="$project/bin:$PATH" "${cmd[@]}" "$prompt" >"$out"
  else
    "${cmd[@]}" "$prompt" >"$out"
  fi
  local code
  code=$?
  set -e
  if [ "$code" -ne 0 ]; then
    echo "efficacy-run.sh: agent $name exited $code (see $out)" >&2
    return "$code"
  fi
  if [ -n "${session:-}" ]; then
    echo "session $session" >&2
    return 0
  fi
  local id
  id=$(session_of "$out")
  if [ -z "$id" ]; then
    echo "efficacy-run.sh: $out has no session id" >&2
    return 1
  fi
  session=$id
  echo "session $session" >&2
}

archive_prompt() {
  printf '%s\n\n%s\n' "$(cat "$src/prompts/cli.md")" "$(cat "$1")"
}

run_arm() {
  local arm=$1 project db prompt
  case "$arm" in
  seed)
    "$root/scripts/efficacy-fixture.sh" --prepare with
    db=seed.db
    prompt=$(archive_prompt "$src/prompts/seed.md")
    ;;
  with)
    "$root/scripts/efficacy-fixture.sh" --prepare feature "$R/snapshot"
    db=with.db
    prompt=$(archive_prompt "$src/prompts/feature.md")
    ;;
  plan)
    "$root/scripts/efficacy-fixture.sh" --prepare plan "$R/snapshot"
    db=plan.db
    prompt=$(archive_prompt "$src/prompts/feature-plan.md")
    ;;
  control)
    "$root/scripts/efficacy-fixture.sh" --prepare control
    db=control.db
    prompt=$(cat "$src/prompts/feature.md")
    ;;
  esac
  project=$(efficacy_project)
  disable_mcp "$project"
  if [ "$arm" = with ] || [ "$arm" = plan ]; then
    "$root/scripts/efficacy-gate.sh" launch "$arm" "$R/snapshot"
  else
    "$root/scripts/efficacy-gate.sh" launch "$arm"
  fi
  "$root/scripts/efficacy-wall.sh" "$R" "$arm" start
  session=""
  local turn_code=0
  run_turn "$arm" "$prompt" "$project" || turn_code=$?
  if [ "$turn_code" -eq 0 ] && [ "$arm" = plan ]; then
    run_turn "$arm-accept" "accept" "$project" || turn_code=$?
    local n=0
    while [ "$turn_code" -eq 0 ] && [ "$n" -lt 4 ] && [ "$(plan_pending "$project")" = yes ]; do
      n=$((n + 1))
      run_turn "$arm-continue-$n" "continue" "$project" || turn_code=$?
    done
    if [ "$turn_code" -eq 0 ] && [ "$(plan_pending "$project")" = yes ]; then
      echo "efficacy-run.sh: plan still has a pending phase after 4 continues" >&2
      turn_code=1
    fi
  fi
  "$root/scripts/efficacy-wall.sh" "$R" "$arm" end
  local -a agent_args=()
  local id
  while IFS= read -r id; do
    [ -n "$id" ] && agent_args+=(--agent "$id")
  done < <(collect_ids "$project" "${session:-}")
  local score_code=0
  "$root/scripts/efficacy-score.sh" "$R" "$arm" "$db" "${agent_args[@]}" || score_code=$?
  if [ "$arm" = seed ] && [ "$turn_code" -eq 0 ] && [ "$score_code" -eq 0 ]; then
    "$root/scripts/efficacy-snapshot.sh" "$R" || return $?
  fi
  if [ "$turn_code" -ne 0 ]; then
    return "$turn_code"
  fi
  return "$score_code"
}

for arm in "${arms[@]}"; do
  if [ "$arm" = with ] || [ "$arm" = plan ]; then
    if ! efficacy_snapshot_db "$R/snapshot" >/dev/null; then
      echo "efficacy-run.sh: $arm needs $R/snapshot from a finished seed" >&2
      exit 1
    fi
  fi
  run_arm "$arm"
done
echo "efficacy-run: $R"
