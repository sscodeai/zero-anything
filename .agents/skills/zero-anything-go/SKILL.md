---
name: zero-anything-go
description: "Project-specific Go engineering standards, invariants, and overrides for zero-anything. Use whenever writing, reviewing, refactoring, or testing Go code or scripts in this repository."
---

# zero-anything-go

Project override layer for zero-anything. It refines generic Go skills with domain
rules that no upstream skill can know.

## Precedence

Project invariants in `AGENTS.md` > this skill > samber/cc-skills-golang topic skills
> Effective Go baseline.

This skill supersedes samber/cc-skills-golang@golang-code-style,
@golang-naming, @golang-error-handling, @golang-project-layout, @golang-testing, and
@golang-cli for zero-anything projects where stated below.

## Load references on demand

- [Gate invariants](./references/gate-invariants.md) - soundness, noise discipline, removals, determinism.
- [go-zero conventions](./references/gozero-conventions.md) - zrpc/rest layout, goctl and buf boundaries.
- [Migration filler rules](./references/migration-filler.md) - fidelity over style while filling skeletons.

## Overrides and project rules

### Process boundary and errors

- Package entry points expose `Run(ctx context.Context, args []string, stdout, stderr io.Writer) int`.
  `os.Exit` belongs only in `cmd/*/main.go`.
- Parse flags into a per-run config struct; do not add package-level flag variables.
- Keep the `za-gate` exit-code contract: 0 match, 1 divergence, 2 bad input, 3
  observation failed, 4 incomplete baseline.
- Errors are wrapped with context (`%w`) and returned. Deliberate suppression is
  allowed only in `internal/double` fault-injection paths and must carry a
  `//nolint:errcheck // reason` comment.
- Existing code may still violate these rules; fix opportunistically when touching
  the file, not in unrelated behavioural changes.

### Determinism

- Every emitter (`.api`, `.proto`, journals, baselines, verdicts) must be
  byte-stable and round-trip safe. Sort keys and collections explicitly; never rely
  on map iteration order.
- Generated artifacts go under `out/` and stay out of commits.

### Generated code and layout

- Never edit `services/checkout/gen/`, `*.pb.go`, or goctl output by hand.
- Keep the existing top-level layout (`cmd/`, `internal/`, `services/`, `scripts/`,
  `testdata/`, `docs/`, `deploy/`). Adding a top-level directory requires an ADR.

### Testing

- Two-speed testing: pure packages (`internal/gate`, `internal/infer`,
  `internal/apidraft`, `internal/protodraft`) get unit, golden, fuzz, and race tests
  that run without Docker.
- Docker-backed scripts are acceptance proofs; do not replace or weaken them.
- Prefer stdlib testing and table-driven cases. Add testify only if the repository
  adopts it deliberately.

### Dependencies

- Single Go module. Keep go-zero and goctl pinned at the version in `go.mod`.
- Standard library first. New third-party dependencies need a short justification
  in the PR or an ADR.
- Do not add tooling dependencies without a `tool` directive or a documented install path.

### Observability and output

- Human-readable verdict output on stdout is a contract; keep it stable.
- Diagnostic logs go to stderr. Do not introduce telemetry dependencies into the
  CLI gate without an ADR.

### Migration mode

- When filling migration skeletons, behavioural fidelity outranks code quality
  advice. See the migration filler reference.
