// Command za-double is a logging, mutation-capable stand-in for a plain-HTTP
// service.
//
// It serves a real contract, journal every request with its reply, and can inject
// a named defect. That makes it two things at once: the observation surface the
// gate reads outbound edges from, and the mutation harness that proves the gate
// catches defects.
package main

import (
	"context"
	"os"

	"github.com/sscodeai/zero-anything/internal/double"
)

func main() {
	os.Exit(double.Run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}
