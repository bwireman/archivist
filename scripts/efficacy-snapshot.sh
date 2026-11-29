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
snapdir="$R/snapshot"
mkdir -p "$snapdir"
archive_db=$(efficacy_archive_db)
if [ ! -f "$archive_db" ]; then
  echo "efficacy-snapshot.sh: missing $archive_db" >&2
  exit 1
fi
if ! efficacy_checkpoint "$root" "$archive_db"; then
  echo "efficacy-snapshot.sh: checkpoint failed" >&2
  exit 1
fi
cp "$archive_db" "$snapdir/archive.db"
if [ ! -f "$R/seed.db" ]; then
  cp "$archive_db" "$R/seed.db"
fi
efficacy_copy_install "$W" "$snapdir"
if [ -f "$(efficacy_prepared_commit)" ]; then
  cp "$(efficacy_prepared_commit)" "$snapdir/prepared-commit"
fi
echo "$snapdir"
