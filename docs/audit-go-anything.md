# Audit: boracomet/go-anything vs the zero-anything opportunity

Audited 2026-12-07 by direct source inspection: a depth-1 clone of
`boracomet/go-anything` at the time of writing (~217,769 lines of Go under `internal/`
and `cmd/`). Not based on the README.

## Verified facts

| Item | Finding |
|---|---|
| Origin | A Go port of `erkamyaman/rust-anything` (13.8K stars). Created 2026-12-02. |
| Size | 217,769 lines of Go, 47 internal packages, 11 source-language plugins (C, C#, Java, Kotlin, PHP, PowerShell, Python, Ruby, Rust, Swift, TS/JS). |
| go-zero support | **Zero.** `grep -ri "go-zero\|zeromicro\|goctl"` over `*.go` and `*.md` returns nothing. |
| Gin support | **Zero.** Same grep for `gin-gonic` / `"gin"` returns nothing. HTTP work is `net/http` only. |
| Only web-framework path | `Laravel -> Laravel Go` (`internal/laravel` is a single `laravel.go`). |
| ROADMAP item 9 | "Express -> Go (large): a front door on `net/http` (or chi/Gin)". Rails and Django "wait". |
| ROADMAP item 7 | "Replaying outside services (large)" — **not done**. Apps that call LLMs / payment APIs cannot be checked. |
| ROADMAP item 8 | "From shadow traffic to cases (medium)" — **not done**. |
| ROADMAP item 5 | Profile-guided builds (PGO) — **not done**. |

## What it actually does

Unit-level: bridge one function from a source language into Go behind a CGO/WASM bridge,
record the original's real behaviour as cases, replay them against the port, and only call
it done when every case matches. Whole-app: `app record` / `front-door` / `wire` / `replay` / `lift`
put a Go front door in front of a CLI or HTTP server and move units over one at a time until the
fallback rate is zero.

There is no concept of a service topology, an RPC boundary, or a generated web project skeleton.

## The four unfilled layers (our opportunity)

1. **Code-generation layer.** Its output is a Go function plus a bridge. It never emits a web
   project: no routes, no layering, no config, no DI. go-zero's `goctl` is the opposite — its output
   IS the project structure (`.api` -> `handler/logic/svc` + `etc/*.yaml` + `proto`). Wiring HTTP
   behaviour recording onto goctl-generated structure is done by nobody.
2. **Cross-service boundary.** It handles "function unit" or "whole app as one black box". It has no
   topology model. go-zero is inherently multi-service + RPC. The real difficulty of a microservice
   migration is that one HTTP request crosses three services; after changing one, proving the three
   together still behave identically is out of reach for a per-endpoint recorder.
3. **Blockers it admits.** External dependency replay (#7) is fatal for real services that call
   third parties. Shadow-to-cases (#8) and PGO (#5) also open.
4. **Go ecosystem specifics.** goctl `.api` DSL, `serviceGroup`, `Timeout`, `Middlewares`, `Breaker`
   are where ~90% of the rework in a go-zero migration lives. It does not know them and does not
   plan to.

## Positioning for zero-anything

**Migrate legacy microservices to go-zero; done means the whole call chain replays identically
under real traffic, not that it compiles.**

Three things nobody else does:

1. **Topology-aware recording** — derive service graph from gateway access logs / APM traces / eBPF,
   identify RPC candidates.
2. **`.api`-first generation** — reverse-engineer the `.api` DSL draft (routes, path params, request
   and response structs) from recorded traffic, then hand it to `goctl`. The review step is the
   hardest thing and it is human work.
3. **Cross-service contract gate** — compare the chain's final response, every downstream RPC's
   in/out, and the final DB state. Monolith mode emits a Gin project judged by the same gate.

## Open risk to settle first

`goctl api parse` already turns `.api` into code. If it (or another tool) can already infer the
`.api` from traffic, the novelty claim has to be re-stated. This is question 1 of the discovery run.
