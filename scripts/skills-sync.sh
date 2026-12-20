#!/usr/bin/env bash
# Materialise or verify the pinned upstream agent skills.
#
# Usage:
#   scripts/skills-sync.sh            fetch the pinned skill pack into .agents/skills
#   scripts/skills-sync.sh --check    fail if upstream main moved past the pinned revision
#   scripts/skills-sync.sh --update   advance the samber pin to upstream main, then sync
#
# The project override skill (.agents/skills/zero-anything-go/) is never touched.
set -euo pipefail

Z="$(cd "$(dirname "$0")/.." && pwd)"
cd "$Z" || exit 1

LOCK="$Z/docs/standards/skills.lock"
SKILLS_DIR="$Z/.agents/skills"

die() { echo "skills-sync: $*" >&2; exit 1; }

[ -f "$LOCK" ] || die "missing $LOCK"

MODE="sync"
case "${1:-}" in
  ""|sync|--sync) MODE="sync" ;;
  --check) MODE="check" ;;
  --update) MODE="update" ;;
  *) die "unknown option: $1" ;;
esac

# Prints one tab-separated record per lock entry: name, repo, revision, path.
read_lock() {
  awk '!/^[[:space:]]*#/ && NF >= 3 { print $1 "\t" $2 "\t" $3 "\t" (NF >= 4 ? $4 : "") }' "$LOCK"
}

upstream_head() {
  local repo="$1"
  git ls-remote "$repo" refs/heads/main | awk '{print $1; exit}'
}

check_pins() {
  local drifted=0 name repo rev head
  while IFS=$'\t' read -r name repo rev _; do
    [ -n "$name" ] || continue
    head="$(upstream_head "$repo" || true)"
    [ -n "$head" ] || die "cannot reach $repo"
    if [ "$head" = "$rev" ]; then
      echo "ok    $name $rev"
    else
      echo "DRIFT $name pinned=$rev upstream=$head" >&2
      drifted=1
    fi
  done < <(read_lock)
  return "$drifted"
}

update_samber_pin() {
  local repo rev tmp
  repo="$(read_lock | awk '$1 == "samber/cc-skills-golang" { print $2; exit }')"
  [ -n "$repo" ] || die "no samber/cc-skills-golang entry in $LOCK"
  rev="$(upstream_head "$repo" || true)"
  [ -n "$rev" ] || die "cannot resolve upstream main for $repo"
  tmp="$(mktemp "$LOCK.XXXXXX")"
  awk -v repo="$repo" -v rev="$rev" '
    /^[[:space:]]*#/ || NF < 3 { print; next }
    $2 == repo { $3 = rev }
    { print }
  ' "$LOCK" > "$tmp"
  mv "$tmp" "$LOCK"
  echo "updated samber/cc-skills-golang -> $rev"
}

sync_samber() {
  local line name repo rev tmp count dir base dest
  line="$(read_lock | awk '$1 == "samber/cc-skills-golang" { print; exit }')"
  [ -n "$line" ] || die "no samber/cc-skills-golang entry in $LOCK"
  IFS=$'\t' read -r name repo rev _ <<< "$line"

  tmp="$(mktemp -d "${TMPDIR:-/tmp}/skills-sync.XXXXXX")"
  if ! git clone --quiet --no-checkout "$repo" "$tmp/repo"; then
    rm -rf "$tmp"
    die "cannot clone $repo"
  fi
  if ! git -C "$tmp/repo" checkout --quiet "$rev"; then
    rm -rf "$tmp"
    die "cannot checkout pinned revision $rev"
  fi

  mkdir -p "$SKILLS_DIR"
  count=0
  for dir in "$tmp/repo/skills"/golang-*; do
    [ -d "$dir" ] || continue
    base="$(basename "$dir")"
    [ "$base" = "zero-anything-go" ] && continue
    dest="$SKILLS_DIR/$base"
    rm -rf "$dest"
    cp -R "$dir" "$dest"
    count=$((count + 1))
  done
  rm -rf "$tmp"
  [ "$count" -gt 0 ] || die "no golang-* skills found at $rev"
  echo "synced $count skill(s) from $name@$rev into .agents/skills"
}

case "$MODE" in
  check)
    check_pins
    ;;
  update)
    update_samber_pin
    sync_samber
    ;;
  sync)
    sync_samber
    ;;
esac
