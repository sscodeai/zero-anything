# Security Policy

## Supported versions

The `main` branch is the supported line. Security fixes land there first and are
included in subsequent commits and tags.

## Reporting a vulnerability

Please do not open a public issue for a security problem. Report it privately
through GitHub Security Advisories:

https://github.com/sscodeai/zero-anything/security/advisories/new

Include:

- affected commit or version and the path, target, or deployment involved;
- a minimal reproduction or proof of concept;
- the impact you observed or believe is possible;
- any suggested fix or mitigation.

You can expect an acknowledgement within a few days and a coordinated fix and
disclosure timeline after triage. Please avoid including real credentials,
private data, or production traffic in reports.

## Scope

In scope:

- gate soundness or power bugs that let a behavioural regression pass (for
  example, a broken noise mask, accepted-removal bypass, or observation path
  that silently misses a surface);
- command or input injection in the gate, inference, CLI, or Docker harness;
- secrets, private network details, or PII leaking through committed fixtures,
  journals, baselines, or logs;
- supply-chain issues in pinned tools, workflows, dependencies, or generated code;
- path traversal or unsafe file handling in CLI tools and inference output.

Out of scope:

- deliberate mutations documented as `internal/double` test defects;
- findings that require an already compromised host or Docker daemon;
- issues in the upstream OpenTelemetry demo or go-zero/goctl that have not been
  adapted here, unless zero-anything makes the impact worse.

## Hardening notes

- `make hygiene` checks for private IPs, credential patterns, and required
  licence files before publication.
- `make vuln` runs `govulncheck`; CI also runs `go mod tidy -diff` and pinned
  linters. Keep tool versions pinned in `scripts/install-tools.sh` and workflows.
- Third-party HTTP/gRPC doubles are test harnesses and must never be exposed to
  untrusted networks.
