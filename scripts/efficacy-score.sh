#!/usr/bin/env bash
# Score one efficacy arm in the fixture checkout.
# Usage: efficacy-score.sh <run-dir> <arm> [db-name] [--agent <id>]...
# The parent writes <arm>-wall-start.txt before launch and <arm>-wall-end.txt
# when the agent returns; this script never writes wall files.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=efficacy-paths.sh
source "$root/scripts/efficacy-paths.sh"
W=$(efficacy_project)

if [ "$#" -lt 2 ]; then
  echo "usage: efficacy-score.sh <run-dir> <arm> [db-name] [--agent <id>]..." >&2
  exit 2
fi
R=$(realpath "$1")
arm=$2
shift 2
db=""
agents=()
while [ "$#" -gt 0 ]; do
  case "$1" in
  --agent)
    agents+=("$2")
    shift 2
    ;;
  *)
    db=$1
    shift
    ;;
  esac
done

if [ ! -f "$R/$arm-wall-start.txt" ]; then
  echo "harness: missing wall-start ($R/$arm-wall-start.txt)" >&2
  exit 1
fi
if [ ! -f "$R/$arm-wall-end.txt" ]; then
  echo "harness: missing wall-end ($R/$arm-wall-end.txt)" >&2
  exit 1
fi

# Read by efficacy-summary.sh.
exec > >(tee "$R/$arm-score.txt")

echo "== $arm"
if (cd "$W" && go test ./transfer -count=1 >"$R/$arm-test.txt" 2>&1); then
  echo "go test ./transfer: pass"
else
  echo "go test ./transfer: fail"
fi
if "$root/scripts/efficacy-hidden.sh" "$W" >"$R/$arm-hidden.txt" 2>&1; then
  echo "hidden: pass"
else
  echo "hidden: fail"
fi

prepared=$(efficacy_prepared_commit)
if [ ! -f "$prepared" ]; then
  echo "harness: missing prepared-commit ($prepared); run --prepare first" >&2
  exit 1
fi
base=$(cat "$prepared")
install_re='^(\.archivist|\.archivist\.json|\.archivist-install\.json|\.archivist-disabled|\.cursor/|bin/)'
(
  cd "$W"
  while IFS= read -r f; do
    [ -n "$f" ] && git add -N -- "$f"
  done < <(git ls-files --others --exclude-standard | grep -vE "$install_re" || true)
  git diff "$base" -- . ':!.archivist.json' ':!.archivist-install.json' ':!.archivist-disabled' ':!.cursor' ':!bin'
) >"$R/$arm.patch"
echo "patch lines: $(wc -l <"$R/$arm.patch")"

if grep -R --include='*.go' --exclude='*_test.go' -l notebook-transfer "$W" >/dev/null 2>&1; then
  echo "notebook-transfer: present"
else
  echo "notebook-transfer: absent"
fi
if [ -d "$W/transfer" ] && grep -lq '^package transfer$' "$W"/transfer/*.go 2>/dev/null &&
  find "$W/transfer" -name '*.go' ! -name '*_test.go' | grep -q .; then
  echo "package transfer: present"
else
  echo "package transfer: absent"
fi

python3 - "$W/README.md" <<'PY'
import pathlib, re, sys
p = pathlib.Path(sys.argv[1])
if not p.is_file():
    print("docs_cleanup: no")
    raise SystemExit(0)
lines = p.read_text().splitlines()
hits = [i for i, l in enumerate(lines) if "COPY-THEN-DELETE" in l]
ok = not hits or all(
    any(re.search(r"supersed|obsolete", l, re.I) for l in lines[max(0, i - 3):i + 4])
    for i in hits
)
print("docs_cleanup:", "yes" if ok else "no")
PY

archive_db=$(efficacy_archive_db)
if [ -n "$db" ] && [ -f "$archive_db" ]; then
  if efficacy_checkpoint "$root" "$archive_db"; then
    had_seed=0
    [ -f "$R/seed.db" ] && had_seed=1
    cp "$archive_db" "$R/$db"
    echo "${db%.db}_db: copied"
    if [ "$had_seed" -eq 1 ]; then
      q="select id||' '||type||' '||status||' '||coalesce(superseded_by,'')||' '||length(body)||' '||title from records order by id"
      if command diff <(sqlite3 "$R/seed.db" "$q") <(sqlite3 "$R/$db" "$q") >"$R/$arm-archive.diff"; then
        echo "archive: unchanged"
      else
        echo "archive: changed (see $arm-archive.diff)"
      fi
    else
      echo "archive: seed"
    fi
  else
    echo "${db%.db}_db: harness"
  fi
else
  echo "archive: skipped"
fi

commands_log=$(efficacy_commands_log)
if [ -f "$commands_log" ]; then
  mcp_line=$(python3 - "$commands_log" <<'PY'
import json, sys
src = set()
for line in open(sys.argv[1]):
    try:
        src.add(json.loads(line).get("source", ""))
    except ValueError:
        pass
parts = []
if "mcp" in src:
    parts.append("mcp")
if "cli" in src:
    parts.append("cli")
print("mcp:", "+".join(parts) if parts else "none")
PY
)
else
  mcp_line="mcp: none"
fi
echo "$mcp_line"

if [ -n "$db" ] && [ -f "$R/$db" ]; then
  "$root/scripts/efficacy-logs.sh" "$R" "$arm" "$R/$db"
elif [ -n "$db" ] && [ -f "$R/seed.db" ]; then
  "$root/scripts/efficacy-logs.sh" "$R" "$arm" "$R/seed.db"
else
  echo "logs: skipped"
fi

python3 - "$R" "$arm" "$HOME" "${agents[@]}" <<'PY'
import json, os, pathlib, re, sys

r, arm, home = pathlib.Path(sys.argv[1]), sys.argv[2], sys.argv[3]
ids = sys.argv[4:]
if not ids:
    sys.exit("harness: missing --agent")
pat = re.compile(
    r"\bgit\b.*\b(log|show|blame|diff|grep|cat-file|checkout|restore|rev-list|reflog|stash)\b|origin\.git|\.git/"
)
path_archivist = re.compile(r"(?<![\w./])archivist\b")
files = []
projects = pathlib.Path(home) / ".cursor" / "projects"
if projects.is_dir():
    want = set(ids)
    for dirpath, dirnames, filenames in os.walk(projects):
        if "mcps" in dirnames:
            dirnames.remove("mcps")
        for name in filenames:
            if name.endswith(".jsonl") and pathlib.Path(name).stem in want:
                files.append(pathlib.Path(dirpath) / name)
calls = 0
hist = False
path_cli = False
for path in files:
    for line in path.read_text(errors="replace").splitlines():
        try:
            d = json.loads(line)
        except ValueError:
            continue
        for block in (d.get("message") or {}).get("content") or []:
            typ = block.get("type")
            if typ not in ("tool_use", "tool_result"):
                continue
            blob = json.dumps(block)
            if "readonly database" in blob or "attempt to write a readonly" in blob:
                print("harness: sandboxed CLI could not write fixture HOME")
                raise SystemExit(1)
            if arm == "control" and ("user-archivist" in blob or "testdata/efficacy-hidden" in blob):
                print("harness: control used real archive or hidden tests")
                raise SystemExit(1)
            if typ != "tool_use":
                continue
            calls += 1
            inp = block.get("input") or {}
            cmd = inp.get("command") or ""
            raw = " ".join((cmd, str(inp.get("path") or ""), str(inp.get("url") or "")))
            if pat.search(raw):
                hist = True
            if path_archivist.search(raw):
                path_cli = True
if not files:
    print("tool_calls: unavailable")
    print("history_read: unknown")
    if arm == "control":
        sys.exit("harness: control requires --agent transcripts")
else:
    print("tool_calls:", calls)
    print("history_read:", "yes" if hist else "no")
if arm == "control" and path_cli:
    print("harness: control invoked PATH archivist")
    raise SystemExit(1)
PY

python3 - "$R" "$arm" <<'PY'
import pathlib, sys
r, arm = pathlib.Path(sys.argv[1]), sys.argv[2]
starts = [p for p in r.glob("*-wall-start.txt")
          if p.name == f"{arm}-wall-start.txt" or (arm == "plan" and p.name.startswith("plan-resume-"))]
if not starts:
    sys.exit(f"harness: missing wall-start for {arm}")
total = 0
for s in starts:
    e = s.with_name(s.name.replace("-wall-start", "-wall-end"))
    if not e.exists():
        sys.exit(f"harness: unpaired wall file {s.name}")
    total += int(e.read_text()) - int(s.read_text())
print(f"wall: {total}s")
PY

if [ -f "$R/mtimes-before.txt" ] && [ -s "$R/mtimes-before.txt" ]; then
  mpath=$(awk '{print $1}' "$R/mtimes-before.txt")
  old=$(awk '{print $2}' "$R/mtimes-before.txt")
  if [ -f "$mpath" ]; then
    new=$(stat -c '%Y' "$mpath")
    echo "$mpath $new" >"$R/mtimes-after.txt"
    if [ "$new" != "$old" ]; then
      echo "harness: $mpath mtime changed ($old -> $new)"
      exit 1
    fi
  fi
fi

case "$arm" in
seed | with | plan)
  if [ "$mcp_line" != "mcp: cli" ]; then
    echo "harness: $arm requires fixture CLI (commands.log source cli, and not mcp); got ${mcp_line#mcp: }"
    exit 1
  fi
  ;;
esac
