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
	"encoding/json"
	"fmt"
	"os"
	"sort"

	"github.com/sscodeai/zero-anything/internal/bigquery"
	"github.com/sscodeai/zero-anything/internal/descread"
)

func main() {
	descPath := "testdata/demo.desc"
	if len(os.Args) > 1 {
		descPath = os.Args[1]
	}
	valuesPath := "out/numvalues.json"
	if len(os.Args) > 2 {
		valuesPath = os.Args[2]
	}

	truth, err := descread.NumericFields(descPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read descriptor: %v\n", err)
		os.Exit(2)
	}
	obs, err := bigquery.Load(valuesPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read observations: %v\n", err)
		os.Exit(2)
	}
	if len(obs) == 0 {
		fmt.Fprintln(os.Stderr, "no observations — nothing to measure")
		os.Exit(2)
	}

	r := bigquery.Audit(truth, obs)

	fmt.Printf("numeric fields compared: %d\n", r.Total)
	fmt.Printf("  decided by constraint : %d\n", r.Decided)
	fmt.Printf("  decided by name prior : %d\n", r.ByPrior)
	fmt.Printf("  still undecided       : %d\n", r.Undecided)
	fmt.Println()
	fmt.Printf("WRONG vs descriptor     : %d / %d\n", r.Wrong, r.Total)
	fmt.Printf("wrong if all int64      : %d / %d\n", r.Naive, r.Total)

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
		fmt.Println("\nmisses:")
		for _, d := range misses {
			fmt.Printf("  %-46s chose %-8s (%s)\n", d.Field, d.Type, d.Basis)
		}
	}

	b, _ := json.MarshalIndent(r, "", "  ")
	if err := os.WriteFile("out/numaudit.json", b, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write: %v\n", err)
		os.Exit(2)
	}
	fmt.Println("\nwrote out/numaudit.json")
}
