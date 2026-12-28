package gate

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	buildversion "github.com/sscodeai/zero-anything/internal/version"
)

// chainFromTopology builds the runtime view the observation code needs. Every address
// comes from the topology declaration, so gating a different system is a file change,
// not a code change.
func chainFromTopology(ctx context.Context, topo *Topology, journalPath string) (Chain, error) {
	ch := Chain{JournalPath: journalPath}

	// The cart service is only needed by the legacy case shape, which resets and
	// fills a cart before driving PlaceOrder. A topology without a `cart` service
	// simply cannot use that shape, and the generic `setup` steps are used instead.
	if svc, ok := topo.Services["cart"]; ok {
		addr, err := svc.ResolveAddr(ctx)
		if err != nil {
			return ch, fmt.Errorf("cart: %w", err)
		}
		ch.Cart = addr
	}
	if len(topo.Kafka) > 0 {
		ch.KafkaCtr = topo.Kafka[0].Container
		ch.KafkaTopic = topo.Kafka[0].Topic
	}

	// Verify every declared entry point is reachable before a run starts: a topology
	// whose entry point is down should fail at the front door, not mid-case.
	for _, ep := range topo.EntryPoints {
		svc := topo.Services[ep.Service]
		if _, err := svc.ResolveAddr(ctx); err != nil {
			return ch, fmt.Errorf("entry point %q (%s): %w", ep.Name, ep.Service, err)
		}
	}
	return ch, nil
}

// Run executes the gate with explicit arguments and output streams and returns the
// process exit code instead of calling os.Exit. The exit-code contract is unchanged:
// 0 all cases match, 1 a case diverged, 2 bad input or a missing prerequisite,
// 3 the observation could not be taken, 4 the baseline is structurally incomplete.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("za-gate", flag.ContinueOnError)
	fs.SetOutput(stderr)

	topologyPath := fs.String("topology", "testdata/topology.json",
		"topology declaration: services, entry points, edges")
	baselinePath := fs.String("baseline", "out/baseline.json",
		"baseline observation file; written on --record, compared on --check")
	casesPath := fs.String("cases", "testdata/cases.json",
		"recorded request set")
	doRecord := fs.Bool("record", false,
		"capture the baseline from the live system")
	doCheck := fs.Bool("check", false,
		"compare the live system against the baseline")
	verdictPath := fs.String("verdict", "out/verdict.json",
		"where to write the verdict")
	journalPath := fs.String("journal", "",
		"JSONL journal written by the doubles; defaults to the topology's")
	wantSurfaces := fs.String("require-surfaces", "",
		"surfaces that must each appear when recording; defaults to the topology's")
	removalsPath := fs.String("expected-removals", "",
		"JSON file declaring internal edges a repartition is allowed to remove")
	showVersion := fs.Bool("version", false, "print build version and exit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if *showVersion {
		writeln(stdout, buildversion.String())
		return 0
	}
	if !*doRecord && !*doCheck {
		writeln(stderr, "usage: za-gate --record | --check  [--topology t.json] [--cases c.json]")
		return 2
	}

	topo, err := LoadTopology(*topologyPath)
	if err != nil {
		writef(stderr, "load topology: %v\n", err)
		return 2
	}
	jp := *journalPath
	if jp == "" {
		jp = topo.Journal
	}
	required := *wantSurfaces
	if required == "" {
		required = strings.Join(topo.Surfaces(), ",")
	}

	var cases []Request
	if err := readJSON(*casesPath, &cases); err != nil {
		writef(stderr, "read cases: %v\n", err)
		return 2
	}
	if len(cases) == 0 {
		writeln(stderr, "no cases to run")
		return 2
	}

	ch, err := chainFromTopology(ctx, topo, jp)
	if err != nil {
		writef(stderr, "resolve topology: %v\n", err)
		return 2
	}

	writef(stdout, "topology: %s (%d service(s), %d entry point(s), %d edge(s))\n",
		topo.Name, len(topo.Services), len(topo.EntryPoints), len(topo.Edges))

	if *doRecord {
		// Warm the system before the first recorded case.
		//
		// A freshly started entry point has no connection to its downstreams yet: the
		// first call pays for dialing gRPC clients, opening HTTP keep-alive pools and
		// connecting the Kafka producer. That first call can therefore produce no
		// outbound edges at all, and the case records one signal fewer than its
		// neighbours — which the per-case surface check correctly rejects, but as a
		// harness failure rather than a real finding.
		//
		// The warm-up is not recorded and not compared; it exists so case 1 is measured
		// in the same steady state as case 2 and 3.
		if _, err := Observe(ctx, topo, ch, cases[0]); err != nil {
			writef(stderr, "warm-up failed: %v\n", err)
			return 3
		}
		writeln(stdout, "warm-up: one unrecorded call so case 1 is measured in steady state")

		var obs []Observation
		for _, c := range cases {
			o, err := Observe(ctx, topo, ch, c)
			if err != nil {
				writef(stderr, "case %s: %v\n", c.ID, err)
				return 3
			}

			// A case that recorded fewer surfaces than its neighbours is usually a
			// transient downstream hiccup (a 500 from one leaf), not a property of the
			// system. Retry once before deciding the topology is inconsistent — recording
			// a thin baseline would blame the candidate for the rest of its life.
			if missing := thinSurfaces([]Observation{o}, required); len(missing) > 0 {
				writef(stdout, "case %s recorded thin (%v); retrying once\n", c.ID, missing)
				if o2, err := Observe(ctx, topo, ch, c); err == nil {
					o = o2
				}
			}

			writef(stdout, "recorded %s: %d signals (%s)\n", o.CaseID, len(o.Signals), surfaceList(o))
			obs = append(obs, o)
		}
		// A thin baseline is silent now and blames the candidate later.
		if missing := thinSurfaces(obs, required); len(missing) > 0 {
			writef(stderr,
				"baseline is thin: %v never appeared in any case.\n"+
					"The topology declares these surfaces, so a recording that never "+
					"exercises one is incomplete and would later blame the candidate.\n"+
					"Check that the doubles/stubs are running before recording.\n", missing)
			return 4
		}
		// A declared edge that never fires is usually a broken double.
		if idle := idleEdges(topo, obs); len(idle) > 0 {
			writeln(stderr, "declared edges that never fired:")
			for _, e := range idle {
				writef(stderr, "  %s -> %s (%s, key %q)\n", e.From, e.To, e.Transport, e.Key)
			}
			return 4
		}
		if err := writeJSON(*baselinePath, obs); err != nil {
			writef(stderr, "write baseline: %v\n", err)
			return 3
		}
		writef(stdout, "baseline written to %s (%d cases)\n", *baselinePath, len(obs))

		// A contaminated baseline is silent now and blames the candidate later.
		if problems := checkCaseIsolation(cases, obs); len(problems) > 0 {
			writeln(stderr, "\nbaseline records look cross-contaminated:")
			for _, p := range problems {
				writeln(stderr, "  "+p)
			}
			writeln(stderr,
				"Each case's outbound payload must carry its own request values. "+
					"A shared journal without per-case delimiting causes this.")
			return 5
		}
		writeln(stdout, "case isolation: each case's payloads carry its own input")
		return 0
	}

	// --check
	var baseline []Observation
	if err := readJSON(*baselinePath, &baseline); err != nil {
		writef(stderr, "read baseline: %v\n", err)
		return 2
	}
	byID := map[string]Observation{}
	for _, o := range baseline {
		byID[o.CaseID] = o
	}

	removals, err := loadExpectedRemovals(*removalsPath)
	if err != nil {
		writef(stderr, "read expected removals: %v\n", err)
		return 2
	}

	var verdicts []Verdict
	anyRed := false

	// Same warm-up as the record path, for the same reason: case 1 must be measured in
	// the steady state its baseline was recorded in, not while connections are being
	// established.
	if _, err := Observe(ctx, topo, ch, cases[0]); err != nil {
		writef(stderr, "warm-up failed: %v\n", err)
		return 3
	}

	for _, c := range cases {
		base, ok := byID[c.ID]
		if !ok {
			writef(stderr, "case %s has no baseline\n", c.ID)
			return 2
		}
		cand, err := Observe(ctx, topo, ch, c)
		if err != nil {
			writef(stderr, "case %s: %v\n", c.ID, err)
			return 3
		}
		raw := Diff(base, cand)
		failed, accepted := partitionDiffs(raw, removals)

		v := Verdict{
			CaseID:   c.ID,
			Green:    len(failed) == 0,
			Surfaces: surfacesOf(failed),
			Diffs:    failed,
		}
		for _, a := range accepted {
			surface, key, _ := parseMissing(a)
			if r, ok := matchRemoval(removals, surface, key); ok {
				v.AcceptedRemovals = append(v.AcceptedRemovals, r)
			}
		}
		if !v.Green {
			anyRed = true
		}
		verdicts = append(verdicts, v)
	}

	if err := writeJSON(*verdictPath, verdicts); err != nil {
		writef(stderr, "write verdict: %v\n", err)
		return 3
	}
	printVerdicts(topo, verdicts, stdout)

	if anyRed {
		return 1
	}
	return 0
}

// writef and writeln write to the streams passed to Run. Stream write failures are
// deliberately ignored: they cannot change the behavioural verdict or exit code.
func writef(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func writeln(w io.Writer, args ...any) {
	_, _ = fmt.Fprintln(w, args...)
}

// idleEdges reports declared edges that produced no signal in any case.
func idleEdges(topo *Topology, obs []Observation) []Edge {
	fired := map[string]bool{}
	for _, o := range obs {
		for _, s := range o.Signals {
			fired[s.Surface+"\x00"+s.Key] = true
		}
	}
	var idle []Edge
	for _, e := range topo.Edges {
		if e.Surface == "" || e.Key == "" {
			continue
		}
		if !fired[e.Surface+"\x00"+e.Key] {
			idle = append(idle, e)
		}
	}
	return idle
}

func printVerdicts(topo *Topology, vs []Verdict, out io.Writer) {
	for _, v := range vs {
		if v.Green {
			writef(out, "PASS %s\n", v.CaseID)
		} else {
			writef(out, "FAIL %s  surfaces=%v\n", v.CaseID, v.Surfaces)
			for _, d := range v.Diffs {
				// Say where the difference came from, not only that it exists.
				if surface, key, ok := diffLocation(d); ok {
					if e, found := topo.EdgeByKey(surface, key); found {
						writef(out, "  (edge %s -> %s over %s)\n", e.From, e.To, e.Transport)
					}
				}
				writef(out, "  %s\n", d)
			}
		}
		// Accepted boundary changes are reported even on a green case: a human must be
		// able to see that an internal edge moved, and why.
		for _, r := range v.AcceptedRemovals {
			writef(out, "  ~ accepted removal: [%s] %s\n    reason: %s\n    replaced by: %s\n",
				r.Surface, r.Key, strings.TrimSpace(r.Reason), r.ReplacedBy)
		}
	}
	green := 0
	for _, v := range vs {
		if v.Green {
			green++
		}
	}
	writef(out, "\n%d/%d cases green\n", green, len(vs))
	writef(out, "verdict: %s\n", filepath.Base(os.Args[0]))
}

// diffLocation pulls (surface, key) out of a diff line, so the report can name the
// edge a difference came from.
func diffLocation(d string) (surface, key string, ok bool) {
	if !strings.HasPrefix(d, "[") {
		return "", "", false
	}
	end := strings.Index(d, "]")
	if end <= 1 {
		return "", "", false
	}
	surface = d[1:end]
	rest := strings.TrimSpace(d[end+1:])
	for _, marker := range []string{"MISSING in candidate: ", "EXTRA in candidate: "} {
		if strings.HasPrefix(rest, marker) {
			return surface, strings.TrimSpace(rest[len(marker):]), true
		}
	}
	if strings.HasPrefix(rest, "CHANGED ") {
		key := strings.TrimSpace(rest[len("CHANGED "):])
		if nl := strings.IndexByte(key, '\n'); nl >= 0 {
			key = strings.TrimSpace(key[:nl])
		}
		return surface, key, true
	}
	return surface, "", false
}
