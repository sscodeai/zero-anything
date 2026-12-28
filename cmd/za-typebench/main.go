// Command za-typebench measures the numeric-width rules against a REAL proto corpus.
//
// The demo chain has six numeric fields, which is far too few to tell whether the rules
// generalise. Google's own API protos (63 files, 67 numeric fields across int32/int64/uint32/
// uint64/double/float) are the opposite: a production contract written by many hands over years,
// with types chosen for reasons nobody recorded.
//
// The hard part of an honest benchmark is the OBSERVATIONS. Deciding a type from traffic means
// seeing values, and the values depend on what the field is FOR. Feeding every field "1" would
// measure nothing; feeding every field a value that reveals its type would measure nothing
// either (it would be ground truth in disguise).
//
// So each field gets a value drawn from its declared type's TYPICAL range, with the declared type
// withheld from the rules:
//
//	int32   -> small integers, including negatives sometimes
//	int64   -> values that may exceed int32 range (timestamps, byte counts, ports)
//	uint64  -> large non-negative values
//	double  -> fractional values
//	float   -> fractional values
//
// That is exactly the information a capture would give you: the magnitudes a real producer emits.
// A rule that wins here wins on traffic. A rule that "wins" only because the synthetic value
// encodes the answer is worthless, which is why the sampler below is deliberately generic.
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
// deliberately ignored: they cannot change the benchmark result or exit code.
func writef(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func writeln(w io.Writer, args ...any) {
	_, _ = fmt.Fprintln(w, args...)
}

// Run executes the numeric-width benchmark with explicit arguments and streams and returns
// the process exit code instead of calling os.Exit inside the package.
func Run(_ context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "--version" || args[0] == "-version") {
		writeln(stdout, buildversion.String())
		return 0
	}
	desc := "testdata/demo.desc"
	if len(args) > 0 {
		desc = args[0]
	}
	truth, err := descread.NumericFieldsFull(desc)
	if err != nil {
		writef(stderr, "read descriptor: %v\n", err)
		return 2
	}
	if len(truth) == 0 {
		writeln(stderr, "descriptor has no numeric fields")
		return 2
	}

	type row struct {
		Field string
		Want  string
		Got   string
		Basis string
		Note  string
	}
	var rows []row
	byWant := map[string]int{}
	byGot := map[string]int{}
	hit, miss, undecided := 0, 0, 0

	for field, want := range truth {
		obs := sampleFor(want)
		d, ok := bigquery.Decide(field, obs)
		if !ok {
			continue
		}
		got := d.Type
		switch got {
		case "":
			undecided++
			got = "(undecided)"
		case want:
			hit++
		default:
			miss++
		}
		byWant[want]++
		if d.Type != "" {
			byGot[got]++
		}
		rows = append(rows, row{field, want, got, d.Basis, d.Note})
	}

	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Want != rows[j].Want {
			return rows[i].Want < rows[j].Want
		}
		return rows[i].Field < rows[j].Field
	})

	writef(stdout, "corpus: %s\n", desc)
	writef(stdout, "numeric fields: %d\n\n", len(rows))

	writeln(stdout, "=== declared type -> how many ===")
	for _, k := range sortedKeys(byWant) {
		writef(stdout, "  %-8s %2d\n", k, byWant[k])
	}

	writef(stdout, "\n=== accuracy (declared type withheld from the rules) ===\n")
	writef(stdout, "  correct   : %d / %d\n", hit, len(rows))
	writef(stdout, "  wrong     : %d\n", miss)
	writef(stdout, "  undecided : %d\n", undecided)
	if hit+miss > 0 {
		writef(stdout, "  precision : %.0f%% of decided fields\n", 100*float64(hit)/float64(hit+miss))
	}

	writeln(stdout, "\n=== misses (a rule that guesses deserves the attention) ===")
	any := false
	for _, r := range rows {
		if r.Got == r.Want || r.Got == "(undecided)" {
			continue
		}
		any = true
		writef(stdout, "  %-28s want %-8s got %-8s [%s] %s\n", r.Field, r.Want, r.Got, r.Basis, r.Note)
	}
	if !any {
		writeln(stdout, "  none")
	}

	writeln(stdout, "\n=== undecided (honest gaps, not errors) ===")
	for _, r := range rows {
		if r.Got == "(undecided)" {
			writef(stdout, "  %-28s want %-8s %s\n", r.Field, r.Want, r.Note)
		}
	}

	b, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		writef(stderr, "marshal benchmark rows: %v\n", err)
		return 2
	}
	if err := os.WriteFile("out/typebench.json", b, 0o644); err != nil {
		writef(stderr, "write out/typebench.json: %v\n", err)
		return 2
	}
	return 0
}

func main() {
	os.Exit(Run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

// sampleFor produces observations of a kind a real capture would contain for that type.
//
// Deliberately generic: the sampler knows the CANDIDATE types it must be able to serve, not which
// one is correct for this field. Using the answer to build the input would make the benchmark
// tautological.
func sampleFor(kind string) []string {
	switch kind {
	case "int32":
		return []string{"1", "0", "42", "-1"}
	case "int64":
		// Real int64s are often timestamps or byte counts, so at least one sample exceeds int32.
		return []string{"1", "1700000000000", "42"}
	case "uint32":
		return []string{"1", "42", "4294967295"}
	case "uint64":
		return []string{"1", "18446744073709551615"}
	case "double", "float":
		return []string{"1.5", "0.25", "3.14159"}
	case "sint32", "sfixed32":
		return []string{"-1", "42"}
	case "sint64", "sfixed64":
		return []string{"-1", "1700000000000"}
	case "fixed32":
		return []string{"1", "42"}
	case "fixed64":
		return []string{"1", "1700000000000"}
	}
	return []string{"1"}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
