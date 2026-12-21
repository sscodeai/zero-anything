#!/usr/bin/env bash
# Swap in the repartitioned topology: shipping+quote become one service.
#
# Shipping keeps its name and port because that is who checkout calls. The quote
# service is removed from the network entirely, so if the merged service still
# tried to reach it, the call would fail — which is how we know the merge is real
# and not just a second copy running alongside.
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
cd "$Z/opentelemetry-demo" || exit 1
export DEMO_VERSION=3.1.0

CGO_ENABLED=0 GOOS=linux go -C "$Z" build -ldflags="-s -w" \
  -o "$Z/bin/logistics" ./services/logistics || exit 1
cp "$Z/services/logistics/etc/logistics.yaml" "$Z/bin/logistics.yaml"

docker compose \
  -f compose.yaml \
  -f "$Z/deploy/kafka-overlay.yaml" \
  -f "$Z/deploy/zero-override.yaml" \
  -f "$Z/deploy/doubles-overlay.yaml" \
  -f "$Z/deploy/logistics-overlay.yaml" \
  up -d --no-deps --force-recreate shipping email >/dev/null 2>&1

# Stop the quote service outright. It must not be reachable: a leftover instance
# would hide a missing in-process implementation behind a working HTTP call.
docker compose -f compose.yaml -f "$Z/deploy/doubles-overlay.yaml" rm -sf quote >/dev/null 2>&1
docker stop quote >/dev/null 2>&1
docker rm -f quote >/dev/null 2>&1

sleep 3
docker ps --format '{{.Names}}\t{{.Status}}' | grep -E 'shipping|quote|email|checkout'
