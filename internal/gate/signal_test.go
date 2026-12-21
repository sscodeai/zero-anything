package gate

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestCanonicalJSONSortsKeysAndPreservesNumbers(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "top-level keys",
			raw:  `{"b":1,"a":2}`,
			want: `{"a":2,"b":1}`,
		},
		{
			name: "nested objects and arrays",
			raw:  `{"z":{"b":true,"a":[3,{"d":"x","c":"y"}]}}`,
			want: `{"z":{"a":[3,{"c":"y","d":"x"}],"b":true}}`,
		},
		{
			name: "numbers keep exact literal text",
			raw:  `{"big":9007199254740993,"frac":1.25,"exp":1e3}`,
			want: `{"big":9007199254740993,"exp":1e3,"frac":1.25}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := canonicalJSON([]byte(tt.raw))
			if err != nil {
				t.Fatalf("canonicalJSON: %v", err)
			}
			if got != tt.want {
				t.Fatalf("canonicalJSON = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestCanonicalJSONMasksNoiseValuesButKeepsKeys(t *testing.T) {
	raw := `{
		"orderId": "5c9a9480-9f6f-4e24-9d3a-2a8ef7b11a01",
		"order_id": "5c9a9480-9f6f-4e24-9d3a-2a8ef7b11a02",
		"nested": {"shippingTrackingId": "5c9a9480-9f6f-4e24-9d3a-2a8ef7b11a03", "keep": 1},
		"list": [{"transactionId": "5c9a9480-9f6f-4e24-9d3a-2a8ef7b11a04"}],
		"transaction_id": "5c9a9480-9f6f-4e24-9d3a-2a8ef7b11a05"
	}`
	got, err := canonicalJSON([]byte(raw))
	if err != nil {
		t.Fatalf("canonicalJSON: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal([]byte(got), &decoded); err != nil {
		t.Fatalf("canonical output is not JSON: %v\n%s", err, got)
	}
	for _, key := range []string{"orderId", "order_id", "transaction_id"} {
		v, ok := decoded[key]
		if !ok {
			t.Fatalf("noise key %q disappeared: %s", key, got)
		}
		if v != "<UUID>" {
			t.Fatalf("noise key %q = %v, want <UUID>", key, v)
		}
	}
	nested, ok := decoded["nested"].(map[string]any)
	if !ok {
		t.Fatalf("nested is not an object: %s", got)
	}
	if nested["shippingTrackingId"] != "<UUID>" {
		t.Fatalf("nested noise = %v, want <UUID>", nested["shippingTrackingId"])
	}
	if nested["keep"] != float64(1) {
		t.Fatalf("non-noise nested field = %v, want 1", nested["keep"])
	}
	list, ok := decoded["list"].([]any)
	if !ok || len(list) != 1 {
		t.Fatalf("list = %v, want one object", decoded["list"])
	}
	item, ok := list[0].(map[string]any)
	if !ok || item["transactionId"] != "<UUID>" {
		t.Fatalf("masked list item = %v", list[0])
	}
}

func TestCanonicalJSONRejectsInvalidInput(t *testing.T) {
	for _, raw := range []string{"", "{", `{"a":}`} {
		if _, err := canonicalJSON([]byte(raw)); err == nil {
			t.Fatalf("canonicalJSON(%q) succeeded, want error", raw)
		}
	}
}

func TestIsNoiseField(t *testing.T) {
	for _, k := range []string{
		"orderId", "order_id",
		"shippingTrackingId", "shipping_tracking_id",
		"transactionId", "transaction_id",
	} {
		if !isNoiseField(k) {
			t.Fatalf("isNoiseField(%q) = false, want true", k)
		}
	}
	for _, k := range []string{"OrderId", "orderid", "", "total"} {
		if isNoiseField(k) {
			t.Fatalf("isNoiseField(%q) = true, want false", k)
		}
	}
}

func TestDiffReportsEverySurfaceInDeterministicOrder(t *testing.T) {
	base := Observation{
		CaseID: "case-1",
		Signals: []Signal{
			{Surface: "response", Key: "grpc.PlaceOrder", Value: `{"ok":true}`},
			{Surface: "downstream_http", Key: "quote POST /getquote", Value: "req={} resp={}"},
			{Surface: "downstream_http", Key: "mail POST /send", Value: "req=old resp=ok"},
			{Surface: "kafka", Key: "topic:orders", Value: "fields=a"},
			{Surface: "state", Key: "state.cart", Value: `["item"]`},
		},
	}
	cand := Observation{
		CaseID: "case-1",
		Signals: []Signal{
			{Surface: "response", Key: "grpc.PlaceOrder", Value: `{"ok":true}`},
			{Surface: "downstream_http", Key: "quote POST /getquote", Value: `req={} resp={"x":1}`},
			{Surface: "downstream_http", Key: "extra POST /extra", Value: "req={} resp=ok"},
			{Surface: "kafka", Key: "topic:orders", Value: "fields=a"},
			{Surface: "consumer", Key: "cart-group", Value: "advanced 1 messages"},
		},
	}

	want := []string{
		"[consumer] EXTRA in candidate: cart-group",
		"[downstream_http] EXTRA in candidate: extra POST /extra",
		"[downstream_http] MISSING in candidate: mail POST /send",
		"[downstream_http] CHANGED quote POST /getquote\n    base: req={} resp={}\n    cand: req={} resp={\"x\":1}",
		"[state] MISSING in candidate: state.cart",
	}
	got := Diff(base, cand)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Diff:\n got: %#v\nwant: %#v", got, want)
	}
	if again := Diff(base, cand); !reflect.DeepEqual(again, got) {
		t.Fatalf("Diff is not deterministic between calls")
	}
}

func TestDiffEqualObservationsIsEmpty(t *testing.T) {
	obs := Observation{
		CaseID: "case-1",
		Signals: []Signal{
			{Surface: "response", Key: "grpc.PlaceOrder", Value: "same"},
			{Surface: "kafka", Key: "topic:orders", Value: "same"},
		},
	}
	if got := Diff(obs, obs); len(got) != 0 {
		t.Fatalf("Diff equal = %v, want none", got)
	}
	if got := Diff(Observation{}, Observation{}); len(got) != 0 {
		t.Fatalf("Diff empty = %v, want none", got)
	}
}

func TestTruncateKeepsHeadAndTail(t *testing.T) {
	if got := truncate("short", 10); got != "short" {
		t.Fatalf("truncate(short) = %q", got)
	}
	if got := truncate("0123456789", 10); got != "0123456789" {
		t.Fatalf("truncate exact length = %q", got)
	}
	want := "01234\n    ...\n    67890"
	if got := truncate("01234567890", 10); got != want {
		t.Fatalf("truncate long = %q, want %q", got, want)
	}
}

func TestSurfacesOfExtractsSortedUniqueSurfaces(t *testing.T) {
	in := []string{
		"[response] CHANGED key",
		"[state] MISSING key",
		"not a diff line",
		"[downstream_http] EXTRA key",
		"[response] EXTRA another",
		"[broken",
		"[] MISSING key",
	}
	want := []string{"downstream_http", "response", "state"}
	if got := surfacesOf(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("surfacesOf = %v, want %v", got, want)
	}
	if got := surfacesOf(nil); len(got) != 0 {
		t.Fatalf("surfacesOf(nil) = %v", got)
	}
}

func TestSurfaceListListsDistinctSurfacesSorted(t *testing.T) {
	o := Observation{Signals: []Signal{
		{Surface: "response"},
		{Surface: "kafka"},
		{Surface: "downstream_http"},
		{Surface: "response"},
	}}
	if got := surfaceList(o); got != "downstream_http,kafka,response" {
		t.Fatalf("surfaceList = %q", got)
	}
	if got := surfaceList(Observation{}); got != "" {
		t.Fatalf("surfaceList(empty) = %q", got)
	}
}

func TestThinSurfacesNamesEveryMissingCaseSurface(t *testing.T) {
	obs := []Observation{
		{CaseID: "case-a", Signals: []Signal{
			{Surface: "response"}, {Surface: "kafka"}, {Surface: "state"},
		}},
		{CaseID: "case-b", Signals: []Signal{
			{Surface: "response"},
		}},
	}
	got := thinSurfaces(obs, "response, kafka ,state")
	want := []string{"kafka (case case-b)", "state (case case-b)"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("thinSurfaces = %v, want %v", got, want)
	}
	if got := thinSurfaces(obs[:1], "response,kafka,state"); len(got) != 0 {
		t.Fatalf("thinSurfaces complete = %v, want none", got)
	}
	if got := thinSurfaces(obs, ""); len(got) != 0 {
		t.Fatalf("thinSurfaces empty want = %v, want none", got)
	}
	if got := thinSurfaces(obs, "response,,response"); len(got) != 0 {
		t.Fatalf("thinSurfaces duplicate/blank want = %v, want none", got)
	}
}
