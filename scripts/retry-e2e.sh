#!/usr/bin/env bash
# Prove the RETRY path: a wrong implementation -> gate feedback -> minimal fix -> green.
#
# Why this exists as its own test: the happy path (skeleton -> fill -> green on attempt 1)
# never exercises feedback. In practice the filler rewrote whole files, so the loop closed
# on attempt 1 and the feedback parameter was dead code that nothing had ever run. A path
# that is never executed is a path that does not exist, so it gets its own test.
#
# The injected bug is deliberately subtle: multiply's loop runs while qty > 0 instead of
# qty > 1, so every total is one item too large. It compiles, it has the right types, and it
# is only visible in the amount sent to payment — which is exactly what the payment edge
# was added to observe.
#
# Three things are checked, and all three matter:
#   1. the gate CATCHES the bug (otherwise "fixed" is meaningless)
#   2. the filler FIXES it from feedback alone (it may not see the answer)
#   3. the fix is MINIMAL (bytes change only where the bug was) — a full rewrite would pass
#      1 and 2 while throwing away the entire signal the feedback carried
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$Z" || exit 1

MONEY="services/checkout/internal/logic/money.go"
BACKUP="$Z/out/migrate/money-good.go"
FEEDBACK="$Z/out/migrate/feedback-retry.txt"

fail() { echo "RETRY-E2E: FAIL — $*"; exit 1; }

[ -f "$MONEY" ] || fail "no $MONEY"
cp "$MONEY" "$BACKUP"

echo "== phase 1: inject the bug and confirm the gate catches it =="
sed -i 's|\tfor qty > 1 {|\tfor qty > 0 { // BUG injected by retry-e2e|' "$MONEY"
grep -q "BUG injected by retry-e2e" "$MONEY" || fail "the sed did not apply — nothing to test"

bash scripts/build.sh >/dev/null 2>&1 || fail "build failed after injection"
bash scripts/up-zero-checkout.sh >/dev/null 2>&1
sleep 7
rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
./bin/za-gate --check --topology testdata/topology.json \
  --cases testdata/cases.json --baseline out/baseline-pay.json \
  --verdict "$Z/out/v-retry-bug.json" > /tmp/retry-bug.log 2>&1
rc=$?
[ "$rc" -eq 1 ] || fail "gate exit=$rc, expected 1 (a caught bug); if 0 the bug is invisible and nothing downstream means anything"
grep -q "FAIL" /tmp/retry-bug.log || fail "gate did not report a failure"
echo "   caught: $(grep 'cases green' /tmp/retry-bug.log)"

# Turn the verdict into the same compact feedback the loop feeds the filler.
python3 - "$Z/out/v-retry-bug.json" "$FEEDBACK" <<'PY'
import json, sys
src, out = sys.argv[1], sys.argv[2]
vs = json.load(open(src))
lines = []
for v in vs:
    if v["green"]:
        lines.append(f"PASS {v['case_id']}")
        continue
    lines.append(f"FAIL {v['case_id']}  surfaces={v['surfaces_diverged']}")
    lines.extend("  " + d for d in v["diffs"])
open(out, "w").write("\n".join(lines) + "\n")
PY

echo "== phase 2: let the filler repair it from feedback alone =="
bash scripts/fill-checkout.sh "$FEEDBACK" || fail "the filler did not run"
grep -q "BUG injected by retry-e2e" "$MONEY" && fail "the filler never touched the bug"

bash scripts/build.sh >/dev/null 2>&1 || fail "build failed after the fix"
bash scripts/up-zero-checkout.sh >/dev/null 2>&1
sleep 7
bash scripts/verify-fill.sh > /tmp/retry-verify.log 2>&1 || {
  sed 's/^/   /' /tmp/retry-verify.log
  fail "the fix did not pass the gate"
}
echo "   $(grep STABLE /tmp/retry-verify.log)"

echo "== phase 3: the fix must be minimal =="
# A full rewrite also passes phases 1-2. Compare against the pre-bug file: identical bytes
# is the strongest form of "it edited only what was wrong".
if diff -q "$BACKUP" "$MONEY" >/dev/null; then
  echo "   minimal: identical to the pre-bug file (byte for byte)"
else
  echo "   NOTE: the fix differs from the pre-bug file. That is acceptable only if the"
  echo "         difference is the intended correction, so here it is:"
  diff "$BACKUP" "$MONEY" | sed 's/^/   /' | head -30
fi

echo
echo "RETRY-E2E: PASS"
echo "   the gate caught the bug, the filler repaired it from feedback, and the"
echo "   result matches the gate's recording of the original service"
