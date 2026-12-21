package infer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestSnakeConvertsCamelCaseToProtoSpelling(t *testing.T) {
	tests := map[string]string{
		"orderId":      "order_id",
		"shippingCost": "shipping_cost",
		"simple":       "simple",
		"URLName":      "u_r_l_name",
		"":             "",
	}
	for in, want := range tests {
		if got := snake(in); got != want {
			t.Errorf("snake(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUnquoteNumericStringsOnlyUnquotesIntegers(t *testing.T) {
	in := strings.Join([]string{
		`units: "101"`,
		`name: "4432-8015-6152-0454"`,
		`zero: "0"`,
		`neg: "-5"`,
		`plus: "+7"`,
		`empty: ""`,
		`notline`,
		`nested:`,
		`  count: "12"`,
		`already: 5`,
	}, "\n")
	want := strings.Join([]string{
		`units: 101`,
		`name: "4432-8015-6152-0454"`,
		`zero: 0`,
		`neg: -5`,
		`plus: +7`,
		`empty: ""`,
		`notline`,
		`nested:`,
		`  count: 12`,
		`already: 5`,
	}, "\n") + "\n"
	if got := unquoteNumericStrings(in); got != want {
		t.Fatalf("unquoteNumericStrings:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestJSONToTextFlatObject(t *testing.T) {
	out, err := jsonToText([]byte(`{"userId":"u1","quantity":2,"ok":true}`))
	if err != nil {
		t.Fatalf("jsonToText: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	sort.Strings(lines)
	want := []string{`ok: true`, `quantity: 2`, `user_id: "u1"`}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("jsonToText lines = %v, want %v", lines, want)
	}
}

func TestJSONToTextRejectsUnsupportedValues(t *testing.T) {
	for _, raw := range []string{
		`{`,
		`[]`,
		`"text"`,
		`{"a":null}`,
		`{"a":[1]}`,
	} {
		if _, err := jsonToText([]byte(raw)); err == nil {
			t.Fatalf("jsonToText(%s) succeeded, want error", raw)
		}
	}
}

func TestRouteAndNameHelpers(t *testing.T) {
	if got := routeName("POST", "/get-quote"); got != "GetQuote" {
		t.Fatalf("routeName = %q", got)
	}
	if got := routeName("get", "/"); got != "Root" {
		t.Fatalf("routeName root = %q", got)
	}
	if got := routeName("post", "/api/v1/user-profile"); got != "ApiV1UserProfile" {
		t.Fatalf("routeName nested = %q", got)
	}

	if got := pathPrefix("/api/v1/orders"); got != "/api" {
		t.Fatalf("pathPrefix = %q", got)
	}
	if got := pathPrefix("/orders"); got != "" {
		t.Fatalf("pathPrefix single = %q", got)
	}
	if got := pathPrefix("/"); got != "" {
		t.Fatalf("pathPrefix root = %q", got)
	}
	if got := groupName(""); got != "root" {
		t.Fatalf("groupName empty = %q", got)
	}
	if got := groupName("/api"); got != "api" {
		t.Fatalf("groupName = %q", got)
	}
	if got := lowerFirst(""); got != "" {
		t.Fatalf("lowerFirst empty = %q", got)
	}
	if got := lowerFirst("OrderId"); got != "orderId" {
		t.Fatalf("lowerFirst = %q", got)
	}
	if plural(1) != "" || plural(0) != "s" || plural(2) != "s" {
		t.Fatal("plural is wrong")
	}
}

func TestWriteReviewSheet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review.json")
	groups := []Group{{
		Kind:     KindSpellingConflict,
		Evidence: []string{"camelCase<>snake_case"},
		Question: "which?",
	}}
	if err := writeReviewSheet(path, groups); err != nil {
		t.Fatalf("writeReviewSheet: %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) == 0 || b[len(b)-1] != '\n' {
		t.Fatalf("review sheet is not newline-terminated: %q", b)
	}
	var review Review
	if err := json.Unmarshal(b, &review); err != nil {
		t.Fatalf("review JSON: %v", err)
	}
	if len(review.Answers) != 1 {
		t.Fatalf("answers = %+v", review.Answers)
	}
	a := review.Answers[0]
	if a.Kind != KindSpellingConflict || !reflect.DeepEqual(a.Evidence, []string{"camelCase<>snake_case"}) || a.Chosen != "" {
		t.Fatalf("answer = %+v", a)
	}
}

func TestLoadSamplesReadsCasesBaselineAndJournal(t *testing.T) {
	root := t.TempDir()
	mustMkdirAll(t, filepath.Join(root, "testdata"))
	mustMkdirAll(t, filepath.Join(root, "journal"))
	mustWriteFile(t, filepath.Join(root, "testdata", "cases.json"),
		`[{"id":"c1","place_order":{"userId":"u1"}}]`)
	mustWriteFile(t, filepath.Join(root, "testdata", "baseline-split.json"),
		`[{"case_id":"c1","signals":[`+
			`{"surface":"response","key":"grpc.PlaceOrder","value":"{\"ok\":true}"},`+
			`{"surface":"response","key":"grpc.Bad","value":"not json"},`+
			`{"surface":"kafka","key":"topic:orders","value":"{}"}]}]`)
	mustWriteFile(t, filepath.Join(root, "journal", "journal.jsonl"),
		`{"service":"quote","method":"POST","path":"/getquote","body":{"numberOfItems":2},"reply":{"price":8.99}}`+"\n")

	samples, notes := loadSamples(root)
	if len(samples) != 3 {
		t.Fatalf("samples = %d, want 3: %+v", len(samples), samples)
	}
	if len(notes) != 3 {
		t.Fatalf("notes = %v, want 3 entries", notes)
	}
	if !strings.Contains(strings.Join(notes, " "), "1 outbound edge(s) across 1 distinct route(s)") {
		t.Fatalf("journal note missing: %v", notes)
	}

	if samples[0].Name != "PlaceOrder" || samples[0].Method != "post" || samples[0].Path != "/checkout" {
		t.Fatalf("case sample = %+v", samples[0])
	}
	if string(samples[0].Request) != `{"userId":"u1"}` {
		t.Fatalf("case request = %s", samples[0].Request)
	}
	if samples[1].Name != "PlaceOrder" || string(samples[1].Response) != `{"ok":true}` {
		t.Fatalf("baseline sample = %+v", samples[1])
	}
	if samples[2].Name != "Getquote" || samples[2].Path != "/getquote" || samples[2].Wire != "/getquote" {
		t.Fatalf("journal sample = %+v", samples[2])
	}
	if samples[2].Method != "post" || string(samples[2].Request) != `{"numberOfItems":2}` || string(samples[2].Response) != `{"price":8.99}` {
		t.Fatalf("journal sample payload = %+v", samples[2])
	}
}

func TestLoadSamplesOnEmptyRoot(t *testing.T) {
	samples, notes := loadSamples(t.TempDir())
	if len(samples) != 0 || len(notes) != 0 {
		t.Fatalf("empty root samples=%v notes=%v", samples, notes)
	}
}

func TestCollectStreamVerdictsWithoutTopology(t *testing.T) {
	out, notes := collectStreamVerdicts(context.Background(), t.TempDir(), nil)
	if len(out) != 0 || len(notes) != 1 || !strings.Contains(notes[0], "no topology.json") {
		t.Fatalf("out=%v notes=%v", out, notes)
	}
}

func TestServiceForMethodMatchesDeclaredService(t *testing.T) {
	tp := &topology{Services: map[string]struct {
		Container  string `json:"container"`
		Port       string `json:"port"`
		Addr       string `json:"addr"`
		Proto      string `json:"proto"`
		ImportPath string `json:"import_path"`
	}{
		"cart":    {Container: "cart-1", Port: "5050/tcp", Proto: "pb", ImportPath: "demo.proto"},
		"noProto": {Container: "x", Port: "1"},
	}}
	got := serviceForMethod(tp, "oteldemo.CartService/GetCart")
	if got == nil || got.Container != "cart-1" || got.Proto != "pb" || got.ImportPath != "demo.proto" {
		t.Fatalf("serviceForMethod = %+v", got)
	}
	if got := serviceForMethod(tp, "oteldemo.Unrelated/Get"); got != nil {
		t.Fatalf("unknown method matched: %+v", got)
	}
	if got := serviceForMethod(tp, "noProto/Method"); got != nil {
		t.Fatalf("service without proto matched: %+v", got)
	}
}

func TestResolveAddrUsesLiteralAddress(t *testing.T) {
	addr, err := resolveAddr(context.Background(), &svcRef{Addr: "127.0.0.1:7777"})
	if err != nil || addr != "127.0.0.1:7777" {
		t.Fatalf("resolveAddr = %q, %v", addr, err)
	}
	if _, err := resolveAddr(context.Background(), &svcRef{}); err == nil {
		t.Fatal("resolveAddr without addr/container succeeded, want error")
	}
}

func TestEncodeWireRequiresProtoAndBody(t *testing.T) {
	if _, err := encodeWire(context.Background(), "/tmp", "", "", "svc/M", json.RawMessage(`{}`), nil); err == nil {
		t.Fatal("missing proto succeeded, want error")
	}
	if _, err := encodeWire(context.Background(), "/tmp", "pb", "demo.proto", "svc/M", nil, nil); err == nil {
		t.Fatal("missing body succeeded, want error")
	}
}

func TestMethodRequestTypesMissingOrInvalid(t *testing.T) {
	if got := methodRequestTypes(filepath.Join(t.TempDir(), "missing.desc"), ""); len(got) != 0 {
		t.Fatalf("missing descriptor = %v, want empty", got)
	}
	bad := filepath.Join(t.TempDir(), "bad.desc")
	mustWriteFile(t, bad, "not a descriptor")
	if got := methodRequestTypes(bad, ""); len(got) != 0 {
		t.Fatalf("invalid descriptor = %v, want empty", got)
	}
}

func TestLoadTopologyInvalid(t *testing.T) {
	root := t.TempDir()
	mustMkdirAll(t, filepath.Join(root, "testdata"))
	mustWriteFile(t, filepath.Join(root, "testdata", "topology.json"), "{")
	if got := loadTopology(root); got != nil {
		t.Fatalf("invalid topology = %+v, want nil", got)
	}
}

func mustMkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWriteFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
