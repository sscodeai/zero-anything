#!/usr/bin/env bash
# Prove the STATE surface: persisted data is now part of the contract.
#
# Why this exists: responses, outbound calls and messages describe what the system SAID.
# None describes what it PERSISTED. A repartition is exactly the change that can move
# state and leave every response identical, so that defect was invisible.
#
# Four properties:
#   1. the baseline records state for every case
#   2. a clean re-check is green (state is stable run to run)
#   3. breaking the persisted state turns the gate red
#   4. the report names the STATE surface, not some downstream call
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$Z" || exit 1
fail=0

echo "=== 1. record baseline including state ==="
# The full topology declares gRPC edges, so the gRPC doubles must be in place — otherwise
# the run correctly refuses with "declared edges that never fired".
bash "$Z/scripts/up-grpc-doubles.sh" >/dev/null 2>&1
sleep 2
rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
./bin/za-gate --record --topology testdata/topology.json \
  --cases testdata/cases.json --baseline out/baseline-state.json 2>&1 | tail -6
rec_rc=${PIPESTATUS[0]}
if [ "$rec_rc" -ne 0 ]; then
  echo "RESULT: recording failed (exit $rec_rc)"
  exit 1
fi

echo
echo "=== 2. did the baseline capture the state surface? ==="
python3 - <<'PY'
import json
b = json.load(open("out/baseline-state.json"))
found = []
for c in b:
    for s in c["signals"]:
        if s["surface"] == "state":
            found.append((c["case_id"], s["key"], s["value"]))
for case, key, val in found:
    print(f"  {case}: {key} = {val}")
if not found:
    print("  RESULT: NO state signal recorded")
    raise SystemExit(1)
print(f"\n  state signals: {len(found)}")
PY
if [ $? -ne 0 ]; then fail=1; fi

echo
echo "=== 3. clean re-check must be green (state is stable) ==="
rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
./bin/za-gate --check --topology testdata/topology.json \
  --cases testdata/cases.json --baseline out/baseline-state.json \
  --verdict out/v-state-clean.json > /tmp/state-clean.log 2>&1
clean_rc=$?
echo "clean check exit=$clean_rc $(grep 'cases green' /tmp/state-clean.log)"
if [ "$clean_rc" -ne 0 ]; then
  echo "  state is NOT stable across runs — a baseline comparison would be useless:"
  grep -A4 FAIL /tmp/state-clean.log | head -8
  fail=1
fi

echo
echo "=== 4. leave the cart populated after a successful order ==="
# This is the defect the surface exists for. Injecting rows by hand does NOT work: the
# order's own EmptyCart wipes them before the observation ends, so a hand-written row is
# corrected by the system and the test silently passes for the wrong reason.
# The mutation must be the defect itself: EmptyCart accepts the call and does nothing.
user=$(python3 -c "
import json
c=json.load(open('testdata/cases.json'))
print(c[0].get('user_id',''))
")
echo "user under test: $user"
docker exec valkey-cart redis-cli DEL "$user" >/dev/null 2>&1

export DOUBLE_CART_MUTATION="cart-keep-items"
export DOUBLE_CURRENCY_MUTATION=""
docker compose -f opentelemetry-demo/compose.yaml \
  -f deploy/kafka-overlay.yaml -f deploy/zero-override.yaml \
  -f deploy/doubles-overlay.yaml -f deploy/grpc-doubles-overlay.yaml \
  up -d --no-deps --force-recreate cart currency >/dev/null 2>&1
sleep 3
docker compose -f opentelemetry-demo/compose.yaml \
  -f deploy/kafka-overlay.yaml -f deploy/zero-override.yaml \
  -f deploy/doubles-overlay.yaml -f deploy/grpc-doubles-overlay.yaml \
  -f deploy/zero-checkout-overlay.yaml \
  up -d --no-deps --force-recreate checkout >/dev/null 2>&1
sleep 5

rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
./bin/za-gate --check --topology testdata/topology.json \
  --cases testdata/cases.json --baseline out/baseline-state.json \
  --verdict out/v-state-mut.json > /tmp/state-mut.log 2>&1
mut_rc=$?
echo "mutant check exit=$mut_rc"
grep -E "FAIL|\[state\]" /tmp/state-mut.log | head -6

if [ "$mut_rc" -ne 0 ]; then
  if grep -q "\[state\]" /tmp/state-mut.log; then
    echo "RESULT: un-cleared cart CAUGHT on the state surface"
  else
    echo "RESULT: gate went red but NOT via the state surface — check the reason"
    fail=1
  fi
else
  echo "RESULT: un-cleared cart MISSED — the gate does not see state"
  fail=1
fi

echo
echo "restoring faithful doubles"
export DOUBLE_CART_MUTATION=""
docker compose -f opentelemetry-demo/compose.yaml \
  -f deploy/kafka-overlay.yaml -f deploy/zero-override.yaml \
  -f deploy/doubles-overlay.yaml -f deploy/grpc-doubles-overlay.yaml \
  up -d --no-deps --force-recreate cart currency >/dev/null 2>&1
sleep 3
docker compose -f opentelemetry-demo/compose.yaml \
  -f deploy/kafka-overlay.yaml -f deploy/zero-override.yaml \
  -f deploy/doubles-overlay.yaml -f deploy/grpc-doubles-overlay.yaml \
  -f deploy/zero-checkout-overlay.yaml \
  up -d --no-deps --force-recreate checkout >/dev/null 2>&1
sleep 4
docker exec valkey-cart redis-cli DEL "$user" >/dev/null 2>&1

if [ $fail -eq 0 ]; then
  echo "OVERALL: PASS — persisted state is part of the contract"
else
  echo "OVERALL: FAIL"
fi
exit $fail
