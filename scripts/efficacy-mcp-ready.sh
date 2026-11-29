#!/usr/bin/env bash
# Check that Cursor has loaded the fixture's archivist MCP server, and no other.
# Run after moving the agent root into the fixture, before each archive arm
# (seed, with, plan). Never control. Never in parallel with the launch.
# Scans every ~/.cursor/projects/*/mcps directory: a Task launched from this
# repo still loads user-archivist even when the fixture project looks clean.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=efficacy-paths.sh
source "$root/scripts/efficacy-paths.sh"
project=$(efficacy_project)
folder=$(basename "$project")
fixture_re="^project-[0-9]+-${folder}-archivist$"

tries=${EFFICACY_MCP_READY_TRIES:-6}
slee=${EFFICACY_MCP_READY_SLEEP:-5}
ready=""
others=""
i=0
while [ "$i" -lt "$tries" ]; do
  i=$((i + 1))
  ready=""
  others=""
  fixtures=""
  for mcps in "$HOME"/.cursor/projects/*/mcps; do
    [ -d "$mcps" ] || continue
    for path in "$mcps"/*; do
      [ -e "$path" ] || continue
      name=$(basename "$path")
      case "$name" in
      *archivist) ;;
      *) continue ;;
      esac
      if printf '%s\n' "$name" | grep -Eq "$fixture_re"; then
        if [ -f "$path/tools/search.json" ]; then
          fixtures="$fixtures $name"
          ready=$name
        fi
      else
        others="$others $name ($mcps)"
      fi
    done
  done
  fixtures=${fixtures# }
  nfix=0
  if [ -n "$fixtures" ]; then
    nfix=$(printf '%s\n' $fixtures | grep -c .)
  fi
  if [ "$nfix" -eq 1 ] && [ -z "$others" ]; then
    break
  fi
  ready=""
  if [ "$i" -lt "$tries" ]; then
    sleep "$slee"
  fi
done

if [ -n "$others" ]; then
  echo "efficacy-mcp-ready.sh: another archivist server is loaded:$others" >&2
  echo "  It opens a different archive. Disable user-archivist in Cursor Settings > MCP (every workspace), then rerun." >&2
  echo "  Archive arms need only the fixture server (project-N-${folder}-archivist)." >&2
  exit 1
fi
if [ -z "$ready" ]; then
  echo "efficacy-mcp-ready.sh: fixture archivist MCP is not loaded (no unique project-N-${folder}-archivist with tools/search.json)." >&2
  echo "  With $project as the workspace root, enable that server in Cursor Settings > MCP." >&2
  echo "  Do not launch a Task from the Archivist repo; move_agent_to_root into the fixture first." >&2
  exit 1
fi
echo "mcp ready: $ready"
