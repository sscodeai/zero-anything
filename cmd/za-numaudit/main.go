// Command za-numaudit measures how often the proto draft's numeric types would be WRONG.
//
// The draft reports every numeric field as int64 and asks a human. That is honest and does not
// scale: 11 of 16 open questions in the demo's proto are this one issue.
//
// This audit answers the question that decides whether disambiguation is worth building: when
// observations are all the evidence available, how often is the chosen type right?
//
// Ground truth comes from a .proto descriptor — available in this repo, unavailable in the real
// migration. Comparing against it is the only way to tell whether a disambiguation rule helps
// or merely produces confident mistakes.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"

	"github.com/sscodeai/zero-anything/internal/bigquery"
	"github.com/sscodeai/zero-anything/internal/descread"
	buildversion "github.com/sscodeai/zero-anything/internal/version"
)

// writef and writeln write to the streams passed to Run. Stream write failures are
// deliberately ignored: they cannot change the audit result or exit code.
func writef(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func writeln(w io.Writer, args ...any) {
	_, _ = fmt.Fprintln(w, args...)
}

// Run executes the numeric audit with explicit arguments and streams and returns the
// process exit code instead of calling os.Exit inside the package.
func Run(_ context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "--version" || args[0] == "-version") {
		writeln(stdout, buildversion.String())
		return 0
	}
	descPath := "testdata/demo.desc"
	if len(args) > 0 {
		descPath = args[0]
	}
	valuesPath := "out/numvalues.json"
	if len(args) > 1 {
		valuesPath = args[1]
	}

	truth, err := descread.NumericFields(descPath)
	if err != nil {
		writef(stderr, "read descriptor: %v\n", err)
		return 2
	}
	obs, err := bigquery.Load(valuesPath)
	if err != nil {
		writef(stderr, "read observations: %v\n", err)
		return 2
	}
	if len(obs) == 0 {
		writeln(stderr, "no observations — nothing to measure")
		return 2
	}

	r := bigquery.Audit(truth, obs)

	writef(stdout, "numeric fields compared: %d\n", r.Total)
	writef(stdout, "  decided by constraint : %d\n", r.Decided)
	writef(stdout, "  decided by name prior : %d\n", r.ByPrior)
	writef(stdout, "  still undecided       : %d\n", r.Undecided)
	writeln(stdout)
	writef(stdout, "WRONG vs descriptor     : %d / %d\n", r.Wrong, r.Total)
	writef(stdout, "wrong if all int64      : %d / %d\n", r.Naive, r.Total)

	// Name the misses. A rule that is wrong somewhere is worse than no rule, so the audit has
	// to say where.
	var misses []bigquery.Decision
	for _, d := range r.Details {
		leaf := d.Field
		for i := len(leaf) - 1; i >= 0; i-- {
			if leaf[i] == '.' {
				leaf = leaf[i+1:]
				break
			}
		}
		want, ok := truth[leaf]
		if !ok || d.Type == want {
			continue
		}
		misses = append(misses, d)
	}
	if len(misses) > 0 {
		sort.Slice(misses, func(i, j int) bool { return misses[i].Field < misses[j].Field })
		writeln(stdout, "\nmisses:")
		for _, d := range misses {
			writef(stdout, "  %-46s chose %-8s (%s)\n", d.Field, d.Type, d.Basis)
		}
	}

	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		writef(stderr, "marshal report: %v\n", err)
		return 2
	}
	if err := os.WriteFile("out/numaudit.json", b, 0o644); err != nil {
		writef(stderr, "write: %v\n", err)
		return 2
	}
	writeln(stdout, "\nwrote out/numaudit.json")
	return 0
}

func main() {
	os.Exit(Run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}
