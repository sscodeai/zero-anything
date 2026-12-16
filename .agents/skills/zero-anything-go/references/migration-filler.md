# Migration filler rules

During the migration loop, `scripts/fill-checkout.sh` invokes an agent to fill the
go-zero skeleton in `services/checkout/internal/logic`. The behavioural gate is the
judge; the filler never sees the gate implementation or a previous solution.

## Fidelity outranks style

Generic Go skills advise improving error handling and removing quirks. In migration
candidates that advice is subordinate to observable equivalence:

- A failed confirmation email is logged and ignored; the order still succeeds.
- The error from clearing the cart is discarded, as in the original.
- Money multiplication is repeated addition (`MultiplySlow`), not `units * qty`.
- The shipping quote is requested in USD and converted afterwards.

Do not fix or modernise these behaviours in the candidate. Only make style changes
that preserve observable behaviour exactly: formatting, naming, doc comments,
context propagation, and race safety.

## Editing discipline

- Write only inside the target logic directory. Never change `main.go`,
  `internal/svc/`, `internal/config/`, `etc/`, or `gen/`.
- Read every file first. If a file already holds an implementation, make the
  smallest targeted edit that fixes the reported divergence. Do not regenerate the
  file from scratch.
- Treat the original service as the specification. Gate feedback reports where
  behaviour differs, not what the code should be.
- Do not add dependencies or change constructor signatures.
- Ensure `go build ./services/checkout/...` succeeds and the files are gofmt-clean.

## Separation of concerns

The filler may read the original service, the skeleton, generic engineering
standards, and the last gate diff. It must not read a previous go-zero solution or
modify the baseline, the noise mask, expected removals, or gate scripts.
