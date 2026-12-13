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
cd "$Z/opentelemetry-demo"

BIN=/opt/kafka/bin
BOOT=kafka:9092

kt() { docker exec kafka "$BIN/kafka-topics.sh" --bootstrap-server "$BOOT" "$@" 2>/dev/null; }

echo "[1] kafka"
docker compose -f compose.yaml -f "$ZA_ROOT/deploy/kafka-overlay.yaml" up -d kafka >/dev/null 2>&1
for _ in $(seq 1 40); do
  kt --list | grep -qx __consumer_offsets && break
  sleep 2
done
kt --list | grep -qx __consumer_offsets || { echo "    kafka never became reachable at $BOOT" >&2; exit 1; }
echo "    reachable"

echo "[2] topic"
if ! kt --list | grep -qx orders; then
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
for _ in $(seq 1 30); do
  docker exec kafka "$BIN/kafka-consumer-groups.sh" --bootstrap-server "$BOOT" --list 2>/dev/null \
    | grep -qx accounting && break
  sleep 2
done
if docker exec kafka "$BIN/kafka-consumer-groups.sh" --bootstrap-server "$BOOT" --list 2>/dev/null \
     | grep -qx accounting; then
  echo "    group 'accounting' registered"
else
  echo "    group 'accounting' did not register — consumer is not connecting" >&2
  docker logs accounting 2>&1 | tail -4 >&2
  exit 1
fi
