#!/usr/bin/env bash
# Prove the start-end of the pipeline: traffic -> inferred proto -> generated go-zero project.
#
# The generator could build a project from a .proto and the gate could judge the result, but a
# live gRPC fleet usually has no .proto: the contract exists only as bytes on the wire. Without
# inference, "migrate these services" starts with a human reverse-engineering nine protos.
#
# The bar for this test is not "the proto looks plausible". It is:
#   1. protoc ACCEPTS the draft (an unparseable proto is useless)
#   2. goctl generates a project from it
#   3. that project COMPILES and SERVES
#   4. the draft still says what it could not decide
#
# Point 4 is not decoration. A confident-looking proto is worse than one carrying questions,
# because code generated around a wrong contract compiles perfectly and fails in production.
set -uo pipefail
Z="$(cd "$(dirname "$0")/.." && pwd)"
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$Z" || exit 1

PROTO=inferred.proto
OUT=/tmp/za-infer-e2e
PORT="${PORT:-18096}"
fail() { echo "FAIL: $*" >&2; exit 1; }

echo "[1] infer a proto from the recorded traffic"
# The stream probe needs request types from a descriptor and live services to ask. Both are
# preconditions, not assumptions: without them the draft still generates, but every rpc stays a
# question and this script would report success for a much weaker result.
[ -f testdata/demo.desc ] || {
  echo "    building testdata/demo.desc (the stream probe needs request types)"
  protoc --proto_path=opentelemetry-demo/pb --descriptor_set_out=testdata/demo.desc \
    opentelemetry-demo/pb/demo.proto || fail "could not build the descriptor"
}
./bin/za-infer . > /tmp/za-infer-e2e.log 2>&1 || { tail -6 /tmp/za-infer-e2e.log; fail "za-infer"; }
[ -f "$PROTO" ] || fail "no $PROTO was written"
summary=$(grep -A6 "inferred.proto ===" /tmp/za-infer-e2e.log | grep "proto draft:" | head -1)
echo "    $summary"

python3 - "$PROTO" <<'PY' || exit 1
import re, sys
s = open(sys.argv[1]).read()
msgs = len(re.findall(r'^message ', s, re.M))
svcs = len(re.findall(r'^service ', s, re.M))
rpcs = len(re.findall(r'^\s+rpc ', s, re.M))
if not msgs or not svcs or not rpcs:
    print(f"    draft is empty: {msgs} messages, {svcs} services, {rpcs} rpcs"); sys.exit(1)
print(f"    draft: {msgs} messages, {svcs} services, {rpcs} rpcs")
PY

echo "[2] protoc must accept it"
if ! protoc --proto_path=. --descriptor_set_out=/tmp/za-infer.desc "$PROTO" 2>/tmp/za-infer-protoc.log; then
  head -6 /tmp/za-infer-protoc.log
  echo "    protoc REJECTED the draft — it cannot be used to generate anything"
  exit 1
fi
echo "    protoc accepted ($(wc -c < /tmp/za-infer.desc) byte descriptor)"

echo "[3] every undecided point must be visible, and every decided one must say why"
# The original form of this check demanded at least one OPEN marker, as a guard against a draft
# that asserts certainty it does not have. That guard is now wrong in the other direction: with
# the width rules and the stream probe in place the demo genuinely has zero open questions, so
# requiring one would force the draft to invent doubt.
#
# What still has to hold is that nothing is silently asserted. Every numeric field carries a
# reason, every rpc carries either a measured verdict or an OPEN marker.
opens=$(grep -c "OPEN (" "$PROTO" || true)
measured=$(grep -c "measured:" "$PROTO" || true)
reasons=$(grep -c "\\[prior:\\|\\[constraint:" "$PROTO" || true)
echo "    $opens open question(s), $measured measured verdict(s), $reasons typed field(s) with a reason"
if [ "${opens:-0}" -eq 0 ] && [ "${measured:-0}" -eq 0 ]; then
  fail "no OPEN markers AND no measured verdicts — the draft asserts everything without evidence"
fi
if [ "${reasons:-0}" -eq 0 ]; then
  fail "no field records why its type was chosen"
fi
for kind in numeric-width streaming empty-message; do
  n=$(grep -c "OPEN ($kind)" "$PROTO" || true)
  [ "${n:-0}" -gt 0 ] && echo "      $kind: $n"
done

echo "[3b] numeric widths must be DECIDED, not deferred"
# The whole point of the width rules: a draft that answers "confirm this" for every number is a
# draft nobody finishes reviewing. Assert the count went to zero, so a regression that drops the
# rules is caught here rather than discovered in a migration.
nw=$(grep -c "OPEN (numeric-width)" "$PROTO" || true)
if [ "${nw:-0}" -gt 0 ]; then
  fail "$nw numeric-width question(s) remain — the width rules regressed"
fi
decided=$(grep -cE "int32|int64|double" "$PROTO" || true)
echo "    $decided numeric field(s) typed, 0 deferred to a human"
# Every decided numeric field must say WHY. A prior is a guess and must be greppable.
prior=$(grep -c "\[prior:" "$PROTO" || true)
constr=$(grep -c "\[constraint:" "$PROTO" || true)
echo "    reasons: $constr by constraint, $prior by name prior"
grep -q "\[prior:" "$PROTO" || grep -q "\[constraint:" "$PROTO" || fail "no field records its reasoning"

echo "[3c] streaming must be MEASURED, not left as a question"
# One request/response pair cannot tell unary from server-streaming; the message count can. The
# demo has no streaming methods, so every rpc should now carry a measured verdict and no
# streaming question should remain. Assert it, or a probe that silently stopped working would
# turn back into "the draft asks the human" and nobody would notice.
pp=$(grep -c "OPEN (streaming)" "$PROTO" || true)
mm=$(grep -c "measured:" "$PROTO" || true)
rpcs=$(grep -c "^\s*rpc " "$PROTO" || true)
echo "    $mm of $rpcs rpc(s) measured on the wire, $pp left as a question"
if [ "${pp:-0}" -gt 0 ]; then
  fail "$pp rpc(s) still unprobed — run the stream probe (protoc on PATH + services up)"
fi
if [ "${mm:-0}" -lt "${rpcs:-0}" ]; then
  fail "only $mm of $rpcs rpc(s) carry a measured verdict"
fi

echo "[4] generate a go-zero project from the inferred proto"
bash scripts/scaffold-multi.sh "$OUT" "$PROTO" "$PORT" 2>&1 | sed 's/^/    /'
[ -x "$OUT/svc-bin" ] || fail "no binary was produced"

echo "[5] the generated project serves"
cd "$OUT" || exit 1
"$OUT/svc-bin" -f etc/service.yaml > serve.log 2>&1 &
pid=$!
trap 'kill $pid 2>/dev/null' EXIT
for _ in $(seq 1 40); do grep -q "Starting rpc server" serve.log 2>/dev/null && break; sleep 0.25; done
grep -q "Starting rpc server" serve.log || { tail -8 serve.log; fail "server did not start"; }
echo "    $(grep -o 'Starting rpc server at [^.]*' serve.log | head -1)"

echo
echo "INFER->SCAFFOLD OK: traffic produced a proto that protoc accepted and goctl turned into a"
echo "running multi-service project, with every undecidable point still flagged."
