#!/usr/bin/env bash
# The migration loop: skeleton -> FILLER writes logic -> JUDGE gates it -> retry on red.
#
# This is the layer that turns "a gate that can tell you if a migration is correct" into
# "a pipeline that performs the migration". The division of labour is the whole point:
#
#   the filler  sees the ORIGINAL source, the skeleton, and the last gate diff
#   the judge   sees only behaviour, never the source
#
# Because the two never share context, a green result cannot be the filler pleasing the
# judge. That independence is what makes the result mean something.
#
# Each round:
#   1. FILL     pi reconstructs the logic from the original service (+ last feedback)
#   2. BUILD    a compile failure is a result, and is fed to the next round
#   2c. QUALITY advisory lint/vet findings are appended to feedback, never gated
#   3. DEPLOY   swap in the go-zero service
#   4. GATE     compare behaviour against the original's baseline
#   5. FEEDBACK turn the verdict into a compact diff for the next round, or stop on green
#
# Usage: migrate-loop.sh [max-attempts] [--keep]
#   --keep  don't reset the skeleton first (resume a partial run)
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$Z" || exit 1

MAX_ATTEMPTS=3
KEEP=0
for a in "$@"; do
  case "$a" in
    --keep) KEEP=1 ;;
    *) MAX_ATTEMPTS="$a" ;;
  esac
done

ROUND_DIR="$Z/out/migrate"
mkdir -p "$ROUND_DIR"
SKELETON="$Z/testdata/skeleton"

echo "=============================================================="
echo " migration loop"
echo "   filler: pi, reading $Z/opentelemetry-demo/src/checkout"
echo "   judge:  za-gate, comparing behaviour only"
echo "   attempts: $MAX_ATTEMPTS"
echo "=============================================================="

# Reset to the skeleton unless resuming. This is what makes the run a real test: every
# loop starts from "no behaviour at all", not from a half-finished implementation.
if [ "$KEEP" -eq 0 ]; then
  if [ ! -d "$SKELETON" ]; then
    echo "ABORT: no skeleton snapshot at $SKELETON"
    echo "       create it with: mkdir -p testdata/skeleton && cp -r services/checkout/internal/logic testdata/skeleton/"
    exit 2
  fi
  rm -rf services/checkout/internal/logic
  cp -R "$SKELETON/logic" services/checkout/internal/logic
  echo "reset to skeleton ($(find services/checkout/internal/logic -name '*.go' | wc -l) file(s))"
fi
echo

FEEDBACK=""
for attempt in $(seq 1 "$MAX_ATTEMPTS"); do
  echo "--- attempt $attempt/$MAX_ATTEMPTS -------------------------------"

  # 1. FILL
  echo "[1] fill"
  if ! bash "$Z/scripts/fill-checkout.sh" "$FEEDBACK"; then
    echo "    the filler failed to run; stopping"
    exit 3
  fi

  # 2. BUILD
  echo "[2] build"
  if ! go build ./services/checkout/... > "$ROUND_DIR/build-$attempt.log" 2>&1; then
    echo "    BUILD FAILED — this is feedback, not a gate result"
    head -12 "$ROUND_DIR/build-$attempt.log" | sed 's/^/    /'
    cp "$ROUND_DIR/build-$attempt.log" "$ROUND_DIR/feedback-$attempt.txt"
    FEEDBACK="$ROUND_DIR/feedback-$attempt.txt"
    continue
  fi
  echo "    ok"

  # 2b. FORMAT — the behavioural gate cannot see formatting, so a run can be green and
  # still leave the tree failing `make fmt`. Fix it here rather than letting it surface
  # later as an unrelated CI failure.
  if [ -n "$(gofmt -l services/checkout/internal/logic/)" ]; then
    echo "    gofmt: fixing $(gofmt -l services/checkout/internal/logic/ | tr '\n' ' ')"
    gofmt -w services/checkout/internal/logic/
  fi

  # 2c. QUALITY — advisory findings for the next attempt. This is deliberately
  # non-blocking and kept out of the gate verdict: style checks must never trade
  # away observable behaviour fidelity.
  QUALITY_LOG="$ROUND_DIR/quality-$attempt.txt"
  : > "$QUALITY_LOG"
  if command -v golangci-lint >/dev/null 2>&1; then
    golangci-lint run ./services/checkout/... >> "$QUALITY_LOG" 2>&1 || true
  fi
  go vet ./services/checkout/... >> "$QUALITY_LOG" 2>&1 || true

  # 3. DEPLOY
  echo "[3] deploy"
  if ! bash "$Z/scripts/build.sh" > "$ROUND_DIR/deploy-$attempt.log" 2>&1; then
    echo "    binary build failed"
    head -10 "$ROUND_DIR/deploy-$attempt.log" | sed 's/^/    /'
    exit 3
  fi
  bash "$Z/scripts/up-zero-checkout.sh" >/dev/null 2>&1
  sleep 7

  # 4. GATE
  echo "[4] gate"
  rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
  ./bin/za-gate --check \
    --topology "$Z/testdata/topology.json" \
    --cases "$Z/testdata/cases.json" \
    --baseline "$Z/out/baseline-pay.json" \
    --verdict "$ROUND_DIR/verdict-$attempt.json" \
    > "$ROUND_DIR/gate-$attempt.log" 2>&1
  rc=$?

  if [ "$rc" -eq 0 ]; then
    echo "    GREEN"
    echo
    echo "=============================================================="
    echo " MIGRATION COMPLETE on attempt $attempt"
    echo " the filler reconstructed the logic and matched the original"
    echo " verdicts: $ROUND_DIR/verdict-$attempt.json"
    echo "=============================================================="
    exit 0
  fi

  echo "    RED (exit $rc)"
  # 5. FEEDBACK — which surface diverged and the two values. A bare "it failed" gives the
  # filler nothing to act on; the full log buries the signal in noise.
  python3 - "$ROUND_DIR/verdict-$attempt.json" "$ROUND_DIR/feedback-$attempt.txt" <<'PY'
import json, sys
src, out = sys.argv[1], sys.argv[2]
try:
    vs = json.load(open(src))
except Exception as e:
    open(out, "w").write(f"could not read verdict: {e}\n")
    raise SystemExit(0)
lines = []
for v in vs:
    if v["green"]:
        lines.append(f"PASS {v['case_id']}")
        continue
    lines.append(f"FAIL {v['case_id']}  surfaces={v['surfaces_diverged']}")
    for d in v["diffs"]:
        lines.append("  " + d)
open(out, "w").write("\n".join(lines) + "\n")
print(f"    feedback: {out} ({len(lines)} lines)")
PY
  if [ -s "$QUALITY_LOG" ]; then
    {
      echo
      echo "ADVISORY quality findings (non-blocking; apply only if behaviour stays identical):"
      sed -n '1,20p' "$QUALITY_LOG"
    } >> "$ROUND_DIR/feedback-$attempt.txt"
  fi
  sed -n '1,10p' "$ROUND_DIR/feedback-$attempt.txt" | sed 's/^/    /'
  FEEDBACK="$ROUND_DIR/feedback-$attempt.txt"
done

echo
echo "=============================================================="
echo " NOT CONVERGED after $MAX_ATTEMPTS attempt(s)"
echo " feedback: $ROUND_DIR/feedback-*.txt"
echo " the loop did not close; that is a real result about the"
echo " pipeline, not about the gate"
echo "=============================================================="
exit 1
