#!/usr/bin/env bash
# Three clean re-checks of the merged topology against the split baseline.
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
cd "$Z" || exit 1
for i in 1 2 3; do
  rm -f journal/journal.jsonl
  touch journal/journal.jsonl
  chmod 666 journal/journal.jsonl
  ./bin/za-gate --check --cases "$Z/testdata/cases.json" --baseline out/baseline-split.json \
    --expected-removals "$Z/expected-removals.json" \
    --verdict "out/v-verify-$i.json" > "/tmp/verify-$i.log" 2>&1
  echo "run $i exit=$? $(grep 'cases green' "/tmp/verify-$i.log")"
done
