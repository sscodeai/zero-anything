package gate

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// chainFromTopology builds the runtime view the observation code needs. Every address
// comes from the topology declaration, so gating a different system is a file change,
// not a code change.
func chainFromTopology(topo *Topology, journalPath string) (Chain, error) {
	ch := Chain{JournalPath: journalPath}

	// The cart service is only needed by the legacy case shape, which resets and
	// fills a cart before driving PlaceOrder. A topology without a `cart` service
	// simply cannot use that shape, and the generic `setup` steps are used instead.
	if svc, ok := topo.Services["cart"]; ok {
		addr, err := svc.ResolveAddr()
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
		if _, err := svc.ResolveAddr(); err != nil {
			return ch, fmt.Errorf("entry point %q (%s): %w", ep.Name, ep.Service, err)
		}
	}
	return ch, nil
}

func Run() {
	var (
		topologyPath = flag.String("topology", "testdata/topology.json",
			"topology declaration: services, entry points, edges")
		baselinePath = flag.String("baseline", "out/baseline.json",
			"baseline observation file; written on --record, compared on --check")
		casesPath = flag.String("cases", "testdata/cases.json",
			"recorded request set")
		doRecord = flag.Bool("record", false,
			"capture the baseline from the live system")
		doCheck = flag.Bool("check", false,
			"compare the live system against the baseline")
		verdictPath = flag.String("verdict", "out/verdict.json",
			"where to write the verdict")
		journalPath = flag.String("journal", "",
			"JSONL journal written by the doubles; defaults to the topology's")
		wantSurfaces = flag.String("require-surfaces", "",
			"surfaces that must each appear when recording; defaults to the topology's")
		removalsPath = flag.String("expected-removals", "",
			"JSON file declaring internal edges a repartition is allowed to remove")
	)
	flag.Parse()

	if !*doRecord && !*doCheck {
		fmt.Fprintln(os.Stderr, "usage: za-gate --record | --check  [--topology t.json] [--cases c.json]")
		os.Exit(2)
	}

	topo, err := LoadTopology(*topologyPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load topology: %v\n", err)
		os.Exit(2)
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
		fmt.Fprintf(os.Stderr, "read cases: %v\n", err)
		os.Exit(2)
	}
	if len(cases) == 0 {
		fmt.Fprintln(os.Stderr, "no cases to run")
		os.Exit(2)
	}

	ch, err := chainFromTopology(topo, jp)
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolve topology: %v\n", err)
		os.Exit(2)
	}

	fmt.Printf("topology: %s (%d service(s), %d entry point(s), %d edge(s))\n",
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
		if _, err := Observe(topo, ch, cases[0]); err != nil {
			fmt.Fprintf(os.Stderr, "warm-up failed: %v\n", err)
			os.Exit(3)
		}
		fmt.Println("warm-up: one unrecorded call so case 1 is measured in steady state")

		var obs []Observation
		for _, c := range cases {
			o, err := Observe(topo, ch, c)
			if err != nil {
				fmt.Fprintf(os.Stderr, "case %s: %v\n", c.ID, err)
				os.Exit(3)
			}

			// A case that recorded fewer surfaces than its neighbours is usually a
			// transient downstream hiccup (a 500 from one leaf), not a property of the
			// system. Retry once before deciding the topology is inconsistent — recording
			// a thin baseline would blame the candidate for the rest of its life.
			if missing := thinSurfaces([]Observation{o}, required); len(missing) > 0 {
				fmt.Printf("case %s recorded thin (%v); retrying once\n", c.ID, missing)
				if o2, err := Observe(topo, ch, c); err == nil {
					o = o2
				}
			}

			fmt.Printf("recorded %s: %d signals (%s)\n", o.CaseID, len(o.Signals), surfaceList(o))
			obs = append(obs, o)
		}
		// A thin baseline is silent now and blames the candidate later.
		if missing := thinSurfaces(obs, required); len(missing) > 0 {
			fmt.Fprintf(os.Stderr,
				"baseline is thin: %v never appeared in any case.\n"+
					"The topology declares these surfaces, so a recording that never "+
					"exercises one is incomplete and would later blame the candidate.\n"+
					"Check that the doubles/stubs are running before recording.\n", missing)
			os.Exit(4)
		}
		// A declared edge that never fires is usually a broken double.
		if idle := idleEdges(topo, obs); len(idle) > 0 {
			fmt.Fprintln(os.Stderr, "declared edges that never fired:")
			for _, e := range idle {
				fmt.Fprintf(os.Stderr, "  %s -> %s (%s, key %q)\n", e.From, e.To, e.Transport, e.Key)
			}
			os.Exit(4)
		}
		if err := writeJSON(*baselinePath, obs); err != nil {
			fmt.Fprintf(os.Stderr, "write baseline: %v\n", err)
			os.Exit(3)
		}
		fmt.Printf("baseline written to %s (%d cases)\n", *baselinePath, len(obs))

		// A contaminated baseline is silent now and blames the candidate later.
		if problems := checkCaseIsolation(cases, obs); len(problems) > 0 {
			fmt.Fprintln(os.Stderr, "\nbaseline records look cross-contaminated:")
			for _, p := range problems {
				fmt.Fprintln(os.Stderr, "  "+p)
			}
			fmt.Fprintln(os.Stderr,
				"Each case's outbound payload must carry its own request values. "+
					"A shared journal without per-case delimiting causes this.")
			os.Exit(5)
		}
		fmt.Println("case isolation: each case's payloads carry its own input")
		return
	}

	// --check
	var baseline []Observation
	if err := readJSON(*baselinePath, &baseline); err != nil {
		fmt.Fprintf(os.Stderr, "read baseline: %v\n", err)
		os.Exit(2)
	}
	byID := map[string]Observation{}
	for _, o := range baseline {
		byID[o.CaseID] = o
	}

	removals, err := loadExpectedRemovals(*removalsPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read expected removals: %v\n", err)
		os.Exit(2)
	}

	var verdicts []Verdict
	anyRed := false

	// Same warm-up as the record path, for the same reason: case 1 must be measured in
	// the steady state its baseline was recorded in, not while connections are being
	// established.
	if _, err := Observe(topo, ch, cases[0]); err != nil {
		fmt.Fprintf(os.Stderr, "warm-up failed: %v\n", err)
		os.Exit(3)
	}

	for _, c := range cases {
		base, ok := byID[c.ID]
		if !ok {
			fmt.Fprintf(os.Stderr, "case %s has no baseline\n", c.ID)
			os.Exit(2)
		}
		cand, err := Observe(topo, ch, c)
		if err != nil {
			fmt.Fprintf(os.Stderr, "case %s: %v\n", c.ID, err)
			os.Exit(3)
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
		fmt.Fprintf(os.Stderr, "write verdict: %v\n", err)
		os.Exit(3)
	}
	printVerdicts(topo, verdicts)

	if anyRed {
		os.Exit(1)
	}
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

func printVerdicts(topo *Topology, vs []Verdict) {
	for _, v := range vs {
		if v.Green {
			fmt.Printf("PASS %s\n", v.CaseID)
		} else {
			fmt.Printf("FAIL %s  surfaces=%v\n", v.CaseID, v.Surfaces)
			for _, d := range v.Diffs {
				// Say where the difference came from, not only that it exists.
				if surface, key, ok := diffLocation(d); ok {
					if e, found := topo.EdgeByKey(surface, key); found {
						fmt.Printf("  (edge %s -> %s over %s)\n", e.From, e.To, e.Transport)
					}
				}
				fmt.Printf("  %s\n", d)
			}
		}
		// Accepted boundary changes are reported even on a green case: a human must be
		// able to see that an internal edge moved, and why.
		for _, r := range v.AcceptedRemovals {
			fmt.Printf("  ~ accepted removal: [%s] %s\n    reason: %s\n    replaced by: %s\n",
				r.Surface, r.Key, strings.TrimSpace(r.Reason), r.ReplacedBy)
		}
	}
	green := 0
	for _, v := range vs {
		if v.Green {
			green++
		}
	}
	fmt.Printf("\n%d/%d cases green\n", green, len(vs))
	fmt.Printf("verdict: %s\n", filepath.Base(os.Args[0]))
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
