#!/usr/bin/env bash
# Determinism check: baseline + 3 clean re-checks. No mutation, so every check
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
# must be green. A single FAIL here means the gate has a false positive.
set -u
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$(cd "$(dirname "$0")/.." && pwd)" || exit 1

rm -f journal/journal.jsonl
touch journal/journal.jsonl
chmod 666 journal/journal.jsonl

# The doubles are started by the caller, but their HTTP listeners can still be binding
# when the first case runs. A missing surface on case 1 only — while later cases have it —
# is the signature of a cold listener, not a thin topology.
for _ in $(seq 1 20); do
  qp=$(docker port quote 8090/tcp 2>/dev/null | head -1 | sed 's/.*://')
  [ -n "$qp" ] && curl -sf --noproxy '*' -X POST -H 'Content-Type: application/json' \
      -d '{"numberOfItems":1}' "http://127.0.0.1:$qp/getquote" >/dev/null 2>&1 && break
  sleep 1
done

"$Z/bin/za-gate" --record --topology "$Z/testdata/topology-original.json" --cases "$Z/testdata/cases.json" --baseline out/baseline.json > /tmp/rec.log 2>&1
echo "record exit=$?"

for i in 1 2 3; do
  "$Z/bin/za-gate" --check --topology "$Z/testdata/topology-original.json" --cases "$Z/testdata/cases.json" --baseline out/baseline.json \
    --verdict "out/v-clean-$i.json" > "/tmp/chk$i.log" 2>&1
  code=$?
  fails=$(grep -c '^FAIL' "/tmp/chk$i.log" || true)
  echo "check $i exit=$code fails=$fails"
done

echo
echo "=== check 1 output ==="
cat /tmp/chk1.log
