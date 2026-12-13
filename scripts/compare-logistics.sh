#!/usr/bin/env bash
# Compare the merged logistics service against the two services it replaces.
Z="$(cd "$(dirname "$0")/.." && pwd)"
#
# This is the repartition check in isolation: same requests at the same paths,
# byte-for-byte responses. It runs before the full gate because a local mismatch
# is cheaper to read here than through three observation surfaces.
set -u
cd "$(cd "$(dirname "$0")/.." && pwd)"/zero-logistics
go build -o /tmp/logistics . || exit 1
sed 's/Port: 50050/Port: 15050/' etc/logistics.yaml > /tmp/log-test.yaml

pkill -f "/tmp/logistics -f /tmp/log-test.yaml" 2>/dev/null
sleep 1
/tmp/logistics -f /tmp/log-test.yaml >/tmp/logistics.log 2>&1 &
sleep 2

SP=$(docker port shipping 50050/tcp | head -1 | sed 's/.*://')
fail=0

echo "=== /get-quote: shipping (Rust) vs logistics (merged) ==="
for n in 1 2 3 4 5 7 10 25; do
  req="{\"address\":{\"streetAddress\":\"1 Test St\",\"city\":\"Tokyo\",\"state\":\"TK\",\"country\":\"Japan\",\"zipCode\":\"100\"},\"items\":[{\"productId\":\"OLJCESPC7Z\",\"quantity\":$n}]}"
  orig=$(curl -s --noproxy '*' -X POST -H 'Content-Type: application/json' -d "$req" "http://127.0.0.1:$SP/get-quote")
  mine=$(curl -s --noproxy '*' -X POST -H 'Content-Type: application/json' -d "$req" "http://127.0.0.1:15050/get-quote")
  if [ "$orig" = "$mine" ]; then
    echo "  n=$n OK   $orig"
  else
    echo "  n=$n DIFF"
    echo "    orig=$orig"
    echo "    mine=$mine"
    fail=1
  fi
done

echo
echo "=== /getquote: quote (PHP) vs logistics (merged) ==="
# The PHP service is the reference for this endpoint, but it is not running in
# the gated chain (the double stands in for it). Compare against the arithmetic
# the PHP source defines: 8.99 per item, round to 2 decimals.
for n in 1 2 3 5 10; do
  mine=$(curl -s --noproxy '*' -X POST -H 'Content-Type: application/json' \
    -d "{\"numberOfItems\":$n}" "http://127.0.0.1:15050/getquote")
  want=$(python3 -c "print(round(8.99*$n, 2))")
  if [ "$mine" = "$want" ]; then
    echo "  n=$n OK   $mine"
  else
    echo "  n=$n DIFF  mine=$mine want=$want"
    fail=1
  fi
done

echo
echo "=== /ship-order: tracking id shape ==="
ship=$(curl -s --noproxy '*' -X POST -H 'Content-Type: application/json' \
  -d '{"address":{"streetAddress":"1 Test St","city":"Tokyo","state":"TK","country":"Japan","zipCode":"100"},"items":[{"productId":"OLJCESPC7Z","quantity":1}]}' \
  "http://127.0.0.1:15050/ship-order")
echo "  $ship"
echo "$ship" | grep -qE '"tracking_id":"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"' \
  || { echo "  tracking id is not a UUID"; fail=1; }

echo
if [ $fail -eq 0 ]; then
  echo "VERDICT: merged service matches both originals"
else
  echo "VERDICT: MISMATCH"
fi
exit $fail
