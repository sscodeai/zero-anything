#!/usr/bin/env bash
# Prove that a multi-entry-point case sees something a single-call case cannot.
#
# The claim being tested: some defects are only visible across two calls. A single-call case
# resets state and opens its own journal window, so it can only see (a) its one response,
# (b) the edges that fired inside that call, (c) what got persisted. If a bug leaves all
# three intact but makes the SECOND call see the wrong world, a one-call case is blind to it
# by construction — not by oversight.
#
# The scenario: fill cart -> place order -> read cart back. The third call must see an empty
# cart. The injected mutant skips EmptyCart entirely.
#
# Why the state surface is removed for phase 2: with `state` declared, the redis check also
# catches this bug, and then the run proves nothing about multi-entry. Dropping `state` for
# the run isolates what the second entry point contributes on its own. That is the honest
# comparison — same code, one variable changed.
set -uo pipefail
Z="$(cd "$(dirname "$0")/.." && pwd)"
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$Z" || exit 1

TOPOLOGY=testdata/topology.json
NOSTATE=/tmp/za-topo-nostate.json
BASE=/tmp/za-base-nostate.json
LOGIC=services/checkout/internal/logic/checkout.go

fail() { echo "FAIL: $*" >&2; exit 1; }

[ -f /tmp/za-me-good.go ] || fail "/tmp/za-me-good.go missing (pre-mutation backup)"

# The doubles must be recording before anything is judged. Acceptance leaves the chain in the
# ORIGINAL shape (real cart/currency, no payment double), so a script that assumes the gRPC
# doubles are in place records a baseline with no edges and then "catches" nothing — or, worse,
# records a baseline against the wrong chain and reports every correct run as a failure.
bash scripts/up-grpc-doubles.sh >/dev/null 2>&1
for c in cart currency payment; do
  for _ in $(seq 1 20); do
    grep -q /journal < <(docker inspect "$c" --format '{{range .Mounts}}{{.Destination}} {{end}}' 2>/dev/null) && break
    sleep 1
  done
  grep -q /journal < <(docker inspect "$c" --format '{{range .Mounts}}{{.Destination}} {{end}}' 2>/dev/null) || { echo "FAIL: $c has no /journal mount — doubles are not recording" >&2; exit 2; }
done

echo "[0] topology without the state surface"
# The multi-entry case lives in its own fixture so the original-chain acceptance (which has only
# one entry point) stays runnable. Here we need ALL cases, because the baseline is recorded once
# for the whole set.
python3 - testdata/cases.json testdata/cases-multi.json <<'PYEOF'
import json, sys
out = []
for p in sys.argv[1:]:
    out.extend(json.load(open(p)))
json.dump(out, open('/tmp/za-cases-all.json', 'w'), indent=2)
PYEOF
python3 - "$TOPOLOGY" "$NOSTATE" <<'PY'
import json, sys
t = json.load(open(sys.argv[1]))
t['state'] = []
json.dump(t, open(sys.argv[2], 'w'), indent=2)
PY
echo "    written (state removed — this isolates the entry-point contribution)"

echo "[1] record the baseline with CORRECT code"
cp /tmp/za-me-good.go "$LOGIC"
bash scripts/build.sh >/dev/null 2>&1 || fail "build (correct)"
bash scripts/up-zero-checkout.sh >/dev/null 2>&1
sleep 8
rm -f journal/journal.jsonl && touch journal/journal.jsonl && chmod 666 journal/journal.jsonl
./bin/za-gate --record --topology "$NOSTATE" --cases /tmp/za-cases-all.json \
  --baseline "$BASE" > /tmp/za-me-record.log 2>&1 || { tail -5 /tmp/za-me-record.log; fail "record"; }
grep -q "case-multi-entry" /tmp/za-me-record.log || fail "multi-entry case did not record"
echo "    $(grep 'case-multi-entry' /tmp/za-me-record.log | sed 's/^ *//')"

# The baseline must contain an EmptyCart edge, or this whole test is measuring nothing:
# a missing edge in the baseline is exactly the blind spot that let an earlier run pass.
python3 - "$BASE" <<'PY' || exit 1
import json, sys
b = json.load(open(sys.argv[1]))
for o in b:
    if o['case_id'] != 'case-multi-entry':
        continue
    keys = [s['key'] for s in o['signals'] if s['surface'] == 'downstream_http']
    if not any('EmptyCart' in k for k in keys):
        print("    BASELINE HAS NO EmptyCart EDGE — the test would be vacuous")
        sys.exit(1)
    print("    baseline carries the EmptyCart edge")
    # The third call must be empty, or "after" is not measuring the clean-up.
    after = [s for s in o['signals'] if s['key'].endswith('after.get-cart')]
    if not after:
        print("    BASELINE HAS NO after.get-cart SIGNAL")
        sys.exit(1)
    print("    baseline after.get-cart =", after[0]['value'][:60])
PY

echo "[2] inject the mutant (EmptyCart skipped, no error raised)"
python3 - "$LOGIC" <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
old = '''	if _, err := c.svc.Cart.EmptyCart(ctx, &pb.EmptyCartRequest{UserId: userID}); err != nil {
		return fmt.Errorf("failed to empty user cart during checkout: %w", err)
	}'''
if old not in s:
    print("    mutant anchor not found"); sys.exit(1)
open(p, 'w').write(s.replace(old, '	_ = userID // MUTANT: EmptyCart skipped, no error surfaced'))
PY
grep -q "MUTANT: EmptyCart skipped" "$LOGIC" || fail "mutant injection failed"
bash scripts/build.sh >/dev/null 2>&1 || fail "build (mutant)"
bash scripts/up-zero-checkout.sh >/dev/null 2>&1
sleep 8
rm -f journal/journal.jsonl && touch journal/journal.jsonl && chmod 666 journal/journal.jsonl
./bin/za-gate --check --topology "$NOSTATE" --cases /tmp/za-cases-all.json \
  --baseline "$BASE" --verdict /tmp/za-me-verdict.json > /tmp/za-me-check.log 2>&1
rc=$?

grep -q "FAIL case-multi-entry" /tmp/za-me-check.log || {
  echo "    multi-entry case did NOT fail — the capability is not proven"; tail -8 /tmp/za-me-check.log; exit 1; }
grep -q "after.get-cart" /tmp/za-me-check.log || {
  echo "    multi-entry failed, but not on the second entry point's response"; exit 1; }
echo "    multi-entry caught it on the SECOND call's response"
echo "    $(grep -A2 'response\] CHANGED grpc.after' /tmp/za-me-check.log | head -3 | tr '\n' ' ' | cut -c1-160)"

# A single-call case may also fail here (the EmptyCart edge is missing from it too), so the
# proof that the second entry point adds signal is the response-surface diff above, not the
# pass/fail of the one-call cases.
echo
echo "[3] restore"
cp /tmp/za-me-good.go "$LOGIC"
bash scripts/build.sh >/dev/null 2>&1
if [ "$rc" -eq 0 ]; then
  echo "    WARNING: the mutant passed the gate" >&2
  exit 1
fi
echo "MULTI-ENTRY OK"
