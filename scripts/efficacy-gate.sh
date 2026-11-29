#!/usr/bin/env bash
# Refuse to launch an efficacy arm when isolation or snapshot layout is wrong.
# Usage:
#   efficacy-gate.sh cli-ready <arm>
#   efficacy-gate.sh snapshot <snapshot>
#   efficacy-gate.sh walls <run-dir> <arm>
#   efficacy-gate.sh launch <arm> [snapshot]
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=efficacy-paths.sh
source "$root/scripts/efficacy-paths.sh"

cmd=${1:-}
shift || true
case "$cmd" in
cli-ready)
  exec "$root/scripts/efficacy-cli-ready.sh" "${1:?arm}"
  ;;
snapshot)
  snap=${1:-}
  db=$(efficacy_snapshot_db "$snap") || {
    echo "efficacy-gate.sh: snapshot has no archive.db, index.db, or seed.db ($snap)" >&2
    exit 1
  }
  echo "snapshot ok: $db"
  ;;
walls)
  R=$(realpath "${1:?run-dir}")
  arm=${2:?arm}
  if [ ! -f "$R/$arm-wall-start.txt" ] || [ ! -f "$R/$arm-wall-end.txt" ]; then
    echo "efficacy-gate.sh: need $R/$arm-wall-start.txt and $arm-wall-end.txt (unsandboxed efficacy-wall.sh)" >&2
    exit 1
  fi
  echo "walls ok: $arm"
  ;;
launch)
  arm=${1:?arm}
  snap=${2:-}
  case "$arm" in
  control | seed | with)
    "$root/scripts/efficacy-cli-ready.sh" "$arm"
    ;;
  feature | plan)
    "$root/scripts/efficacy-cli-ready.sh" "$arm"
    "$0" snapshot "$snap"
    ;;
  *)
    echo "usage: efficacy-gate.sh launch seed|with|plan|control|feature [snapshot]" >&2
    exit 2
    ;;
  esac
  if [ ! -f "$(efficacy_prepared_commit)" ]; then
    echo "efficacy-gate.sh: missing prepared-commit; run --prepare first" >&2
    exit 1
  fi
  echo "launch ok: $arm"
  ;;
*)
  echo "usage: efficacy-gate.sh cli-ready|snapshot|walls|launch ..." >&2
  exit 2
  ;;
esac
