#!/usr/bin/env bash
# Benchmark the numeric-width rules against a REAL proto corpus.
#
# The demo chain has six numeric fields — too few to tell whether the rules generalise. Google's
# own API protos ship with the Python grpc stack: 60+ files, 100+ numeric fields across
# int32/int64/uint32/uint64/float/double, written by many hands over years with types chosen for
# reasons nobody wrote down. That is the opposite of a toy, and it is already on disk.
#
# What this measures is the question the demo cannot answer: when the declared type is withheld,
# how often does a rule guessing from values + names get it RIGHT, and how often does it get it
# WRONG? The second number matters more. A rule that says "undecided" wastes a human's time; a
# rule that says the wrong thing costs a silently truncated production field.
set -uo pipefail
Z="$(cd "$(dirname "$0")/.." && pwd)"
export PATH="/srv/hermes/tools/bin:$PATH"
cd "$Z" || exit 1

SITE="${HERMES_SITE_PACKAGES:-/srv/hermes/.hermes/hermes-agent/venv/lib/python3.11/site-packages}"
if [ ! -d "$SITE/google/api" ]; then
  # Fall back to asking python, so this works if the venv moves.
  SITE=$(python3 -c "import google, os; p=os.path.dirname(os.path.dirname(google.__file__)); print(p)" 2>/dev/null || true)
fi
if [ -z "${SITE:-}" ] || [ ! -d "$SITE/google/api" ]; then
  echo "FAIL: google protos not found (set HERMES_SITE_PACKAGES to a dir containing google/api)" >&2
  exit 2
fi

# Well-known types (descriptor.proto, duration.proto, ...) are not installed system-wide; the Go
# module cache carries a copy and protoc needs them to resolve imports.
WKT=$(ls -d /srv/hermes/go/pkg/mod/github.com/bufbuild/protocompile@*/wellknownimports 2>/dev/null | tail -1)
[ -n "$WKT" ] || { echo "FAIL: well-known proto types not found in the Go module cache" >&2; exit 2; }

WORK=/tmp/za-typebench-corpus
rm -rf "$WORK"; mkdir -p "$WORK"
cp -R "$SITE/google" "$WORK/"

files=()
n=0
while IFS= read -r f; do
  if ! protoc --proto_path="$WORK" --proto_path="$WKT" --descriptor_set_out=/dev/null "$f" 2>/dev/null; then
    echo "FAIL: cannot compile $f" >&2
    exit 2
  fi
  files+=("$f")
  n=$((n+1))
done < <(find "$WORK/google" -name "*.proto")
echo "corpus: $n proto file(s) compile individually"

protoc --proto_path="$WORK" --proto_path="$WKT" --include_imports \
  --descriptor_set_out="$WORK/corpus.desc" \
  "${files[@]}" || {
    echo "FAIL: could not build the combined descriptor" >&2; exit 2; }
echo "descriptor: $(wc -c < "$WORK/corpus.desc") bytes"

echo
go run ./cmd/za-typebench "$WORK/corpus.desc"
rc=$?

# The one number that makes this worth running: a rule that is CONFIDENTLY WRONG is worse than no
# rule, so a regression in `wrong` fails the script even if accuracy improved.
wrong=$(python3 - <<'PY'
import json
try:
    rows = json.load(open("out/typebench.json"))
except Exception:
    print(-1); raise SystemExit
print(sum(1 for r in rows if r["Got"] != r["Want"] and r["Got"] != "(undecided)"))
PY
)
if [ "${wrong:-1}" -ne 0 ]; then
  echo
  echo "FAIL: $wrong field(s) confidently wrong — a wrong width truncates data silently" >&2
  exit 1
fi
echo
echo "TYPEBENCH OK: 0 confidently-wrong fields"
exit $rc
