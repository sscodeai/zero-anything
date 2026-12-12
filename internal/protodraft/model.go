package protodraft

import (
	"fmt"
	"math/big"
	"sort"
	"strings"

	"github.com/sscodeai/zero-anything/internal/bigquery"
)

// The draft deliberately does NOT import the inference package. It takes plain data, which
// keeps the two shapes — REST (.api) and gRPC (.proto) — independent, so a change to the JSON
// folding cannot silently alter the proto spelling and vice versa.

// InStruct is one inferred message, as the caller sees it.
type InStruct struct {
	Name   string
	Fields []InField
}

// InField is one inferred member.
type InField struct {
	Name     string
	JSONName string
	Type     string
	Optional bool
	// Had and Total are the evidence counts: how many samples carried the field.
	Had   int
	Total int
	// Raw holds every literal value observed for this field. A numeric type cannot be decided
	// from the JSON type alone (int32, int64, uint32 and double all print the same), so the
	// values themselves are carried through for the width decision.
	Raw []string
}

// InRoute is one observed endpoint.
type InRoute struct {
	Name     string
	Request  string
	Response string
	// Wire is the original gRPC method name when the transport is gRPC, empty otherwise.
	Wire string
}

// Input is everything the draft needs.
type Input struct {
	Structs []InStruct
	Routes  []InRoute
	// Package and GoPackage are the proto package and option go_package.
	Package   string
	GoPackage string
	// Streams maps a wire method ("oteldemo.CartService/GetCart") to a probe verdict for it.
	//
	// A captured request/response pair cannot distinguish unary from server-streaming; the frame
	// count can. When a verdict is present the draft stops asking and states the fact, because an
	// open question a measurement already answered is noise that hides the real ones.
	Streams map[string]StreamVerdict
}

// StreamVerdict is what a wire probe concluded about one method.
type StreamVerdict struct {
	// Kind is "streaming", "unary" or "unknown".
	Kind string
	// Messages is how many messages one response carried.
	Messages int
	// Detail is the probe's own note, for the proto comment.
	Detail string
}

// Model is a .proto draft derived from observed traffic.
//
// This is the STARTING POINT the migration was missing. The generator could build a project
// from a .proto, and the gate could judge the result, but a live gRPC fleet usually has no
// .proto to start from: the contract exists only as bytes on the wire. Recording those bytes
// and inferring the shapes closes the loop.
//
// The inference is deliberately conservative in the same way the .api draft is: anything the
// observations cannot settle becomes an OPEN QUESTION, never a silent choice. A proto guessed
// wrong is worse than a proto with a question in it, because code generation will happily
// produce services around the wrong contract.
type Model struct {
	// Package is the proto package.
	Package string
	// GoPackage is the option go_package value.
	GoPackage string
	// Messages are the inferred request/response types.
	Messages []Message
	// Services are the inferred services.
	Services []Service
	// Open lists what could not be settled from the observations.
	Open []Question
}

// Message is one proto message.
type Message struct {
	Name   string
	Fields []PField
}

// PField is one proto field.
type PField struct {
	Name   string
	Type   string
	Number int
	// Repeated is set when every observation carried a list.
	Repeated bool
	// Optional is set when some observations omitted the field entirely.
	Optional bool
	// Evidence is how many samples carried it, for the review note.
	Evidence string
	// Basis says why the type was chosen: "constraint", "prior", or empty when the JSON type
	// was unambiguous. A name prior is a guess dressed as a type, and the draft must show which
	// fields rest on one.
	Basis string
	// Note is the human-readable reason, emitted as a comment.
	Note string
}

// Service is one proto service.
type Service struct {
	Name  string
	RPCs  []RPC
	Notes []string
}

// RPC is one method.
type RPC struct {
	Name     string
	Request  string
	Response string
	// Stream says the method was OBSERVED to be server-streaming (2+ messages in one response).
	Stream bool
	// StreamEvidence records how that was decided. "probe: N messages" means it was measured on
	// the wire; empty means no probe ran and the question stays open.
	StreamEvidence string
}

// Question is one thing a human must decide before the proto is usable.
type Question struct {
	Kind    string
	Subject string
	Detail  string
}

// FromSamples builds a proto model from observed gRPC exchanges.
//
// serviceByMethod maps a wire method ("oteldemo.CartService/GetCart") to the service name the
// topology declares, so the draft groups methods the way the fleet does rather than by
// guessing from the message names.
func FromSamples(in Input) *Model {
	m := &Model{Package: in.Package, GoPackage: in.GoPackage}

	// Messages come straight from the inferred structs; only the type spelling changes,
	// because proto has its own names for the same JSON shapes.
	for _, s := range in.Structs {
		msg := Message{Name: legalIdent(s.Name)}
		for i, f := range s.Fields {
			msg.Fields = append(msg.Fields, pField(f, i+1))
		}
		m.Messages = append(m.Messages, msg)
	}

	// One service per observed wire prefix. Routes carry Method/Path for HTTP; for gRPC the
	// sample Name is "Service/Method" and Path holds the transport marker.
	type rpcKey struct{ svc, method string }
	bySvc := map[string][]RPC{}
	seen := map[rpcKey]bool{}
	// Index the emitted message names by their suffix, so an rpc can reference the message that
	// actually exists rather than a name rebuilt from parts. The inference derives names from
	// the friendly route spelling ("OteldemoCartServiceEmptyCartReq"), and a proto that
	// references a message it never declares is rejected outright — so match, do not construct.
	bySuffix := map[string]string{}
	for _, msg := range m.Messages {
		bySuffix[strings.ToLower(msg.Name)] = msg.Name
	}
	pick := func(want string) string {
		if v, ok := bySuffix[strings.ToLower(want)]; ok {
			return v
		}
		// Tolerate the "Oteldemo" package prefix the inference attaches to gRPC route names.
		for lower, real := range bySuffix {
			if strings.HasSuffix(lower, strings.ToLower(want)) {
				return real
			}
		}
		return want
	}

	for _, r := range in.Routes {
		// Prefer the wire name: it carries the Service/Method split that the friendly Name
		// destroys. Fall back to Name for HTTP-shaped routes, which produce no service.
		src := r.Wire
		if src == "" {
			src = r.Name
		}
		svc, method := splitMethod(src)
		if svc == "" {
			continue
		}
		if seen[rpcKey{svc, method}] {
			continue
		}
		seen[rpcKey{svc, method}] = true
		rpc := RPC{
			Name:     method,
			Request:  pick(svc + method + "Req"),
			Response: pick(svc + method + "Resp"),
		}
		// A wire verdict beats speculation. "streaming" is PROVEN (2+ messages arrived);
		// "unary" is consistent-with, not proof — a one-message stream looks identical — so the
		// evidence string carries that distinction into the file.
		if v, ok := in.Streams[src]; ok && v.Kind != "" {
			switch v.Kind {
			case "streaming":
				rpc.Stream = true
				rpc.StreamEvidence = fmt.Sprintf("probe: %d messages in one response", v.Messages)
			case "unary":
				rpc.StreamEvidence = "probe: one message (a 1-message stream would look the same)"
			}
		}
		bySvc[svc] = append(bySvc[svc], rpc)
	}
	names := make([]string, 0, len(bySvc))
	for k := range bySvc {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, n := range names {
		rpcs := bySvc[n]
		sort.Slice(rpcs, func(i, j int) bool { return rpcs[i].Name < rpcs[j].Name })
		m.Services = append(m.Services, Service{Name: n, RPCs: rpcs})
	}

	m.Open = openQuestions(m, len(in.Routes))

	// Every rpc must reference a message this file declares. A method observed with only one
	// side (a request with no recorded response, say) would otherwise reference a name that
	// does not exist, and protoc rejects the whole file. Emitting an empty placeholder makes
	// the gap VISIBLE in the draft instead of making the draft unparseable — and the review
	// question below says so.
	declared := map[string]bool{}
	for _, msg := range m.Messages {
		declared[msg.Name] = true
	}
	var missing []string
	add := func(name string) {
		if name == "" || declared[name] {
			return
		}
		declared[name] = true
		missing = append(missing, name)
		m.Messages = append(m.Messages, Message{Name: name})
	}
	for _, svc := range m.Services {
		for _, r := range svc.RPCs {
			add(r.Request)
			add(r.Response)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		m.Open = append(m.Open, Question{
			Kind:    "empty-message",
			Subject: strings.Join(missing, ", "),
			Detail: "referenced by an rpc but never observed, so emitted empty. Either the traffic " +
				"did not exercise that direction or the fields were dropped before recording. " +
				"Fill these from the original source before generating.",
		})
	}

	return m
}

// legalIdent turns an arbitrary name into a legal proto identifier.
//
// The inference produces names from human-friendly route spellings, which can contain dots and
// slashes. A proto file with an illegal identifier is not "almost right" — protoc rejects the
// whole file, so the draft would be unusable for the one thing it exists for.
func legalIdent(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		case r == '.' || r == '/' || r == '-' || r == ' ':
			// Drop separators rather than turning them into underscores: "Oteldemo.Cart" then
			// reads "OteldemoCart", which is still recognisable.
		default:
			// anything else is dropped
		}
	}
	out := b.String()
	if out == "" {
		return "Unnamed"
	}
	if out[0] >= '0' && out[0] <= '9' {
		out = "M" + out
	}
	return out
}

// splitMethod turns "oteldemo.CartService/GetCart" into ("CartService", "GetCart").
func splitMethod(name string) (string, string) {
	slash := strings.LastIndex(name, "/")
	if slash < 0 {
		return "", ""
	}
	svc := name[:slash]
	if dot := strings.LastIndex(svc, "."); dot >= 0 {
		svc = svc[dot+1:]
	}
	return svc, name[slash+1:]
}

// protoType maps an inferred Go/JSON type onto a proto scalar, or "" when the observation
// cannot decide.
func protoType(t string) (string, bool) {
	switch t {
	case "string":
		return "string", true
	case "bool":
		return "bool", true
	case "int64", "int", "int32", "uint32", "uint64":
		return "int64", true
	case "float64", "float32":
		return "double", true
	case "bytes":
		return "bytes", true
	}
	return "", false
}

// numericLiterals reports whether every value is an INTEGER literal, quoted or not.
//
// Requiring ALL values narrows this to a numeric field: one occurrence of "hello" disqualifies
// it, so a real string field is not converted.
//
// Quoted and bare are both accepted because one field can arrive both ways in the same system:
// a Go service emits protobuf-JSON, which quotes 64-bit integers to avoid precision loss, while
// another implementation emits them bare. Measured on this chain, Money.units arrives as both
// "101" and 101. Requiring quotes would have missed half the evidence.
func numericLiterals(raw []string) bool {
	if len(raw) == 0 {
		return false
	}
	for _, r := range raw {
		s := r
		if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
			s = s[1 : len(s)-1]
		}
		if s == "" {
			return false
		}
		if _, ok := new(big.Int).SetString(s, 10); !ok {
			return false
		}
	}
	return true
}

func pField(f InField, num int) PField {
	typ, ok := protoType(f.Type)
	repeated := strings.HasPrefix(f.Type, "[]")
	base := strings.TrimPrefix(f.Type, "[]")
	if repeated {
		if t2, ok2 := protoType(base); ok2 {
			typ, ok = t2, true
		}
	}
	decided := ""
	note := ""
	// The width rules BELOW handle a plain numeric field. This branch exists for the case the
	// JSON folding got the KIND wrong: protobuf-JSON spells int64 as a quoted string, so a money
	// field arrives typed `string` (or `interface{}` when implementations disagree about
	// quoting). Without this, the map/string fallback claims the field before any width rule can
	// run and the draft declares Money.units as a string.
	//
	// Only `string` and the not-ok fallback are intercepted. A field already typed int64/int32/
	// double goes through the normal rules, so `quantity` keeps its int32 name prior instead of
	// becoming int64 just for being integral.
	if !ok || typ == "string" {
		if numericLiterals(f.Raw) {
			typ = "int64"
			ok = true
			decided = "constraint"
			note = "integer literals only (quoted or bare): a 64-bit int that JSON spelled as text"
		}
	}

	if !ok {
		// A nested struct or a type the observations disagreed on. Report it as a message
		// reference: the inferred nested struct is emitted separately, so the name resolves.
		typ = base
		typ = strings.TrimPrefix(typ, "interface{}")
		if typ == "" || typ == "{}" {
			typ = "map<string, string>"
		} else if !strings.HasPrefix(typ, "map<") {
			typ = legalIdent(typ)
		}
	} else if typ == "string" && numericLiterals(f.Raw) {
		// protobuf-JSON quotes 64-bit integers ("units":"101") while emitting 32-bit ones
		// bare ("nanos":960000000), because a JSON number loses precision above 2^53. A field
		// whose every observed value is a quoted integer literal is therefore a 64-bit integer
		// that the JSON folding called a string.
		//
		// This is only asserted when EVERY value is a quoted integer, so a genuine string field
		// that happened to hold "123" once is not converted. protobuf also quotes int64 in
		// canonical form, so the shape is narrow and recognisable.
		typ = "int64"
		decided = "constraint"
		note = "quoted integer literals: protobuf-JSON spells 64-bit ints as strings"
	} else if typ == "int64" || typ == "double" {
		// The inference reports every number as int64 because JSON does not distinguish
		// widths. Narrow it with the observed values, and keep the reason so the review sheet
		// can say WHY a type was chosen rather than just what it is.
		name := f.JSONName
		if name == "" {
			name = f.Name
		}
		if d, ok := bigquery.Decide(name, f.Raw); ok && d.Type != "" {
			typ = d.Type
			decided = d.Basis
			note = d.Note
		}
	}
	name := snakeCase(f.JSONName)
	if name == "" {
		name = snakeCase(f.Name)
	}
	ev := ""
	if f.Total > 0 {
		ev = fmt.Sprintf("%d/%d samples", f.Had, f.Total)
	}
	return PField{
		Name:     name,
		Type:     typ,
		Number:   num,
		Repeated: repeated,
		Optional: f.Optional || f.Had < f.Total,
		Evidence: ev,
		Basis:    decided,
		Note:     note,
	}
}

// snakeCase converts a JSON/Go name to proto field style.
func snakeCase(s string) string {
	var b strings.Builder
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r + 32)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// openQuestions lists what the observations cannot settle and a human must decide.
//
// Each entry is something a generator would otherwise GUESS, and a wrong guess here becomes a
// contract that every downstream service compiles against.
func openQuestions(m *Model, routeCount int) []Question {
	var out []Question

	// A field seen only as a number could be int32, int64, uint32 or double. Proto encodes
	// them all as varint/fixed64 and JSON shows the same text for several of them, so the
	// observations genuinely cannot decide — and the answer changes the wire format.
	for _, msg := range m.Messages {
		for _, f := range msg.Fields {
			// Only a field whose width is genuinely still open becomes a question. A type
			// settled by range is a derivation, and a type chosen by a name prior is already
			// labelled inline — asking a human about those would bury the real questions.
			if (f.Type == "int64" || f.Type == "double") && f.Basis != "constraint" && f.Basis != "prior" {
				out = append(out, Question{
					Kind:    "numeric-width",
					Subject: msg.Name + "." + f.Name,
					Detail: fmt.Sprintf("observed as a number (%s); the values fit several proto widths and no name "+
						"rule settles it. Confirm against the original source or a hexdump of the frame.", f.Evidence),
				})
			}
		}
	}

	// Streaming is indistinguishable from a single request/response pair IN ONE SAMPLE, so an
	// rpc stays a question only when no probe ran. A probe answers it: a server that sends two or
	// more messages for one request is streaming, and asking about it afterwards is noise.
	for _, s := range m.Services {
		for _, r := range s.RPCs {
			if r.StreamEvidence != "" {
				continue
			}
			out = append(out, Question{
				Kind:    "streaming",
				Subject: s.Name + "." + r.Name,
				Detail: "recorded as one request/response pair and NOT probed on the wire; server-streaming " +
					"and unary look identical in one exchange. Run the stream probe or confirm before generating.",
			})
		}
	}

	// A message that appears as both a request and a response may be one type or two.
	req := map[string]bool{}
	resp := map[string]bool{}
	for _, s := range m.Services {
		for _, r := range s.RPCs {
			req[r.Request] = true
			resp[r.Response] = true
		}
	}
	for name := range req {
		if resp[name] {
			out = append(out, Question{
				Kind:    "shared-message",
				Subject: name,
				Detail:  "used as both a request and a response type; confirm they are really the same message.",
			})
		}
	}

	// Samples that produced no service at all usually mean the method name was not on the wire.
	if len(m.Services) == 0 && routeCount > 0 {
		out = append(out, Question{
			Kind:    "no-service",
			Subject: "topology",
			Detail:  "samples carried no Service/Method name; the recorder must capture the wire method for a proto draft to group RPCs.",
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Subject < out[j].Subject
	})
	return out
}

// Emit renders the proto text.
//
// The output is meant to be read and edited by a human before anything is generated from it:
// open questions are emitted as comments next to the construct they question, so the review
// happens where the decision is made rather than in a separate report nobody opens.
func (m *Model) Emit() string {
	var b strings.Builder

	b.WriteString("// Code generated from recorded traffic by za-infer. DO NOT TRUST WITHOUT REVIEW.\n")
	b.WriteString("//\n")
	b.WriteString("// Every field here was observed on the wire; every comment was NOT. A generated proto is a\n")
	b.WriteString("// hypothesis about the contract, and code generated from a wrong hypothesis compiles fine.\n")
	b.WriteString("// Review the OPEN items before generating a project from this file.\n")
	b.WriteString("syntax = \"proto3\";\n\n")
	fmt.Fprintf(&b, "package %s;\n", m.Package)
	fmt.Fprintf(&b, "option go_package = %q;\n\n", m.GoPackage)

	qBySubject := map[string][]Question{}
	for _, q := range m.Open {
		qBySubject[q.Subject] = append(qBySubject[q.Subject], q)
	}

	for _, msg := range m.Messages {
		fmt.Fprintf(&b, "message %s {\n", msg.Name)
		for _, f := range msg.Fields {
			for _, q := range qBySubject[msg.Name+"."+f.Name] {
				fmt.Fprintf(&b, "  // OPEN (%s): %s\n", q.Kind, wrap(q.Detail, 92, "  //   "))
			}
			label := ""
			// A map field carries no label: protoc rejects "repeated map<...>" and
			// "optional map<...>" outright. Writing the draft by hand is where this gets
			// noticed; letting protoc check the emitted file is where it gets caught.
			isMap := strings.HasPrefix(f.Type, "map<")
			if !isMap && f.Repeated {
				label = "repeated "
			}
			if !isMap && f.Optional && !f.Repeated {
				label = "optional "
			}
			ev := ""
			if f.Evidence != "" {
				ev = fmt.Sprintf("  // %s", f.Evidence)
			}
			// Say WHY the width was chosen. A name prior is a guess, and a migration should be
			// able to grep for the fields it rests on rather than trust the whole file equally.
			if f.Basis == "prior" || f.Basis == "constraint" {
				ev = fmt.Sprintf("  // %s [%s: %s]", f.Evidence, f.Basis, f.Note)
			}
			fmt.Fprintf(&b, "  %s%s %s = %d;%s\n", label, f.Type, f.Name, f.Number, ev)
		}
		b.WriteString("}\n\n")
	}

	for _, svc := range m.Services {
		fmt.Fprintf(&b, "service %s {\n", svc.Name)
		for _, r := range svc.RPCs {
			for _, q := range qBySubject[svc.Name+"."+r.Name] {
				fmt.Fprintf(&b, "  // OPEN (%s): %s\n", q.Kind, wrap(q.Detail, 92, "  //   "))
			}
			if r.StreamEvidence != "" {
				fmt.Fprintf(&b, "  // measured: %s\n", r.StreamEvidence)
			}
			stream := ""
			if r.Stream {
				stream = "stream "
			}
			fmt.Fprintf(&b, "  rpc %s(%s) returns (%s%s);\n", r.Name, r.Request, stream, r.Response)
		}
		b.WriteString("}\n\n")
	}

	other := m.Open[:0:0]
	for _, q := range m.Open {
		if q.Kind == "shared-message" || q.Kind == "no-service" {
			other = append(other, q)
		}
	}
	if len(other) > 0 {
		b.WriteString("// OPEN QUESTIONS that are not attached to one field:\n")
		for _, q := range other {
			// Skip the per-rpc streaming notes: they were already emitted inline.
			if q.Kind == "streaming" {
				continue
			}
			fmt.Fprintf(&b, "//   [%s] %s: %s\n", q.Kind, q.Subject, wrap(q.Detail, 92, "//     "))
		}
	}
	return b.String()
}

// wrap re-flows text at width, prefixing continuation lines.
func wrap(s string, width int, indent string) string {
	words := strings.Fields(s)
	var b strings.Builder
	line := 0
	for i, w := range words {
		if i > 0 && line+len(w)+1 > width {
			b.WriteString("\n")
			b.WriteString(indent)
			line = 0
		} else if i > 0 {
			b.WriteString(" ")
			line++
		}
		b.WriteString(w)
		line += len(w)
	}
	return b.String()
}

// Summary is a one-screen review aid: counts, then every open question.
func (m *Model) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "proto draft: %d message(s), %d service(s), %d rpc(s), %d open question(s)\n",
		len(m.Messages), len(m.Services), m.rpcCount(), len(m.Open))
	if len(m.Open) == 0 {
		b.WriteString("no open questions — still review the draft: absence of conflict is not proof of correctness\n")
		return b.String()
	}
	byKind := map[string]int{}
	for _, q := range m.Open {
		byKind[q.Kind]++
	}
	kinds := make([]string, 0, len(byKind))
	for k := range byKind {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		fmt.Fprintf(&b, "  %-16s %d\n", k, byKind[k])
	}
	return b.String()
}

func (m *Model) rpcCount() int {
	n := 0
	for _, s := range m.Services {
		n += len(s.RPCs)
	}
	return n
}
