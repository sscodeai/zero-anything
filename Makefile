# zero-anything developer entry points.
#
# Everything a reviewer might want to re-run is a target here, so the claim "it
# works" is one command away from being checked.

SHELL := /bin/bash
Z := $(CURDIR)

.PHONY: help build tools test test-race cover vet fmt lint shellcheck proto-check vuln tidy-check quality acceptance mutants repartition infer grpc state total consumer multi-entry loop hygiene clean ci typebench numaudit infer-proto scaffold retry

help: ## show this help
	@grep -hE '^[a-z-]+:.*##' $(MAKEFILE_LIST) | sed 's/:.*##/\t/' | column -t -s $$'\t'

build: ## build every binary into bin/
	@bash scripts/build.sh

tools: ## install the external tools the proofs need (grpcurl, goctl, buf, protoc generators)
	@bash scripts/install-tools.sh

test: ## unit tests
	@go test ./...

test-race: ## unit tests with the race detector and shuffled order
	@go test -race -shuffle=on ./...

cover: ## unit tests with coverage report and per-package thresholds
	@mkdir -p out
	@go test -coverprofile=out/cover.out ./...
	@bash scripts/cover-gate.sh out/cover.out
	@go tool cover -func=out/cover.out | tail -1

vet: ## static analysis
	@go vet ./...

lint: ## static analysis with golangci-lint
	@command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint not found: https://golangci-lint.run/docs/welcome/install/"; exit 1; }
	@golangci-lint run ./...

shellcheck: ## lint shell scripts at warning severity
	@command -v shellcheck >/dev/null 2>&1 || { echo "shellcheck not found: https://www.shellcheck.net/"; exit 1; }
	@shellcheck -S warning scripts/*.sh

proto-check: ## lint protobuf and fail on generated-code drift
	@command -v buf >/dev/null 2>&1 || { echo "buf not found: run make tools"; exit 1; }
	@command -v protoc-gen-go >/dev/null 2>&1 || { echo "protoc-gen-go not found: run make tools"; exit 1; }
	@command -v protoc-gen-go-grpc >/dev/null 2>&1 || { echo "protoc-gen-go-grpc not found: run make tools"; exit 1; }
	@cd services/checkout && buf lint
	@cd services/checkout && buf generate
	@git diff --exit-code -- services/checkout/gen

vuln: ## scan dependencies and the standard library for known vulnerabilities
	@command -v govulncheck >/dev/null 2>&1 || { echo "govulncheck not found: go install golang.org/x/vuln/cmd/govulncheck@v1.11.0"; exit 1; }
	@govulncheck ./...

tidy-check: ## fail if go.mod or go.sum are not tidy
	@go mod tidy -diff

quality: fmt vet lint shellcheck proto-check test-race cover vuln tidy-check ## full local quality gate

fmt: ## fail if anything is unformatted
	@out=$$(gofmt -l cmd internal services 2>/dev/null); \
	if [ -n "$$out" ]; then echo "unformatted:"; echo "$$out"; exit 1; fi; \
	echo "gofmt clean"

acceptance: ## soundness + power of the gate on the original chain
	@bash scripts/acceptance.sh

mutants: ## planted-defect run only
	@bash scripts/run-mutants.sh

repartition: ## merge two services, verify, prove the exemption is not a hole
	@bash scripts/repartition.sh

infer: ## derive a .api from the recorded traffic, then gate the result
	@bash scripts/infer-e2e.sh

grpc: ## prove gRPC edges are observable and a changed argument is caught
	@bash scripts/grpc-edge-e2e.sh

state: ## prove persisted state is observed and a lost write is caught
	@bash scripts/state-e2e.sh

total: ## prove the order total is observed and a wrong one is caught
	@bash scripts/total-e2e.sh

hygiene: ## pre-publication audit: secrets, private IPs, licence files
	@bash scripts/hygiene.sh

typebench: ## benchmark the width rules on 100+ real Google API fields (0 wrong required)
	@bash scripts/typebench.sh

numaudit: ## measure numeric-width inference against a proto descriptor (ground truth)
	@python3 scripts/extract-numvalues.py
	@protoc --proto_path=opentelemetry-demo/pb --descriptor_set_out=testdata/demo.desc opentelemetry-demo/pb/demo.proto
	@go run ./cmd/za-numaudit testdata/demo.desc out/numvalues.json

infer-proto: ## traffic -> inferred .proto (protoc-accepted) -> generated go-zero project
	@bash scripts/infer-e2e.sh

consumer: ## prove a published-but-unprocessed message fails the gate
	@bash scripts/consumer-e2e.sh

multi-entry: ## prove a two-entry-point case sees what a single call cannot
	@bash scripts/multi-entry-e2e.sh

scaffold: ## proto -> goctl multi-service project, filled and matched against the original
	@bash scripts/scaffold-e2e.sh

retry: ## prove the feedback path: bug -> gate red -> minimal fix -> green
	@bash scripts/retry-e2e.sh

loop: ## full migration loop from the skeleton (pi fills, gate judges)
	@bash scripts/migrate-loop.sh 3

clean: ## remove build output and gate artefacts
	@rm -rf bin out/v-*.json journal/*.jsonl

ci: quality hygiene ## what CI runs before the Docker jobs (including shellcheck and proto checks)
