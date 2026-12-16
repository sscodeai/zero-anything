# AGENTS.md

zero-anything migrates a fleet of legacy services to go-zero and proves nothing
changed. The behavioural gate is the judge: a migration is done only when the
system's clients cannot tell it happened.

This file is the single source of truth for engineering rules in this repository.
`CLAUDE.md` imports it; other agents read it directly.

## Commands

| Command | Purpose |
| --- | --- |
| `make help` | list all developer targets |
| `make ci` | quality gate (fmt, vet, lint, race tests, coverage, vuln, tidy) and hygiene |
| `make quality` | fmt, vet, lint, race tests, coverage, vuln, tidy |
| `make build` | build every binary into `bin/` |
| `make test` | unit tests (`go test ./...`) |
| `make vet` | static analysis (`go vet ./...`) |
| `make fmt` | fail if anything is unformatted |
| `make acceptance` | soundness and power of the gate on the original chain |
| `make mutants` | planted-defect run only |
| `make repartition` | merge two services and prove the exemption is not a hole |
| `make infer` | derive a `.api` from recorded traffic, then gate it |
| `make loop` | full migration loop (filler fills, gate judges) |
| `make hygiene` | pre-publication audit: secrets, private IPs, licence files |

The Docker-backed targets need the upstream demo; see `README.md` for setup.

## Architecture map

- `cmd/za-*` - command entry points (`za-gate`, `za-double`, `za-infer`, ...).
- `internal/gate/` - observation, canonicalisation, diffing, expected removals, topology.
- `internal/infer/` - traffic to type/route inference, decision grouping, review application.
- `internal/apidraft/` and `internal/protodraft/` - deterministic emitters from the inferred model.
- `internal/double/` - fault-injection HTTP and gRPC doubles that journal outbound calls.
- `internal/bigquery/`, `internal/h2probe/`, `internal/descread/` - support probes and numeric audits.
- `services/checkout/` - go-zero `zrpc` rewrite of the original Go checkout service.
- `services/logistics/` - merged shipping and quote services on go-zero `rest`.
- `scripts/` - build, acceptance, mutation, repartition, and migration-loop runners.
- `testdata/` - recorded cases, baselines, topology, skeletons.
- `docs/` - design notes, capability assessment, and findings.

## Non-negotiable invariants

1. The gate is the judge. Never edit baselines, the noise mask, expected-removals,
   or acceptance scripts to turn a red run green. Fix the candidate or record an
   honest removal.
2. Expected removals match by exact `(surface, key)`, carry a `reason` and
   `replaced_by`, are printed even on green runs, and must be proven unable to hide
   a real defect.
3. Noise fields are measured, not guessed. Masking replaces a value and keeps the
   key, so a vanished field still reads as a structural difference.
4. Emitters are deterministic: byte-stable output and a round-trip fixed point for
   `.api` and `.proto`; stable ordering for journals, baselines, and verdicts.
   Run artifacts belong under `out/`.
5. Generated code is read-only: `services/checkout/gen/`, `*.pb.go`, and goctl
   output are never hand-edited. Regenerate with buf/goctl.
6. `za-gate` exit codes are a contract: 0 all cases match, 1 a case diverged,
   2 bad input or a missing prerequisite, 3 the observation could not be taken,
   4 the baseline is structurally incomplete.
7. Unit tests in CI never require Docker. Docker-backed proofs live in `scripts/`
   and Makefile targets and are not a substitute for unit tests of pure logic.
8. Hygiene: no secrets, private IPs, or unmasked PII in committed traffic or
   fixtures. Run `make hygiene`.
9. During migration filling, observable fidelity outranks style improvements:
   preserve the original service's quirks; only make behaviour-neutral changes.

## Go baseline

Distilled from Effective Go (https://go.dev/doc/effective_go):

- Always run `gofmt`; formatting is non-negotiable.
- Use MixedCaps; exported names are MixedCaps, unexported are mixedCaps; no underscores.
- Check and return errors; do not panic in library code.
- Share memory by communicating; prefer channels and clear ownership.
- Keep interfaces small; accept interfaces, return concrete types.
- Document every exported symbol, starting with the symbol name.

Project-specific depth lives in `.agents/skills/zero-anything-go/SKILL.md`.

## Skill routing

Install the full `samber/cc-skills-golang` pack; `golang-how-to` is the router.
Use this table when touching high-risk areas:

| Area | Skills to load |
| --- | --- |
| gate, observation, state, Kafka consumer | golang-concurrency, golang-context, golang-safety, golang-error-handling |
| CLI commands and flags | golang-cli, golang-documentation, golang-testing |
| gRPC doubles and go-zero services | golang-grpc, golang-concurrency, golang-observability |
| `.api` and `.proto` inference and emitters | golang-data-structures, golang-testing, golang-safety |
| CI, lint, dependencies, security | golang-continuous-integration, golang-lint, golang-dependency-management, golang-security |
| refactors and language upgrades | golang-refactoring, golang-modernize |
| tests and benchmarks | golang-testing, golang-benchmark |

## Precedence and overrides

Rule authority, highest first:

1. The invariants in this file.
2. `.agents/skills/zero-anything-go/SKILL.md` (project override skill).
3. `samber/cc-skills-golang` topic skills.
4. Effective Go baseline above.

When a generic skill conflicts with the project, the higher layer wins. The project
override skill names the upstream skills it supersedes; update it when adding a
deviation. Do not fork or hand-edit upstream skills: they are fetched from the pinned
revision in `docs/standards/skills.lock`.

## Definition of done

- `make ci` passes; quality checks added by the repo pass.
- New pure logic has table-driven unit tests, golden snapshots, or fuzz tests that
  do not require Docker.
- Exported symbols have doc comments; package docs are current.
- No generated file is edited by hand.
- Behaviour changes include gate evidence or an explicit accepted removal.
- No secrets, private IPs, or PII enter the tree.
