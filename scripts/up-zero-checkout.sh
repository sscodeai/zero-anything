#!/usr/bin/env bash
# Swap the original Go checkout service for the go-zero rewrite.
#
# The rest of the chain is untouched: same downstreams, same ports, same contract.
# Only the process behind oteldemo.CheckoutService changes.
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
export DEMO_VERSION=3.1.0
cd "$Z/opentelemetry-demo" || exit 1

# The overlay list must match every other bring-up script. Missing grpc-doubles here is not
# harmless: the cart/currency/payment containers get recreated WITHOUT the journaling
# doubles in front of them, so all the gRPC edges silently stop being recorded and the gate
# reports them as MISSING in the candidate. That reads like the rewrite dropped its
# downstream calls, when in fact the observation layer was removed.
exec docker compose \
  -f compose.yaml \
  -f "$Z/deploy/kafka-overlay.yaml" \
  -f "$Z/deploy/zero-override.yaml" \
  -f "$Z/deploy/doubles-overlay.yaml" \
  -f "$Z/deploy/grpc-doubles-overlay.yaml" \
  -f "$Z/deploy/zero-checkout-overlay.yaml" \
  up -d --no-deps --force-recreate checkout
