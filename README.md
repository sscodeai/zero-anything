# zero-anything

**Migrate a fleet of legacy services to go-zero, and prove nothing changed.**

The hard part of a migration is never writing the new code — an agent can do that.
The hard part is answering *"is the new system actually the same?"* after the service
boundaries have been redrawn.

`zero-anything` answers that with a **black-box equivalence gate**. It records what
the original system does, replays the same inputs against the candidate, and calls
the migration done only when every observable consequence matches. Because the gate
sits at the system's outer boundary, the internal partition is free to change: seven
services can become three, and a cross-process HTTP hop can become an in-process
call, without invalidating the result.

Everything below is measured on a running system, not asserted.

See [CONTRIBUTING.md](CONTRIBUTING.md) for development workflow,
[SECURITY.md](SECURITY.md) for vulnerability reporting, and
[docs/standards/QUALITY.md](docs/standards/QUALITY.md) for the quality rules and
agent standards.

## Status

| Capability | State | Evidence |
|---|---|---|
| Behavioural gate (sound) | **works** | 3/3 green across consecutive runs, 0 false positives |
| Behavioural gate (powerful) | **works** | 3/3 planted defects caught, correct surface named |
| **Topology as data** | **works** | services / entry points / edges declared in `testdata/topology.json`; an idle declared edge fails the recording |
| **gRPC edges observed and mutable** | **works** | cart GetCart, cart EmptyCart, currency Convert journaled; a mutated argument is caught while the response stays normal |
| **Persisted state observed** | **works** | declared per-case Redis/Postgres probes; an un-cleared cart is caught on the state surface ALONE, with response, mail and Kafka all correct |
| go-zero rewrite of one service | **works** | `checkout` rewritten, 3/3 green × 3 against the original's baseline |
| Service repartition (2 → 1) | **works** | `shipping`+`quote` merged into `logistics`, gate green, internal hop reported as an accepted removal |
| `.api` generation end | **works** | synthesised 20 routes → goctl → 45 files → compiles; round trip is a fixed point, emission byte-stable |
| `.api` inference end | **works for JSON bodies** | 7 samples → 12 types + 2 routes → goctl → compiles |
| Review grouping | **works** | 11 raw conflicts collapse into 2 answerable questions; one answer rewrites all 11 fields |
| Async consumers, multi-entry-point scenarios | **works** | consumer-group committed offsets catch a stopped consumer on the consumer surface alone; multi-entry cases catch a skipped `EmptyCart` on `after.get-cart` |

## The target it was proven on

`open-telemetry/opentelemetry-demo` (Astronomy Shop) v3.1.0, checkout chain — chosen
because it is genuinely heterogeneous rather than conveniently uniform. The source
snapshot used by the proofs is pinned in `scripts/clone-demo.sh` so CI does not drift
with upstream `main`.

```
checkout (Go)
  ├─ gRPC → cart (C#)              state in valkey
  ├─ gRPC → product-catalog (Go)
  ├─ gRPC → currency (C++)
  ├─ HTTP → shipping (Rust)        POST /get-quote
  ├─ gRPC → payment (Node)         external charge
  ├─ HTTP → email (Ruby)           POST /send_order_confirmation
  ├─ Kafka → orders topic          protobuf order event
  └─ (shipping → quote (PHP)       POST /getquote, 8.99 per item)
```

Three transports, seven languages, eight edges, one entry point
(`oteldemo.CheckoutService/PlaceOrder`, itself gRPC).

## Five signal surfaces

The gate watches five independent classes of behaviour. Each is necessary; none
subsumes the others.

| Surface | What it captures | Why it is needed |
|---|---|---|
| `response` | the entry point's canonical JSON, noise fields masked | the externally visible contract |
| `downstream_http` | every outbound call — HTTP (method, path, body, reply) and gRPC (service, method, args, reply) | catches a dropped mail, a wrong quote, or a changed gRPC argument that the response happens not to reveal |
| `kafka` | the order event, UUID-masked, as printable fields | catches a missing or corrupted message, which no response exposes |
| `state` | declared persisted state, per case, from Redis or Postgres | catches work that never happened: data not written, or written and not cleared |
| `consumer` | declared consumer-group committed-offset delta per case | catches a published message that was never processed |

Each surface has at least one mutant only it can detect, or it is decoration. The four
that prove it:

- **`downstream_http` alone** — mail delivery silently dropped. The entry-point response is
  byte-identical and the Kafka message is unchanged.
- **`downstream_http` alone** — a gRPC argument rewritten while the reply stays correct.
- **`state` alone** — `EmptyCart` accepted and ignored. Response, mail and Kafka all
  correct; the cart is still populated.
- **`consumer` alone** — the accounting consumer stopped. Responses, edges, Kafka event and
  cart state all match; only the committed-offset delta moves from 1 to 0.

## Noise discipline

Parity tooling dies on unexplained nondeterminism. The noise set here was **measured,
not guessed**, and it is deliberately tiny: `orderId` / `order_id`,
`shippingTrackingId` / `shipping_tracking_id`, `transactionId` / `transaction_id`.
Everything else is compared byte for byte, including money computed across Rust, C++,
Go and PHP.

Five runs of the unmodified chain differed in exactly the id fields and nothing else
— that is the empirical basis for the set. Masking replaces the *value* and keeps the
*key*, so a field that disappears still reads as a structural difference.

## Repartition: merging services without breaking the gate

When services are consolidated, an internal edge legitimately disappears. A gate that
compares per-service calls calls that a regression and blocks a correct merge; a gate
that compares what the system does to its clients sees nothing change and is right.

`shipping`(Rust)+`quote`(PHP) → one go-zero `logistics` service. The
`shipping → quote` HTTP hop became an in-process call and the quote container was
removed from the network. The gate stayed green and **reported the disappearance**:

```
PASS case-single-item
  ~ accepted removal: [downstream_http] quote POST /getquote
    reason: The PHP quote service was merged into the logistics service...
    replaced by: internal/logic.Logistics.quoteUnitPrice (in-process)
```

Removals are declarations, not suppressions: matched by exact `(surface, key)`,
reported even on green cases, and proven unable to hide a real defect (breaking the
price on a client-facing surface still turns the gate red).

## `.api` synthesis

goctl has **no** `parse` command, and `.api` files are hand-written today. This project
synthesises them from traffic.

What the spike proved, and what it disproved about the obvious plan:

- the published `go-zero` module **does not contain goctl**; the parser is a separate
  module and must be a pinned dependency
- `api/format` is a **text formatter, not an AST emitter** — nothing in goctl turns a
  spec into text, so emission is ours to own and byte stability is ours to assert
- goctl **requires `@handler`** before every route; a synthesiser must invent handler
  names, and those name generated files

## Inference: conservative by construction

7 recorded samples produced 12 types and 2 routes with no schema supplied. The
valuable output is what it **refused to decide**.

```
[1] spelling-conflict  (9 occurrences)
    affects: Cost.CurrencyCode, Item.ProductId, Order.OrderId, Order.ShippingAddress, ...
    question: The same fields arrive as camelCase ("productId") and as snake_case
              ("product_id") depending on which client sent them. Which convention
              does the client of THIS api use?

[2] type-conflict  (2 occurrences)
    affects: Cost.Units, ShippingCost.Units
    question: was observed as [number string]. A protobuf int64 arrives as a JSON
              string while a plain JSON body sends a number...
```

`11 raw occurrences → 2 questions`. Answering them once rewrites all 11 fields.

**A field observed with two JSON kinds becomes `interface{}`, never a guess.** Picking
`int64` breaks half the real traffic; picking `string` breaks the other half; both
fail silently until production. `interface{}` compiles, generates a working project,
and is visibly wrong to a reviewer. A draft that is loudly incomplete beats a draft
that is quietly wrong.

## Install

```sh
go install github.com/sscodeai/zero-anything/cmd/za-gate@latest
go install github.com/sscodeai/zero-anything/cmd/za-double@latest
go install github.com/sscodeai/zero-anything/cmd/za-infer@latest
```

Requires Go 1.26.12+. For `goctl` project generation, install it separately:
`go install github.com/zeromicro/go-zero/tools/goctl@v1.11.0`.

Releases are tagged `vMAJOR.MINOR.PATCH`; `@latest` resolves to the newest published
release. See [docs/RELEASING.md](docs/RELEASING.md) for the version policy and release
checklist.

## Use

```sh
# 1. record what the ORIGINAL system does
za-gate --record --cases cases.json --baseline out/baseline.json

# 2. swap in the rewrite, then gate it against that baseline
za-gate --check --cases cases.json --baseline out/baseline.json

# declaring an internal edge a repartition removes
za-gate --check --cases cases.json --baseline out/baseline.json \
        --expected-removals expected-removals.json

# 3. draft a .api from what was recorded
za-infer .                 # writes inferred.api + review.json
za-infer . --apply         # fold the answered review.json back in
```

Exit codes: `0` everything matched, `1` a case diverged, `2` bad input or a missing
prerequisite, `3` the observation could not be taken, `4` the baseline is structurally
incomplete.

## Layout

```
cmd/za-gate/          behaviour comparator
cmd/za-double/        logging, mutation-capable HTTP double
cmd/za-infer/         traffic -> .api inference

internal/gate/        signal capture, canonicalisation, diffing, removals
internal/double/      the double's server and mutations
internal/infer/       type/route inference, decision grouping, review application
internal/apidraft/    .api model and text emitter

services/checkout/    the go-zero rewrite of the Go checkout service
services/logistics/   the merged Rust-shipping + PHP-quote service

deploy/               compose overlays (kafka, doubles, merged topology)
scripts/              build, acceptance, mutation, repartition runners
templates/scaffold/   AGENTS.md, .golangci.yml, Makefile seeded into scaffolded projects
docs/                 findings and architecture
testdata/             recorded cases and baselines
```

## Reproduce

The full proof needs Docker and the demo's images:

```sh
bash scripts/install-tools.sh   # grpcurl, goctl, buf
bash scripts/clone-demo.sh      # pinned opentelemetry-demo source snapshot

bash scripts/build.sh           # build every binary
make acceptance                 # soundness + power on the split topology
make repartition                # merge two services, verify, prove the exemption isn't a hole
make infer                      # traffic -> .api -> review -> goctl -> compile
```

Or, without the harness: `make ci` runs gofmt, vet, tests and the pre-publication audit.

## Honest scope

- **Only `checkout` and the `shipping`+`quote` merge are migrated.** The other services
  still run their original implementations.
- **gRPC doubles cover `cart`, `currency`, and `payment`; HTTP doubles cover `quote`
  and `email`.** The `checkout` entry point and the original `shipping` service are not
  wrapped in forwarding doubles, so their outbound calls are observed through the
  responses and journaled edges they produce.
- **Topology is data, not a graph UI.** Services, entry points, and edges are declared
  in `testdata/topology.json`, and failures name the edge that moved; there is no
  interactive topology visualisation.
- **Inference covers JSON bodies only**: no query parameters, no path templates
  (`GET /x/:id`), no status codes, no headers, no error responses. It is structural,
  not semantic — it knows `Units` is a number, not that it is a money amount whose
  `Nanos` companion must be split.
- **The review step is a file, not a UI.** `review.json` is answerable by hand or by a
  script; nothing guides a reviewer through it interactively.

## Licence

MIT. The vendored observation vocabulary owes its shape to
[rust-anything](https://github.com/erkamyaman/rust-anything) (MIT) via
[go-anything](https://github.com/boracomet/go-anything) (MIT); see `NOTICE`.
