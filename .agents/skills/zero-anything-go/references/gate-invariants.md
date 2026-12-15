# Gate invariants

The behavioural gate is the product. Every change must preserve its soundness (a
matching candidate really is behaviourally equivalent) and its power (a planted
defect really is caught and named).

## Four signal surfaces

Each surface has at least one mutant only it can detect, or it is decoration.

| Surface | What it captures |
| --- | --- |
| `response` | canonical JSON at the entry point, noise fields masked |
| `downstream_http` | outbound HTTP and gRPC calls: method, path, arguments, reply |
| `kafka` | messages published to the order-events topic, UUID-masked |
| `state` | declared persisted state read from Redis or Postgres per case |
| `consumer` | consumer-group committed offset delta |

Do not add a surface without a mutant that proves it is necessary, and do not
remove or weaken one because a run is inconvenient.

## Expected removals

- Match identity, never category: exact `(surface, key)`.
- Every entry carries `reason` and `replaced_by`.
- Accepted removals are reported on green runs too.
- An accepted removal must be proven unable to hide a real defect. Breaking a
  client-facing value after a merge must still turn the gate red.

## Noise discipline

- The noise set is measured empirically, not guessed. Current fields:
  `orderId`, `order_id`, `shippingTrackingId`, `shipping_tracking_id`,
  `transactionId`, `transaction_id`.
- Masking replaces the value and keeps the key so a disappearing field still reads
  as a structural difference.
- Changing the noise set requires recording evidence in the same change.

## Determinism

- `.api` and `.proto` emission must be a round-trip fixed point and byte-stable.
- Compare and emit collections in sorted order; never depend on map iteration order.
- Journals, baselines, and verdicts are stable JSON. Artifacts go under `out/`.

## Exit-code contract

`za-gate` exit codes are consumed by scripts and CI:

- 0: everything matched
- 1: a case diverged
- 2: bad input or missing prerequisite
- 3: the observation could not be taken
- 4: the baseline is structurally incomplete

Never repurpose an exit code for style or quality failures. Quality checks live in
`make quality`.

## Rules that outrank generic Go advice

1. Never make a red gate green by changing the baseline, the noise mask, expected
   removals, or acceptance scripts.
2. Preserve upstream quirks in migrated candidates; behaviour fidelity comes first.
3. Keep pure logic testable without Docker, even when the full proof needs Docker.
