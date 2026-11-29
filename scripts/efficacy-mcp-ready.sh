#!/usr/bin/env bash
# Check that the fixture workspace has loaded its archivist MCP server, and no other.
# Run after moving the agent root into the fixture, before each archive arm
# (seed, with, plan). Never control. Never in parallel with the launch.
#
# Only the fixture project's mcps/ directory matters: other checkouts'
# project-*-archivist servers are not in this agent. A directory counts as
# loaded when it has tools/search.json. STATUS.md with no tools is an error
# stub, not a live server (the fixture often has a dead user-archivist).
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=efficacy-paths.sh
source "$root/scripts/efficacy-paths.sh"
project=$(efficacy_project)
folder=$(basename "$project")
fixture_re="^project-[0-9]+-${folder}-archivist$"
slug=$(efficacy_cursor_slug "$project")
mcps="$HOME/.cursor/projects/$slug/mcps"

cwd=$(pwd -P)
if [ "$cwd" != "$project" ]; then
  echo "efficacy-mcp-ready.sh: cwd is $cwd, not the fixture $project." >&2
  echo "  move_agent_to_root into the fixture first. Do not launch a Task from the Archivist repo." >&2
  exit 1
fi

tries=${EFFICACY_MCP_READY_TRIES:-6}
slee=${EFFICACY_MCP_READY_SLEEP:-5}
ready=""
others=""
i=0
while [ "$i" -lt "$tries" ]; do
  i=$((i + 1))
  ready=""
  others=""
  nfix=0
  if [ -d "$mcps" ]; then
    for path in "$mcps"/*; do
      [ -e "$path" ] || continue
      name=$(basename "$path")
      case "$name" in
      *archivist) ;;
      *) continue ;;
      esac
      [ -f "$path/tools/search.json" ] || continue
      if printf '%s\n' "$name" | grep -Eq "$fixture_re"; then
        nfix=$((nfix + 1))
        ready=$name
      else
        others="$others $name"
      fi
    done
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
  echo "efficacy-mcp-ready.sh: another archivist server is loaded in the fixture:$others" >&2
  echo "  It opens a different archive. Disable user-archivist in Cursor Settings > MCP for this workspace, then rerun." >&2
  echo "  Archive arms need only the fixture server (project-N-${folder}-archivist)." >&2
  exit 1
fi
if [ -z "$ready" ]; then
  echo "efficacy-mcp-ready.sh: fixture archivist MCP is not loaded (no unique project-N-${folder}-archivist with tools/search.json in $mcps)." >&2
  echo "  With $project as the workspace root, enable that server in Cursor Settings > MCP." >&2
  exit 1
fi
echo "mcp ready: $ready"
