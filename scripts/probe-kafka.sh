#!/usr/bin/env bash
# Verify the Kafka order-events edge is live and capture one message.
set -u
TOOLS_BIN="${TOOLS_BIN:-$HOME/tools/bin}"
export PATH="$TOOLS_BIN:$PATH"
cd "$(cd "$(dirname "$0")/.." && pwd)"/opentelemetry-demo || exit 1

CP=$(docker port checkout 5050/tcp | head -1 | sed 's/.*://')
CART=$(docker port cart 7070/tcp | head -1 | sed 's/.*://')
UID_="kafka-verify-$(date +%s)"

reset_cart () {
  grpcurl -plaintext -import-path pb -proto demo.proto \
    -d "{\"userId\":\"$UID_\"}" localhost:$CART oteldemo.CartService/EmptyCart >/dev/null 2>&1
  grpcurl -plaintext -import-path pb -proto demo.proto \
    -d "{\"userId\":\"$UID_\",\"item\":{\"productId\":\"OLJCESPC7Z\",\"quantity\":1}}" \
    localhost:$CART oteldemo.CartService/AddItem >/dev/null 2>&1
}

reset_cart
echo "=== placing order for $UID_ ==="
grpcurl -plaintext -import-path pb -proto demo.proto \
  -d "{\"userId\":\"$UID_\",\"userCurrency\":\"USD\",\"address\":{\"streetAddress\":\"1 Test St\",\"city\":\"Tokyo\",\"state\":\"TK\",\"country\":\"JP\",\"zipCode\":\"100-0001\"},\"email\":\"moon@example.com\",\"creditCard\":{\"creditCardNumber\":\"4432-8015-6152-0454\",\"creditCardCvv\":672,\"creditCardExpirationYear\":2039,\"creditCardExpirationMonth\":1}}" \
  localhost:$CP oteldemo.CheckoutService/PlaceOrder 2>&1 | head -8

echo
echo "=== kafka orders topic (last message, hex) ==="
timeout 25 docker exec kafka /opt/kafka/bin/kafka-console-consumer.sh \
  --bootstrap-server kafka:9092 --topic orders --from-beginning \
  --max-messages 1 --timeout-ms 15000 2>/dev/null | od -A d -t x1z | head -12
