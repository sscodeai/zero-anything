# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html),
with minor releases allowed to carry breaking changes before `1.0.0`.

## [Unreleased]

## [0.1.0] - 2026-12-31

### Added

- Behavioural equivalence gate with five independent signal surfaces: canonical
  `response`, journaled `downstream_http` (HTTP and gRPC), masked `kafka` events,
  declared `state` probes for Redis and Postgres, and `consumer` group offset deltas.
- Topology-as-data model declaring services, entry points, edges, state checks and
  consumers, with startup validation, idle-edge detection, and exact expected-removal
  declarations that are reported even on green runs.
- Multi-entry-point cases (`steps`) that observe writes made by an earlier call in the
  same recording window.
- HTTP and gRPC forwarding doubles with journaling and mutation flags for quote, email,
  cart, currency and payment, enabling edge-level and argument-level parity checks.
- Record/check CLI (`za-gate`) with baseline isolation checks, deterministic
  canonicalisation and documented exit codes.
- Traffic inference for `.api` drafts (JSON bodies, grouped review decisions, apply
  flow) and `.proto` drafts (numeric-width evidence, streaming checks, open questions).
- go-zero service migration targets: `checkout` rewritten on `zrpc`, and the
  `shipping` + `quote` repartition merged into the `logistics` service.
- goctl scaffold generation from protobuf contracts, including multi-service
  registration and standards templates.
- Docker-backed proof suite: acceptance, mutants, gRPC edge, state, total, consumer,
  multi-entry and scaffold proofs, plus manual `retry` and `loop` filler proofs.
- CI and nightly workflows covering build quality, protobuf drift, Docker proofs,
  coverage floors, vulnerability scanning, shell linting and pre-publication hygiene.
- Auxiliary CLI tools `za-double`, `za-infer`, `za-numaudit`, `za-probestream` and
  `za-typebench`, with build version reporting from Go build info.
- Project documentation for architecture, capability assessment, positioning,
  topology, quality standards, AI review and release maintenance.

### Changed

- Pinned the `opentelemetry-demo` source snapshot used by proofs to a validated
  upstream commit instead of cloning the moving default branch.
- Expanded local `make ci` to run the same shellcheck and protobuf checks as CI, and
  raised per-package coverage floors after adding unit tests for doubles, inference
  entry points, consumer probes and state probes.
