# Releasing

This document is the maintenance checklist for versioned releases of zero-anything.

## Version policy

- Releases are tagged on `main` as `vMAJOR.MINOR.PATCH` (Semantic Versioning).
- Before `1.0.0`, minor releases may contain breaking changes to CLI flags, baseline
  formats or generated artifacts; patch releases are fixes and documentation only.
- Go module consumers use `@latest` or a pinned tag. Publishing a `vX.Y.Z` tag is what
  makes `go install github.com/sscodeai/zero-anything/cmd/<tool>@latest` resolve to a
  release rather than a pseudo-version.
- Every release must have a matching `CHANGELOG.md` section. Move entries from
  `[Unreleased]` under the new version and date before tagging.

## Pre-release checklist

1. Confirm `main` is clean and synced with `origin/main`, and CI is green (`build`,
   `proto`, `gate`).
2. Run `make ci` locally when tooling is available (gofmt, vet, golangci-lint,
   shellcheck, proto-check, race tests, coverage floors, govulncheck, tidy, hygiene).
3. Confirm the latest scheduled `Nightly Proofs` run on `main` is 7/7 green:
   `mutants`, `grpc`, `state`, `total`, `consumer`, `multi-entry`, `scaffold`. If a
   scheduled run has not appeared yet (GitHub schedules can be delayed), dispatch
   `nightly-proofs.yml` manually on `main`.
4. Manual filler proofs are required before a release when the filler or migration loop
   changed, and are good practice otherwise:
   - With `pi` and `OPENCODE_GO_API_KEY` available, run `make retry` and `make loop`
     against the live chain and baseline, or run the `Manual Filler Proofs` workflow
     (`retry` and `loop`) from an environment that provides the `pi` binary and the
     repository secret.
   - The GitHub-hosted workflow requires a runner with `pi` installed and the
     `OPENCODE_GO_API_KEY` repository secret; if either is unavailable, record the
     skipped check and the reason in the release notes.
5. Review the pinned target source commit in `scripts/clone-demo.sh` and the demo image
   version used by the scripts; update them only as a deliberate change with proof runs.
6. Confirm README, `docs/CAPABILITY.md` and `docs/POSITION.md` still describe the
   shipped capabilities accurately.

## Tag and release

```sh
git switch main
git pull --ff-only
git tag -a vX.Y.Z -m "vX.Y.Z"
git push origin vX.Y.Z
gh release create vX.Y.Z --title "vX.Y.Z" --notes-file CHANGELOG.md
```

For the release notes, use the matching `CHANGELOG.md` section (or curate highlights
with `--notes`). After publishing, verify that the install command resolves:

```sh
go install github.com/sscodeai/zero-anything/cmd/za-gate@vX.Y.Z
za-gate --version
```
