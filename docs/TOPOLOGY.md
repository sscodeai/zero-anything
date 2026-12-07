# Checkout chain: measured topology and gate baseline

All facts below were measured on this host on 2026-12-07, not read from docs.
Target: `open-telemetry/opentelemetry-demo` v3.1.0 (Astronomy Shop).

## Why this chain

It is the most heterogeneous real system available: one Go entry point fanning out to
seven services written in seven different languages, over three different transports.
If the gate holds here it holds anywhere.

| Hop | From | To | Language | Transport | Side effect |
|---|---|---|---|---|---|
| 1 | checkout | cart | C# | gRPC | state in valkey |
| 2 | checkout | product-catalog | Go | gRPC | none |
| 3 | checkout | currency | C++ | gRPC | none |
| 4 | checkout | shipping | Rust | **HTTP POST /get-quote** | none |
| 5 | checkout | payment | Node | gRPC | charge (external) |
| 6 | checkout | email | Ruby | gRPC | sends mail (external) |
| 7 | checkout | quote | PHP | HTTP | none |
| 8 | checkout | kafka | - | Kafka produce | order events |

Entry point: `oteldemo.CheckoutService/PlaceOrder`, a **gRPC** call, not HTTP.
`checkout` exposes no HTTP listener; its health check is a gRPC health probe
returning `status: SERVING`.

## Transport mix (this is the central design constraint)

The chain is not uniformly gRPC. `quoteShipping` issues a hand-rolled
`http.NewRequestWithContext("POST", shippingSvcAddr+"/get-quote")` with a
`Content-Type: application/json` body, and reads back `cost_usd`. Everything else
is protobuf over gRPC. So the gate must key semantic comparison on
`(transport, service, method, canonical-args)` rather than assume one wire format.

Observed evidence: when the cart was empty, checkout returned
`shipping quote failure: failed POST to shipping service: expected 200, got 400`,
which proves hop 4 is ordinary HTTP and reached the Rust service.

## Determinism baseline: PASSED 5/5

Same logical request, cart reset before each run, `PlaceOrder` called five times.

Raw diff across runs: exactly two fields differ, `order.orderId` and
`order.shippingTrackingId`. Both are UUIDs (`orderId` is time-ordered UUIDv1, visible
in the shared `-f1e3-11f1-` middle segment).

After normalising those two fields only:

```
run1 == run2 : IDENTICAL
run1 == run3 : IDENTICAL
run1 == run4 : IDENTICAL
run1 == run5 : IDENTICAL
VERDICT: 5/5 deterministic after UUID normalisation
```

Everything else is byte-identical across runs, including cross-language money:

- `shippingCost` 17.98 USD, computed by the Rust service
- item `cost` 101.959999999 USD, converted by the C++ currency service
- address echo, item list, quantity

This is the evidence that the gate is sound. It does not prove the gate catches
bugs (that needs planted mutants) but it rules out unexplainable nondeterminism,
which is the failure mode that kills parity tools.

## Known upstream defect worked around

`ghcr.io/open-telemetry/demo:3.1.0-payment` ships without
`@opentelemetry/auto-instrumentations-node` while its compose entry hard-codes
`NODE_OPTIONS=--require @opentelemetry/auto-instrumentations-node/register`. The
container crash-loops with `MODULE_NOT_FOUND` and the chain never comes up.
`zero-override.yaml` blanks `NODE_OPTIONS` for payment. We gate on behaviour, not
telemetry, so the auto-instrumentation is not needed.

## Reproduce

```
bash up-checkout.sh            # brings up 12 containers, checkout chain only
bash probe-determinism.sh      # 5 runs + normalisation + pairwise diff
```

Artifacts land in `repro/`.

## Host constraints

6 cores, 15 GB RAM (~5 GB free), 55 GB disk free. The full demo (with Prometheus,
Grafana, Jaeger, the frontend and the load generator) is too heavy for this box;
only the checkout chain is brought up. Images are prebuilt from ghcr.io, never
compiled locally.
