#!/usr/bin/env bash
# Enforce per-package unit-test coverage floors from a Go coverage profile.
#
# Usage: scripts/cover-gate.sh [coverage-profile]   (default: out/cover.out)
#
# Floors are regression guards, not aspirational targets: they sit just below the
# current measured coverage for packages that have real unit tests. Service packages
# still rely on Docker acceptance proofs and are not listed here.
set -euo pipefail

PROFILE="${1:-out/cover.out}"
[ -f "$PROFILE" ] || { echo "cover-gate: missing profile $PROFILE" >&2; exit 2; }

THRESHOLDS="
internal/apidraft 85
internal/bigquery 82
internal/descread 95
internal/double 78
internal/gate 66
internal/h2probe 70
internal/infer 75
internal/protodraft 90
services/checkout/internal/logic 65
services/logistics/internal/logic 85
"

SUMMARY="$(mktemp "${TMPDIR:-/tmp}/cover-gate.XXXXXX")"
trap 'rm -f "$SUMMARY"' EXIT

awk -v module="github.com/sscodeai/zero-anything/" '
  $1 == "mode:" { next }
  {
    split($1, loc, ":")
    pkg = loc[1]
    sub(module, "", pkg)
    sub(/\/[^\/]+$/, "", pkg)
    total[pkg] += $2
    if ($3 + 0 > 0) covered[pkg] += $2
  }
  END {
    for (pkg in total) {
      if (total[pkg] > 0) {
        printf "%s %.1f\n", pkg, 100.0 * covered[pkg] / total[pkg]
      }
    }
  }
' "$PROFILE" | sort > "$SUMMARY"

echo "coverage by package:"
cat "$SUMMARY"

failed=0
while read -r pkg floor; do
  [ -n "$pkg" ] || continue
  line="$(grep -E "^${pkg} " "$SUMMARY" || true)"
  if [ -z "$line" ]; then
    echo "MISSING $pkg (minimum ${floor}%)" >&2
    failed=1
    continue
  fi
  actual="${line##* }"
  if awk -v a="$actual" -v f="$floor" 'BEGIN { exit !(a + 0 >= f + 0) }'; then
    echo "ok      $pkg ${actual}% (min ${floor}%)"
  else
    echo "BELOW   $pkg ${actual}% (min ${floor}%)" >&2
    failed=1
  fi
done <<< "$THRESHOLDS"

if [ "$failed" -ne 0 ]; then
  echo "coverage gate: FAILED" >&2
  exit 1
fi
echo "coverage gate: PASS"
