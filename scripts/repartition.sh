#!/usr/bin/env bash
# Repartition verification: prove that merging two services into one changed
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
# nothing a client can see, and that the gate did not go blind in the process.
#
#   split topology    shipping (Rust) --HTTP--> quote (PHP)     2 services
#   merged topology   logistics (go-zero)                       1 service
#
# Three phases:
#   1. split topology, record the baseline from the ORIGINALS
#   2. merged topology, gate it — the internal hop must be reported as an
#      accepted removal and everything client-facing must match
#   3. merged topology with pricing deliberately wrong — the accepted-removal
#      exemption must NOT hide a real defect
#
# Phase 3 is the point. An exemption that suppresses genuine failures is worse
# than no exemption: it makes a green verdict meaningless.
set -u
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$(cd "$(dirname "$0")/.." && pwd)" || exit 1

ok=0
fail=0
check () { if [ "$1" = 0 ]; then ok=$((ok+1)); else fail=$((fail+1)); fi; }

note () { printf '%s\n' "$*"; }

note "=============================================================="
note "PHASE 1: split topology (shipping Rust + quote PHP), record baseline"
note "=============================================================="
bash "$Z/scripts/up-checkout.sh" >/dev/null 2>&1
for _ in $(seq 1 30); do docker port checkout 5050/tcp >/dev/null 2>&1 && break; sleep 1; done
bash "$Z/scripts/up-doubles.sh" >/dev/null 2>&1
export DOUBLE_QUOTE_MUTATION=""
export DOUBLE_MAIL_MUTATION=""
docker compose -f opentelemetry-demo/compose.yaml \
  -f deploy/kafka-overlay.yaml -f deploy/zero-override.yaml -f deploy/doubles-overlay.yaml \
  up -d --no-deps --force-recreate quote email >/dev/null 2>&1
sleep 3

rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
"$Z/bin/za-gate" --record --topology "$Z/testdata/topology-original.json" \
  --cases "$Z/testdata/cases.json" --baseline "$Z/out/baseline-split.json" >/tmp/rp-rec.log 2>&1
rec_rc=$?
check "$rec_rc"
note "record baseline: exit=$rec_rc"
grep -o "quote POST /getquote" "$Z/out/baseline-split.json" >/dev/null && note "baseline contains the shipping->quote hop (as expected before the merge)"

note ""
note "=============================================================="
note "PHASE 2: merged topology (logistics), gate against the split baseline"
note "=============================================================="
bash "$Z/scripts/up-merged.sh" >/dev/null 2>&1
sleep 4
note "quote containers running: $(docker ps --filter name=quote --format '{{.Names}}' | wc -l) (must be 0)"
note "shipping entrypoint: $(docker inspect shipping --format '{{json .Config.Entrypoint}}')"

for i in 1 2 3; do
  rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
  "$Z/bin/za-gate" --check --topology "$Z/testdata/topology-original.json" \
    --cases "$Z/testdata/cases.json" --baseline "$Z/out/baseline-split.json" \
    --expected-removals "$Z/expected-removals.json" \
    --verdict "out/v-rp-merged-$i.json" >"/tmp/rp-merged-$i.log" 2>&1
  code=$?
  check $code
  note "merged check $i: exit=$code $(grep 'cases green' "/tmp/rp-merged-$i.log")"
done
note ""
note "accepted removals reported:"
grep -c "accepted removal" /tmp/rp-merged-1.log | xargs -I{} echo "  {} occurrence(s)"

note ""
note "=============================================================="
note "PHASE 3: merged topology with WRONG pricing, gate must still fail"
note "=============================================================="
cp services/logistics/etc/logistics.yaml /tmp/rp-logistics.bak
sed -i 's/CostPerItem: 8.99/CostPerItem: 9.00/' services/logistics/etc/logistics.yaml
cp services/logistics/etc/logistics.yaml bin/logistics.yaml
docker restart shipping >/dev/null 2>&1
sleep 5

rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
"$Z/bin/za-gate" --check --topology "$Z/testdata/topology-original.json" \
  --cases "$Z/testdata/cases.json" --baseline "$Z/out/baseline-split.json" \
  --expected-removals "$Z/expected-removals.json" \
  --verdict out/v-rp-mutant.json >/tmp/rp-mutant.log 2>&1
code=$?
note "mutant gate exit=$code"
head -6 /tmp/rp-mutant.log

# A non-zero exit is required here; report it as a PASS of the harness.
if [ "$code" != 0 ]; then
  note "RESULT repartition-mutant: CAUGHT (the exemption did not hide the defect)"
  ok=$((ok+1))
else
  note "RESULT repartition-mutant: MISSED — an accepted removal swallowed a real defect"
  fail=$((fail+1))
fi

cp /tmp/rp-logistics.bak services/logistics/etc/logistics.yaml
cp services/logistics/etc/logistics.yaml bin/logistics.yaml
docker restart shipping >/dev/null 2>&1
sleep 4

note ""
note "=============================================================="
note "SUMMARY"
note "=============================================================="
python3 - <<'PY'
import glob, json, os
rows = []
for path in sorted(glob.glob("out/v-rp-merged-*.json")):
    vs = json.load(open(path))
    green = sum(1 for v in vs if v["green"])
    acc = sum(len(v.get("accepted_removals") or []) for v in vs)
    rows.append((os.path.basename(path), green, len(vs), acc))
for name, green, total, acc in rows:
    print(f"  {name}: {green}/{total} green, {acc} accepted removal(s)")
mut = json.load(open("out/v-rp-mutant.json"))
red = sum(1 for v in mut if not v["green"])
print(f"  v-rp-mutant.json: {red}/{len(mut)} red (defect caught)")
allok = all(g == t for _, g, t, _ in rows) and red > 0
print()
print("OVERALL:", "PASS" if allok else "FAIL")
PY
