# Migration filler engineering brief

This brief is appended to the filler prompt by `scripts/fill-checkout.sh`. It
describes engineering standards for the code you write during a migration. Generic
Go guidelines apply only when they do not change observable behaviour.

## Precedence

1. Observable behaviour of the ORIGINAL service, as judged by za-gate.
2. The explicit rules in the fill prompt and this brief.
3. Project conventions and generic Go style advice.

If a generic rule (error handling cleanup, removing dead code, replacing a
deliberate quirk) conflicts with observable behaviour, preserve behaviour and leave
a short comment explaining the choice. Never "fix" a documented quirk.

## Editing contract

- Only edit files under `services/checkout/internal/logic/`.
- Do not touch `main.go`, `internal/svc/`, `internal/config/`, `etc/`, `gen/`, or
  `pb/`.
- Read every target file before editing. If a file already contains real logic,
  make the smallest targeted replacement that addresses the reported divergence.
  Do not regenerate or rewrite a file wholesale.
- Keep the existing constructor signature and embedded gRPC server type.
- Do not add dependencies, change module paths, or add new packages.

## Code expectations where behaviour is unchanged

- `gofmt` must be clean. Run `gofmt -w services/checkout/internal/logic` before
  finishing.
- Use idiomatic Go naming and keep functions focused; do not introduce
  package-level mutable state.
- Preserve the `context.Context` already passed into methods; do not replace it
  with `context.Background()`.
- Check errors where the original checked them. Where the original deliberately
  ignored an error (for example the cart-clear error), preserve that choice and
  document it briefly.
- Do not add sleeps, retries, caching, concurrency, or logging that could change
  timing, side effects, or the signals observed by the doubles.
- New exported identifiers, if any, need doc comments starting with the name.
- Avoid map iteration order in anything that produces output; sort keys when order
  is observable.
- Keep the existing money representation and arithmetic exactly as observed; do
  not replace integer arithmetic with floating point or vice versa.

## Verification before replying

- `go build ./services/checkout/...` must succeed from the repository root.
- Re-check the files changed with `git diff --stat` (read-only) and confirm only
  files in the target logic directory changed.
- The reply is one line summarising what changed; do not paste code into the
  reply.

## Advisory quality findings

Static-analysis findings may be appended to the feedback file by the migration
loop. They are advisory, not a gate verdict. Apply a finding only if it is
behaviour-neutral; otherwise keep the original behaviour and explain the choice
in a code comment or your one-line reply.
