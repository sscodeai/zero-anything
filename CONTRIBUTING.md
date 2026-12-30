# Contributing

zero-anything is a behavioural-equivalence gate for service migrations. Keep
changes small, reviewable, and backed by evidence.

## Development setup

Requirements: Go 1.26.12 (from `go.mod`), git, shellcheck, and optionally Docker
for the end-to-end proofs.

```sh
make tools     # grpcurl, goctl, buf, and protoc generators at pinned versions
make ci        # fast gate: formatting, vet, lint, shellcheck, proto, tests, coverage, vuln, tidy, hygiene
make quality   # the same code-quality checks without the hygiene audit
```

Docker-backed proofs are documented in `README.md` (`make acceptance`,
`make repartition`, `make infer`, and the targets in `make help`). Materialise the
pinned target source first with `bash scripts/clone-demo.sh`. Unit tests in `make ci`
must run without Docker; keep new pure logic testable on its own.

`make retry` and `make loop` are manual filler proofs that require `pi` and
`OPENCODE_GO_API_KEY`; see [docs/RELEASING.md](docs/RELEASING.md) for when they are
part of the release checklist.

## Agent skills

Project guidance for coding agents lives in `AGENTS.md` and
`.agents/skills/zero-anything-go/`. Fetch the pinned upstream skill pack with:

```sh
bash scripts/skills-sync.sh          # materialise pinned golang-* skills
bash scripts/skills-sync.sh --check  # verify upstream pins did not drift
```

Do not edit fetched upstream skills in place; keep deviations in the project
override skill and update the lock in `docs/standards/skills.lock` deliberately.

## Commit and PR conventions

- Use small, atomic commits with conventional subjects, for example
  `fix(gate): ...`, `test(infer): ...`, `docs: ...`, `ci: ...`.
- Keep each commit buildable and tested; do not mix refactors with behaviour
  changes unless the commit explains both.
- Keep generated files untouched: regenerate protobuf code with `buf generate`
  and let `make vet`/`make ci` confirm the result.
- Follow the precedence in `AGENTS.md`: project invariants outrank generic Go
  skills. In particular, never weaken baselines, the noise mask, expected
  removals, or acceptance scripts to make a failing gate green.

## Pull request checklist

- [ ] `make ci` passes locally.
- [ ] New pure logic has unit, golden, fuzz, or race tests that do not need Docker.
- [ ] Behavioural changes include gate evidence or an explicit accepted removal.
- [ ] Generated files are regenerated, not hand-edited.
- [ ] Documentation and exported Go doc comments are updated.
- [ ] The change follows `docs/standards/QUALITY.md` and, when relevant, the
      AI review checklist in `docs/standards/AI-REVIEW.md`.
