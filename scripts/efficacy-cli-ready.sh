#!/usr/bin/env bash
# The fixture agent uses ./bin/archivist. MCP must not be available.
# Usage: efficacy-cli-ready.sh <arm>
# Archive arms need bin/archivist. Control needs .archivist-disabled and no shim.
# Fails when the fixture has .cursor/mcp.json, or a server in ~/.cursor/mcp.json
# is missing from this project's mcp-disabled.json.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=efficacy-paths.sh
source "$root/scripts/efficacy-paths.sh"

arm=${1:?arm}
project=$(efficacy_project)
case "$arm" in
seed | with | plan | feature | control) ;;
*)
  echo "efficacy-cli-ready.sh: unknown arm $arm" >&2
  exit 2
  ;;
esac

slug=$(efficacy_agent_slug "$project")
disabled="$HOME/.cursor/projects/$slug/mcp-disabled.json"
user_mcp="$HOME/.cursor/mcp.json"

python3 - "$arm" "$project" "$user_mcp" "$disabled" <<'PY'
import json, os, sys

arm, project, user_mcp, disabled = sys.argv[1:]
project_mcp = os.path.join(project, ".cursor", "mcp.json")
if os.path.exists(project_mcp):
    sys.exit("efficacy-cli-ready.sh: remove fixture MCP config %s" % project_mcp)
shim = os.path.join(project, "bin", "archivist")
marker = os.path.join(project, ".archivist-disabled")
if arm == "control":
    if os.path.exists(shim):
        sys.exit("efficacy-cli-ready.sh: control still has %s" % shim)
    if not os.path.isfile(marker):
        sys.exit("efficacy-cli-ready.sh: control is missing %s" % marker)
elif not os.access(shim, os.X_OK):
    sys.exit("efficacy-cli-ready.sh: missing executable %s" % shim)

want = []
if os.path.isfile(user_mcp):
    try:
        cfg = json.load(open(user_mcp))
    except ValueError as err:
        sys.exit("efficacy-cli-ready.sh: %s: %s" % (user_mcp, err))
    servers = cfg.get("mcpServers") or {}
    if isinstance(servers, dict):
        want = sorted(servers)
have = []
if os.path.isfile(disabled):
    try:
        raw = json.load(open(disabled))
    except ValueError as err:
        sys.exit("efficacy-cli-ready.sh: %s: %s" % (disabled, err))
    if isinstance(raw, list):
        have = [x for x in raw if isinstance(x, str)]
missing = [name for name in want if name not in have]
if missing:
    sys.exit(
        "efficacy-cli-ready.sh: disable these MCP servers for the fixture (%s): %s"
        % (disabled, ", ".join(missing))
    )
print("cli ready:", arm)
PY
