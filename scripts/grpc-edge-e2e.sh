#!/usr/bin/env bash
# Prove the gRPC edge is observable AND that a changed ARGUMENT is caught.
#
# This is the capability the earlier build lacked. Before the gRPC doubles, only the
# final response and the HTTP edges were compared, so a migration that changed what was
# SENT to cart or currency while the response stayed identical passed silently — the
# most common defect a repartition produces.
#
# Three properties:
#   1. the baseline records gRPC edges (cart GetCart, currency Convert)
#   2. a clean re-check is green (the doubles introduce no false positive)
#   3. a mutated gRPC argument turns the gate red
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$Z" || exit 1
fail=0

bring_up () {
  # $1 = cart mutation. Checkout is recreated last so it resolves the doubles fresh.
  export DOUBLE_CART_MUTATION="${1:-}"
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
}

echo "=== 0. bring up the chain with gRPC doubles ==="
bash "$Z/scripts/up-grpc-doubles.sh" >/dev/null 2>&1
sleep 2
echo "cart entries in topology: $(grep -c '"cart GRPC' testdata/topology.json)"

echo
echo "=== 1. record baseline (gRPC doubles forwarding faithfully) ==="
bring_up ""
rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
./bin/za-gate --record --topology testdata/topology.json \
  --cases testdata/cases.json --baseline out/baseline-grpc.json > /tmp/grpc-rec.log 2>&1
rec_rc=$?
tail -5 /tmp/grpc-rec.log
if [ "$rec_rc" -ne 0 ]; then
  echo "RESULT: recording failed (exit $rec_rc)"
  exit 1
fi

echo
echo "=== 2. which edges did the baseline capture? ==="
python3 - <<'PY'
import json
b = json.load(open("out/baseline-grpc.json"))
keys = sorted({s["key"] for c in b for s in c["signals"] if s["surface"] == "downstream_http"})
for k in keys:
    print("  ", k)
grpc_keys = [k for k in keys if "GRPC" in k]
print(f"\n  gRPC edges observed: {len(grpc_keys)}")
if not grpc_keys:
    print("  RESULT: NO gRPC edge observed — the doubles are not on the path")
    raise SystemExit(1)
PY
if [ $? -ne 0 ]; then fail=1; fi

echo
echo "=== 3. clean re-check must be green ==="
rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
./bin/za-gate --check --topology testdata/topology.json \
  --cases testdata/cases.json --baseline out/baseline-grpc.json \
  --verdict out/v-grpc-clean.json > /tmp/grpc-clean.log 2>&1
clean_rc=$?
echo "clean check exit=$clean_rc $(grep 'cases green' /tmp/grpc-clean.log)"
if [ "$clean_rc" -ne 0 ]; then
  echo "  the doubles introduce a false positive:"
  grep -A3 FAIL /tmp/grpc-clean.log | head -8
  fail=1
fi

echo
echo "=== 4. mutate the GetCart ARGUMENT (response stays normal) ==="
bring_up "cart-wrong-args"
rm -f journal/journal.jsonl; touch journal/journal.jsonl; chmod 666 journal/journal.jsonl
./bin/za-gate --check --topology testdata/topology.json \
  --cases testdata/cases.json --baseline out/baseline-grpc.json \
  --verdict out/v-grpc-mut.json > /tmp/grpc-mut.log 2>&1
mut_rc=$?
echo "mutant check exit=$mut_rc"
grep -E "FAIL|CHANGED.*cart|edge checkout" /tmp/grpc-mut.log | head -6

if [ "$mut_rc" -ne 0 ]; then
  echo "RESULT: changed gRPC argument CAUGHT"
else
  echo "RESULT: changed gRPC argument MISSED — the gate cannot see gRPC arguments"
  fail=1
fi

echo
echo "restoring faithful doubles"
bring_up ""

echo
if [ $fail -eq 0 ]; then
  echo "OVERALL: PASS — gRPC edges are observable and behavioural"
else
  echo "OVERALL: FAIL"
fi
exit $fail
