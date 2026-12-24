#!/usr/bin/env bash
# Rebuild the go-zero checkout, swap it in, and gate it three times.
Z="$(cd "$(dirname "$0")/.." && pwd)"
set -u
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$(cd "$(dirname "$0")/.." && pwd)" || exit 1

CGO_ENABLED=0 GOOS=linux go -C . build ./services/checkout -ldflags="-s -w" -o ../bin/zero-checkout . || exit 1
bash "$Z/scripts/up-zero-checkout.sh" >/dev/null 2>&1
sleep 6

for i in 1 2 3; do
  rm -f journal/journal.jsonl
  touch journal/journal.jsonl
  chmod 666 journal/journal.jsonl
  "$Z/bin/za-gate" --check --cases "$Z/testdata/cases.json" --baseline out/baseline.json \
    --verdict "out/v-zfinal-$i.json" > "/tmp/zf$i.log" 2>&1
  echo "run $i exit=$? $(grep 'cases green' "/tmp/zf$i.log")"
done
