# Position relative to go-anything

`boracomet/go-anything` is a Go port of
[rust-anything](https://github.com/erkamyaman/rust-anything): ~217,000 lines of Go,
created 2026-12-02, eleven source-language plugins. It is real engineering, and this
project borrows its vocabulary (case format, normalisers, two-run settling).

This document is about where the two differ, established by reading its source rather
than its README (audit: `docs/audit-go-anything.md`).

## The verified gap

| Question | go-anything | zero-anything |
|---|---|---|
| go-zero target | **zero references.** `grep -ri "go-zero\|zeromicro\|goctl"` over all `*.go` and `*.md` returns nothing | the target; `checkout` rewritten on `zrpc`, `logistics` on `rest` |
| Gin target | **zero references** to `gin-gonic` | not built (deliberately — see below) |
| Service topology | no model; units are functions or one whole app | declared topology: services, entry points, edges, state probes and consumers as data |
| Service repartition | not a concept; its roadmap item 9 is "Express → Go (or chi/Gin)" | **proven**: `shipping`+`quote` merged, gate green, hop reported |
| External dependency replay | roadmap item 7, **not done** | done for the chain's HTTP leaves and gRPC edges (journaled forwarding doubles + mutation) |
| `.api` synthesis | absent | proven end to end (synthesis, inference, review) |

Its unique strength is breadth: eleven source languages, an Android path, WASM
bridges. This project deliberately does not compete there.

## Why not Gin

The brief was "monolith → Gin, microservices → go-zero". Building the Gin path first
would have been the cheaper demo: no protobuf, no etcd, fewer front doors. It was
rejected for one reason — **the case this tool exists for is repartition**, and a
monolith emitter proves nothing about repartition.

Gin remains a reasonable second target. It is not first.

## What was borrowed, and what was not

**Borrowed (conceptually):** the case format, the normaliser vocabulary
(timestamps/uuids/key-order, two-run settling), and the framing that behaviour — not
compilation — is what "done" means.

**Not borrowed (code):** nothing is vendored from go-anything. Its packages are all
`internal/`, so they cannot be imported; and at two days old with a 90-minute CI corpus
it is not a dependency anyone should pin. The observation surfaces here were written
against a different target (three transports including Kafka, not two), so the overlap
is small even conceptually.

**Explicitly disagrees:** go-anything records at function and whole-app granularity. For
a microservice fleet that is the wrong unit — the request crosses services, and the
interesting failure mode is a boundary that moved, not a function whose return value
drifted.

## What neither project has

- Fleet-scale composition of multiple topologies, baselines and case sets in one run
- Query parameters, path templates, status codes or error responses in inference
- Non-Kafka queues and scheduled-job observation
- A usable review UI for a large inferred surface

Stating these plainly is more useful than a feature matrix that implies completeness.
