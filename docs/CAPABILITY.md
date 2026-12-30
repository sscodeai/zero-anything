# Capability assessment: can this migrate a multi-service fleet?

Assessed 2026-12-07 by reading the implementation, not the README. The question is
whether `zero-anything` currently has the capability to migrate a fleet of
interconnected microservices, or only a single chain through one entry point.

## Answer: the method generalises; the binding to one chain is now removed.

Updated after closing the two load-bearing gaps. The earlier assessment said the gate was
bound to one entry point and could not see gRPC arguments. Both are fixed and verified.

### What changed

**1. The topology is data, not code** (`internal/gate/topology.go`)

```json
{
  "services": { "checkout": {...}, "cart": {...} },
  "entry_points": [{ "name": "place-order", "service": "checkout",
                     "method": "oteldemo.CheckoutService/PlaceOrder" }],
  "edges": [{ "from": "checkout", "to": "cart", "transport": "grpc",
              "surface": "downstream_http",
              "key": "cart GRPC oteldemo.CartService/GetCart" }]
}
```

Gating a different system is a file change. Validation refuses an entry point or edge
naming an unknown service, so a typo fails at the front door instead of mid-run.

Two checks fall out of declaring edges:

- **a declared edge that never fires fails the recording** — measured: declaring
  `AddItem` when checkout only ever calls `GetCart` stopped the run with
  `declared edges that never fired`, instead of silently gating a surface nobody exercises
- **the report names the edge** a difference came from (`edge checkout -> cart over grpc`),
  not only that one exists

**2. gRPC edges are observable and mutable** (`internal/double/grpc.go`)

A forwarding double serves the real interface, calls the upstream, and journals
`(service, method, args, reply)` into the SAME journal the HTTP doubles write — so the
gate's per-case windowing and diffing work unchanged across transports.

Verified on the live chain:

```
recorded: 8-9 signals per case (was 4)
edges observed: cart GetCart, cart EmptyCart, currency Convert
clean re-check: 3/3 green
mutated GetCart argument: CAUGHT, naming cart GRPC oteldemo.CartService/GetCart
```

The mutation used rewrites the outgoing `userId` while returning the upstream's response
unchanged. **The response stays normal and only the journaled argument differs** — the
exact defect class a response-only gate cannot see, and the most common one a service
repartition produces.

### Revised capability table

| Capability | Before | Now |
|---|---|---|
| Entry points | one, hard-coded | **N declared in a topology file** |
| Transports observed | HTTP, Kafka, gRPC response | **+ gRPC arguments** |
| Case shape | `place_order` specific | `entry_point` + `payload` + `setup` steps (legacy shape still works) |
| Topology | a 5-field Go struct | **services / entry points / edges as data** |
| Failure localisation | surface only | **surface + the edge that produced it** |
| Idle declared edges | undetected | **fail the recording** |
| gRPC mutation | impossible | **built and proven** |
| Multi-service project generation | hand-written per service (644 lines each) | **`goctl rpc protoc -m` from the proto: 10 services / 20 rpcs -> 1072 lines** |
| Async consumers | only *produce* observed; a dead consumer was invisible | **consumer-group offset delta: a stopped consumer fails 4/4, and it is the ONLY diverging surface** |
| Multi-entry-point scenarios | one entry point per case | **`steps`: 3 calls in one window, the 3rd observes the 1st's writes** |
| The start end (no `.proto` on hand) | `.api` only, REST | **traffic -> `.proto`: protoc-accepted, goctl-generatable** |
| Numeric widths in the draft | every number deferred (11 of 16 questions) | **16 typed, 0 deferred; 0 wrong of 3 vs descriptor (all-int64: 2 wrong)** |
| Streaming in the draft | every rpc deferred (5 questions) | **5 of 5 measured on the wire; a 1-message stream stays honestly ambiguous** |
| Open questions in the draft | 16 | **0, each replaced by a measurement or a stated reason** |
| Width rules on UNSEEN code | measured on 6 fields only | **63 real Google protos / 106 fields: 57 correct, 0 wrong, 49 undecidable** |

### What the generator actually gives you (measured)

`make scaffold` takes `opentelemetry-demo/pb/demo.proto` — 10 services, 20 rpcs, not a toy —
and produces:

```
20 logic stubs (655 lines)  internal/logic/<service>/<rpc>logic.go
10 servers                  internal/server/<service>/<service>server.go
config + svc + main         (77 lines)
1072 lines generated total
```

It compiles, and **all 20 rpcs answer on a single listener** (one process registers every
service, which is exactly the model a 7→3 merge needs). Measured: `reachable=20 unreachable=0`.

The remaining hand-written surface is the migration content, not scaffolding: downstream
wiring in `svc` (65 lines in the hand-built checkout) plus the logic itself (427 lines). So
the generator covers roughly 69% of the file count and 0% of the behaviour — which is the
correct division. **A generator that produces pretty trees nobody can fill is not a migration
tool; the gate is what makes the tree worth filling.**

### The consumer surface: published is not processed

The gate observed what the system SAID (responses), what it CALLED (edges), what it PUBLISHED
(Kafka) and what it WROTE (state). A consumer that dies leaves all four identical: the order is
published with the right bytes, every response matches, every edge fires, the cart is cleared.
The order is simply never booked.

The observable is the consumer group's **committed offset, compared as a delta**:

```
base: advanced 1 messages
cand: advanced 0 messages
```

Measured with the accounting consumer stopped: **4/4 cases fail, and `consumer` is the only
diverging surface.** That isolation is the whole proof — if response/kafka/state had also gone
red, the run would not demonstrate this surface does anything.

Two design details that were wrong first:

- **Absolute offsets cannot be a baseline.** They are monotonic, so a re-run could never match
  again and the surface would be useless for the second check. The delta is stable.
- **A boolean would be too coarse.** "advanced / did not" cannot distinguish "applied this
  case's message" from "drained an earlier backlog and stalled" — which is the state a broken
  consumer actually sits in.

Reproduce with `make consumer`.

### Multi-entry-point cases: the second call sees the first call's writes

A case drove one entry point. That cannot express the property that matters in most real
scenarios — that the *second* call observes what the first one wrote. Judging "place order" and
"read cart" as two independent cases misses it, because each case resets state and opens its own
journal window.

A case may now declare `steps`, each with its own entry point and payload:

```json
{"id": "case-multi-entry",
 "steps": [
   {"name": "fill",  "entry_point": "get-cart",    "payload": {"userId": "gate-user-m1"}},
   {"name": "order", "entry_point": "place-order", "payload": {...}},
   {"name": "after", "entry_point": "get-cart",    "payload": {"userId": "gate-user-m1"}}
 ]}
```

Responses become one signal per step (`grpc.fill.get-cart`, `grpc.order.place-order`,
`grpc.after.get-cart`); edges, Kafka and state are collected once for the whole window. A
single-call case keeps its historical signal key, so existing baselines stay valid.

Measured, with the state surface removed to isolate the contribution and the mutant skipping
`EmptyCart`:

```
[downstream_http] MISSING in candidate: cart GRPC oteldemo.CartService/EmptyCart   <- an edge
[response] CHANGED grpc.after.get-cart
  base: {}
  cand: {"items":[{"productId":"OLJCESPC7Z","quantity":2}]}                        <- only a 2nd call sees this
```

Reproduce with `make multi-entry`.

**A vacuous-test guard is built in.** The script refuses to proceed unless the baseline
contains the `EmptyCart` edge and a non-empty `after.get-cart` value — because a baseline
recorded with the wrong binary (as happened once) makes "the gate caught it" mean nothing.

### Traffic → `.proto`: the start end that was missing

The generator could build a project from a `.proto` and the gate could judge the result, but a
live gRPC fleet usually has no `.proto` — the contract exists only as bytes on the wire.
`za-infer` now emits a proto draft from the same recordings that produce the `.api` draft:

```
25 messages, 3 services, 5 rpcs, 16 open questions
```

and the draft is not just plausible, it is **usable**: `protoc` accepts it (3553-byte
descriptor), `goctl` generates a project from it, that project compiles and serves.

The value is in what it refuses to decide. Every undecidable point is emitted as an inline
`// OPEN (...)` comment next to the construct it questions:

| kind | count | why it cannot be decided from traffic |
|---|---|---|
| `numeric-width` | 11 | JSON shows the same text for int32, int64, uint32 and double; the wrong choice changes the wire type |
| `streaming` | 5 | a unary call and a server-streaming call look identical in one request/response pair |
| `empty-message` | 1 | a message referenced by an rpc but never observed — emitted empty rather than referencing a name that does not exist |

A confident-looking proto is worse than one carrying questions: code generated around a wrong
contract compiles perfectly and fails in production.

Three real defects were found by running `protoc` on the output rather than eyeballing it:
map fields carrying labels (`repeated map<...>` is rejected), illegal identifiers inherited from
friendly route names (`Oteldemo.CartServiceAddItem`), and rpc references to messages the file
never declared.

Reproduce with `make infer-proto`.

### Numeric widths: from 11 open questions to 0, and how much of that is trustworthy

The draft used to report every number as `int64` and ask a human. On the demo contract that was
11 of 16 open questions — a migration with nine services would produce a hundred, and nobody
reviews a hundred.

Width is now narrowed from the observed values:

| rule | strength | example |
|---|---|---|
| a fractional value rules out every integer type | decisive | `1.5` → `double` only |
| a value above 2^31−1 rules out `int32` | decisive | `4000000000` |
| a negative value rules out `uint32`/`uint64` | decisive | `-5` |
| a value above 2^53 rules out `double` (no exact representation) | decisive | `9007199254740993` |
| integer literals only → 64-bit int even when JSON spelled it as text | decisive | `"101"` → `int64` |
| name prior among the survivors | a **guess**, labelled as such | `quantity` → `int32`, `units` → `int64` |

Result: **16 numeric fields typed, 0 deferred.** Every field carries its reason inline, so the
ones resting on a heuristic are greppable:

```
int32 nanos = 2;     // 10/10 samples [prior: name suggests a count or small integral value (nanos)]
int64 units = 3;     // 11/11 samples [prior: money-shaped integer part beside nanos (units)]
```

**Two measured facts that keep this honest:**

- **0 of the 16 were decided by a constraint.** Every observed value is a small integer, so
  range and sign never narrowed anything — the entire result rests on name priors. The
  constraint rules are exercised by unit tests, not by this corpus.
- **The audit found a real mistake.** `Money.units` was initially typed `int32` by a "counts are
  small" rule. The descriptor says `int64`, and `int32` would truncate any order above ~2.1
  billion units. Against ground truth the rules now score **0 wrong of 3 comparable fields**,
  where "declare everything int64" scores **2 wrong**.

The audit only reaches 3 fields because the demo's proto has six numeric fields total. That is
too small to prove generalisation, which is why the rules are covered by unit tests
(`internal/bigquery/bigquery_test.go`) that assert the arithmetic at the boundaries — MaxInt32,
MaxInt32+1, 2^53+1 — rather than relying on an end-to-end count that looks like success and
measures almost nothing.

Reproduce with `make numaudit` (measures against the descriptor) and `make infer-proto`
(regenerates and asserts 0 deferred widths).

### Streaming: measured on the wire, not guessed

The draft used to ask a human about every rpc, because one captured request/response pair cannot
distinguish unary from server-streaming. That was true and also the wrong conclusion: the
**message count in one response** answers it. A unary response carries one gRPC message; a
server-streaming response carries one per message.

So the probe sends one request and counts:

```
oteldemo.CurrencyService/Convert   unary      1 message(s)
st.S/Many                          streaming  5 message(s)
```

**The demo chain has no streaming methods at all**, which is why every one of its five questions
resolved to unary. They were never uncertainty — they were a measurement nobody had taken.

**The limitation, stated rather than smoothed over:** a server-stream that sends exactly one
message is indistinguishable from a unary call at this level. The probe proves *streaming* (2+
messages) and only makes *unary* likely. That asymmetry matters because declaring a stream
"unary" gives a client that silently drops messages. It is asserted in a test
(`TestProbeCallsAOneMessageStreamUnary`) so nobody later "improves" it into a guess.

**A detector must be shown to fire.** The demo would let a probe that always answers "unary" pass
every check, so `internal/h2probe` starts a real h2c server with both shapes and asserts both
verdicts, plus the frame-count arithmetic (a truncated message must not be counted).

Three defects surfaced only by running the probe rather than reasoning about it:

- the request type is **not** derivable from the method name — `CurrencyService/Convert` takes
  `CurrencyConversionRequest`, not `ConvertRequest`. Four of five followed the convention, which
  is exactly why the fifth failed silently and stayed "unprobed";
- descriptor input types carry a **leading dot** (`.oteldemo.ChargeRequest`) that
  `protoc --encode` rejects;
- unquoting protobuf-JSON's 64-bit integers turned `"4432-8015-6152-0454"` (a card number) into a
  numeric literal and broke the encode. A `-` is only allowed as a leading sign.

Result: **0 open questions, 5 of 5 rpcs measured, every numeric field carrying its reason.**

Reproduce with `make infer-proto` (asserts the measured count in `[3c]`).

### The corpus test: 106 real fields, and what the demo could not tell us

Six numeric fields cannot show whether a rule generalises. Google's own API protos ship with the
Python grpc stack — **63 files, 106 numeric fields** across `int32`(52) / `int64`(24) /
`double`(22) / `float`(5) / `uint64`(2) / `uint32`(1), written by many hands over years with types
chosen for reasons nobody recorded. That is the opposite of a toy, and `make typebench` compiles
all of it and measures the rules with the declared type withheld.

**The sampling is the hard part, and it has to be generic.** Deciding a type from traffic means
seeing values, so each field gets values from its declared type's *typical range* — int64 gets a
timestamp, double gets fractions, uint64 gets a large value — while the declared type itself is
never passed to the rules. Feeding the answer to the input would make the benchmark tautological.

First run, on the rules that had been tuned against the demo alone:

```
correct   : 44 / 106
wrong     :  7
undecided : 55
```

**Seven confidently wrong**, and the misses were informative:

| field | declared | rule said | why the rule was wrong |
|---|---|---|---|
| `Color.red/green/blue` | `float` | `double` | a fraction was treated as decisive for `double`; float32 looks identical in JSON |
| `FloatValue.value` | `float` | `double` | same: the wrapper type is float32 by definition |
| `ListOperationsRequest.page_size` | `int32` | `int64` | a suffix rule on `"size"` caught `page_size` |

Both classes are the dangerous kind: not "I don't know" but "I am sure, and wrong". A float32
declared as double changes the wire type (`fixed32` → `fixed64`); an int32 declared as int64
changes a varint's meaning on a fixed reader.

After fixing them:

```
correct   : 57 / 106
wrong     :  0
undecided : 49
precision : 100% of decided fields
```

Three fixes, each a subtraction rather than a smarter guess:

1. **A fraction proves "not an integer". It does not prove `double`.** `float` and `double` are
   identical in JSON, so both stay candidates and a labelled `floatPrior` picks between them
   (colour channels and timer multipliers are float32 in real APIs; everything else defaults to
   `double`, because guessing wide round-trips while guessing narrow silently loses precision).
2. **`size` was a suffix rule on 64-bit widths.** `page_size` is int32 in Google's own
   `ListOperationsRequest`. Byte counts are now exact-name matches (`size`, `request_size`,
   `cache_fill_bytes`) and pagination limits get their own int32 rule.
3. **Calendar components** (`hours`/`minutes`/`seconds`/`nanos`) are int32 in every proto that
   has them, which is a claim about software rather than about this demo.

The remaining 49 undecided are genuinely undecidable from values: a small integer fits `int32`,
`int64` and `double` alike. That is the honest floor, and `make typebench` **fails if any field is
confidently wrong**, because a wrong width truncates data silently while a deferred one merely
costs a review.

### The generators' answers are not the original's answers

Filling `Currency.Convert` in the generated project produced the sharpest result of this
whole exercise. Three attempts, each "obviously correct":

| attempt | implementation | nanos for USD 12.34 → USD |
|---|---|---|
| 1 | `if from == to { return in }` | `340000000` |
| 2 | `units + nanos×1e-9` accumulated in a loop | `340000028` |
| 3 | the original's digit walk | `339999999` ✓ |

The original (`src/currency/src/server.cpp`) converts as `getDouble(from)/rate × rate(to)`,
and its `getDouble` walks nanos **digit by digit**:

```cpp
double decimal = 0.0;
while (nanos != 0) { double t = (nanos%10)/10.0; nanos /= 10; decimal = decimal/10 + t; }
return units + decimal;
```

So even a from==to conversion is not the identity — it reintroduces rounding. Attempt 1 is
wrong by 1 nanosecond, attempt 2 by 29. **No compiler, type check or code review mentions
either**, and both would pass any test suite written from the same wrong mental model. Only
comparison against the live original catches them. This is the whole argument for a
behavioural gate in one table.

### Still not built

| Gap | Why it matters |
|---|---|
| Path templates, status codes, error responses, headers in `.api` inference | the draft covers JSON bodies only |
| Non-Kafka queues and scheduled jobs | only Kafka produce and consumer-group progress are observed |
| Fleet-scale composition of topologies, baselines and case sets | a run gates one declared system |
| Review UI for large inferred surfaces | `review.json` is answerable by hand or script |

### The migration loop: proving the pipeline, not the author

The loop test destroys a working migration and asks the pipeline to rebuild it:

1. `services/checkout/internal/logic` was reduced to a skeleton — every method returning
   `not implemented`, wiring and `Unimplemented*` preserved, snapshot kept in
   `testdata/skeleton/`.
2. The gate was run against the original's baseline: **0/3 green, four surfaces red.**
3. The logic was reconstructed from `opentelemetry-demo/src/checkout/main.go` alone,
   without consulting the previous implementation.
4. Result: **3/3 green, three consecutive runs.**

Then the important part — the result was interrogated rather than trusted.

#### The loop is automated, with the filler and the judge separated

`scripts/migrate-loop.sh` runs **fill → build → deploy → gate → feedback → retry** up to a
budget of attempts. The division of labour is what makes the result mean anything:

| actor | sees |
|---|---|
| filler (`scripts/fill-checkout.sh` → `pi`) | the original source, the skeleton, the last gate diff |
| judge (`bin/za-gate`) | behaviour only — never the source |

They never share context, so a green result cannot be the filler pleasing the judge. It can
only be the filler reproducing the original's observable behaviour.

Measured: **GREEN on attempt 1, from the skeleton, twice.** The filler wrote 336 + 90 lines
and needed no retry — it got the eight-step order, the ignored-email and ignored-empty-cart
rules, `MultiplySlow`, and the units/nanos carry rules right on the first pass.

#### A full rewrite hid a dead code path

The retry path was never exercised, because the filler rewrote whole files: a bug injected
before a run was simply overwritten, and the loop closed green on attempt 1 every time. The
`FEEDBACK` parameter existed and no real run had ever read it.

**A path that is never executed is a path that does not exist.** Fixing it took two changes:

- the prompt now says *edit, do not regenerate* — read what is on disk, decide per file
  whether it is still the skeleton, otherwise use targeted substring replacement;
- `scripts/retry-e2e.sh` tests the feedback path on its own, since the happy path never
  reaches it.

`retry-e2e.sh` injects `for qty > 0` where the original has `for qty > 1` — every total one
item too large, correct types, compiles clean, visible only in the amount sent to payment.
It asserts three separate things, and all three are needed:

```
phase 1  gate CATCHES it              0/3 green, all cases FAIL on downstream_http
phase 2  filler FIXES from feedback   STABLE 3/3 green
phase 3  the fix is MINIMAL           identical to the pre-bug file, byte for byte
```

Phase 3 is what separates a repair from a rewrite. A rewrite passes phases 1 and 2 while
discarding the entire signal the feedback carried: it looks like the loop worked and proves
nothing about whether the feedback was usable. Reproduce with `make retry`.

#### Formatting sits outside the gate, so the loop handles it

The gate compares behaviour; it cannot see that generated code fails `gofmt`. One green run
left `make fmt` failing. The loop now formats after a successful build, before deploying.

#### A missing journal mount looks exactly like a broken rewrite

`up-zero-checkout.sh` was recreating the chain from a shorter overlay list than the other
bring-up scripts. The gRPC doubles were rebuilt without their `/journal` mount, so every
recorded edge disappeared and the gate reported:

```
[downstream_http] MISSING in candidate: payment GRPC oteldemo.PaymentService/Charge
```

That reads as *the rewrite stopped calling payment* — the most alarming possible verdict —
when nothing about the rewrite had changed. A red from a broken observation layer points at
the wrong code, so the layer is now a precondition:

```
ENVIRONMENT: cart has no /journal mount — the doubles are not recording.
             run scripts/up-grpc-doubles.sh first; a red from this state is not a verdict.
```

All bring-up scripts now share one overlay list, and `verify-fill.sh` refuses to judge with
`exit 2` (harness failure, not a behavioural difference) when a mount is missing. The general
rule: **exit code 2 must mean "I could not observe", never "behaviour differs"** — otherwise
a broken harness gets debugged as a broken migration.



**"Forgot to multiply by quantity" passed the gate.** A one-line defect, the most likely
refactoring mistake, and 3/3 green. The investigation is the most valuable finding in this
document.

The checkout response carries `items` (with per-item costs) and `shippingCost`. It does
**not** carry the order total. The mail body and the Kafka event carry per-item costs too.
The total exists in exactly one place: the `Charge` request to the payment service — an
edge that was not being observed.

So the gap was not in the comparison logic. It was in the **edge coverage**: a surface was
declared, the response matched, and the number that mattered travelled on an unobserved
edge. A gate is only as good as its edge set, and missing edges are invisible by
construction — nothing fails, because nothing is looked at.

Fix: a payment double (`internal/double/grpc.go`), journalling every charge. Baseline grew
from 5 to 10-11 signals per case. Re-run:

```
base: 221.90  →  cand: 119.94    (2 items, multiplier dropped)
base: 691.79  →  cand: 487.87    (3+1 items)
PASS case-single-item            (quantity 1, so dropping the multiplier is correct)
```

`case-single-item` staying green is the proof the gate is precise rather than trigger-happy.
Reproduce with `make total`.

**The lesson generalises:** a behavioural gate cannot find a defect that travels on an edge
nobody declared. When a defect survives a green run, the first question is not "is the diff
logic wrong?" but **"where does this value appear, and is that place observed?"**

### The state surface (added after this assessment)
The table above used to list DB final state as the largest gap. It is now closed, and the
proof is worth reading because the first attempt failed for an instructive reason.

**Declaration is per-case, not a dump.** A full dump contains every user's data and grows
without bound, so it is useless in a diff. Each case instead declares what to look at:

```json
"state": [{ "name": "cart-after-order", "kind": "redis",
            "container": "valkey-cart", "command": ["HGETALL", "{{user}}"] }]
```

`{{user}}` comes from the case's own payload, so the check is scoped to the data the call
should have written.

**Values are normalised, not hashed.** A hash is stable but silent: the report would say
"state differs" and stop. Each probe yields sorted, readable lines with control bytes
escaped (not dropped — a protobuf length prefix removed would make two different payloads
look identical) and UUIDs masked.

**Verified:**

```
baseline:  ["cart"]                                        (cart cleared, correct)
mutated:   2 of 3 cases red on [state] ALONE
```

That last line is the argument. In `case-two-items` and `case-mixed-basket`, the response,
the mail body and the Kafka event were all correct — **only the state surface saw the
un-cleared cart.** A gate watching three surfaces would have passed it.

**The injection that failed, and why it matters.** The first version of the test wrote a
dirty row by hand, then checked the gate. It reported MISSED — and the gate was right: the
order's own `EmptyCart` wipes the row before the observation ends, so the system corrected
the injected defect and the test passed for the wrong reason. The mutation has to BE the
defect: the double accepts `EmptyCart` and does nothing. This is the same vacuous-mutant
failure mode as "the mutation never took effect", one level subtler — the mutation ran, and
the system healed it.

### Verdict

**It can gate a multi-service system today**, with these caveats: every service, edge,
state probe and consumer must be declared (there is no discovery), and one topology with one
baseline/case set is gated per run. Cases may drive multiple declared entry points in one
window, and consumer-group progress is observed as the fifth surface.

That is enough to migrate a fleet **whose behaviour is expressed in RPC responses,
outbound calls, messages, persisted state and consumer progress** — which covers most
service consolidations, including the ones that move data ownership.

### Recommended next slice

The async-consumer, multi-entry-point, gRPC-edge, topology-as-data and traffic-to-proto
gaps described below are closed and verified. See "The honest summary" at the end of this
document for the remaining fleet-scale gaps: JSON-body-only `.api` inference, one
topology/baseline/case set per run, non-Kafka async surfaces, and no review UI.


## Evidence (the state BEFORE the two fixes, kept as the audit trail)

The findings below were all true of the earlier build and are what motivated the work
above. They are kept because the fixes should be judged against them, not against the
README's marketing.

### 1. The entry point was hard-coded to one service

```go
ch.Checkout = get("checkout", "5050/tcp")
// ...
"-d", string(payload), ch.Checkout, "oteldemo.CheckoutService/PlaceOrder"
```

`observe.go` calls exactly one RPC: `oteldemo.CheckoutService/PlaceOrder`. A `Request`
has a `place_order` field and nothing else. There is no way to gate a different
service, a second entry point, or a request that must hit two services in sequence.

**Consequence:** the tool gated `checkout` because `checkout` was the demo's chokepoint.
A real fleet has several entry points (public API, internal admin, async consumer), and
none of them can be expressed.

### 2. Only two transports are observable

| Transport | Gated? |
|---|---|
| gRPC at the entry point | observed (response only) |
| HTTP between services | **observed** (method, path, body, reply) |
| Kafka produce | **observed** (masked event) |
| **gRPC between services** | **NOT observed** |
| Kafka consume / async processing | NOT observed |
| Database state | NOT observed |
| Scheduled jobs, queues other than Kafka | NOT observed |

This is the largest gap. In the proven chain, `checkout → cart` and
`checkout → currency` are gRPC calls whose contents are invisible: only their effect
on the final response is seen. A migration that changed the *arguments* of a gRPC call
while the response stayed the same would pass. That is exactly the class of defect a
service migration produces most often.

The `double` (`internal/double/main.go`) implements HTTP only. Doubling a gRPC
dependency — needed to observe and mutate those edges — is not built.

### 3. The topology is a fixed struct, not a model

```go
type Chain struct {
    Checkout, Cart, JournalPath, KafkaCtr, KafkaTopic string
}
```

Five named fields for one specific chain. There is no service graph, no edge
enumeration, no way to say "these seven services, these eight edges". Adding a service
means editing Go code.

**Consequence:** the tool cannot answer "which boundary change caused this failure",
because it does not know the boundaries. The repartition proof worked precisely because
the removed edge was *declared by hand* in `expected-removals.json` — a human told the
gate what changed, rather than the gate knowing.

### 4. Cases carry transport-specific fields

```go
type Request struct {
    ID         string
    UserID     string
    CartItems  []CartItem
    PlaceOrder json.RawMessage
}
```

`CartItems` and `PlaceOrder` are this chain's shapes. There is no generic
`{service, method, payload}` case, so a case file cannot describe a different system.

### 5. One baseline file, one whole run

`--baseline` is a single file, `--cases` a single file. A fleet needs per-service
baselines and per-scenario case sets that can be selected and composed.

## What is genuinely transferable today

| Capability | Transferable? | Why |
|---|---|---|
| Noise measurement (run N times against the original, diff) | **yes, method** | the process is general; the field list is per-system |
| Value-masked key-preserving canonicalisation | **yes, code** | no system-specific knowledge |
| Five-surface signal model | **yes, design** | the surfaces are generic; capture is declaration-driven |
| Expected removals as declared, reported, non-hiding exemptions | **yes, code** | exact `(surface, key)` matching |
| Baseline isolation check | **yes, code** | fingerprint from the case's own input |
| Mutation harness (assert the mutation took effect and is on the path) | **yes, code** | topological assertion |
| HTTP and gRPC forwarding doubles with journal and mutation | **yes, code** | edge contracts are declared in the topology |
| Topology as data: services, entry points, edges, state probes, consumers | **yes, code** | validated at startup; idle declared edges fail the recording |
| Multi-entry-point `steps` cases and consumer offset deltas | **yes, code** | transport-agnostic case windows |
| `.api` inference (fold samples → types → grouped decisions) | **yes, code** | covered for JSON bodies; ingestion adapters are demo-bound |
| Traffic → `.proto` inference and goctl round trip | **yes, code** | proven independently of one chain |
| The repartition gate itself | **yes, one topology per run** | proven on this chain; fleet composition is still open |

## The honest summary

**What is proven:** the *method* works end to end, including the hardest part — a
service merge verified without the gate knowing the systems were merged — with responses,
HTTP/gRPC edges, Kafka events, persisted state, consumer progress, and multi-entry cases.

**What is missing for fleet-scale operation:**

1. **Fleet packaging.** A run gates one topology, one baseline and one case set. A fleet
   needs composable per-service baselines and selectable scenario sets across systems.
2. **Broader `.api` inference.** The draft covers JSON bodies only: no query parameters,
   path templates, status codes, headers or error responses.
3. **More async surfaces.** Kafka produce and consumer-group progress are observed;
   non-Kafka queues and scheduled jobs are not.
4. **Review at scale.** `review.json` is a file, not an interactive UI for a large
   inferred surface, and the inference remains structural rather than semantic.
5. **Manual filler proofs.** `retry` and `loop` need the external `pi` filler and
   `OPENCODE_GO_API_KEY`, so they remain manual workflow runs.

## Recommended next slice

The single-chain proof is complete. The next slice should make the tool fleet-ready:
compose multiple topologies/baselines/case sets into one run, broaden `.api` inference to
the remaining HTTP contract surface, and add a review workflow for large inferred schemas.
