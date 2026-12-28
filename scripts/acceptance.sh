#!/usr/bin/env bash
# Full acceptance run for the gate on the SPLIT topology.
#
# Proves two properties, in order:
#   1. SOUNDNESS  - the gate does not cry wolf: three clean re-checks of the
#                   unmodified chain must all be green.
#   2. POWER      - the gate catches real defects: each planted mutant must turn
#                   the gate red and name the surface that carries the defect.
#
# A gate that passes (1) but fails (2) is useless. A gate that passes (2) but fails
# (1) gets ignored by humans within a week. Both are required.
#
# The topology is asserted first. Running this against the merged topology silently
# turns two mutants into no-ops: once shipping+quote are one service, the quote double
# is not on any path, so mutating it changes nothing and the gate correctly reports
# green. That looks exactly like a gate that missed a defect, and it is a harness bug.
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$Z" || exit 1

echo "###############################################################"
echo "# 0. restore the SPLIT topology (shipping Rust + quote PHP)     #"
echo "###############################################################"
# Remove the gRPC doubles so cart/currency are the real services again. Acceptance runs
# against the topology-original declaration, which does not claim the gRPC edges are
# observable — leaving forwarding doubles in place would make the run inconsistent with
# its own declaration.
docker rm -f cart-real currency-real >/dev/null 2>&1
docker compose -f "$Z/opentelemetry-demo/compose.yaml" rm -sf cart currency >/dev/null 2>&1
docker rm -f cart currency >/dev/null 2>&1

bash "$Z/scripts/up-checkout.sh" >/dev/null 2>&1
for _ in $(seq 1 40); do docker port checkout 5050/tcp >/dev/null 2>&1 && break; sleep 1; done
# cart and currency must be up too: the gate resolves them to reset the cart before each
# case, and a missing container fails the whole run at "cannot resolve cart".
for _ in $(seq 1 40); do
  docker port cart 7070/tcp >/dev/null 2>&1 && docker port currency 7001/tcp >/dev/null 2>&1 && break
  sleep 1
done
if ! docker port cart 7070/tcp >/dev/null 2>&1; then
  echo "ABORT: cart is not running after up-checkout.sh; the gate cannot reset carts."
  docker ps -a --filter name=cart --format '{{.Names}} {{.Status}}'
  exit 1
fi
# Force the doubles to a clean state BEFORE starting them. An interrupted mutant run
# leaves the previous mutation in the container's command line, and compose will happily
# reuse it if the variable is unset — the result is a "baseline" recorded against a
# deliberately broken system, which then fails every later comparison.
export DOUBLE_QUOTE_MUTATION=""
export DOUBLE_MAIL_MUTATION=""
export DOUBLE_CART_MUTATION=""
export DOUBLE_CURRENCY_MUTATION=""
bash "$Z/scripts/up-doubles.sh" >/dev/null 2>&1
# Wait for BOTH doubles to actually answer before recording. A fixed sleep is not enough:
# the containers report "started" before their listeners bind, and the first case then
# records no outbound edge — which the per-case surface check correctly rejects, but only
# after a wasted run.
for _ in $(seq 1 30); do
  ok=1
  qp=$(docker port quote 8090/tcp 2>/dev/null | head -1 | sed 's/.*://')
  ep=$(docker port email 6060/tcp 2>/dev/null | head -1 | sed 's/.*://')
  [ -n "$qp" ] && ! curl -sf --noproxy '*' -X POST -H 'Content-Type: application/json' \
      -d '{"numberOfItems":1}' "http://127.0.0.1:$qp/getquote" >/dev/null 2>&1 && ok=0
  [ -n "$ep" ] && ! curl -sf --noproxy '*' -X POST -H 'Content-Type: application/json' \
      -d '{"email":"probe@example.com","order":{}}' \
      "http://127.0.0.1:$ep/send_order_confirmation" >/dev/null 2>&1 && ok=0
  [ -n "$qp" ] && [ -n "$ep" ] && [ "$ok" -eq 1 ] && break
  sleep 1
done
ep=$(docker inspect shipping --format '{{json .Config.Entrypoint}}' 2>/dev/null)
if [ "$ep" = '["/zero/logistics"]' ]; then
  echo "ABORT: shipping is the merged logistics service; acceptance must run on the split topology."
  echo "       Run scripts/repartition.sh for the merged case instead."
  exit 1
fi
echo "shipping entrypoint: $ep  (original Rust service)"
echo "quote container:     $(docker ps --filter name=quote --format '{{.Names}}' | wc -l) (must be 1)"
echo

echo "###############################################################"
echo "# 1. SOUNDNESS: clean chain, 3 re-checks, expect 3/3 green     #"
echo "###############################################################"
bash "$Z/scripts/run-clean.sh" 2>&1 | grep -E "record exit|check [0-9]|PASS|FAIL|cases green"

echo
echo "###############################################################"
echo "# 2. POWER: planted mutants, expect 3/3 caught                 #"
echo "###############################################################"
bash "$Z/scripts/run-mutants.sh" 2>&1 | grep -E "^RESULT|^MUTANT"

echo
echo "###############################################################"
echo "# Verdicts                                                     #"
echo "###############################################################"
python3 - <<'PY'
import glob, json, os

ok = True
for path in sorted(glob.glob("out/v-clean-*.json")):
    vs = json.load(open(path))
    green = sum(1 for v in vs if v["green"])
    print(f"soundness {os.path.basename(path)}: {green}/{len(vs)} green")
    if green != len(vs):
        ok = False

for path in sorted(glob.glob("out/v-mut-*.json")):
    vs = json.load(open(path))
    red = [v for v in vs if not v["green"]]
    surfaces = sorted({s for v in red for s in v["surfaces_diverged"]})
    print(f"power     {os.path.basename(path)}: red={len(red)}/{len(vs)} surfaces={surfaces}")
    if not red:
        ok = False

print()
print("OVERALL:", "PASS" if ok else "FAIL")
PY
