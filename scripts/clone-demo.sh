#!/usr/bin/env bash
# Materialise the pinned opentelemetry-demo source snapshot used by the proofs.
#
# The published demo images and compose overlays are pinned to 3.1.0, and the mutation
# anchors in this repository are validated against a specific upstream commit. Cloning
# upstream main made CI depend on whatever landed last night, so pin the source commit
# too. Update DEMO_REF deliberately, then rerun the Docker proofs.
set -euo pipefail
Z="$(cd "$(dirname "$0")/.." && pwd)"
DEMO_REPO="${DEMO_REPO:-https://github.com/open-telemetry/opentelemetry-demo.git}"
DEMO_REF="${DEMO_REF:-312df1f4dd3e8e32800bf1be195d85057e0daf20}"
DEMO_DIR="${DEMO_DIR:-$Z/opentelemetry-demo}"

if [ -d "$DEMO_DIR/.git" ]; then
  have="$(git -C "$DEMO_DIR" rev-parse --verify HEAD 2>/dev/null || true)"
  if [ "$have" = "$DEMO_REF" ]; then
    echo "opentelemetry-demo already at $DEMO_REF"
    exit 0
  fi
  echo "opentelemetry-demo at ${have:-unknown}; expected $DEMO_REF" >&2
  echo "remove $DEMO_DIR or check out $DEMO_REF manually" >&2
  exit 1
fi
if [ -e "$DEMO_DIR" ]; then
  echo "$DEMO_DIR exists but is not a git checkout" >&2
  exit 1
fi

git init --quiet "$DEMO_DIR"
git -C "$DEMO_DIR" remote add origin "$DEMO_REPO"
git -C "$DEMO_DIR" fetch --quiet --depth 1 origin "$DEMO_REF"
git -C "$DEMO_DIR" checkout --quiet --detach FETCH_HEAD
echo "opentelemetry-demo at $DEMO_REF"
