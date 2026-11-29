#!/usr/bin/env bash
# Pack a restore-able snapshot after seed (or any arm).
# Usage: efficacy-snapshot.sh <run-dir>
# Writes <run-dir>/snapshot/archive.db plus install files when present.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=efficacy-paths.sh
source "$root/scripts/efficacy-paths.sh"
if [ "$#" -ne 1 ]; then
  echo "usage: efficacy-snapshot.sh <run-dir>" >&2
  exit 2
fi
R=$(realpath "$1")
W=$(efficacy_project)
out="$R/snapshot"
mkdir -p "$out"
archive_db=$(efficacy_archive_db)
if [ ! -f "$archive_db" ]; then
  echo "efficacy-snapshot.sh: missing $archive_db" >&2
  exit 1
fi
out=$(cd "$root" && EFFICACY_CHECKPOINT="$archive_db" \
  go test ./internal/efficacy/ -run '^TestCheckpointWALOnDB$' -count=1 -v 2>&1)
if ! grep -q -- '--- PASS: TestCheckpointWALOnDB' <<<"$out"; then
  echo "efficacy-snapshot.sh: checkpoint failed" >&2
  printf '%s\n' "$out" >&2
  exit 1
fi
cp "$archive_db" "$R/snapshot/archive.db"
if [ ! -f "$R/seed.db" ]; then
  cp "$archive_db" "$R/seed.db"
fi
if [ -f "$W/.archivist-install.json" ]; then
  cp -a "$W/.archivist-install.json" "$R/snapshot/.archivist-install.json"
fi
if [ -f "$W/.archivist.json" ]; then
  cp -a "$W/.archivist.json" "$R/snapshot/.archivist.json"
fi
if [ -d "$W/.cursor" ]; then
  rm -rf "$R/snapshot/.cursor"
  cp -a "$W/.cursor" "$R/snapshot/.cursor"
fi
if [ -f "$(efficacy_prepared_commit)" ]; then
  cp "$(efficacy_prepared_commit)" "$R/snapshot/prepared-commit"
fi
echo "$R/snapshot"
