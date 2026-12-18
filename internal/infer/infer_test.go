package infer

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/sscodeai/zero-anything/internal/protodraft"
)

func TestLiteralTextPreservesSpelling(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want string
	}{
		{"bare number", json.Number("101"), "101"},
		{"quoted number", "101", `"101"`},
		{"float", float64(1.5), "1.5"},
		{"bool", true, "true"},
		{"nil", nil, "<nil>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := literalText(tt.in); got != tt.want {
				t.Fatalf("literalText(%#v) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestKindOf(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want string
	}{
		{"nil", nil, "null"},
		{"bool", false, "bool"},
		{"string", "x", "string"},
		{"bare number", json.Number("12"), "number"},
		{"fraction number", json.Number("1.5"), "number"},
		{"object", map[string]any{}, "object"},
		{"array", []any{}, "array"},
		{"unknown int", 12, "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := kindOf(tt.in); got != tt.want {
				t.Fatalf("kindOf(%#v) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestExported(t *testing.T) {
	tests := map[string]string{
		"order_id":    "OrderId",
		"shipping-id": "ShippingId",
		"user name":   "UserName",
		"a.b.c":       "ABC",
		"productId":   "ProductId",
		"URL":         "URL",
		"order__id":   "OrderId",
		"":            "Field",
		"___":         "Field",
	}
	for in, want := range tests {
		if got := exported(in); got != want {
			t.Errorf("exported(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDedupeRoutesKeepsFirstPerMethodAndPath(t *testing.T) {
	in := []Route{
		{Name: "first", Method: "post", Path: "/checkout"},
		{Name: "duplicate", Method: "post", Path: "/checkout"},
		{Name: "same path other method", Method: "get", Path: "/checkout"},
		{Name: "other path", Method: "post", Path: "/orders"},
	}
	got := dedupeRoutes(in)
	if len(got) != 3 {
		t.Fatalf("dedupeRoutes returned %d routes, want 3: %+v", len(got), got)
	}
	if got[0].Name != "first" {
		t.Fatalf("first route = %q, want first", got[0].Name)
	}
}

func TestInferFoldsSamplesConservatively(t *testing.T) {
	samples := []Sample{
		{
			Name: "PlaceOrder", Method: "post", Path: "/checkout",
			Request:  json.RawMessage(`{"user_id":"u1","items":[{"product_id":"p1","quantity":2}],"note":null}`),
			Response: json.RawMessage(`{"orderId":"o1","total":101,"ok":true,"tags":["a","b"]}`),
		},
		{
			Name: "PlaceOrder", Method: "post", Path: "/checkout",
			Request:  json.RawMessage(`{"userId":"u2","items":[{"productId":"p2","quantity":"3"}]}`),
			Response: json.RawMessage(`{"order_id":"o2","total":"101","ok":false,"tags":["c"]}`),
		},
	}
	res, err := Infer(samples)
	if err != nil {
		t.Fatalf("Infer: %v", err)
	}
	if len(res.Routes) != 1 {
		t.Fatalf("routes = %d, want 1", len(res.Routes))
	}
	route := res.Routes[0]
	if route.Request != "PlaceOrderReq" || route.Response != "PlaceOrderResp" {
		t.Fatalf("route = %+v", route)
	}

	byName := map[string]Struct{}
	for _, st := range res.Structs {
		byName[st.Name] = st
	}
	for _, name := range []string{"PlaceOrderReq", "PlaceOrderResp", "Items"} {
		if _, ok := byName[name]; !ok {
			t.Fatalf("missing struct %q in %v", name, structNames(res.Structs))
		}
	}

	req := fieldByName(t, byName["PlaceOrderReq"], "UserId")
	if req.Type != "string" || req.JSONName != "userId" {
		t.Fatalf("UserId field = %+v", req)
	}
	if !reflect.DeepEqual(req.JSONNames, []string{"userId", "user_id"}) {
		t.Fatalf("UserId JSONNames = %v", req.JSONNames)
	}
	if req.Optional || req.SamplesThatHad != 2 || req.SamplesTotal != 2 {
		t.Fatalf("UserId evidence = %+v", req)
	}

	note := fieldByName(t, byName["PlaceOrderReq"], "Note")
	if note.Type != "interface{}" || !note.Optional {
		t.Fatalf("Note field = %+v", note)
	}
	items := fieldByName(t, byName["PlaceOrderReq"], "Items")
	if items.Type != "[]Items" {
		t.Fatalf("Items type = %q, want []Items", items.Type)
	}

	item := byName["Items"]
	if got := fieldByName(t, item, "Quantity").Type; got != "interface{}" {
		t.Fatalf("Quantity type = %q, want interface{}", got)
	}
	if got := fieldByName(t, item, "ProductId").JSONNames; !reflect.DeepEqual(got, []string{"productId", "product_id"}) {
		t.Fatalf("ProductId JSONNames = %v", got)
	}

	resp := byName["PlaceOrderResp"]
	if got := fieldByName(t, resp, "Total").Type; got != "interface{}" {
		t.Fatalf("Total type = %q, want interface{}", got)
	}
	if got := fieldByName(t, resp, "Tags").Type; got != "[]string" {
		t.Fatalf("Tags type = %q, want []string", got)
	}
	if got := fieldByName(t, resp, "Ok").Type; got != "bool" {
		t.Fatalf("Ok type = %q, want bool", got)
	}

	var spelling, typeConflict, unclassifiable int
	for _, d := range res.Decisions {
		switch d.Kind {
		case KindSpellingConflict:
			spelling++
			if len(d.Evidence) < 2 {
				t.Fatalf("spelling decision missing evidence: %+v", d)
			}
		case KindTypeConflict:
			typeConflict++
		case KindUnclassifiable:
			unclassifiable++
		}
	}
	if spelling != 3 || typeConflict != 2 || unclassifiable != 1 {
		t.Fatalf("decision counts spelling=%d type=%d unclassifiable=%d, want 3/2/1",
			spelling, typeConflict, unclassifiable)
	}
	if groups := res.Groups(); len(groups) != 3 {
		t.Fatalf("Groups = %d, want 3", len(groups))
	}
}

func TestInferReportsNonObjectRoots(t *testing.T) {
	res, err := Infer([]Sample{{
		Name:     "Flat",
		Request:  json.RawMessage(`[1,2]`),
		Response: json.RawMessage(`"text"`),
	}})
	if err != nil {
		t.Fatalf("Infer: %v", err)
	}
	if len(res.Structs) != 0 || len(res.Decisions) != 2 {
		t.Fatalf("structs=%d decisions=%d, want 0 structs and 2 root decisions", len(res.Structs), len(res.Decisions))
	}
	for _, d := range res.Decisions {
		if d.Kind != KindRootNotObject || d.Owner != "Flat" {
			t.Fatalf("decision = %+v", d)
		}
	}
	if res.Decisions[0].Field != "request" || res.Decisions[0].Evidence[0] != "array" {
		t.Fatalf("request decision = %+v", res.Decisions[0])
	}
	if res.Decisions[1].Field != "response" || res.Decisions[1].Evidence[0] != "string" {
		t.Fatalf("response decision = %+v", res.Decisions[1])
	}
}

func TestInferRejectsMalformedSample(t *testing.T) {
	if _, err := Infer([]Sample{{Name: "Bad", Request: json.RawMessage(`{`)}}); err == nil {
		t.Fatal("malformed request succeeded, want error")
	}
	if _, err := Infer([]Sample{{Name: "Bad", Response: json.RawMessage(`{`)}}); err == nil {
		t.Fatal("malformed response succeeded, want error")
	}
}

func TestResolveTypeAndArrayTypeEdgeCases(t *testing.T) {
	tests := []struct {
		name      string
		obs       *fieldObs
		wantType  string
		wantKinds []string
	}{
		{
			name:     "object",
			obs:      &fieldObs{kinds: map[string]int{"object": 1}, childType: "Child"},
			wantType: "Child",
		},
		{
			name:     "array of objects",
			obs:      &fieldObs{kinds: map[string]int{"array": 1}, arrayItemKinds: map[string]int{"object": 1}, childType: "[]Child"},
			wantType: "[]Child",
		},
		{
			name:     "array of strings",
			obs:      &fieldObs{kinds: map[string]int{"array": 1}, arrayItemKinds: map[string]int{"string": 1}},
			wantType: "[]string",
		},
		{
			name:      "mixed array",
			obs:       &fieldObs{kinds: map[string]int{"array": 1}, arrayItemKinds: map[string]int{"string": 1, "number": 1}},
			wantType:  "[]interface{}",
			wantKinds: []string{"array-item"},
		},
		{
			name:     "null kind",
			obs:      &fieldObs{kinds: map[string]int{"null": 1}},
			wantType: "interface{}",
		},
		{
			name:     "unknown kind",
			obs:      &fieldObs{kinds: map[string]int{"weird": 1}},
			wantType: "interface{}",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, dec := resolveType("Owner", "Field", tt.obs)
			if got != tt.wantType {
				t.Fatalf("resolveType = %q, want %q", got, tt.wantType)
			}
			if tt.wantKinds != nil && dec == nil {
				t.Fatalf("expected a decision for %s", tt.name)
			}
		})
	}

	// A numeric array is flagged because int64 vs float64 cannot be decided here.
	obs := &fieldObs{kinds: map[string]int{"array": 1}, arrayItemKinds: map[string]int{"number": 1}}
	if got, dec := arrayType("Owner", "IDs", obs); got != "[]float64" || dec == nil || dec.Kind != KindTypeConflict {
		t.Fatalf("numeric array = %q, decision=%+v", got, dec)
	}
	// Unknown element kinds stay open.
	obs = &fieldObs{kinds: map[string]int{"array": 1}, arrayItemKinds: map[string]int{"?": 1}}
	if got, dec := arrayType("Owner", "Vals", obs); got != "[]interface{}" || dec == nil || dec.Kind != KindUnclassifiable {
		t.Fatalf("unknown array = %q, decision=%+v", got, dec)
	}

	// Multiple scalar kinds become interface{} plus a type conflict.
	multi := &fieldObs{kinds: map[string]int{"string": 1, "number": 1}}
	if got, dec := resolveType("Owner", "Total", multi); got != "interface{}" || dec == nil || dec.Kind != KindTypeConflict {
		t.Fatalf("conflict = %q, decision=%+v", got, dec)
	}
	if got, dec := resolveType("Owner", "Label", &fieldObs{kinds: map[string]int{"string": 1}}); got != "string" || dec != nil {
		t.Fatalf("string = %q, decision=%+v", got, dec)
	}
	if got, dec := resolveType("Owner", "Flag", &fieldObs{kinds: map[string]int{"bool": 1}}); got != "bool" || dec != nil {
		t.Fatalf("bool = %q, decision=%+v", got, dec)
	}
	if got, dec := resolveType("Owner", "Count", &fieldObs{kinds: map[string]int{"number": 1}}); got != "int64" || dec != nil {
		t.Fatalf("number = %q, decision=%+v", got, dec)
	}
}

func TestProtoInputMapsInferenceResult(t *testing.T) {
	res := &Result{
		Structs: []Struct{{
			Name: "OrderReq",
			Fields: []Field{{
				Name: "UserId", JSONName: "userId", Type: "string", Optional: true,
				SamplesThatHad: 1, SamplesTotal: 2, RawValues: []string{`"u1"`},
			}},
		}},
		Routes: []Route{{Name: "Get", Method: "post", Path: "/orders", Request: "OrderReq", Response: "OrderResp", Wire: "svc.Order/Get"}},
	}
	streams := map[string]protodraft.StreamVerdict{
		"svc.Order/Get": {Kind: "streaming", Messages: 2},
	}
	in := protoInput(res, rootProtoPackage, rootProtoGoPkg, streams)
	if in.Package != "migrated" || in.GoPackage != "./pb" {
		t.Fatalf("input header = %+v", in)
	}
	if len(in.Structs) != 1 || in.Structs[0].Name != "OrderReq" || len(in.Structs[0].Fields) != 1 {
		t.Fatalf("input structs = %+v", in.Structs)
	}
	f := in.Structs[0].Fields[0]
	if f.Name != "UserId" || f.JSONName != "userId" || !f.Optional || f.Had != 1 || f.Total != 2 {
		t.Fatalf("input field = %+v", f)
	}
	if !reflect.DeepEqual(f.Raw, []string{`"u1"`}) {
		t.Fatalf("input raw values = %v", f.Raw)
	}
	if len(in.Routes) != 1 || in.Routes[0].Wire != "svc.Order/Get" {
		t.Fatalf("input routes = %+v", in.Routes)
	}
	if v := in.Streams["svc.Order/Get"]; v.Kind != "streaming" || v.Messages != 2 {
		t.Fatalf("input streams = %+v", in.Streams)
	}
}

func fieldByName(t *testing.T, st Struct, name string) Field {
	t.Helper()
	for _, f := range st.Fields {
		if f.Name == name {
			return f
		}
	}
	t.Fatalf("struct %s has no field %s; fields=%v", st.Name, name, st.Fields)
	return Field{}
}

func structNames(ss []Struct) []string {
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		out = append(out, s.Name)
	}
	sort.Strings(out)
	return out
}

func TestFieldsSortedInStructs(t *testing.T) {
	res, err := Infer([]Sample{{
		Name:     "S",
		Response: json.RawMessage(`{"b":1,"a":"x","c":true}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Structs) != 1 {
		t.Fatalf("structs = %v", structNames(res.Structs))
	}
	names := make([]string, 0, len(res.Structs[0].Fields))
	for _, f := range res.Structs[0].Fields {
		names = append(names, f.Name)
	}
	if strings.Join(names, ",") != "A,B,C" {
		t.Fatalf("field order = %v, want A,B,C", names)
	}
}
