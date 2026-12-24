#!/usr/bin/env bash
# End-to-end: prove the gate AND the migration on the same chain.
Z="$(cd "$(dirname "$0")/.." && pwd)"
#
#   phase 1  original checkout, clean baseline + 3 gated re-checks (soundness)
#   phase 2  original checkout, 3 planted mutants (power)
#   phase 3  go-zero checkout swapped in, gated 3 times against the SAME baseline
#
# Phase 3 is the deliverable: the baseline was recorded from the original, so a
# green verdict there means the rewrite is behaviourally identical, judged by
# something that never read its source.
set -u
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$(cd "$(dirname "$0")/.." && pwd)" || exit 1

ok=0
fail=0
note () { printf '%s\n' "$*"; }
check () { if [ "$1" = 0 ]; then ok=$((ok+1)); else fail=$((fail+1)); fi; }

note "=============================================================="
note "PHASE 1: original checkout, soundness"
note "=============================================================="
bash "$Z/scripts/up-checkout.sh" >/dev/null 2>&1
# Wait for the entry point to actually answer: recreating checkout takes a few
# seconds and the gate resolves ports from the running container, so a check that
# starts too early fails with exit 2 ("checkout or cart is not running"), which
# looks like a gate defect rather than a timing one.
for _ in $(seq 1 30); do
  if docker port checkout 5050/tcp >/dev/null 2>&1 && \
     docker port cart 7070/tcp >/dev/null 2>&1; then
    break
  fi
  sleep 1
done
# The doubles must be in place BEFORE recording, or the baseline has no
# downstream_http signals and every later run reports them as EXTRA. This was a
# real defect in the first version of this script: up-checkout.sh recreates
# quote/email as the upstream images, which silently removes the journal.
bash "$Z/scripts/up-doubles.sh" >/dev/null 2>&1
# A mutation left over from an interrupted earlier run would poison the
# baseline: the first e2e attempt recorded quote=9 (the off-by-one mutant) as
# the ORIGINAL behaviour, and every clean run then failed. Force the doubles to
# a known-clean state before recording, and assert the quote contract.
export DOUBLE_QUOTE_MUTATION=""
export DOUBLE_MAIL_MUTATION=""
docker compose -f opentelemetry-demo/compose.yaml \
  -f deploy/kafka-overlay.yaml -f deploy/zero-override.yaml -f deploy/doubles-overlay.yaml \
  up -d --no-deps --force-recreate quote email >/dev/null 2>&1
sleep 3
QP=$(docker port quote 8090/tcp | head -1 | sed 's/.*://')
quote_probe=$(curl -s --noproxy '*' -X POST -H 'Content-Type: application/json' \
  -d '{"numberOfItems":2}' "http://127.0.0.1:$QP/getquote")
if [ "$quote_probe" != "17.98" ]; then
  note "ABORT: quote double is not in its clean state (got '$quote_probe', want '17.98')."
  note "A leftover mutation would be recorded as the original's behaviour."
  exit 1
fi
note "quote double clean: $quote_probe"
for i in 1 2 3; do
  rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
  if [ "$i" = 1 ]; then
    "$Z/bin/za-gate" --record --cases "$Z/testdata/cases.json" --baseline out/baseline-e2e.json >/tmp/e2e-rec.log 2>&1
    check $?
    note "record baseline: exit=$?"
  fi
  "$Z/bin/za-gate" --check --cases "$Z/testdata/cases.json" --baseline out/baseline-e2e.json \
    --verdict "out/v-e2e-orig-$i.json" >"/tmp/e2e-orig-$i.log" 2>&1
  code=$?
  check $code
  note "original check $i: exit=$code $(grep 'cases green' "/tmp/e2e-orig-$i.log")"
done

note ""
note "=============================================================="
note "PHASE 2: original checkout, planted mutants"
note "=============================================================="
bash "$Z/scripts/run-mutants.sh" >/tmp/e2e-mut.log 2>&1
grep '^RESULT' /tmp/e2e-mut.log | while read -r line; do
  note "$line"
  case "$line" in *CAUGHT*) : ;; *) exit 1 ;; esac
done
check $?

note ""
note "=============================================================="
note "PHASE 3: go-zero checkout, gated against the original's baseline"
note "=============================================================="
bash "$Z/scripts/up-zero-checkout.sh" >/dev/null 2>&1
for _ in $(seq 1 30); do
  docker port checkout 5050/tcp >/dev/null 2>&1 && break
  sleep 1
done
# Re-assert the doubles AND their clean state: run-mutants.sh restores them, but
# an interrupted run can leave a mutation behind and it would blame the rewrite.
# The variables are EXPORTED because `VAR=x docker compose` does not reach
# compose's ${VAR} interpolation.
export DOUBLE_QUOTE_MUTATION=""
export DOUBLE_MAIL_MUTATION=""
docker compose -f opentelemetry-demo/compose.yaml \
  -f deploy/kafka-overlay.yaml -f deploy/zero-override.yaml -f deploy/doubles-overlay.yaml \
  up -d --no-deps --force-recreate quote email >/dev/null 2>&1
sleep 6
for i in 1 2 3; do
  rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
  "$Z/bin/za-gate" --check --cases "$Z/testdata/cases.json" --baseline out/baseline-e2e.json \
    --verdict "out/v-e2e-zero-$i.json" >"/tmp/e2e-zero-$i.log" 2>&1
  code=$?
  check $code
  note "go-zero check $i: exit=$code $(grep 'cases green' "/tmp/e2e-zero-$i.log")"
done

note ""
note "=============================================================="
note "SUMMARY"
note "=============================================================="
python3 - <<'PY'
import glob, json, os
rows = []
for path in sorted(glob.glob("out/v-e2e-*.json")):
    vs = json.load(open(path))
    green = sum(1 for v in vs if v["green"])
    rows.append((os.path.basename(path), green, len(vs)))
for name, green, total in rows:
    print(f"  {name}: {green}/{total} green")
allgreen = all(g == t for _, g, t in rows)
print()
print("OVERALL:", "PASS" if allgreen else "FAIL")
PY
