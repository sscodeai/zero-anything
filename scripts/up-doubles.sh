#!/usr/bin/env bash
# Bring the two plain-HTTP leaves up as logging, mutation-capable doubles.
#
# Mutation is selected by environment:
#   DOUBLE_QUOTE_MUTATION = "" | quote-off-by-one | quote-drop-response
#   DOUBLE_MAIL_MUTATION  = "" | mail-drop
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
export ZA_ROOT="$Z"
export DEMO_VERSION=3.1.0
cd "$Z/opentelemetry-demo" || exit 1

exec docker compose \
  -f compose.yaml \
  -f "$Z/deploy/kafka-overlay.yaml" \
  -f "$Z/deploy/zero-override.yaml" \
  -f "$Z/deploy/doubles-overlay.yaml" \
  up -d --no-deps --force-recreate quote email
