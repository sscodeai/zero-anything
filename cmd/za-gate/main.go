// Command za-gate runs black-box behavioural parity between two versions of a
// running system.
//
// Usage:
//
//	za-gate --record --cases cases.json --baseline out/baseline.json
//	za-gate --check  --cases cases.json --baseline out/baseline.json
//
// Exit codes: 0 all cases match, 1 a case diverged, 2 bad input or a missing
// prerequisite, 3 a harness failure (the observation could not be taken),
// 4 the baseline is structurally incomplete.
package main

import (
	"context"
	"os"

	"github.com/sscodeai/zero-anything/internal/gate"
)

func main() {
	os.Exit(gate.Run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}
