#!/usr/bin/env bash
# Mutation testing: plant a deliberate defect and prove the gate catches it,
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
# naming the right surface.
#
# Each mutant must:
#   1. actually be running (asserted, not assumed)
#   2. make the gate exit non-zero
#   3. report the surface that carries the defect
#
# Step 1 exists because it was missing once and produced a false "MISSED":
# `VAR=x docker compose ...` does NOT reach compose's ${VAR} interpolation the
# way an exported variable does, so the double restarted UNMUTATED and the gate
# was blamed for missing a defect that was never there. A mutant that is not
# running is a harness failure, not a verdict.
set -u
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$(cd "$(dirname "$0")/.." && pwd)" || exit 1

start_doubles () {
  local qmut="$1" mmut="$2"
  export DOUBLE_QUOTE_MUTATION="$qmut"
  export DOUBLE_MAIL_MUTATION="$mmut"
  docker compose -f opentelemetry-demo/compose.yaml \
    -f deploy/kafka-overlay.yaml -f deploy/zero-override.yaml -f deploy/doubles-overlay.yaml \
    up -d --no-deps --force-recreate quote email >/dev/null 2>&1
  sleep 3
}

# The quote double only matters if the chain still calls it. After the repartition,
# shipping and quote are one service and the double is off every path, so a quote
# mutation changes nothing and the gate correctly reports green — which reads as a
# missed defect. Refuse instead of reporting a false MISSED.
assert_quote_on_path () {
  local ep
  ep=$(docker inspect shipping --format '{{json .Config.Entrypoint}}' 2>/dev/null || echo "")
  if [ "$ep" = '["/zero/logistics"]' ]; then
    echo "HARNESS FAILURE: shipping is the merged logistics service, so the quote double"
    echo "  is not on any path. Quote mutants cannot judge the gate in this topology."
    echo "  Run scripts/acceptance.sh, which restores the split topology first."
    return 1
  fi
  return 0
}

# assert_mutation <what> <expected reply fragment> <probe command>
assert_quote () {
  local want="$1"
  local qp got
  qp=$(docker port quote 8090/tcp | head -1 | sed 's/.*://')
  got=$(curl -s --noproxy '*' -X POST -H 'Content-Type: application/json' \
    -d '{"numberOfItems":2}' "http://127.0.0.1:$qp/getquote")
  if [ "$got" != "$want" ]; then
    echo "HARNESS FAILURE: quote double replied '$got', expected '$want'."
    echo "The mutation is not running, so this mutant cannot judge the gate."
    return 1
  fi
  echo "mutation confirmed running (quote replied '$got')"
}

run_mutant () {
  local name="$1" quote_mut="$2" mail_mut="$3" want_surface="$4" want_quote_reply="$5"

  echo "=============================================================="
  echo "MUTANT: $name  (quote=$quote_mut mail=$mail_mut)"
  echo "=============================================================="

  start_doubles "$quote_mut" "$mail_mut"
  if [ -n "$quote_mut" ] && ! assert_quote_on_path; then
    echo "RESULT $name: HARNESS_FAILURE (quote double is not on the path)"
    return
  fi
  if ! assert_quote "$want_quote_reply"; then
    echo "RESULT $name: HARNESS_FAILURE (mutation never took effect)"
    return
  fi

  "$Z/bin/za-gate" --check --topology "$Z/testdata/topology-original.json" --cases "$Z/testdata/cases.json" --baseline out/baseline.json \
    --verdict "out/v-mut-$name.json" > "/tmp/mut-$name.log" 2>&1
  local code=$?

  echo "gate exit=$code"
  cat "/tmp/mut-$name.log"

  python3 - "$name" "$code" "$want_surface" <<'PY'
import json, sys
name, code, want = sys.argv[1], int(sys.argv[2]), sys.argv[3]
try:
    vs = json.load(open(f"out/v-mut-{name}.json"))
except Exception as e:
    print(f"RESULT {name}: ERROR reading verdict: {e}")
    sys.exit()
red = [v for v in vs if not v["green"]]
surfaces = sorted({s for v in red for s in v["surfaces_diverged"]})
ok = code != 0 and want in surfaces
print(f"RESULT {name}: exit_nonzero={code != 0} surfaces={surfaces} want={want} -> {'CAUGHT' if ok else 'MISSED'}")
PY
  echo
}

# Mutant A: the shipping quote is one cent too high. Changes the amount charged
# and the amount mailed, so it must surface at the entry point AND the mail edge.
run_mutant "quote-off-by-one" "quote-off-by-one" "" "response" "17.99"

# Mutant B: the quote service returns an empty object, so the cost field is gone.
# checkout must fail, changing the entry-point response.
run_mutant "quote-drop-response" "quote-drop-response" "" "response" "{}"

# Mutant C: the mail service accepts the request but does not deliver. The
# response and the quote are untouched, so only the mail edge reveals it.
run_mutant "mail-drop" "" "mail-drop" "downstream_http" "17.98"

echo "restoring clean doubles"
start_doubles "" ""
unset DOUBLE_QUOTE_MUTATION DOUBLE_MAIL_MUTATION
sleep 2
