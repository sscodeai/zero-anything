#!/usr/bin/env bash
# Determinism proof: 5 runs, normalise known-noise fields, assert byte-identical.
set -u
Z="$(cd "$(dirname "$0")/.." && pwd)"
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$Z/opentelemetry-demo" || exit 1

CP=$(docker port checkout 5050/tcp | head -1 | sed 's/.*://')
CART=$(docker port cart 7070/tcp | head -1 | sed 's/.*://')
OUT="${ZA_REPRO_DIR:-$Z/out/repro}"
mkdir -p "$OUT"; rm -f "$OUT"/*.json

REQ='{"userId":"moon-test-1","userCurrency":"USD","address":{"streetAddress":"1600 Amphitheatre Parkway","city":"Mountain View","state":"CA","country":"United States","zipCode":"94043"},"email":"moon@example.com","creditCard":{"creditCardNumber":"4432-8015-6152-0454","creditCardCvv":672,"creditCardExpirationYear":2039,"creditCardExpirationMonth":1}}'

for i in 1 2 3 4 5; do
  grpcurl -plaintext -import-path pb -proto demo.proto \
    -d '{"userId":"moon-test-1"}' localhost:$CART oteldemo.CartService/EmptyCart >/dev/null 2>&1
  grpcurl -plaintext -import-path pb -proto demo.proto \
    -d '{"userId":"moon-test-1","item":{"productId":"OLJCESPC7Z","quantity":2}}' \
    localhost:$CART oteldemo.CartService/AddItem >/dev/null 2>&1
  grpcurl -plaintext -import-path pb -proto demo.proto -d "$REQ" \
    localhost:$CP oteldemo.CheckoutService/PlaceOrder > "$OUT/run$i.raw.json" 2>&1
done

# Normalise: UUIDv1/uuid4-ish id fields only. Amounts, addresses, items must survive.
for i in 1 2 3 4 5; do
  sed -E 's/"(orderId|shippingTrackingId)": "[0-9a-f-]{36}"/"\1": "<UUID>"/' \
    "$OUT/run$i.raw.json" > "$OUT/run$i.norm.json"
done

echo "=== normalised run1 ==="
cat "$OUT/run1.norm.json"
echo
echo "=== pairwise comparison ==="
FAIL=0
for i in 2 3 4 5; do
  if diff -q "$OUT/run1.norm.json" "$OUT/run$i.norm.json" >/dev/null; then
    echo "run1 == run$i : IDENTICAL"
  else
    echo "run1 vs run$i : DIFFERS"
    diff -u "$OUT/run1.norm.json" "$OUT/run$i.norm.json"
    FAIL=1
  fi
done
echo
if [ $FAIL -eq 0 ]; then
  echo "VERDICT: 5/5 deterministic after UUID normalisation"
else
  echo "VERDICT: NOT deterministic"
fi
