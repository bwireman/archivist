#!/usr/bin/env bash
# Paths for the efficacy fixture. The shim sets HOME to <work>/home/home,
# so the database and command log live there, not in the checkout.
# Source this file. It does not run commands.

efficacy_work() {
  printf '%s\n' "${EFFICACY_WORK:-${XDG_CACHE_HOME:-$HOME/.cache}/archivist-efficacy}"
}

efficacy_project() {
  realpath "$(efficacy_work)/project"
}

# Cursor agent project dir slug: non-alphanumerics become one dash.
efficacy_agent_slug() {
  python3 -c 'import re,sys; print(re.sub(r"[^A-Za-z0-9]+","-",sys.argv[1]).strip("-"))' "$1"
}

efficacy_home() {
  printf '%s\n' "$(efficacy_work)/home/home"
}

# Same bytes as config.CheckoutHex: SHA-256 of the canonical project path.
efficacy_hex() {
  printf '%s' "$(efficacy_project)" | sha256sum | awk '{print $1}'
}

efficacy_archive_db() {
  printf '%s\n' "$(efficacy_home)/.archivist/archive.db"
}

efficacy_commands_log() {
  printf '%s\n' "$(efficacy_home)/.archivist/checkouts/$(efficacy_hex)/commands.log"
}

efficacy_prepared_commit() {
  printf '%s\n' "$(efficacy_work)/prepared-commit"
}

# Snapshot database: a .db file, or a directory holding archive.db, index.db, or seed.db.
efficacy_snapshot_db() {
  local snap=${1:-}
  if [ -z "$snap" ]; then
    return 1
  fi
  if [ -f "$snap" ]; then
    printf '%s\n' "$snap"
    return 0
  fi
  if [ ! -d "$snap" ]; then
    return 1
  fi
  local cand
  for cand in archive.db index.db seed.db; do
    if [ -f "$snap/$cand" ]; then
      printf '%s\n' "$snap/$cand"
      return 0
    fi
  done
  return 1
}

# Truncate WAL on db. repo is the Archivist checkout (go test ./internal/efficacy).
efficacy_checkpoint() {
  local repo=$1 db=$2 out
  out=$(cd "$repo" && EFFICACY_CHECKPOINT="$db" \
    go test ./internal/efficacy/ -run '^TestCheckpointWALOnDB$' -count=1 -v 2>&1)
  if ! grep -q -- '--- PASS: TestCheckpointWALOnDB' <<<"$out"; then
    printf '%s\n' "$out" >&2
    return 1
  fi
}

# Copy optional install files from src checkout (or snapshot dir) to dst.
efficacy_copy_install() {
  local src=$1 dst=$2
  if [ -f "$src/.archivist-install.json" ]; then
    cp -a "$src/.archivist-install.json" "$dst/.archivist-install.json"
  fi
  if [ -f "$src/.archivist.json" ]; then
    cp -a "$src/.archivist.json" "$dst/.archivist.json"
  fi
  if [ -d "$src/.cursor" ]; then
    rm -rf "$dst/.cursor"
    cp -a "$src/.cursor" "$dst/.cursor"
  fi
}
