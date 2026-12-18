package infer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/sscodeai/zero-anything/internal/h2probe"
	"github.com/sscodeai/zero-anything/internal/protodraft"
)

// topology mirrors the fields of testdata/topology.json that the probe needs.
//
// It is read here rather than imported from the gate so the inference CLI keeps working against a
// plain directory without pulling the whole gate in.
type topology struct {
	Services map[string]struct {
		Container  string `json:"container"`
		Port       string `json:"port"`
		Addr       string `json:"addr"`
		Proto      string `json:"proto"`
		ImportPath string `json:"import_path"`
	} `json:"services"`
	EntryPoints []struct {
		Name    string `json:"name"`
		Service string `json:"service"`
		Method  string `json:"method"`
	} `json:"entry_points"`
}

// collectStreamVerdicts probes every observed gRPC method for streaming.
//
// Why probe at all: one captured request/response pair cannot tell unary from server-streaming.
// The number of messages in one response can, and the demo chain turns out to have no streaming
// methods at all — so the draft's five "streaming" questions were not uncertainty, they were a
// measurement nobody had taken.
//
// Failure is not fatal. A method that cannot be probed keeps its open question, which is the
// right degradation: the draft must not claim knowledge it does not have.
func collectStreamVerdicts(ctx context.Context, root string, samples []Sample) (map[string]protodraft.StreamVerdict, []string) {
	out := map[string]protodraft.StreamVerdict{}
	var notes []string

	tp := loadTopology(root)
	if tp == nil {
		return out, []string{"no topology.json; streaming verdicts were not probed"}
	}

	// One probe request body per method comes from the recorded sample, which already carries a
	// request that the server accepted once.
	sampleByMethod := map[string]Sample{}
	for _, s := range samples {
		if s.Wire == "" || strings.HasPrefix(s.Wire, "/") {
			continue // HTTP-shaped route, not gRPC
		}
		if _, ok := sampleByMethod[s.Wire]; !ok {
			sampleByMethod[s.Wire] = s
		}
	}

	probed, failed := 0, 0
	// Request types come from a descriptor when the caller built one; the demo's lives in
	// testdata/ because the numeric audit needs it anyway.
	reqTypes := methodRequestTypes(filepath.Join(root, "testdata", "demo.desc"), "")
	for method, s := range sampleByMethod {
		svc := serviceForMethod(tp, method)
		if svc == nil {
			failed++
			continue
		}
		addr, err := resolveAddr(ctx, svc)
		if err != nil {
			if os.Getenv("ZA_PROBE_DEBUG") != "" {
				fmt.Fprintf(os.Stderr, "probe skip %s: addr: %v\n", method, err)
			}
			failed++
			continue
		}
		raw, err := encodeWire(ctx, root, svc.Proto, svc.ImportPath, method, s.Request, reqTypes)
		if err != nil {
			if os.Getenv("ZA_PROBE_DEBUG") != "" {
				fmt.Fprintf(os.Stderr, "probe skip %s: encode: %v\n", method, err)
			}
			failed++
			continue
		}
		v, err := h2probe.Probe(ctx, addr, method, raw, 8*time.Second, nil)
		if err != nil {
			if os.Getenv("ZA_PROBE_DEBUG") != "" {
				fmt.Fprintf(os.Stderr, "probe skip %s: %v\n", method, err)
			}
			failed++
			continue
		}
		out[method] = protodraft.StreamVerdict{Kind: v.Kind, Messages: v.Messages, Detail: v.Detail}
		probed++
	}

	if probed > 0 || failed > 0 {
		notes = append(notes, fmt.Sprintf("streaming probe: %d method(s) measured, %d left open", probed, failed))
	}
	return out, notes
}

func loadTopology(root string) *topology {
	b, err := os.ReadFile(filepath.Join(root, "testdata", "topology.json"))
	if err != nil {
		return nil
	}
	var t topology
	if err := json.Unmarshal(b, &t); err != nil {
		return nil
	}
	return &t
}

type svcRef struct {
	Container  string
	Port       string
	Addr       string
	Proto      string
	ImportPath string
}

func serviceForMethod(tp *topology, method string) *svcRef {
	// "oteldemo.CartService/GetCart" -> entry point name is not the method, so match by prefix:
	// the service part before "/" ends with the logical name.
	svcPart := method
	if i := strings.Index(svcPart, "/"); i >= 0 {
		svcPart = svcPart[:i]
	}
	short := svcPart
	if i := strings.LastIndex(short, "."); i >= 0 {
		short = short[i+1:]
	}
	for name, s := range tp.Services {
		if !strings.EqualFold(name, short) && !strings.Contains(strings.ToLower(short), strings.ToLower(name)) {
			continue
		}
		if s.Proto == "" {
			continue
		}
		return &svcRef{Container: s.Container, Port: s.Port, Addr: s.Addr, Proto: s.Proto, ImportPath: s.ImportPath}
	}
	return nil
}

func resolveAddr(ctx context.Context, s *svcRef) (string, error) {
	if s.Addr != "" {
		return s.Addr, nil
	}
	if s.Container == "" || s.Port == "" {
		return "", fmt.Errorf("service has neither addr nor container/port")
	}
	out, err := exec.CommandContext(ctx, "docker", "port", s.Container, s.Port).Output()
	if err != nil {
		return "", fmt.Errorf("docker port %s %s: %w", s.Container, s.Port, err)
	}
	first := strings.Split(strings.TrimSpace(string(out)), "\n")[0]
	if i := strings.LastIndex(first, ":"); i >= 0 {
		return "127.0.0.1" + first[i:], nil
	}
	return "", fmt.Errorf("unparseable docker port output %q", first)
}

// methodRequestTypes reads the request message name for every rpc from a compiled descriptor.
//
// Deriving it from the method name does NOT work: oteldemo.CurrencyService/Convert takes
// oteldemo.CurrencyConversionRequest, not ConvertRequest. A convention that holds for four of
// five methods is worse than no convention, because the fifth fails silently and the method just
// stays "unprobed" forever. The descriptor is authoritative and already exists for the generator.
func methodRequestTypes(descPath, protoPkg string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(descPath)
	if err != nil {
		return out
	}
	var fds descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(b, &fds); err != nil {
		return out
	}
	for _, f := range fds.GetFile() {
		pkg := f.GetPackage()
		if protoPkg != "" {
			pkg = protoPkg
		}
		prefix := ""
		if pkg != "" {
			prefix = pkg + "."
		}
		for _, svc := range f.GetService() {
			for _, m := range svc.GetMethod() {
				// Descriptor input types are fully qualified with a LEADING DOT
				// (".oteldemo.ChargeRequest"); `protoc --encode` wants it without.
				in := strings.TrimPrefix(m.GetInputType(), ".")
				out[prefix+svc.GetName()+"/"+m.GetName()] = in
			}
		}
	}
	return out
}

// encodeWire turns a recorded JSON request into protobuf bytes with `protoc --encode`.
//
// The message type comes from the descriptor when one is available. It is NOT derived from the
// method name: that convention fails for methods like Convert (whose request is
// CurrencyConversionRequest), and the failure mode is a silently unprobed method rather than an
// error.
func encodeWire(ctx context.Context, root, protoDir, protoFile, method string, body json.RawMessage, reqTypes map[string]string) ([]byte, error) {
	if protoDir == "" || protoFile == "" || len(body) == 0 {
		return nil, fmt.Errorf("missing proto or body")
	}
	if !filepath.IsAbs(protoDir) {
		protoDir = filepath.Join(root, protoDir)
	}

	cands := []string{}
	if t, ok := reqTypes[method]; ok && t != "" {
		cands = append(cands, t)
	}
	pkg := ""
	short := method
	if i := strings.Index(short, "/"); i >= 0 {
		short = short[:i]
	}
	if i := strings.LastIndex(short, "."); i >= 0 {
		pkg = short[:i+1]
	}
	methodName := method
	if i := strings.LastIndex(methodName, "/"); i >= 0 {
		methodName = methodName[i+1:]
	}
	cands = append(cands, pkg+methodName+"Request")

	// protobuf-JSON quotes 64-bit integers ("units": "101") while protobuf TEXT format wants them
	// bare. The recorded request keeps the JSON spelling, so a second rendering unquotes pure
	// digit strings. It is only tried after the first fails, so a genuine string field is never
	// silently converted.
	text, err := jsonToText(body)
	if err != nil {
		return nil, err
	}
	textLoose := unquoteNumericStrings(text)
	for _, cand := range cands {
		for _, attempt := range []string{text, textLoose} {
			cmd := exec.CommandContext(ctx, "protoc", "--proto_path="+protoDir, "--encode="+cand, protoFile)
			cmd.Stdin = strings.NewReader(attempt)
			var out, errb bytes.Buffer
			cmd.Stdout = &out
			cmd.Stderr = &errb
			if err := cmd.Run(); err == nil && out.Len() > 0 {
				return out.Bytes(), nil
			}
		}
	}
	return nil, fmt.Errorf("no request message type accepted for %s (tried %v)", method, cands)
}

// unquoteNumericStrings rewrites `field: "123"` as `field: 123`, line by line.
func unquoteNumericStrings(text string) string {
	var out strings.Builder
	for _, line := range strings.Split(text, "\n") {
		out.WriteString(unquoteNumericLine(line))
		out.WriteString("\n")
	}
	return out.String()
}

func unquoteNumericLine(line string) string {
	colon := strings.Index(line, ": ")
	if colon < 0 {
		return line
	}
	val := strings.TrimSpace(line[colon+2:])
	if len(val) < 2 || val[0] != '"' || val[len(val)-1] != '"' {
		return line
	}
	inner := val[1 : len(val)-1]
	if inner == "" {
		return line
	}
	// A leading '-' or '+' is allowed once; every other character must be a digit. Allowing '-'
	// ANYWHERE turned "4432-8015-6152-0454" (a card number) into a numeric literal and broke the
	// encode — the field is a string and must keep its quotes.
	body := inner
	if body[0] == '-' || body[0] == '+' {
		body = body[1:]
	}
	if body == "" {
		return line
	}
	for _, r := range body {
		if r < '0' || r > '9' {
			return line
		}
	}
	return line[:colon+2] + inner
}

// jsonToText renders a JSON object in protobuf text format, which is what `protoc --encode`
// reads. The shapes in this corpus are flat objects of scalars, strings and nested messages, so a
// recursive walk is enough; anything it cannot express makes the probe skip rather than guess.
func jsonToText(b []byte) (string, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return "", err
	}
	var sb strings.Builder
	if err := writeText(&sb, v, 0); err != nil {
		return "", err
	}
	return sb.String(), nil
}

func writeText(sb *strings.Builder, v any, depth int) error {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			sb.WriteString(strings.Repeat("  ", depth))
			sb.WriteString(snake(k))
			if m, ok := val.(map[string]any); ok {
				sb.WriteString(" {\n")
				if err := writeText(sb, m, depth+1); err != nil {
					return err
				}
				sb.WriteString(strings.Repeat("  ", depth) + "}\n")
				continue
			}
			sb.WriteString(": ")
			if err := writeScalar(sb, val); err != nil {
				return err
			}
			sb.WriteString("\n")
		}
		return nil
	}
	return fmt.Errorf("top-level value is not an object")
}

func writeScalar(sb *strings.Builder, v any) error {
	switch t := v.(type) {
	case string:
		sb.WriteString(`"` + strings.ReplaceAll(t, `"`, `\"`) + `"`)
	case json.Number:
		sb.WriteString(t.String())
	case bool:
		fmt.Fprintf(sb, "%t", t)
	case nil:
		return fmt.Errorf("null value")
	default:
		return fmt.Errorf("unsupported scalar %T", v)
	}
	return nil
}

// snake converts a camelCase JSON key to the snake_case protobuf field spelling.
func snake(s string) string {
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
