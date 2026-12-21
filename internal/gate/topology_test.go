package gate

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeTopologyFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "topology.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadTopologyValid(t *testing.T) {
	path := writeTopologyFile(t, `{
		"name": "test-chain",
		"services": {
			"a": {"addr": "127.0.0.1:1001"},
			"b": {"addr": "127.0.0.1:1002"}
		},
		"entry_points": [
			{"name": "main", "service": "a", "method": "svc.Checkout/PlaceOrder", "transport": "grpc"}
		],
		"edges": [
			{"from": "a", "to": "b", "transport": "grpc", "surface": "downstream_http", "key": "b svc.Cart/GetCart"}
		],
		"journal": "journal/test.jsonl",
		"kafka": [{"name": "orders", "container": "kafka", "topic": "orders"}],
		"state": [{"name": "cart", "kind": "redis", "container": "valkey", "command": ["HGETALL", "cart:{{user}}"]}]
	}`)

	topo, err := LoadTopology(path)
	if err != nil {
		t.Fatalf("LoadTopology: %v", err)
	}
	if topo.Name != "test-chain" || len(topo.Services) != 2 || len(topo.EntryPoints) != 1 {
		t.Fatalf("unexpected topology: %+v", topo)
	}
	if topo.Journal != "journal/test.jsonl" {
		t.Fatalf("journal = %q", topo.Journal)
	}
	if len(topo.Kafka) != 1 || topo.Kafka[0].Topic != "orders" {
		t.Fatalf("kafka = %+v", topo.Kafka)
	}
	if len(topo.State) != 1 || topo.State[0].Name != "cart" {
		t.Fatalf("state = %+v", topo.State)
	}

	wantSurfaces := []string{"downstream_http", "kafka", "response", "state"}
	if got := topo.Surfaces(); !reflect.DeepEqual(got, wantSurfaces) {
		t.Fatalf("Surfaces = %v, want %v", got, wantSurfaces)
	}

	edge, ok := topo.EdgeByKey("downstream_http", "b svc.Cart/GetCart")
	if !ok || edge.From != "a" || edge.To != "b" || edge.Transport != "grpc" {
		t.Fatalf("EdgeByKey = %+v, %v", edge, ok)
	}
	if _, ok := topo.EdgeByKey("kafka", "b svc.Cart/GetCart"); ok {
		t.Fatal("EdgeByKey matched the wrong surface")
	}

	ep, err := topo.EntryPointByName("")
	if err != nil || ep.Name != "main" {
		t.Fatalf("default EntryPointByName = %+v, %v", ep, err)
	}
	ep, err = topo.EntryPointByName("main")
	if err != nil || ep.Method != "svc.Checkout/PlaceOrder" {
		t.Fatalf("named EntryPointByName = %+v, %v", ep, err)
	}
	if _, err := topo.EntryPointByName("missing"); err == nil {
		t.Fatal("unknown entry point succeeded, want error")
	}
}

func TestLoadTopologyRejectsInvalidDeclarations(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"invalid json", `{`},
		{"no services", `{"services":{},"entry_points":[{"name":"main","service":"a","method":"m"}]}`},
		{"no entry points", `{"services":{"a":{"addr":"127.0.0.1:1"}},"entry_points":[]}`},
		{"entry point missing name", `{"services":{"a":{"addr":"127.0.0.1:1"}},"entry_points":[{"service":"a","method":"m"}]}`},
		{"entry point missing method", `{"services":{"a":{"addr":"127.0.0.1:1"}},"entry_points":[{"name":"main","service":"a"}]}`},
		{"entry point unknown service", `{"services":{"a":{"addr":"127.0.0.1:1"}},"entry_points":[{"name":"main","service":"b","method":"m"}]}`},
		{"edge from unknown", `{"services":{"a":{"addr":"127.0.0.1:1"}},"entry_points":[{"name":"main","service":"a","method":"m"}],"edges":[{"from":"x","to":"a","transport":"grpc"}]}`},
		{"edge to unknown", `{"services":{"a":{"addr":"127.0.0.1:1"}},"entry_points":[{"name":"main","service":"a","method":"m"}],"edges":[{"from":"a","to":"x","transport":"grpc"}]}`},
		{"edge unknown transport", `{"services":{"a":{"addr":"127.0.0.1:1"}},"entry_points":[{"name":"main","service":"a","method":"m"}],"edges":[{"from":"a","to":"a","transport":"tcp"}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeTopologyFile(t, tt.body)
			if _, err := LoadTopology(path); err == nil {
				t.Fatalf("LoadTopology(%s) succeeded, want error", tt.name)
			}
		})
	}
	if _, err := LoadTopology(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("missing topology file succeeded, want error")
	}
}

func TestTopologySurfacesDefaultsAndDeduplicates(t *testing.T) {
	topo := &Topology{
		Edges: []Edge{
			{Surface: "downstream_http", Key: "one"},
			{Surface: "downstream_http", Key: "two"},
			{Surface: "", Key: "ignored"},
		},
	}
	want := []string{"downstream_http", "response"}
	if got := topo.Surfaces(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Surfaces = %v, want %v", got, want)
	}
	empty := &Topology{}
	if got := empty.Surfaces(); !reflect.DeepEqual(got, []string{"response"}) {
		t.Fatalf("empty Surfaces = %v", got)
	}
}

func TestServiceResolveAddrUsesLiteralAddress(t *testing.T) {
	addr, err := (Service{Addr: "127.0.0.1:9000"}).ResolveAddr(context.Background())
	if err != nil || addr != "127.0.0.1:9000" {
		t.Fatalf("ResolveAddr = %q, %v", addr, err)
	}
	if _, err := (Service{}).ResolveAddr(context.Background()); err == nil {
		t.Fatal("ResolveAddr with no address succeeded, want error")
	}
}

func TestChainFromTopologyUsesDeclaredAddresses(t *testing.T) {
	topo := &Topology{
		Name: "chain",
		Services: map[string]Service{
			"entry": {Addr: "127.0.0.1:1000"},
			"cart":  {Addr: "127.0.0.1:1001"},
		},
		EntryPoints: []EntryPoint{{Name: "main", Service: "entry", Method: "svc/M"}},
		Kafka:       []Topic{{Name: "orders", Container: "kafka-1", Topic: "orders-topic"}},
	}
	ch, err := chainFromTopology(context.Background(), topo, "journal/run.jsonl")
	if err != nil {
		t.Fatalf("chainFromTopology: %v", err)
	}
	if ch.JournalPath != "journal/run.jsonl" || ch.Cart != "127.0.0.1:1001" {
		t.Fatalf("chain = %+v", ch)
	}
	if ch.KafkaCtr != "kafka-1" || ch.KafkaTopic != "orders-topic" {
		t.Fatalf("kafka chain = %+v", ch)
	}

	noCart := &Topology{
		Services:    map[string]Service{"entry": {Addr: "127.0.0.1:1000"}},
		EntryPoints: []EntryPoint{{Name: "main", Service: "entry", Method: "svc/M"}},
	}
	ch, err = chainFromTopology(context.Background(), noCart, "j")
	if err != nil || ch.Cart != "" || ch.KafkaCtr != "" {
		t.Fatalf("minimal chain = %+v, %v", ch, err)
	}

	broken := &Topology{
		Services:    map[string]Service{"entry": {}},
		EntryPoints: []EntryPoint{{Name: "main", Service: "entry", Method: "svc/M"}},
	}
	if _, err := chainFromTopology(context.Background(), broken, "j"); err == nil {
		t.Fatal("unresolvable entry point succeeded, want error")
	}
	badCart := &Topology{
		Services: map[string]Service{
			"entry": {Addr: "127.0.0.1:1000"},
			"cart":  {},
		},
		EntryPoints: []EntryPoint{{Name: "main", Service: "entry", Method: "svc/M"}},
	}
	if _, err := chainFromTopology(context.Background(), badCart, "j"); err == nil {
		t.Fatal("unresolvable cart succeeded, want error")
	}
}

func TestIdleEdgesReportsOnlyDeclaredSilentEdges(t *testing.T) {
	topo := &Topology{Edges: []Edge{
		{From: "a", To: "b", Transport: "http", Surface: "downstream_http", Key: "fired"},
		{From: "a", To: "c", Transport: "grpc", Surface: "downstream_http", Key: "idle"},
		{From: "a", To: "d", Transport: "grpc", Surface: "downstream_http", Key: ""},
		{From: "a", To: "e", Transport: "grpc", Surface: "", Key: "no-surface"},
	}}
	obs := []Observation{
		{CaseID: "c1", Signals: []Signal{{Surface: "downstream_http", Key: "fired"}}},
		{CaseID: "c2", Signals: []Signal{{Surface: "response", Key: "idle"}}},
	}
	got := idleEdges(topo, obs)
	if len(got) != 1 || got[0].To != "c" || got[0].Key != "idle" {
		t.Fatalf("idleEdges = %+v, want only edge to c", got)
	}
}
