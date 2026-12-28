#!/usr/bin/env bash
# Bring up the chain with gRPC doubles in front of cart, currency AND payment.
#
# Payment is the most important of the three: the checkout response, the mail body and the
# Kafka event all carry per-item costs and the shipping cost, but NOT the order total. The
# total appears only in the charge request, so without a payment double a wrong total is
# invisible to every other surface.
#
# Order matters: doubles first, then checkout, because a gRPC client resolves its target at
# dial time and caches the connection. A checkout started first keeps dialling the address
# it cached, and every order then fails with "failed to charge the card" — which reads like
# a payment bug and is a stale client.
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
export DEMO_VERSION=3.1.0
cd "$Z/opentelemetry-demo" || exit 1

# Proofs that use this chain also declare the HTTP edges through quote and email, so
# bring up the HTTP doubles from a clean mutation state as part of the same setup.
export DOUBLE_QUOTE_MUTATION=""
export DOUBLE_MAIL_MUTATION=""

# The originals occupy the names the doubles need.
docker compose -f compose.yaml rm -sf cart currency payment >/dev/null 2>&1
docker rm -f cart currency payment >/dev/null 2>&1

docker compose \
  -f compose.yaml \
  -f "$Z/deploy/kafka-overlay.yaml" \
  -f "$Z/deploy/zero-override.yaml" \
  -f "$Z/deploy/doubles-overlay.yaml" \
  -f "$Z/deploy/grpc-doubles-overlay.yaml" \
  up -d cart-real currency-real payment-real cart currency payment >/dev/null 2>&1

bash "$Z/scripts/up-doubles.sh" >/dev/null 2>&1

for _ in $(seq 1 40); do
  ok=1
  for p in "cart 7070" "currency 7001" "payment 50051" "quote 8090" "email 6060"; do
    set -- $p
    docker port "$1" "$2/tcp" >/dev/null 2>&1 || ok=0
  done
  [ "$ok" -eq 1 ] && break
  sleep 1
done
sleep 4

docker compose \
  -f compose.yaml \
  -f "$Z/deploy/kafka-overlay.yaml" \
  -f "$Z/deploy/zero-override.yaml" \
  -f "$Z/deploy/doubles-overlay.yaml" \
  -f "$Z/deploy/grpc-doubles-overlay.yaml" \
  -f "$Z/deploy/zero-checkout-overlay.yaml" \
  up -d --no-deps --force-recreate checkout >/dev/null 2>&1

sleep 6
docker ps --format '{{.Names}}\t{{.Status}}' | grep -E '^(checkout|cart|currency|payment|shipping|email|quote|kafka)\b'
