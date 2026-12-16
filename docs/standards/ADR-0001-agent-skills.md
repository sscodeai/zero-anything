# ADR-0001: Agent skills and quality gates

- Status: Accepted
- Date: 2026-12-16

## Context

zero-anything is a Go 1.26 module migrating legacy services to go-zero under a
behavioural equivalence gate. Before this change there was no agent guidance, no
lint configuration, no race run, and CI pinned Go 1.25 while `go.mod` required
1.26.0. Only three test files existed; `internal/gate`, `internal/infer`,
`internal/apidraft`, and `internal/protodraft` reported 0% unit coverage because
they were exercised only through Docker scripts.

Two upstream skill sources were evaluated:

- `openshift/hypershift` `.claude/skills/effective-go/SKILL.md`: a short baseline
  distilled from Effective Go.
- `samber/cc-skills-golang`: 40+ atomic, cross-referencing Go engineering skills
  with lazy-loaded references, override support, and trigger descriptions.

## Decision

1. Use four authority layers, highest first: project invariants in `AGENTS.md`,
   the project override skill `.agents/skills/zero-anything-go/`, samber topic
   skills, and the Effective Go baseline. The Effective Go text is folded into
   `AGENTS.md` as six non-negotiable rules rather than installed as a competing
   always-on skill.
2. Treat the samber pack as a pinned external dependency, not copied source.
   `scripts/skills-sync.sh` materialises it into `.agents/skills` (gitignored,
   except the tracked override) from the revision in
   `docs/standards/skills.lock`. `.claude/skills` links to `.agents/skills`.
3. Keep every project-specific deviation in the override skill and its references:
   gate invariants, go-zero conventions, and migration filler rules.
4. Apply the same standards on two planes: repository development and migration
   candidates. In migration mode observable fidelity outranks generic style advice.
5. Pair advisory skills with deterministic enforcement: `.golangci.yml`, a
   `quality` Makefile target, CI checks, and documented gosec exclusions.
6. Keep `za-gate` pure: style and quality checks never change its exit-code
   contract. Docker-backed behavioural proofs remain separate and unchanged.

## Consequences

- Agents get consistent Go guidance without vendoring 46 skills or duplicating
  rule authorities.
- Every generic rule either maps to an automated check or is named as a review
  question in `docs/standards/QUALITY.md`.
- Lint, race, vulnerability, and tidy checks pass locally and in CI.
- The toolchain moved to go1.26.12 and patched dependencies (x/net v0.64.0,
  otel v1.47.0) were required to make the vulnerability gate pass.
- Trade-offs accepted in P1: core package coverage is still 0% and `make cover`
  only reports; the Docker proofs were not rerun in this pass; the gosec
  exclusions above are deliberate and documented.

## Alternatives considered

- Vendor all skills into the repository: rejected because upstream updates become
  merge noise and the repo would carry hundreds of files it does not own.
- Install effective-go alongside samber as another skill: rejected because its
  rules overlap and would create two competing authorities.
- Put style checks into `za-gate` exit codes: rejected because behavioural
  parity and code quality must fail independently.
- Leave CI on Go 1.25 or ignore govulncheck findings: rejected because the
  toolchain mismatch and known vulnerabilities would keep the gate permanently red.

## Pins

- `samber/cc-skills-golang` @ `545e9d9aaf00df6a5ac8ff6c7bb3f977a6621bbf` (MIT)
- `openshift/hypershift` effective-go @ `0632e55acf84d2ffd6065929f5f44d573cb08735`
  (Apache-2.0), path `.claude/skills/effective-go/SKILL.md`
