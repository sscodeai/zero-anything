# go-zero conventions

go-zero is the target framework and goctl is the generator. Neither has an upstream
skill in samber/cc-skills-golang, so project rules live here.

## Service layout

`services/checkout/` is a go-zero `zrpc` service:

- `pb/demo.proto`, `buf.yaml`, `buf.gen.yaml` - protobuf source and generation config.
- `gen/` - generated protobuf stubs; read-only.
- `internal/config/` - configuration structs.
- `internal/svc/` - service context, clients, and dependency wiring.
- `internal/logic/` - business logic, the only hand-edited area for the migration.
- `etc/checkout.yaml` - runtime configuration.
- `main.go` - process entry point.

`services/logistics/` is a go-zero `rest` service with `etc/logistics.yaml`,
`internal/config`, `internal/svc`, and `internal/logic`.

Scaffolded projects generated with `goctl rpc protoc -m` use one process that can
register multiple services on a single listener. That is what makes a 7-to-3 service
merge possible.

## Known go-zero pitfalls

- `zrpc.MustNewServer` takes `func(*grpc.Server)`, not `grpc.ServiceRegistrar`.
- go-zero already registers `grpc.health.v1.Health`. Registering it again panics
  with `duplicate service registration` and crash-loops the container.
- Pricing rules and endpoints belong in `etc/*.yaml`, not hard-coded client calls.
  A network address becoming a config value is what a service merge looks like.
- Keep generated files unmodified; regenerate with `goctl` or `buf`.

## Boundaries

- Never hand-edit `services/checkout/gen/`, `*.pb.go`, or goctl output.
- Changes to `pb/demo.proto` are followed by `buf generate`; verify the generated
  diff is expected.
- The go-zero/goctl module versions in `go.mod` are pinned deliberately. Upgrading
  them requires running the acceptance proofs, not only unit tests.
