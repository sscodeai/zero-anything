#!/usr/bin/env bash
# Reproducibility probe for the checkout chain.
# Same logical request twice, compare everything except known-noise fields.
set -u
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$(cd "$(dirname "$0")/.." && pwd)"/opentelemetry-demo || exit 1

CP=$(docker port checkout 5050/tcp | head -1 | sed 's/.*://')
CART=$(docker port cart 7070/tcp | head -1 | sed 's/.*://')

REQ='{"userId":"moon-test-1","userCurrency":"USD","address":{"streetAddress":"1600 Amphitheatre Parkway","city":"Mountain View","state":"CA","country":"United States","zipCode":"94043"},"email":"moon@example.com","creditCard":{"creditCardNumber":"4432-8015-6152-0454","creditCardCvv":672,"creditCardExpirationYear":2039,"creditCardExpirationMonth":1}}'

run_once () {
  local n="$1"
  # fresh cart state for a deterministic pre-condition
  grpcurl -plaintext -import-path pb -proto demo.proto \
    -d '{"userId":"moon-test-1"}' localhost:$CART oteldemo.CartService/EmptyCart >/dev/null 2>&1
  grpcurl -plaintext -import-path pb -proto demo.proto \
    -d '{"userId":"moon-test-1","item":{"productId":"OLJCESPC7Z","quantity":2}}' \
    localhost:$CART oteldemo.CartService/AddItem >/dev/null 2>&1
  grpcurl -plaintext -import-path pb -proto demo.proto -d "$REQ" \
    localhost:$CP oteldemo.CheckoutService/PlaceOrder > "run${n}.json" 2>&1
}

run_once 1
run_once 2

echo "=== run1 ==="; cat run1.json
echo "=== run2 ==="; cat run2.json
echo "=== diff (raw) ==="
if diff -u run1.json run2.json > /tmp/raw.diff 2>&1; then
  echo "IDENTICAL"
else
  cat /tmp/raw.diff
fi
