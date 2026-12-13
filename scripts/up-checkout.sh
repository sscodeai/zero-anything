#!/usr/bin/env bash
# Bring up the checkout chain of the OpenTelemetry Astronomy Shop demo.
#
# Only the business services are started, not the observability stack: this host
# cannot carry Prometheus, Grafana, Jaeger and the frontend alongside them, and the
# gate does not need them.
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
export DEMO_VERSION=3.1.0
cd "$Z/opentelemetry-demo"

exec docker compose \
  -f compose.yaml \
  -f "$Z/deploy/kafka-overlay.yaml" \
  -f "$Z/deploy/zero-override.yaml" \
  up -d cart currency payment email shipping quote product-catalog checkout kafka
