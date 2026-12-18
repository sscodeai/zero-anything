// Command za-infer derives a go-zero .api draft from recorded traffic.
//
// It reads the artefacts a gated run produces (request cases, captured responses,
// the outbound-edge journal), infers types and routes, and emits:
//
//   - inferred.api   a reviewable .api draft
//   - review.json    one question per GROUP of conflicts, not per field
//
// Run without --apply to produce the draft and the question sheet; with --apply to
// fold the answered sheet back in and re-emit.
package main

import (
	"context"
	"os"

	"github.com/sscodeai/zero-anything/internal/infer"
)

func main() {
	os.Exit(infer.Run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}
