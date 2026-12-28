#!/usr/bin/env bash
# Does the gate catch a WRONG TOTAL? This is the blind spot the migration loop exposed.
#
# Background: when the loop reconstructed checkout's logic, "forgot to multiply by
# quantity" passed the gate. Investigation found why — the checkout response carries the
# items and the shipping cost but NOT the order total, and the mail body and Kafka event
# carry per-item costs, not the sum. The total appears in exactly one place: the charge
# request to the payment service, which was not being observed.
#
# So this script checks two things:
#   1. with a payment double in place, the total is part of the baseline
#   2. a total computed without the quantity multiplier turns the gate red
#
# Phase 3 is the whole point: before the payment double existed, that mutation was invisible.
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$Z" || exit 1
fail=0

restore_ok () {
  cp /tmp/pay-ok.go services/checkout/internal/logic/checkout.go 2>/dev/null || true
}

trap 'restore_ok' EXIT

echo "=== 1. bring up the chain with cart/currency/payment doubles ==="
bash "$Z/scripts/up-grpc-doubles.sh" >/dev/null 2>&1
sleep 3
echo "payment double: $(docker inspect payment --format '{{json .Config.Cmd}}' 2>/dev/null | head -c 90)"

echo
echo "=== 2. the baseline must contain the charge amount ==="
if [ ! -f out/baseline-pay.json ]; then
  echo "no baseline-pay.json; recording"
  rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
  ./bin/za-gate --record --topology testdata/topology.json \
    --cases testdata/cases.json --baseline out/baseline-pay.json > /tmp/pay-rec.log 2>&1
  rc=$?
  tail -4 /tmp/pay-rec.log
  [ $rc -ne 0 ] && { echo "RESULT: recording failed"; exit 1; }
fi

python3 - <<'PY'
import json
b = json.load(open("out/baseline-pay.json"))
amounts = []
for c in b:
    for s in c["signals"]:
        if "PaymentService/Charge" in s["key"]:
            amounts.append((c["case_id"], s["value"][:80]))
for case, v in amounts:
    print(f"  {case}: {v}")
if not amounts:
    print("  RESULT: NO charge amount in the baseline — a wrong total is invisible")
    raise SystemExit(1)
print(f"\n  charge amounts captured: {len(amounts)}")
PY
if [ $? -ne 0 ]; then fail=1; fi

echo
echo "=== 3. clean re-check must be green ==="
cp services/checkout/internal/logic/checkout.go /tmp/pay-ok.go
rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
./bin/za-gate --check --topology testdata/topology.json \
  --cases testdata/cases.json --baseline out/baseline-pay.json \
  --verdict out/v-total-clean.json > /tmp/total-clean.log 2>&1
echo "clean exit=$? $(grep 'cases green' /tmp/total-clean.log)"

echo
echo "=== 4. drop the quantity multiplier: must go red on the charge amount ==="
sed -i 's|multPrice := multiply(it.GetCost(), uint32(it.GetItem().GetQuantity()))|multPrice := it.GetCost()|' \
  services/checkout/internal/logic/checkout.go
if ! grep -q "multPrice := it.GetCost()" services/checkout/internal/logic/checkout.go; then
  echo "RESULT: mutation not applied — the multiply call anchor changed"
  fail=1
elif go build ./... > /tmp/total-build.log 2>&1; then
  bash "$Z/scripts/build.sh" >/dev/null 2>&1
  bash "$Z/scripts/up-zero-checkout.sh" >/dev/null 2>&1
  sleep 7
  rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
  ./bin/za-gate --check --topology testdata/topology.json \
    --cases testdata/cases.json --baseline out/baseline-pay.json \
    --verdict out/v-total-mut.json > /tmp/total-mut.log 2>&1
  mut_rc=$?
  echo "mutant exit=$mut_rc"
  grep -E "^FAIL|amount" /tmp/total-mut.log | head -6

  if [ "$mut_rc" -ne 0 ] && grep -q "PaymentService/Charge" /tmp/total-mut.log; then
    echo "RESULT: wrong total CAUGHT via the charge request"
  else
    echo "RESULT: wrong total MISSED, or caught only incidentally"
    fail=1
  fi
else
  echo "RESULT: the mutated build did not compile"
  head -5 /tmp/total-build.log
  fail=1
fi

echo
echo "restoring the correct implementation"
restore_ok
go build ./... >/dev/null 2>&1
bash "$Z/scripts/build.sh" >/dev/null 2>&1
bash "$Z/scripts/up-zero-checkout.sh" >/dev/null 2>&1
sleep 5

if [ $fail -eq 0 ]; then
  echo "OVERALL: PASS — the order total is observed and a wrong one is caught"
else
  echo "OVERALL: FAIL"
fi
exit $fail
