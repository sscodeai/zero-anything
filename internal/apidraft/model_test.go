package apidraft

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleAPI = `syntax = "v1"

info (
	title: "demo"
)

type Order {
	OrderId string ` + "`json:\"orderId\"`" + `
	Total   int64   ` + "`json:\"total,optional\"`" + `
	Tags    []string ` + "`json:\"tags\"`" + `
}

type Empty {
	Id int64 ` + "`json:\"id\"`" + `
}

@server (
	prefix: /api/v1
	group:  order
)
service shop-api {
	@handler getOrder
	get /orders/:id returns (Order)

	@handler createOrder
	post /orders (Order) returns (Empty)
}
`

func TestParseFileAndEmitRoundTripIsFixedPoint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.api")
	if err := os.WriteFile(path, []byte(sampleAPI), 0o644); err != nil {
		t.Fatal(err)
	}

	m, err := ParseFile(path)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	if len(m.Types) != 2 {
		t.Fatalf("types = %+v, want 2", m.Types)
	}
	if m.Types[0].Name != "Empty" || m.Types[1].Name != "Order" {
		t.Fatalf("types not sorted: %+v", m.Types)
	}
	order := m.Types[1]
	if len(order.Fields) != 3 {
		t.Fatalf("Order fields = %+v", order.Fields)
	}
	wantNames := []string{"OrderId", "Tags", "Total"}
	for i, f := range order.Fields {
		if f.Name != wantNames[i] {
			t.Fatalf("field[%d] = %q, want %q (%+v)", i, f.Name, wantNames[i], order.Fields)
		}
	}
	if order.Fields[2].Type != "int64" || !order.Fields[2].Optional {
		t.Fatalf("optional int64 field = %+v", order.Fields[2])
	}
	if order.Fields[1].Type != "[]string" {
		t.Fatalf("slice field = %+v", order.Fields[1])
	}
	if len(m.Routes) != 2 {
		t.Fatalf("routes = %+v", m.Routes)
	}
	if m.Routes[0].Method != "POST" || m.Routes[0].Path != "/api/v1/orders" || m.Routes[0].Request != "Order" || m.Routes[0].Response != "Empty" {
		t.Fatalf("route[0] = %+v", m.Routes[0])
	}
	if m.Routes[1].Method != "GET" || m.Routes[1].Path != "/api/v1/orders/:id" || m.Routes[1].Handler != "getOrder" {
		t.Fatalf("route[1] = %+v", m.Routes[1])
	}

	first := m.Emit()
	if first != m.Emit() {
		t.Fatal("Emit is not byte-stable across repeated calls")
	}
	emittedPath := filepath.Join(dir, "emitted.api")
	if err := os.WriteFile(emittedPath, []byte(first), 0o644); err != nil {
		t.Fatal(err)
	}
	m2, err := ParseFile(emittedPath)
	if err != nil {
		t.Fatalf("ParseFile(emitted): %v\n%s", err, first)
	}
	if diff := m.Compare(m2); diff != "" {
		t.Fatalf("round-trip model differs:\n%s\nemitted:\n%s", diff, first)
	}
	if second := m2.Emit(); second != first {
		t.Fatalf("Emit is not a fixed point:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

func TestEmitConstructedModel(t *testing.T) {
	m := &Model{
		Types: []TypeModel{{Name: "Order", Fields: []FieldModel{
			{Name: "Id", Type: "string", Tag: `json:"id"`},
			{Name: "Note", Type: "string"},
			{Name: "Total", Type: "int64", Tag: "`json:\"total,optional\"`", Optional: true},
		}}},
		Routes: []RouteModel{
			{Method: "GET", Path: "/api/v1/orders/:id", Response: "Order", Group: "order", Prefix: "/api/v1", Handler: "getOrder"},
			{Method: "POST", Path: "/api/v1/orders", Request: "Order", Response: "Order", Group: "order", Prefix: "/api/v1", Handler: "createOrder"},
			{Method: "GET", Path: "/health", Group: "", Prefix: "", Handler: "health"},
		},
	}
	out := m.Emit()
	if out != m.Emit() {
		t.Fatal("Emit is not byte-stable")
	}
	for _, want := range []string{
		"syntax = \"v1\"\n\n",
		"type Order {\n",
		"\tId string `json:\"id\"`\n",
		"\tNote string\n",
		"\tTotal int64 `json:\"total,optional\"`\n",
		"@handler getOrder\n\tget /orders/:id returns (Order)\n",
		"@handler createOrder\n\tpost /orders (Order) returns (Order)\n",
		"@handler health\n\tget /health\n",
		"service shop-api {\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("Emit output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "``") {
		t.Fatalf("Emit doubled struct tag backticks:\n%s", out)
	}
	if strings.Index(out, "@handler health") > strings.Index(out, "@handler getOrder") {
		t.Fatalf("root group was not emitted before prefixed group:\n%s", out)
	}
}

func TestCompareReportsDifferences(t *testing.T) {
	base := &Model{
		Types:  []TypeModel{{Name: "Order", Fields: []FieldModel{{Name: "Id", Type: "string"}}}},
		Routes: []RouteModel{{Method: "GET", Path: "/orders", Response: "Order"}},
	}
	if diff := base.Compare(base); diff != "" {
		t.Fatalf("Compare identical = %q, want empty", diff)
	}

	typeDiff := &Model{Types: []TypeModel{}, Routes: base.Routes}
	if diff := base.Compare(typeDiff); !strings.Contains(diff, "type count 1 != 0") {
		t.Fatalf("type count diff = %q", diff)
	}
	nameDiff := &Model{Types: []TypeModel{{Name: "Other"}}, Routes: base.Routes}
	if diff := base.Compare(nameDiff); !strings.Contains(diff, "name") {
		t.Fatalf("type name diff = %q", diff)
	}
	fieldCountDiff := &Model{
		Types:  []TypeModel{{Name: "Order", Fields: []FieldModel{{Name: "Id", Type: "string"}, {Name: "Total", Type: "int64"}}}},
		Routes: base.Routes,
	}
	if diff := base.Compare(fieldCountDiff); !strings.Contains(diff, "field count") {
		t.Fatalf("field count diff = %q", diff)
	}
	fieldDiff := &Model{
		Types:  []TypeModel{{Name: "Order", Fields: []FieldModel{{Name: "Id", Type: "int64"}}}},
		Routes: base.Routes,
	}
	if diff := base.Compare(fieldDiff); !strings.Contains(diff, "type Order field") {
		t.Fatalf("field diff = %q", diff)
	}
	routeCountDiff := &Model{Types: base.Types}
	if diff := base.Compare(routeCountDiff); !strings.Contains(diff, "route count 1 != 0") {
		t.Fatalf("route count diff = %q", diff)
	}
	routeDiff := &Model{
		Types:  base.Types,
		Routes: []RouteModel{{Method: "POST", Path: "/orders", Response: "Order"}},
	}
	if diff := base.Compare(routeDiff); !strings.Contains(diff, "route[0]") {
		t.Fatalf("route diff = %q", diff)
	}
}

func TestParseFileErrors(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.api")
	if err := os.WriteFile(bad, []byte("syntax = \"v1\"\nservice {\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseFile(bad); err == nil {
		t.Fatal("invalid .api succeeded, want error")
	}
}
