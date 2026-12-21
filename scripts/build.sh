#!/usr/bin/env bash
# Build every binary this project needs into bin/.
#
# The services are built for linux/amd64 with CGO off so they can be bind-mounted
# into a container without dragging in a libc expectation.
set -eu
Z="$(cd "$(dirname "$0")/.." && pwd)"
cd "$Z" || exit 1

mkdir -p bin

echo "building tools..."
# Static: the tools run inside minimal containers (curlimages/curl) that carry no
# compatible libc, so a dynamically linked binary fails with "no such file or
# directory" — which reads like a missing file, not a linking problem.
CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o bin/za-gate   ./cmd/za-gate
CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o bin/za-double ./cmd/za-double
CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o bin/za-infer  ./cmd/za-infer

echo "building services (linux/amd64, CGO off)..."
CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o bin/checkout  ./services/checkout
CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o bin/logistics ./services/logistics

cp services/checkout/etc/checkout.yaml   bin/checkout.yaml
cp services/logistics/etc/logistics.yaml bin/logistics.yaml

ls -1 bin/
