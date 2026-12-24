#!/usr/bin/env bash
# Run the gate three times against the same implementation.
#
# Three runs, not one: a single green can be a lucky ordering. This is the check that says
# the result is stable, and it must use the SAME topology and baseline that the migration
# loop uses — pointing it at an older topology silently compares against a recording taken
# with fewer observed edges, which reports red on a correct implementation.
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$Z" || exit 1

TOPOLOGY="${TOPOLOGY:-testdata/topology.json}"
BASELINE="${BASELINE:-out/baseline-pay.json}"

# Precondition: the observation layer must be in place before judging anything. If a double
# was recreated without its journal mount, every gRPC edge comes back "MISSING in candidate"
# — which reads like the rewrite dropped its downstream calls. Check the mounts and say so,
# rather than reporting a red that points at the wrong code.
if grep -q '"payment"' "$TOPOLOGY" 2>/dev/null; then
  for c in cart currency payment; do
    if ! docker inspect "$c" --format '{{range .Mounts}}{{.Destination}} {{end}}' 2>/dev/null | grep -q /journal; then
      echo "ENVIRONMENT: $c has no /journal mount — the doubles are not recording." >&2
      echo "             run scripts/up-grpc-doubles.sh first; a red from this state is not a verdict." >&2
      exit 2
    fi
  done
fi

fails=0
for i in 1 2 3; do
  rm -f journal/journal.jsonl
  touch journal/journal.jsonl
  chmod 666 journal/journal.jsonl
  ./bin/za-gate --check --topology "$TOPOLOGY" \
    --cases testdata/cases.json --baseline "$BASELINE" \
    --verdict "out/v-fill-r$i.json" > "/tmp/fr$i.log" 2>&1
  rc=$?
  echo "run $i: exit=$rc $(grep 'cases green' "/tmp/fr$i.log")"
  [ "$rc" -ne 0 ] && fails=$((fails + 1))
done

echo "topology=$TOPOLOGY baseline=$BASELINE"
if [ "$fails" -eq 0 ]; then
  echo "STABLE: 3/3 runs green"
  exit 0
fi
echo "UNSTABLE: $fails/3 runs red"
exit 1
