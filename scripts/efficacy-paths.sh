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
