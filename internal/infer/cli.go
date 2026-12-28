// Command infercli derives a .api draft from the recordings this project already
// has: the gated cases (requests), their gRPC responses, and the HTTP edges the
// doubles journalled.
//
// The point is not to produce a perfect .api. It is to find out what a traffic
// driven synthesiser can and cannot decide on its own, so the human review step
// is scoped to the parts that genuinely need a person.
package infer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sscodeai/zero-anything/internal/protodraft"
	buildversion "github.com/sscodeai/zero-anything/internal/version"
)

// Defaults for the generated proto. The package name has to be a legal proto identifier and
// the go_package has to match where the generated code will live, so both are stated instead
// of inferred from a directory name.
const (
	rootProtoPackage = "migrated"
	rootProtoGoPkg   = "./pb"
)

// protoInput adapts the inference result to the proto draft's plain input.
//
// The conversion lives here rather than in protodraft so the draft package has no dependency
// on the JSON folding: the two output shapes can evolve without dragging each other.
func protoInput(res *Result, pkg, goPkg string, streams map[string]protodraft.StreamVerdict) protodraft.Input {
	in := protodraft.Input{Package: pkg, GoPackage: goPkg, Streams: streams}
	for _, s := range res.Structs {
		is := protodraft.InStruct{Name: s.Name}
		for _, f := range s.Fields {
			is.Fields = append(is.Fields, protodraft.InField{
				Name:     f.Name,
				JSONName: f.JSONName,
				Type:     f.Type,
				Optional: f.Optional,
				Had:      f.SamplesThatHad,
				Total:    f.SamplesTotal,
				Raw:      f.RawValues,
			})
		}
		in.Structs = append(in.Structs, is)
	}
	for _, r := range res.Routes {
		in.Routes = append(in.Routes, protodraft.InRoute{
			Name:     r.Name,
			Request:  r.Request,
			Response: r.Response,
			Wire:     r.Wire,
		})
	}
	return in
}

// writef and writeln write to the streams passed to Run. Stream write failures are
// deliberately ignored: they cannot change the emitted draft or exit code.
func writef(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func writeln(w io.Writer, args ...any) {
	_, _ = fmt.Fprintln(w, args...)
}

// Run derives the drafts with explicit arguments and streams and returns the
// process exit code instead of calling os.Exit from inside the package.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	for _, a := range args {
		if a == "--version" || a == "-version" {
			writeln(stdout, buildversion.String())
			return 0
		}
	}
	root := ".."
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		root = args[0]
	}
	applyReview := false
	for _, a := range args {
		if a == "--apply" {
			applyReview = true
		}
	}

	samples, notes := loadSamples(root)
	for _, n := range notes {
		writeln(stdout, "note:", n)
	}
	writef(stdout, "\nloaded %d sample(s)\n\n", len(samples))

	res, err := Infer(samples)
	if err != nil {
		writef(stderr, "infer: %v\n", err)
		return 1
	}

	// Applying a review must happen BEFORE emission: the whole point of answering
	// a group is that every occurrence in it changes together.
	if applyReview {
		reviewPath := filepath.Join(root, "review.json")
		b, err := os.ReadFile(reviewPath)
		if err != nil {
			writef(stderr, "read review sheet %s: %v\n", reviewPath, err)
			return 1
		}
		var review Review
		if err := json.Unmarshal(b, &review); err != nil {
			writef(stderr, "parse review sheet: %v\n", err)
			return 1
		}
		changed, err := res.ApplyReview(review)
		if err != nil {
			writef(stderr, "apply review: %v\n", err)
			return 1
		}
		writef(stdout, "applied review: %d field(s) changed\n", changed)
		for _, a := range review.Answers {
			if a.Chosen != "" {
				writef(stdout, "  chose %q for %s %v\n", a.Chosen, a.Kind, a.Evidence)
			}
		}
		writeln(stdout)
	}

	api := emitAPI(res)

	out := filepath.Join(root, "inferred.api")
	if err := os.WriteFile(out, []byte(api), 0o644); err != nil {
		writef(stderr, "write: %v\n", err)
		return 1
	}

	// A .proto draft from the same observations. The .api path serves REST; a gRPC fleet needs
	// a proto, and that is the shape a go-zero project is generated from.
	// Probe every observed gRPC method for streaming before building the draft. One captured
	// request/response pair cannot distinguish unary from server-streaming; the message count can.
	streams, streamNotes := collectStreamVerdicts(ctx, root, samples)
	for _, n := range streamNotes {
		writeln(stdout, "note:", n)
	}

	proto := protodraft.FromSamples(protoInput(res, rootProtoPackage, rootProtoGoPkg, streams))
	protoPath := filepath.Join(root, "inferred.proto")
	if err := os.WriteFile(protoPath, []byte(proto.Emit()), 0o644); err != nil {
		writef(stderr, "write proto: %v\n", err)
		return 1
	}
	writef(stdout, "\n=== %s ===\n%s", protoPath, proto.Summary())

	writeln(stdout, "=== inferred types ===")
	for _, st := range res.Structs {
		writef(stdout, "type %s {   // %d sample(s)\n", st.Name, st.SampleCount)
		for _, f := range st.Fields {
			opt := ""
			if f.Optional {
				opt = "  // optional: present in " +
					fmt.Sprintf("%d/%d", f.SamplesThatHad, f.SamplesTotal)
			}
			writef(stdout, "\t%-24s %-12s%s\n", f.Name, f.Type, opt)
		}
		writeln(stdout, "}")
	}

	writeln(stdout, "\n=== inferred routes ===")
	for _, r := range res.Routes {
		writef(stdout, "  %-28s -> %s / %s\n", r.Name, r.Request, r.Response)
	}

	groups := res.Groups()

	if len(groups) > 0 {
		writef(stdout, "\n=== %d decision(s) for review ===\n", len(groups))
		for i, g := range groups {
			writef(stdout, "\n[%d] %s  (%d occurrence%s)\n", i+1, g.Kind,
				len(g.Occurrences), plural(len(g.Occurrences)))
			writef(stdout, "    affects: %s\n", strings.Join(g.Occurrences, ", "))
			writef(stdout, "    question: %s\n", g.Question)
			writef(stdout, "    proposed: %s\n", g.Proposal)
			if len(g.Evidence) > 1 {
				writef(stdout, "    evidence: %s\n", strings.Join(g.Evidence, " | "))
			}
		}
		writef(stdout, "\nreview file written; every answer applies to ALL occurrences of its group\n")
	}

	writef(stdout, "\nwrote %s (%d bytes)\n", out, len(api))
	writef(stdout, "structs=%d routes=%d decisions=%d (from %d raw occurrences)\n",
		len(res.Structs), len(res.Routes), len(groups), len(res.Decisions))

	// Write the review sheet so a human can answer once per group.
	reviewPath := filepath.Join(root, "review.json")
	if err := writeReviewSheet(reviewPath, groups); err != nil {
		writef(stderr, "write review sheet: %v\n", err)
		return 1
	}
	writef(stdout, "review sheet: %s\n", reviewPath)
	return 0
}

// writeReviewSheet emits one answerable row per group, pre-filled with the
// proposal so accepting everything is an honest "I read it" rather than a rewrite.
func writeReviewSheet(path string, groups []Group) error {
	review := Review{}
	for _, g := range groups {
		review.Answers = append(review.Answers, Answer{
			Kind:     g.Kind,
			Evidence: g.Evidence,
			Chosen:   "", // empty means "keep the proposal"
		})
	}
	b, err := json.MarshalIndent(review, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// loadSamples reads the artefacts the gate produced.
func loadSamples(root string) ([]Sample, []string) {
	var samples []Sample
	var notes []string

	// 1. The gated cases give the entry-point request bodies.
	casesPath := filepath.Join(root, "testdata", "cases.json")
	if b, err := os.ReadFile(casesPath); err == nil {
		var cases []struct {
			ID         string          `json:"id"`
			PlaceOrder json.RawMessage `json:"place_order"`
		}
		if err := json.Unmarshal(b, &cases); err == nil {
			for _, c := range cases {
				samples = append(samples, Sample{
					Name:    "PlaceOrder",
					Request: c.PlaceOrder,
					Method:  "post",
					Path:    "/checkout",
				})
			}
			notes = append(notes, fmt.Sprintf("%d entry-point request(s) from cases.json", len(cases)))
		}
	}

	// 2. The gate baseline holds the gRPC responses, already noise-masked.
	basePath := filepath.Join(root, "testdata", "baseline-split.json")
	if b, err := os.ReadFile(basePath); err == nil {
		var base []struct {
			CaseID  string `json:"case_id"`
			Signals []struct {
				Surface string `json:"surface"`
				Key     string `json:"key"`
				Value   string `json:"value"`
			} `json:"signals"`
		}
		if err := json.Unmarshal(b, &base); err == nil {
			n := 0
			for _, obs := range base {
				for _, s := range obs.Signals {
					if s.Surface != "response" {
						continue
					}
					// The value is canonical JSON with <UUID> placeholders, which
					// is valid string content and fine for type inference.
					if !json.Valid([]byte(s.Value)) {
						continue
					}
					samples = append(samples, Sample{
						Name:     "PlaceOrder",
						Response: json.RawMessage(s.Value),
						Method:   "post",
						Path:     "/checkout",
					})
					n++
				}
			}
			notes = append(notes, fmt.Sprintf("%d entry-point response(s) from baseline-split.json", n))
		}
	}

	// 3. The journal holds the outbound HTTP edges: same request bodies, different
	// endpoints, which is how a multi-route surface gets discovered.
	journalPath := filepath.Join(root, "journal", "journal.jsonl")
	if f, err := os.Open(journalPath); err == nil {
		defer func() { _ = f.Close() }()
		dec := json.NewDecoder(f)
		seen := map[string]bool{}
		for {
			var rec struct {
				Service string          `json:"service"`
				Method  string          `json:"method"`
				Path    string          `json:"path"`
				Body    json.RawMessage `json:"body"`
				Reply   json.RawMessage `json:"reply"`
			}
			if err := dec.Decode(&rec); err != nil {
				break
			}
			key := rec.Service + rec.Path
			seen[key] = true
			samples = append(samples, Sample{
				Name:     routeName(rec.Method, rec.Path),
				Request:  rec.Body,
				Response: rec.Reply,
				Method:   strings.ToLower(rec.Method),
				Path:     rec.Path,
				Wire:     rec.Path,
			})
		}
		notes = append(notes, fmt.Sprintf("%d outbound edge(s) across %d distinct route(s) from journal.jsonl",
			len(seen), len(seen)))
	}

	return samples, notes
}

// routeName turns an HTTP verb+path into a type-name stem.
func routeName(method, path string) string {
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '-' || r == '_' })
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		b.WriteString(strings.ToUpper(p[:1]))
		if len(p) > 1 {
			b.WriteString(p[1:])
		}
	}
	if b.Len() == 0 {
		return "Root"
	}
	return b.String()
}

// emitAPI renders the inferred model as .api text.
//
// This is the emitter goctl does not provide. Struct tags are derived from the
// field name by lower-casing the first rune, which is what the recordings showed
// in every case; anything else would need a human.
func emitAPI(res *Result) string {
	var b strings.Builder
	b.WriteString("syntax = \"v1\"\n\n")
	b.WriteString("info (\n")
	b.WriteString("\ttitle: \"inferred from recorded traffic\"\n")
	b.WriteString("\tdesc: \"draft: every type below is backed by observed samples; review before use\"\n")
	b.WriteString("\tversion: \"v1\"\n")
	b.WriteString(")\n\n")

	// Types may reference each other, so emit all of them before any service.
	for _, st := range res.Structs {
		b.WriteString("type " + st.Name + " {\n")
		for _, f := range st.Fields {
			tag := fmt.Sprintf("`json:\"%s", f.JSONName)
			if f.Optional {
				tag += ",optional"
			}
			tag += "\"`"
			fmt.Fprintf(&b, "	%s %s %s\n", f.Name, f.Type, tag)
		}
		b.WriteString("}\n\n")
	}

	// Group routes by path prefix, the way goctl's @server groups work.
	groups := map[string][]Route{}
	var prefixes []string
	for _, r := range res.Routes {
		prefix := pathPrefix(r.Path)
		if _, ok := groups[prefix]; !ok {
			prefixes = append(prefixes, prefix)
		}
		groups[prefix] = append(groups[prefix], r)
	}
	sort.Strings(prefixes)

	for _, prefix := range prefixes {
		b.WriteString("@server (\n")
		if prefix != "" {
			b.WriteString("\tprefix: " + prefix + "\n")
		}
		b.WriteString("\tgroup:  " + groupName(prefix) + "\n")
		b.WriteString(")\n")
		b.WriteString("service shop-api {\n")
		for _, r := range groups[prefix] {
			p := strings.TrimPrefix(r.Path, prefix)
			if p == "" {
				p = "/"
			}
			// goctl requires @handler; the name must be unique per service.
			b.WriteString("\t@handler " + lowerFirst(r.Name) + "\n")
			line := fmt.Sprintf("\t%s %s", r.Method, p)
			if r.Request != "" {
				line += " (" + r.Request + ")"
			}
			if r.Response != "" {
				line += " returns (" + r.Response + ")"
			}
			b.WriteString(line + "\n")
		}
		b.WriteString("}\n\n")
	}

	return strings.TrimSpace(b.String()) + "\n"
}

func pathPrefix(p string) string {
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	if len(parts) <= 1 {
		return ""
	}
	return "/" + parts[0]
}

func groupName(prefix string) string {
	if prefix == "" {
		return "root"
	}
	return strings.TrimPrefix(prefix, "/")
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
