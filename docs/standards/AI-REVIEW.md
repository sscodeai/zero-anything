# AI review checklist

This checklist is the project-specific rubric for the advisory AI pull request
review in `.github/workflows/ai-review.yml`. It complements, and never replaces,
`make ci` and the Docker-backed gate job.

## Gate integrity (blocking)

- Does the change edit baselines, `testdata/`, the noise mask, expected removals,
  or acceptance scripts? A red run must be fixed in the candidate, not in the
  judge.
- Does every expected removal match by exact `(surface, key)`, carry `reason` and
  `replaced_by`, get reported on green runs, and keep the proof that it cannot
  hide a real defect?
- Were noise fields changed without recorded empirical evidence? Masking must
  replace the value and keep the key.
- Does `za-gate` still honor the exit-code contract: 0 match, 1 divergence,
  2 bad input, 3 observation failed, 4 incomplete baseline?
- Are new surfaces or mutations backed by a test that only that surface catches?

## Determinism and generated code (blocking)

- Are `.api`, `.proto`, journal, baseline, and verdict emitters sorted and
  byte-stable? Do they avoid map iteration order and preserve the round-trip
  fixed point?
- Are run artifacts written under `out/` and excluded from commits?
- Is `services/checkout/gen/`, any `*.pb.go`, or goctl output untouched? Changes
  to generated code require regeneration, not hand edits.

## Correctness and safety (blocking for bugs, races, panics)

- Are errors handled, wrapped with context, and returned? Swallowed errors are
  allowed only in `internal/double` fault-injection paths with a reason comment.
- Are goroutines given a clear owner and exit path? Check channel ownership,
  mutex scope, and per-case journaling for data races.
- Is `context.Context` propagated through request, probe, and subprocess paths?
  New `context.Background()` calls in helpers need a reason.
- Are nil dereferences, slice aliasing, integer narrowings, and unchecked
  conversions guarded?

## Migration fidelity (blocking)

- In filler or skeleton changes, are edits limited to the declared target logic
  directory, with generated files and service wiring untouched?
- Are the original service's quirks preserved (ignored cart-clear error,
  confirmation mail failure still succeeding, repeated-addition multiplication,
  USD quote converted afterwards)? Behavioural fidelity outranks style advice.
- Was the judge or its feedback path weakened to make a candidate pass?

## Tests and verification (important)

- Does new pure logic in `internal/gate`, `internal/infer`, `internal/apidraft`,
  or `internal/protodraft` have table-driven, golden, fuzz, or race tests that
  run without Docker?
- Were existing Docker-backed proofs changed or removed? They stay intact and
  separate from unit CI.
- Are new exported symbols documented with comments starting with the symbol
  name, and are package docs still accurate?
- Would `make ci` stay green if this diff were applied to `main`?

## Security and dependencies (blocking for exploitable or supply-chain risk)

- No secrets, private IPs, tokens, or unmasked PII in source, fixtures, docs, or
  examples.
- New third-party dependencies or tooling are justified, minimal, and do not
  bypass the pinned go-zero/goctl, Go toolchain, or vulnerability gates.
- Are new subprocess calls or file paths constrained to repository fixtures and
  operator-supplied configuration rather than untrusted input?
- Do not silence lint rules, widen `.golangci.yml` exclusions, or remove CI steps
  without an explicit rationale.

## Style and clarity (suggestion)

- Focus on issues that linters and `gofmt` cannot detect: misleading names,
  confusing control flow, missing context in comments, or duplicated logic.
- Do not repeat findings that `golangci-lint`, `go vet`, or `gofmt` already
  report, and do not praise correct code.

## Reporting rules

- Every inline comment must name the specific problem, state when it fails or
  matters, and give a concrete fix or safer pattern.
- Label each comment `[BLOCKING]`, `[IMPORTANT]`, or `[SUGGESTION]`.
- Check existing review comments first and avoid duplicates. Use a top-level
  summary only when it adds information beyond the inline comments.
- Adopt the relevant `samber/cc-skills-golang` skills and the project override in
  `.agents/skills/zero-anything-go/SKILL.md`; project invariants in `AGENTS.md`
  take precedence over generic advice.
