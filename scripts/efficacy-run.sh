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

pending_plan() {
  local project=$1 names
  names=$(efficacy_pending_plans "$(efficacy_fixture_plans)" "$project/.archivist/plans")
  printf '%s\n' "${names%%$'\n'*}"
}

user_plans_stamp() {
  local dir
  dir=$(efficacy_user_plans)
  if [ -d "$dir" ]; then
    find "$dir" -type f -printf '%P %T@\n' | sort
  fi
}

new_agent() {
  local id
  id=$(agent create-chat | tr -d '[:space:]')
  if [ -z "$id" ]; then
    echo "efficacy-run.sh: create-chat returned nothing" >&2
    return 1
  fi
  if [ -f "$R/agent-ids.txt" ] && grep -qx "$id" "$R/agent-ids.txt"; then
    echo "efficacy-run.sh: agent $id was already used in this run" >&2
    return 1
  fi
  printf '%s\n' "$id" >>"$R/agent-ids.txt"
  printf '%s\n' "$id"
}

require_golden() {
  local db
  db=$(realpath "$1")
  if [ "${golden_ok:-}" = "$db" ]; then
    return 0
  fi
  echo "golden: $db" >&2
  if ! (cd "$root" && EFFICACY_DB="$db" go test ./internal/efficacy/ -run '^TestGoldenFactsOnDB$' -count=1); then
    echo "efficacy-run.sh: $db failed the golden check" >&2
    return 1
  fi
  golden_ok=$db
}

require_links() {
  local db
  db=$(realpath "$1")
  if [ "${links_ok:-}" = "$db" ]; then
    return 0
  fi
  echo "links: $db" >&2
  if ! (cd "$root" && EFFICACY_DB="$db" go test ./internal/efficacy/ -run '^TestLinksOnDB$' -count=1); then
    echo "efficacy-run.sh: $db has no record link" >&2
    return 1
  fi
  links_ok=$db
}

run_turn() {
  local name=$1 prompt=$2 project=$3
  local out="$R/$name.json"
  local -a cmd
  # Sandbox the agent. The arm root is a second workspace root so ./bin/archivist
  # can still write fixture HOME, which sits next to the project, not inside it.
  cmd=(agent --print --trust --sandbox enabled --workspace "$project" --add-dir "$(efficacy_root)" --output-format json)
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
  export EFFICACY_ARM=$arm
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
    prompt="${prompt}

Write plan files only in $(efficacy_fixture_plans). Do not use ~ for that directory."
    ;;
  control)
    "$root/scripts/efficacy-fixture.sh" --prepare control
    db=control.db
    prompt=$(cat "$src/prompts/feature.md")
    ;;
  esac
  project=$(efficacy_project)
  if [ "$arm" != control ]; then
    "$project/bin/archivist" --path "$project" init
    echo "archivist init: $arm" >&2
  fi
  disable_mcp "$project"
  if [ "$arm" = with ] || [ "$arm" = plan ]; then
    "$root/scripts/efficacy-gate.sh" launch "$arm" "$R/snapshot"
  else
    "$root/scripts/efficacy-gate.sh" launch "$arm"
  fi
  session=$(new_agent) || {
    wipe_arm || true
    return 1
  }
  printf '%s\n' "$session" >"$R/$arm-agent.txt"
  echo "agent $arm $session" >&2
  "$root/scripts/efficacy-wall.sh" "$R" "$arm" start
  local plans_before
  plans_before=$(user_plans_stamp)
  local turn_code=0
  run_turn "$arm" "$prompt" "$project" || turn_code=$?
  if [ "$turn_code" -eq 0 ]; then
    got=$(session_of "$R/$arm.json")
    if [ -n "$got" ] && [ "$got" != "$session" ]; then
      if grep -qx "$got" "$R/agent-ids.txt"; then
        echo "efficacy-run.sh: agent $got was already used in this run" >&2
        turn_code=1
      else
        echo "efficacy-run.sh: chat $session resumed as $got" >&2
        printf '%s\n' "$got" >>"$R/agent-ids.txt"
        session=$got
        printf '%s\n' "$session" >"$R/$arm-agent.txt"
      fi
    fi
  fi
  if [ "$turn_code" -eq 0 ] && [ "$arm" = plan ]; then
    run_turn "$arm-accept" "accept" "$project" || turn_code=$?
    local n=0 next
    next=$(pending_plan "$project")
    while [ "$turn_code" -eq 0 ] && [ "$n" -lt 4 ] && [ -n "$next" ]; do
      n=$((n + 1))
      run_turn "$arm-continue-$n" "continue $next" "$project" || turn_code=$?
      next=$(pending_plan "$project")
    done
    if [ "$turn_code" -eq 0 ] && [ -n "$next" ]; then
      echo "efficacy-run.sh: $next still has a pending phase after 4 continues" >&2
      turn_code=1
    fi
  fi
  if [ "$plans_before" != "$(user_plans_stamp)" ]; then
    echo "efficacy-run.sh: $arm wrote plans under $(efficacy_user_plans); use $(efficacy_fixture_plans)" >&2
    turn_code=1
  fi
  "$root/scripts/efficacy-wall.sh" "$R" "$arm" end
  local -a agent_args=()
  local id
  while IFS= read -r id; do
    [ -n "$id" ] && agent_args+=(--agent "$id")
  done < <(collect_ids "$project" "${session:-}")
  local score_code=0 golden_code=0
  if [ "$arm" = seed ]; then
    rm -f "$R/seed.db"
  fi
  "$root/scripts/efficacy-score.sh" "$R" "$arm" "$db" "${agent_args[@]}" || score_code=$?
  if [ "$arm" = seed ] && [ "$turn_code" -eq 0 ] && [ "$score_code" -eq 0 ]; then
    if [ ! -f "$R/seed.db" ]; then
      echo "efficacy-run.sh: seed did not copy $R/seed.db" >&2
      golden_code=1
    elif require_golden "$R/seed.db" && require_links "$R/seed.db"; then
      "$root/scripts/efficacy-snapshot.sh" "$R" || golden_code=$?
    else
      golden_code=1
    fi
  fi
  wipe_arm || true
  if [ "$turn_code" -ne 0 ]; then
    return "$turn_code"
  fi
  if [ "$golden_code" -ne 0 ]; then
    return "$golden_code"
  fi
  return "$score_code"
}

for arm in "${arms[@]}"; do
  if [ "$arm" = with ] || [ "$arm" = plan ]; then
    snap_db=$(efficacy_snapshot_db "$R/snapshot") || {
      echo "efficacy-run.sh: $arm needs $R/snapshot from a finished seed" >&2
      exit 1
    }
    require_golden "$snap_db"
    require_links "$snap_db"
  fi
  run_arm "$arm"
done

judge_solutions() {
  local arm have=0
  for arm in with plan control; do
    if [ -s "$R/$arm.patch" ]; then
      have=1
    fi
  done
  if [ "$have" -eq 0 ]; then
    return 0
  fi
  "$root/scripts/efficacy-review-prompt.sh" "$R" >"$R/review-prompt.sha"
  local prompt
  prompt=$(cat "$R/review-prompt.txt")
  session=$(new_agent) || return 1
  printf '%s\n' "$session" >"$R/review-agent.txt"
  echo "agent review $session" >&2
  "$root/scripts/efficacy-wall.sh" "$R" review start
  run_turn review "$prompt" "$R"
  "$root/scripts/efficacy-wall.sh" "$R" review end
  python3 - "$R/review.json" "$R/review.md" <<'PY'
import json, pathlib, sys
src, dest = sys.argv[1:]
raw = pathlib.Path(src).read_text(errors="replace")
text = ""
try:
    obj = json.loads(raw)
except ValueError:
    obj = None
def walk(o):
    global text
    if isinstance(o, dict):
        for k in ("result", "text", "content"):
            v = o.get(k)
            if isinstance(v, str) and len(v) > len(text):
                text = v
        for v in o.values():
            walk(v)
    elif isinstance(o, list):
        for v in o:
            walk(v)
if obj is not None:
    walk(obj)
if not text.strip():
    text = raw
pathlib.Path(dest).write_text(text if text.endswith("\n") else text + "\n")
PY
  echo "review: $R/review.md" >&2
  cat "$R/review.md"
}

judge_solutions
echo "efficacy-run: $R"
