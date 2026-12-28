#!/usr/bin/env bash
# Generate a go-zero multi-service project from a .proto, then prove it compiles and serves.
#
# This is the piece that makes bulk migration plausible. Doing one service by hand (main.go,
# config.go, svc, server, logic) is fine for a demo and hopeless for nine services: the manual
# version is 644 lines of scaffolding per service and none of it is the interesting part.
#
# goctl rpc protoc -m does the whole shape in one call from the contract:
#
#   demo.proto (9 services, 20 rpcs)
#     -> internal/logic/<service>/<rpc>logic.go     20 fillable stubs
#     -> internal/server/<service>/<service>server.go
#     -> internal/svc, internal/config, main.go
#
# One process registers every service on one listener, so a migration that merges services
# (7 -> 3) maps onto the generator's own model instead of fighting it.
#
# Requirement: a literal `protoc` on PATH. goctl shells out to it and buf 1.76 has no protoc
# subcommand, so tools/protoc-unroot.sh installs one without root.
set -uo pipefail
Z="$(cd "$(dirname "$0")/.." && pwd)"
OUT="${1:?usage: scaffold-multi.sh <out-dir> <proto> [port]}"
PROTO="${2:?usage: scaffold-multi.sh <out-dir> <proto> [port]}"
PORT="${3:-18080}"

# Resolve the proto before changing directory: callers pass repo-relative paths, and the
# generator needs to run inside the fresh output tree.
case "$PROTO" in
  /*) ;;
  *) PROTO="$PWD/$PROTO" ;;
esac
[ -f "$PROTO" ] || { echo "proto not found: $PROTO" >&2; exit 2; }


TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
command -v protoc >/dev/null || { echo "protoc missing — run scripts/protoc-unroot.sh" >&2; exit 2; }
command -v goctl  >/dev/null || { echo "goctl missing — run make tools" >&2; exit 2; }

rm -rf "$OUT"; mkdir -p "$OUT"; cd "$OUT" || exit 1
cp "$PROTO" demo.proto
printf 'module scaffold\n\ngo 1.21\n' > go.mod

echo "[1] goctl rpc protoc -m"
if ! goctl rpc protoc demo.proto --go_out=./pb --go-grpc_out=./pb --zrpc_out=. -m 2>&1 | tail -3; then
  echo "    generation failed" >&2; exit 1
fi

rpc=$(grep -cE '^\s*rpc ' demo.proto)
svc=$(grep -cE '^service ' demo.proto)
logic=$(find internal/logic -name '*logic.go' 2>/dev/null | wc -l)
echo "    proto: $svc service(s), $rpc rpc(s) -> $logic logic stub(s)"

# One listener for every service. The default config also requires etcd, which a migrated
# service usually does not have; dropping Etcd makes the generated project start stand-alone.
cat > etc/service.yaml <<EOF
Name: migrated.rpc
ListenOn: 0.0.0.0:$PORT
EOF
# goctl writes etc/<name>.yaml from the module/service name; normalise to the one we wrote.
for f in etc/*.yaml; do [ "$f" = "etc/service.yaml" ] || rm -f "$f"; done
sed -i 's|"etc/[a-z.]*\.yaml"|"etc/service.yaml"|' ./*.go 2>/dev/null || true

# Seed project-level engineering standards so generated projects carry the same
# quality expectations as this repository.
if [ -d "$Z/templates/scaffold" ]; then
  cp -R "$Z/templates/scaffold/." "$OUT/"
  echo "    seeded project standards (AGENTS.md, .golangci.yml, Makefile)"
fi

echo "[2] build"
go mod tidy >/dev/null 2>&1
if ! go build ./... > build.log 2>&1; then
  echo "    BUILD FAILED"; head -12 build.log; exit 1
fi
echo "    ok"

echo "[3] serve"
go build -o ./svc-bin . 2>>build.log || { echo "    binary build failed"; exit 1; }
./svc-bin -f etc/service.yaml > serve.log 2>&1 &
pid=$!
trap 'kill $pid 2>/dev/null' EXIT
for _ in $(seq 1 40); do
  grep -q "Starting rpc server" serve.log 2>/dev/null && break
  sleep 0.25
done
if ! grep -q "Starting rpc server" serve.log; then
  echo "    SERVER DID NOT START"; tail -10 serve.log; exit 1
fi

# The generated main registers every service on one port; ask the first rpc of the first
# service whether the shape is real, using the proto we were given rather than a reflection
# guess (the generated project only enables reflection in dev/test mode).
first_method=$(awk '
  /^service /{ s=$2; sub(/\{/,"",s) }
  /rpc /{
    if (s) {
      line=$0
      sub(/^[ \t]+/,"",line)
      split(line, a, " ")
      name=a[2]; sub(/\(.*/,"",name)
      if (!seen[name]) { print s"."name; seen[name]=1; exit }
    }
  }' demo.proto)

if [ -n "$first_method" ]; then
  out=$(grpcurl -plaintext -import-path . -proto demo.proto \
        -d '{}' "127.0.0.1:$PORT" "$first_method" 2>&1)
  if [ $? -eq 0 ]; then
    echo "    $first_method answered: $(printf '%s' "$out" | head -c 80)"
  else
    # A stub rejecting the empty payload still proves the wire path: it answered as a service.
    case "$out" in
      *Unavailable*|*"connection refused"*|*"not found"*)
        echo "    $first_method NOT reachable: $(printf '%s' "$out" | head -c 100)"; exit 1 ;;
      *)
        echo "    $first_method reached (stub rejected the empty payload, as generated)" ;;
    esac
  fi
fi

echo "SCAFFOLD OK: $svc service(s) / $rpc rpc(s) / $logic logic stub(s) in $OUT"
