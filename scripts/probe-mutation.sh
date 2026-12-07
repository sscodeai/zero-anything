#!/usr/bin/env bash
# Confirm whether a mutation reaches the double, which is the pre-condition every
Z="$(cd "$(dirname "$0")/.." && pwd)"
# power assertion depends on. If this fails, a "MISSED" result says nothing about
# the gate: the mutant was never running.
set -u
cd "$(cd "$(dirname "$0")/.." && pwd)"
export DOUBLE_QUOTE_MUTATION="$1"
docker compose -f opentelemetry-demo/compose.yaml \
  -f deploy/kafka-overlay.yaml -f deploy/zero-override.yaml -f deploy/doubles-overlay.yaml \
  up -d --no-deps --force-recreate quote >/dev/null 2>&1
sleep 3
echo "cmd: $(docker inspect quote --format '{{json .Config.Cmd}}')"
QP=$(docker port quote 8090/tcp | head -1 | sed 's/.*://')
echo "reply for 2 items: $(curl -s --noproxy '*' -X POST -H 'Content-Type: application/json' -d '{"numberOfItems":2}' "http://127.0.0.1:$QP/getquote")"
