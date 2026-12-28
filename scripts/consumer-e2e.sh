#!/usr/bin/env bash
# Prove the consumer surface: a message that is published and never processed must fail.
#
# This is the last of the four blind spots found by asking "what would a green run miss".
# Before this, the gate observed what the system SAID (responses), what it CALLED (edges), what
# it PUBLISHED (kafka), and what it WROTE (state). A consumer that dies leaves all four
# identical: the order is published with the right bytes, every response matches, every edge
# fires, the cart is cleared. The order is simply never booked.
#
# The observable is the consumer group's committed offset, compared as a DELTA. Absolute
# offsets are monotonic, so a baseline storing them could never be re-checked; what is stable
# is how far the group moved for this case's message.
#
# Phases:
#   1. baseline with the consumer running        -> advanced 1 messages per case
#   2. stop the consumer, re-check               -> advanced 0, and ONLY on the consumer surface
#   3. restart the consumer, re-check            -> green again (the failure was the consumer,
#                                                   not a broken baseline)
set -uo pipefail
Z="$(cd "$(dirname "$0")/.." && pwd)"
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$Z" || exit 1

TOPO=testdata/topology.json
BASE=out/baseline-cons.json
fail() { echo "FAIL: $*" >&2; exit 1; }

fresh_journal() {
  rm -f journal/journal.jsonl
  touch journal/journal.jsonl
  chmod 666 journal/journal.jsonl
}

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

echo "[0] preconditions"
python3 - testdata/cases.json testdata/cases-multi.json <<'PYEOF'
import json, sys
out = []
for p in sys.argv[1:]:
    out.extend(json.load(open(p)))
json.dump(out, open('/tmp/za-cases-all.json', 'w'), indent=2)
PYEOF
# The topic and the consumer group are not durable across a chain rebuild (acceptance
# recreates kafka), so bring them up rather than assuming. A missing topic makes the group have
# no row at all, which reads as "consumer broken" instead of "consumer never started".
bash scripts/up-consumer.sh > /tmp/za-cons-up.log 2>&1 || {
  tail -30 /tmp/za-cons-up.log; fail "could not bring up the consumer"; }
grep -qx accounting < <(docker ps --format '{{.Names}}')   || fail "accounting container is not running after scripts/up-consumer.sh"
python3 - <<'PYEOF'
import json,sys
out=[]
for p in ('testdata/cases.json','testdata/cases-multi.json'):
    out.extend(json.load(open(p)))
json.dump(out,open('/tmp/za-cases-all.json','w'),indent=2)
PYEOF
python3 - "$TOPO" <<'PY' || exit 1
import json, sys
t = json.load(open(sys.argv[1]))
if not t.get('consumers'):
    print("    no consumers declared in the topology"); sys.exit(1)
for c in t['consumers']:
    print("    declared:", c['name'], "group", c['group'], "topic", c['topic'])
PY

echo "[1] record the baseline with the consumer alive"
fresh_journal
./bin/za-gate --record --topology "$TOPO" --cases /tmp/za-cases-all.json \
  --baseline "$BASE" > /tmp/za-cons-rec.log 2>&1 || { tail -6 /tmp/za-cons-rec.log; fail "record"; }
grep -q "consumer" /tmp/za-cons-rec.log || fail "no consumer signal was recorded"

# The baseline must say the group ADVANCED. A baseline of zeros would make phase 2 vacuous —
# the same trap as a missing edge that makes a "caught" claim meaningless.
python3 - "$BASE" <<'PY' || exit 1
import json, sys
b = json.load(open(sys.argv[1]))
bad = []
for o in b:
    sigs = [s for s in o['signals'] if s['surface'] == 'consumer']
    if not sigs:
        bad.append(o['case_id'] + " (no consumer signal)")
        continue
    if not any('advanced 1' in s['value'] for s in sigs):
        bad.append(o['case_id'] + " (" + sigs[0]['value'] + ")")
if bad:
    print("    baseline does not show a 1-message advance:", "; ".join(bad)); sys.exit(1)
print("    every case advanced exactly 1 message")
PY

echo "[2] stop the consumer and re-check"
docker stop accounting >/dev/null 2>&1 || fail "could not stop accounting"
fresh_journal
./bin/za-gate --check --topology "$TOPO" --cases /tmp/za-cases-all.json \
  --baseline "$BASE" --verdict /tmp/za-cons-verdict.json > /tmp/za-cons-check.log 2>&1
rc=$?

python3 - <<'PY' || exit 1
import json
v = json.load(open('/tmp/za-cons-verdict.json'))
if all(x['green'] for x in v):
    print("    the dead consumer PASSED the gate — the surface does not work"); raise SystemExit(1)
surfaces = set()
for x in v:
    if not x['green']:
        surfaces |= set(x.get('surfaces_diverged') or [])
print("    failing cases:", sum(1 for x in v if not x['green']), "/", len(v))
print("    surfaces that noticed:", sorted(surfaces))
# The proof of independence: no other surface may have noticed. If response/kafka/state also
# went red, the consumer surface is not what caught this.
extra = surfaces - {'consumer'}
if extra:
    print("    OTHER SURFACES ALSO DIVERGED:", sorted(extra))
    print("    -> this run does not isolate the consumer surface")
    raise SystemExit(1)
print("    ONLY the consumer surface noticed — this is the blind spot it exists for")
PY

echo "[3] restart the consumer, expect green again"
docker start accounting >/dev/null 2>&1 || fail "could not restart accounting"
echo "    waiting for the group to catch up"
for _ in $(seq 1 30); do
  lag=$(timeout 30 docker exec -e KAFKA_OPTS= kafka \
          /opt/kafka/bin/kafka-consumer-groups.sh \
          --bootstrap-server kafka:9092 --describe --group accounting 2>/dev/null \
        | awk '$2=="orders"{print $6}' | head -1)
  [ "${lag:-0}" = "0" ] && break
  sleep 2
done
fresh_journal
./bin/za-gate --check --topology "$TOPO" --cases /tmp/za-cases-all.json \
  --baseline "$BASE" > /tmp/za-cons-recheck.log 2>&1
rc2=$?
tail -6 /tmp/za-cons-recheck.log
[ "$rc2" -eq 0 ] || fail "still red after the consumer came back — the baseline is not stable"
[ "$rc" -ne 0 ] || fail "the dead consumer was never caught"

echo "CONSUMER SURFACE OK"
