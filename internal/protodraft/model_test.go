package protodraft

import (
	"reflect"
	"strings"
	"testing"
)

func TestFromSamplesBuildsStableProtoDraft(t *testing.T) {
	in := Input{
		Package:   "migrated",
		GoPackage: "./pb",
		Structs: []InStruct{{
			Name: "PlaceOrderReq",
			Fields: []InField{
				{Name: "UserId", JSONName: "userId", Type: "string", Had: 2, Total: 2},
				{Name: "Note", JSONName: "note", Type: "interface{}", Optional: true, Had: 1, Total: 2},
			},
		}},
		Routes: []InRoute{
			{Name: "oteldemo.CartServiceGetCart", Request: "PlaceOrderReq", Response: "PlaceOrderReq", Wire: "oteldemo.CartService/GetCart"},
			{Name: "oteldemo.CartServiceEmptyCart", Wire: "oteldemo.CartService/EmptyCart"},
		},
		Streams: map[string]StreamVerdict{
			"oteldemo.CartService/GetCart":   {Kind: "streaming", Messages: 3},
			"oteldemo.CartService/EmptyCart": {Kind: "unary", Messages: 1},
		},
	}

	first := FromSamples(in)
	second := FromSamples(in)
	if got, want := first.Emit(), second.Emit(); got != want {
		t.Fatalf("Emit differs between equivalent inputs:\n%s\n---\n%s", got, want)
	}
	emitFirst := first.Emit()
	if first.Emit() != emitFirst {
		t.Fatal("Emit is not byte-stable across repeated calls")
	}

	if len(first.Messages) < 5 {
		t.Fatalf("messages = %d, want generated placeholders as well", len(first.Messages))
	}
	var userId, note *PField
	for i := range first.Messages[0].Fields {
		f := &first.Messages[0].Fields[i]
		switch f.Name {
		case "user_id":
			userId = f
		case "note":
			note = f
		}
	}
	if userId == nil || userId.Type != "string" || userId.Optional || userId.Evidence != "2/2 samples" {
		t.Fatalf("user_id field = %+v", userId)
	}
	if note == nil || note.Type != "map<string, string>" || !note.Optional {
		t.Fatalf("note field = %+v", note)
	}

	if len(first.Services) != 1 || first.Services[0].Name != "CartService" {
		t.Fatalf("services = %+v", first.Services)
	}
	rpcs := first.Services[0].RPCs
	if len(rpcs) != 2 || rpcs[0].Name != "EmptyCart" || rpcs[1].Name != "GetCart" {
		t.Fatalf("rpcs = %+v", rpcs)
	}
	if !rpcs[1].Stream || rpcs[1].StreamEvidence != "probe: 3 messages in one response" {
		t.Fatalf("GetCart rpc = %+v", rpcs[1])
	}
	if rpcs[0].Stream || !strings.Contains(rpcs[0].StreamEvidence, "one message") {
		t.Fatalf("EmptyCart rpc = %+v", rpcs[0])
	}

	var emptyQuestion *Question
	for i := range first.Open {
		if first.Open[i].Kind == "empty-message" {
			emptyQuestion = &first.Open[i]
		}
		if first.Open[i].Kind == "streaming" {
			t.Fatalf("streaming question remained despite probe verdict: %+v", first.Open[i])
		}
	}
	if emptyQuestion == nil || !strings.Contains(emptyQuestion.Subject, "CartServiceGetCartReq") {
		t.Fatalf("empty-message question missing: %+v", first.Open)
	}

	out := first.Emit()
	for _, want := range []string{
		`syntax = "proto3";`,
		`package migrated;`,
		`option go_package = "./pb";`,
		`message PlaceOrderReq {`,
		`string user_id = 1;  // 2/2 samples`,
		`map<string, string> note = 2;  // 1/2 samples`,
		`service CartService {`,
		`rpc GetCart(CartServiceGetCartReq) returns (stream CartServiceGetCartResp);`,
		`rpc EmptyCart(CartServiceEmptyCartReq) returns (CartServiceEmptyCartResp);`,
		`// measured: probe: 3 messages in one response`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("Emit missing %q:\n%s", want, out)
		}
	}
	// A map field must not get optional/repeated labels, which protoc rejects.
	if strings.Contains(out, "optional map<") || strings.Contains(out, "repeated map<") {
		t.Fatalf("map field got a forbidden label:\n%s", out)
	}
}

func TestFromSamplesSharedMessageAndNoServiceQuestions(t *testing.T) {
	noSvc := FromSamples(Input{Routes: []InRoute{{Name: "NoRoute"}}})
	var kinds []string
	for _, q := range noSvc.Open {
		kinds = append(kinds, q.Kind)
	}
	if !reflect.DeepEqual(kinds, []string{"no-service"}) {
		t.Fatalf("no-service questions = %v", kinds)
	}

	shared := &Model{
		Messages: []Message{{Name: "Echo"}},
		Services: []Service{{Name: "EchoService", RPCs: []RPC{{
			Name: "Echo", Request: "Echo", Response: "Echo",
		}}}},
	}
	qs := openQuestions(shared, 1)
	if len(qs) != 2 || qs[0].Kind != "shared-message" || qs[1].Kind != "streaming" {
		t.Fatalf("shared/service questions = %+v", qs)
	}
	if qs[0].Subject != "Echo" || qs[1].Subject != "EchoService.Echo" {
		t.Fatalf("question subjects = %+v", qs)
	}
}

func TestOpenQuestionsNumericWidthAndOrdering(t *testing.T) {
	m := &Model{
		Messages: []Message{{Name: "Cost", Fields: []PField{
			{Name: "units", Type: "int64", Number: 1, Basis: "", Evidence: "2/2 samples"},
			{Name: "nanos", Type: "int32", Number: 2, Basis: "prior"},
		}}},
		Services: []Service{{Name: "S", RPCs: []RPC{{Name: "Call", Request: "Cost", Response: "Cost", StreamEvidence: "probe: one message"}}}},
	}
	qs := openQuestions(m, 1)
	if len(qs) != 2 {
		t.Fatalf("questions = %+v, want numeric-width and shared-message", qs)
	}
	if qs[0].Kind != "numeric-width" || qs[0].Subject != "Cost.units" {
		t.Fatalf("numeric question = %+v", qs[0])
	}
	if qs[1].Kind != "shared-message" || qs[1].Subject != "Cost" {
		t.Fatalf("shared question = %+v", qs[1])
	}
	// A prior or pinned width is not opened for review.
	for _, q := range qs {
		if strings.Contains(q.Subject, "nanos") {
			t.Fatalf("settled field was opened: %+v", q)
		}
	}
}

func TestSplitMethod(t *testing.T) {
	tests := []struct {
		in, svc, method string
	}{
		{"oteldemo.CartService/GetCart", "CartService", "GetCart"},
		{"CartService/GetCart", "CartService", "GetCart"},
		{"svc/M", "svc", "M"},
		{"no-slash", "", ""},
		{"a/b/c", "a/b", "c"},
	}
	for _, tt := range tests {
		svc, method := splitMethod(tt.in)
		if svc != tt.svc || method != tt.method {
			t.Errorf("splitMethod(%q) = %q, %q; want %q, %q", tt.in, svc, method, tt.svc, tt.method)
		}
	}
}

func TestLegalIdent(t *testing.T) {
	tests := map[string]string{
		"Order":         "Order",
		"Oteldemo.Cart": "OteldemoCart",
		"a-b c/d":       "abcd",
		"":              "Unnamed",
		"12abc":         "M12abc",
		"weird!@#Name":  "weirdName",
		"na_me":         "na_me",
	}
	for in, want := range tests {
		if got := legalIdent(in); got != want {
			t.Errorf("legalIdent(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProtoTypeAndNumericLiterals(t *testing.T) {
	tests := map[string]string{
		"string":  "string",
		"bool":    "bool",
		"int":     "int64",
		"int32":   "int64",
		"int64":   "int64",
		"uint32":  "int64",
		"uint64":  "int64",
		"float32": "double",
		"float64": "double",
		"bytes":   "bytes",
	}
	for in, want := range tests {
		got, ok := protoType(in)
		if !ok || got != want {
			t.Errorf("protoType(%q) = %q, %v; want %q, true", in, got, ok, want)
		}
	}
	for _, in := range []string{"interface{}", "map<string, string>", "[]string", ""} {
		if got, ok := protoType(in); ok {
			t.Errorf("protoType(%q) = %q, true; want false", in, got)
		}
	}

	if numericLiterals(nil) {
		t.Fatal("nil raw values counted as numeric")
	}
	for _, raw := range [][]string{
		{"101", "349"},
		{`"101"`, `"349"`},
		{`"101"`, "349"},
		{"-5", "0"},
	} {
		if !numericLiterals(raw) {
			t.Errorf("numericLiterals(%v) = false, want true", raw)
		}
	}
	for _, raw := range [][]string{
		{""},
		{"1.5"},
		{"abc"},
		{`"101"`, "abc"},
		{`"101-x"`},
	} {
		if numericLiterals(raw) {
			t.Errorf("numericLiterals(%v) = true, want false", raw)
		}
	}
}

func TestPFieldTypingAndLabels(t *testing.T) {
	stringField := pField(InField{Name: "UserId", JSONName: "userId", Type: "string", Had: 1, Total: 1}, 1)
	if stringField.Name != "user_id" || stringField.Type != "string" || stringField.Repeated || stringField.Optional {
		t.Fatalf("string field = %+v", stringField)
	}

	repeated := pField(InField{Name: "Tags", JSONName: "tags", Type: "[]string", Had: 1, Total: 2}, 2)
	if repeated.Type != "string" || !repeated.Repeated || !repeated.Optional || repeated.Number != 2 {
		t.Fatalf("repeated field = %+v", repeated)
	}

	quotedInt := pField(InField{Name: "Units", JSONName: "units", Type: "string", Raw: []string{`"101"`, `"349"`}, Had: 2, Total: 2}, 3)
	if quotedInt.Type != "int64" || quotedInt.Basis == "" {
		t.Fatalf("quoted integer field = %+v", quotedInt)
	}

	untyped := pField(InField{Name: "Payload", JSONName: "payload", Type: "interface{}", Had: 1, Total: 1}, 4)
	if untyped.Type != "map<string, string>" || untyped.Basis != "" {
		t.Fatalf("untyped field = %+v", untyped)
	}

	mapped := pField(InField{Name: "Labels", JSONName: "labels", Type: "map<string, string>", Had: 1, Total: 1}, 5)
	if mapped.Type != "map<string, string>" || mapped.Repeated {
		t.Fatalf("map field = %+v", mapped)
	}
}

func TestSnakeCase(t *testing.T) {
	tests := map[string]string{
		"orderId":       "order_id",
		"UserId":        "user_id",
		"already_snake": "already_snake",
		"id":            "id",
		"":              "",
	}
	for in, want := range tests {
		if got := snakeCase(in); got != want {
			t.Errorf("snakeCase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEmitLabelsOpenCommentsAndSummary(t *testing.T) {
	m := &Model{
		Package:   "pkg",
		GoPackage: "./gen",
		Messages: []Message{{Name: "Msg", Fields: []PField{
			{Name: "id", Type: "string", Number: 1, Optional: true, Evidence: "1/2 samples"},
			{Name: "tags", Type: "string", Number: 2, Repeated: true, Evidence: "2/2 samples"},
			{Name: "meta", Type: "map<string, string>", Number: 3, Optional: true, Repeated: true, Evidence: "2/2 samples"},
			{Name: "units", Type: "int64", Number: 4, Basis: "prior", Evidence: "2/2 samples", Note: "name prior"},
		}}},
		Services: []Service{{Name: "Svc", RPCs: []RPC{
			{Name: "Call", Request: "Msg", Response: "Msg", StreamEvidence: "probe: one message"},
			{Name: "Open", Request: "Msg", Response: "Msg"},
		}}},
		Open: []Question{
			{Kind: "streaming", Subject: "Svc.Open", Detail: "no probe ran for this method so streaming is open"},
			{Kind: "shared-message", Subject: "Msg", Detail: "used on both sides"},
		},
	}
	out := m.Emit()
	for _, want := range []string{
		"optional string id = 1;  // 1/2 samples",
		"repeated string tags = 2;  // 2/2 samples",
		"map<string, string> meta = 3;  // 2/2 samples",
		"int64 units = 4;  // 2/2 samples [prior: name prior]",
		"// measured: probe: one message",
		"// OPEN (streaming): no probe ran for this method so streaming is open",
		"// OPEN QUESTIONS that are not attached to one field:",
		"//   [shared-message] Msg: used on both sides",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("Emit missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "optional map<") || strings.Contains(out, "repeated map<") {
		t.Fatalf("map field has forbidden label:\n%s", out)
	}

	summary := m.Summary()
	for _, want := range []string{
		"proto draft: 1 message(s), 1 service(s), 2 rpc(s), 2 open question(s)",
		"streaming",
		"shared-message",
	} {
		if !strings.Contains(summary, want) {
			t.Fatalf("Summary missing %q:\n%s", want, summary)
		}
	}
	empty := (&Model{Open: nil}).Summary()
	if !strings.Contains(empty, "no open questions") {
		t.Fatalf("empty summary = %q", empty)
	}
}

func TestWrap(t *testing.T) {
	got := wrap("one two three four", 7, "  // ")
	if got != "one two\n  // three\n  // four" {
		t.Fatalf("wrap = %q", got)
	}
}
