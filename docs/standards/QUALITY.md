# Quality matrix

Every rule that can be automated has a deterministic check. Rules that cannot be
automated remain review questions in the PR template or AI review.

## Commands

| Command | What it runs |
| --- | --- |
| `make fmt` | gofmt check over `cmd`, `internal`, `services` |
| `make vet` | `go vet ./...` |
| `make lint` | `golangci-lint run ./...` |
| `make test` | `go test ./...` |
| `make test-race` | `go test -race -shuffle=on ./...` |
| `make cover` | unit tests with `out/cover.out`, per-package thresholds and a total line |
| `make vuln` | `govulncheck ./...` |
| `make tidy-check` | `go mod tidy -diff` |
| `make quality` | `fmt`, `vet`, `lint`, `test-race`, `cover`, `vuln`, `tidy-check` |
| `make hygiene` | pre-publication audit: secrets, private IPs, licence files |
| `make ci` | `quality` plus `hygiene` |

## Rule to check

| Rule | Source | Automated check |
| --- | --- | --- |
| Formatting | Effective Go, golang-code-style | `make fmt`, gofmt formatter in golangci-lint |
| Unchecked errors | golang-error-handling, golang-safety | errcheck |
| Error wrapping | golang-error-handling | errorlint, govet printf |
| Suspicious constructs and dead code | golang-code-style, golang-refactoring | staticcheck, unused, ineffassign |
| Common Go mistakes | golang-safety, golang-structs-interfaces | govet |
| Security patterns | golang-security | gosec, with the exclusions below |
| Subprocess and request context | golang-context, golang-cli | noctx |
| HTTP body lifecycle | golang-concurrency | bodyclose |
| Spelling | golang-documentation | misspell |
| Exported doc comments | golang-documentation | revive (`exported` rule) |
| Dependency drift | golang-dependency-management | `make tidy-check` |
| Known vulnerabilities | golang-dependency-management, golang-security | `make vuln` |
| Race safety | golang-concurrency, golang-testing | `make test-race` |
| Gate soundness and power | `AGENTS.md` invariants | `make acceptance`, `make mutants`, `make repartition` (Docker CI job) |
| Secrets, private IPs, licence files | `AGENTS.md` hygiene invariant | `make hygiene` |
| Determinism, fidelity, generated boundaries | `zero-anything-go` skill references | review plus project tests; no linter can decide these |

## Intentional gosec exclusions

Defined in `.golangci.yml` with rationale:

- G204 and G702: docker, grpcurl, and protoc are invoked with values from the
  operator's own configuration and fixtures, not untrusted input.
- G304 and G703: fixture and artifact paths are operator supplied.
- G301, G302, G306: journals and artifacts must be readable by sibling processes
  and the operator, so 0644 files and 0755 directories are required.

G115 is handled inline at the binary framing and migrated quantity conversion sites.

## CI mapping

`.github/workflows/ci.yml` build job runs gofmt, `shellcheck -S warning scripts/*.sh`,
vet, golangci-lint v2.16.0, build,
`go test -race -shuffle=on -coverprofile=cover.out ./...`, enforces the per-package
coverage floors in `scripts/cover-gate.sh`, uploads the coverage artifact, runs
govulncheck v1.11.0, and verifies `go mod tidy -diff`. The gate job runs the
Docker-backed acceptance, repartition, and infer proofs unchanged, after materialising
the target source with the pinned `scripts/clone-demo.sh`.

- `proto` job runs `buf lint` (with the documented upstream-contract exceptions in
  `services/checkout/buf.yaml`) and `buf generate`, then fails on any diff under
  `services/checkout/gen`.
- `.github/workflows/nightly-proofs.yml` runs the deterministic Docker proofs daily:
  `mutants`, `grpc`, `state`, `total`, `consumer`, `multi-entry`, and `scaffold`.
  `retry` and `loop` remain manual because they need the external `pi` filler and
  `OPENCODE_GO_API_KEY`.

The Go toolchain comes from `go.mod` (`go 1.26.12`). Do not pin a separate version
in CI.

## AI review

`.github/workflows/ai-review.yml` runs two advisory Claude Code review jobs on pull
requests: invariants and quality. It installs the pinned upstream skill pack and
reads `docs/standards/AI-REVIEW.md`. It requires an `ANTHROPIC_API_KEY` repository
secret and a connected GitHub app for `anthropics/claude-code-action`; the workflow
skips its review jobs automatically when the secret is absent. AI review
complements, and never replaces, `make ci` and the gate job.

## Baseline and targets

Measured on 2026-12-30 after adding gRPC double, numeric-audit entry-point, and
consumer/state probe tests:

- golangci-lint: 0 issues.
- govulncheck: no vulnerabilities.
- Unit coverage: total 55.9%. Per-package: `internal/apidraft` 89.8%,
  `internal/bigquery` 88.3%, `internal/descread` 100.0%, `internal/double` 84.3%,
  `internal/gate` 71.4%, `internal/h2probe` 75.4%, `internal/infer` 80.3%,
  `internal/version` 95.7%, `internal/protodraft` 95.0%,
  `cmd/za-numaudit` 80.7%, `cmd/za-probestream` 85.5%, `cmd/za-typebench` 88.6%,
  `services/checkout/internal/logic` 73.7%, `services/logistics/internal/logic`
  95.6%. `scripts/cover-gate.sh` enforces regression floors just below these values
  for every listed package, including the service logic packages.
- Docker e2e proofs remain covered by the PR `gate` job and the nightly proof
  matrix; the unit floors complement, and never replace, those behavioural proofs.

## Skills workflow

`scripts/skills-sync.sh` fetches the pinned samber skill pack into `.agents/skills`
(gitignored, except the tracked `zero-anything-go` override). `--check` verifies
upstream `main` has not drifted from `docs/standards/skills.lock`; `--update`
advances the pin and syncs.
