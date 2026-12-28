#!/usr/bin/env bash
# Bring up the Kafka consumer the gate watches.
#
# Two things this script exists to get right, both learned by hitting them:
#
# 1. The broker advertises `kafka:9092`, not localhost. A CLI run with
#    `--bootstrap-server localhost:9092` from inside the broker container connects to the
#    controller socket and times out with "Timed out waiting for a node assignment", which
#    looks like a broken broker and is really a wrong address.
# 2. The `orders` topic may not exist yet (a fresh broker has only __consumer_offsets). A
#    consumer subscribing to a missing topic logs "Subscribed topic not available" and retries
#    forever, which reads as a broken consumer. Create the topic first.
set -uo pipefail
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
export DEMO_VERSION="${DEMO_VERSION:-3.1.0}"
export IMAGE_NAME="${IMAGE_NAME:-ghcr.io/open-telemetry/demo}"
cd "$Z/opentelemetry-demo" || exit 1

BIN=/opt/kafka/bin
BOOT=kafka:9092

# Disable the broker image's OpenTelemetry Java agent for one-shot CLI calls. Starting the
# agent adds several seconds and emits export errors for the absent collector, which makes the
# probe slow and noisy for no benefit.
kt() { timeout 30 docker exec -e KAFKA_OPTS= kafka "$BIN/kafka-topics.sh" --bootstrap-server "$BOOT" "$@" 2>/dev/null; }
kg() { timeout 30 docker exec -e KAFKA_OPTS= kafka "$BIN/kafka-consumer-groups.sh" --bootstrap-server "$BOOT" "$@" 2>/dev/null; }

echo "[1] kafka"
kafka_running() {
  [ "$(docker inspect -f '{{.State.Running}}' kafka 2>/dev/null || true)" = "true" ]
}
if ! kafka_running; then
  docker compose -f compose.yaml -f "$ZA_ROOT/deploy/kafka-overlay.yaml" -f "$ZA_ROOT/deploy/zero-override.yaml" \
    up -d --no-deps kafka >/dev/null 2>&1
fi
# The upstream image's healthcheck is not a reliable broker-readiness signal, and a fresh
# KRaft broker has NO topics yet (__consumer_offsets is created lazily on first group
# activity), so requiring that internal topic would reject a perfectly healthy broker.
# Probe reachability by asking the broker for the topic list and checking the CLI exit code.
ready=0
for _ in $(seq 1 60); do
  if kt --list >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 2
done
if [ "$ready" -ne 1 ]; then
  echo "    kafka broker never became reachable at $BOOT" >&2
  timeout 30 docker exec -e KAFKA_OPTS= kafka "$BIN/kafka-topics.sh" --bootstrap-server "$BOOT" --list 2>&1 | tail -6 >&2 || true
  docker logs kafka 2>&1 | tail -8 >&2
  exit 1
fi
echo "    reachable"

echo "[2] topic"
if ! grep -qx orders < <(kt --list); then
  kt --create --topic orders --partitions 1 --replication-factor 1 >/dev/null
  echo "    created 'orders'"
else
  echo "    'orders' exists"
fi

echo "[3] consumer"
docker compose -f compose.yaml \
  -f "$ZA_ROOT/deploy/kafka-overlay.yaml" \
  -f "$ZA_ROOT/deploy/accounting-overlay.yaml" \
  up -d accounting >/dev/null 2>&1
registered=0
for _ in $(seq 1 30); do
  if grep -qx accounting <<< "$(kg --list)"; then
    registered=1
    break
  fi
  sleep 2
done
if [ "$registered" -eq 1 ]; then
  echo "    group 'accounting' registered"
else
  echo "    group 'accounting' did not register — consumer is not connecting" >&2
  docker logs accounting 2>&1 | tail -4 >&2
  exit 1
fi
