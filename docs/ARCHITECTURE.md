# Architecture

## The one idea

A migration is done when the system's **clients** cannot tell it happened. Everything
else — which services exist, how many there are, what protocol carries an internal
call — is an implementation detail the gate must not care about.

That single decision drives every other choice here. It is also what makes service
repartition possible: merging two services deletes an internal edge on purpose, and a
gate that watched internal edges would call that a regression.

## Five signal surfaces

```
                    ┌─────────────────────────┐
                    │   the client's view     │   ← the only thing compared
                    └─────────────────────────┘
                                 ▲
     ┌───────────────┬───────────┼───────────┬───────────────┐
     │               │           │           │               │
 response     downstream_http   kafka      state          consumer
 canonical JSON  HTTP + gRPC  masked event  Redis/Postgres  offset delta
     │               │           │           │               │
  ┌──┴──┐        ┌───┴───┐   ┌───┴───┐   ┌───┴───┐      ┌────┴────┐
  │ gRPC│        │doubles│   │broker │   │probes │      │  group  │
  │entry│        │journal│   │topic  │   │       │      │ offsets │
  └─────┘        └───────┘   └───────┘   └───────┘      └─────────┘
```

**Observation** (`internal/gate/observe.go`) drives one request or multi-entry `steps`
window against the live system and collects signals from all five surfaces: canonical
response, journaled outbound calls, Kafka events, declared state probes, and committed
consumer-group offsets.

**Canonicalisation** (`internal/gate/signal.go`) re-encodes every payload with sorted
keys and masks the measured noise fields. Masking replaces a *value* and keeps the
*key*, so a disappearing field still reads as a structural difference.

**Comparison** (`internal/gate/signal.go` `Diff`) buckets signals by `(surface, key)`
and reports MISSING / EXTRA / CHANGED. The surface tag is what makes a failure
actionable: "the mail body changed" is a different bug from "the response changed".

## Why five surfaces, and not one

| Mutant | Caught by |
|---|---|
| shipping quote one cent too high | `response` + `downstream_http` |
| quote service returns `{}` | `response` + `downstream_http` + `kafka` |
| confirmation mail silently dropped | **`downstream_http` only** |
| `EmptyCart` accepted and ignored | **`state` only** |
| accounting consumer stopped | **`consumer` only** |

A gate watching only the response sees a byte-identical success and passes a system
that stopped sending receipts, failed to clear persisted state, or stopped processing
published events. Each surface must have at least one mutant only it can detect, or it
is decoration.

## Expected removals: a declaration, not a suppression

`internal/gate/removals.go`.

```json
{ "removed": [
  { "surface": "downstream_http",
    "key": "quote POST /getquote",
    "reason": "merged into logistics; now an in-process call",
    "replaced_by": "internal/logic.Logistics.quoteUnitPrice" }
]}
```

Three properties keep this from becoming a hole:

1. **Identity, not category.** An exact `(surface, key)` match. A rule like "ignore
   downstream_http differences" would blind the gate to every outbound edge.
2. **Reported on green.** The verdict prints `~ accepted removal: ...` even when
   everything passes. A silently tolerated disappearance is indistinguishable from a
   bug nobody looked at.
3. **Proven unable to hide a defect.** After a merge passes, breaking a client-facing
   value must still turn the gate red. `scripts/repartition.sh` phase 3 does exactly
   this and fails if the exemption swallows it.

## Inference: `internal/infer/`

```
samples ──fold──▶ per-type field observations ──resolve──▶ structs + decisions
                    (kinds, spellings, counts)                    │
                                                                  ▼
                                                   group by CAUSE ──▶ questions
                                                                  │
                                            review.json ──answer──┘
                                                                  ▼
                                                             emit .api
```

**Folding** keys fields by their EXPORTED name, not the raw JSON key: `orderId` and
`order_id` both export to `OrderId`, and keying by the raw name produced two members
with the same Go name — which does not compile.

**Resolving** never guesses on conflict. Two JSON kinds for one field → `interface{}`
plus a `Decision`. Two spellings → keep both as evidence, choose one for the tag, and
say so.

**Grouping** is the difference between a usable draft and a wall of warnings. The first
version grouped on exact evidence and produced 9 questions from 11 occurrences, because
every spelling conflict involves a different pair of names. All nine are the *same
cause* — one client sends camelCase, another sends snake_case — so spelling conflicts
group by the **detected convention pair**. Result: `11 → 2`.

**Applying** an answer must reach every member of the group. Choosing `snake_case`
rewrites 9 tags plus 2 types in one step; `scripts/` acceptance asserts that.

## Emitting `.api`: ours, deliberately

goctl's `api/format` takes a **string** and fixes indentation with a `bufio.Scanner`.
There is no AST-to-text path and `spec.ApiSpec` has no `Marshal`. So
`internal/apidraft/model.go` owns emission, and owns two obligations that normally
belong to a canonicaliser:

- **round-trip fixed point**: parse → emit → parse yields the same model
- **byte stability**: emitting the same model twice produces identical bytes

Without the second, every regeneration produces a spurious diff.

Two grammar constraints the emitter cannot avoid: every route needs `@handler` (goctl
rejects it otherwise, and the name determines generated file names), and struct tags
already carry their own backticks (adding a pair yields `` ``json:"x"`` ``, a parse
error on the first field).

## Services

`services/checkout/` — the go-zero `zrpc` rewrite of the Go checkout service. It keeps
the original's eight-step order (`cart → quote → convert → charge → ship → empty cart
→ mail → kafka`) because the gate compares call multisets, and a reordering that
changes what a downstream sees is a migration defect, not a refactor.

`services/logistics/` — the merged Rust-shipping + PHP-quote service on go-zero `rest`.
The pricing rule that used to be a remote dependency is now `CostPerItem` in
`etc/logistics.yaml` and a function call. **A network address becoming a value is what
a merge looks like in configuration.**

Two go-zero behaviours that cost a boot cycle each: `zrpc.MustNewServer` takes
`func(*grpc.Server)`, not `grpc.ServiceRegistrar`; and go-zero already registers
`grpc.health.v1.Health`, so adding your own panics with `duplicate service
registration` and the container crash-loops.

## Deliberate non-goals

- **Not a translator.** Like rust-anything, this has no code translator inside. An
  agent writes the Go; the gate decides whether it is right.
- **Not a per-service comparator.** Comparing each service in isolation breaks the
  moment you merge two, which is the case the tool exists for.
- **Not a schema oracle.** Inference proposes; a human confirms. A wrong inferred type
  silently becomes a wrong struct in every generated handler.
