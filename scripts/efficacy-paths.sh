#!/usr/bin/env bash
# Paths for the efficacy fixture. The shim sets HOME to <work>/home/home,
# so the database and command log live there, not in the checkout.
# Source this file. It does not run commands.

efficacy_work() {
  printf '%s\n' "${EFFICACY_WORK:-${XDG_CACHE_HOME:-$HOME/.cache}/archivist-efficacy}"
}

# One arm is one tree. Unset EFFICACY_ARM keeps the legacy single checkout.
efficacy_root() {
  local base
  base=$(efficacy_work)
  if [ -n "${EFFICACY_ARM:-}" ]; then
    printf '%s\n' "$base/arms/$EFFICACY_ARM"
  else
    printf '%s\n' "$base"
  fi
}

efficacy_project() {
  realpath "$(efficacy_root)/project"
}

# Cursor agent project dir slug: non-alphanumerics become one dash.
efficacy_agent_slug() {
  python3 -c 'import re,sys; print(re.sub(r"[^A-Za-z0-9]+","-",sys.argv[1]).strip("-"))' "$1"
}

efficacy_home() {
  printf '%s\n' "$(efficacy_root)/home/home"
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

# Plans the shim would see. The agent process home is not this directory.
efficacy_fixture_plans() {
  printf '%s\n' "$(efficacy_home)/.archivist/checkouts/$(efficacy_hex)/plans"
}

# Same checkout hex under the process home. A `~` write lands here.
efficacy_user_plans() {
  printf '%s\n' "$HOME/.archivist/checkouts/$(efficacy_hex)/plans"
}

# Plan filenames that still have a phase line "Status: pending", newest first.
efficacy_pending_plans() {
  python3 - "$@" <<'PY'
import pathlib, sys
found = []
for root in sys.argv[1:]:
    path = pathlib.Path(root)
    if not path.is_dir():
        continue
    for plan in path.glob("*.md"):
        text = plan.read_text(errors="replace").splitlines()
        if any(line.strip() == "Status: pending" for line in text):
            found.append(plan)
found.sort(key=lambda p: p.stat().st_mtime, reverse=True)
for plan in found:
    print(plan.name)
PY
}

efficacy_prepared_commit() {
  printf '%s\n' "$(efficacy_root)/prepared-commit"
}

# Delete this arm's tree after it has been scored. Refuse any other path.
wipe_arm() {
  local dir work
  dir=$(efficacy_root)
  work=$(efficacy_work)
  case "$dir" in
  "$work"/arms/*)
    rm -rf "$dir"
    echo "wiped $dir" >&2
    ;;
  *)
    echo "wipe_arm: refuse to wipe $dir" >&2
    return 1
    ;;
  esac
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
