package gate

import (
	"encoding/json"
	"reflect"
	"testing"
)

func FuzzCanonicalJSON(f *testing.F) {
	for _, seed := range []string{
		`{"b":1,"a":2}`,
		`{"orderId":"550e8400-e29b-41d4-a716-446655440000","nested":{"x":[1,2,3]}}`,
		`{"transaction_id":"x","transactionId":"y","n":9007199254740993}`,
		`null`,
		`[]`,
		`"text"`,
		`{`,
		``,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		out, err := canonicalJSON([]byte(raw))
		if err != nil {
			return
		}
		if !json.Valid([]byte(out)) {
			t.Fatalf("canonical output is not valid JSON: %q -> %q", raw, out)
		}
		again, err := canonicalJSON([]byte(out))
		if err != nil {
			t.Fatalf("canonical output failed to decode: %q -> %q: %v", raw, out, err)
		}
		if out != again {
			t.Fatalf("canonicalJSON is not idempotent: %q -> %q -> %q", raw, out, again)
		}
	})
}

func FuzzDiff(f *testing.F) {
	f.Add("response", "grpc.PlaceOrder", `{"a":1}`, "grpc.PlaceOrder", `{"a":2}`)
	f.Add("downstream_http", "quote POST /getquote", "req={} resp={}", "quote POST /getquote", "req={} resp={}")
	f.Add("", "", "", "extra", "value")

	f.Fuzz(func(t *testing.T, surface, baseKey, baseVal, candKey, candVal string) {
		base := Observation{CaseID: "fuzz", Signals: []Signal{{Surface: surface, Key: baseKey, Value: baseVal}}}
		cand := Observation{CaseID: "fuzz", Signals: []Signal{{Surface: surface, Key: candKey, Value: candVal}}}

		first := Diff(base, cand)
		second := Diff(base, cand)
		if !reflect.DeepEqual(first, second) {
			t.Fatalf("Diff is not deterministic: %v vs %v", first, second)
		}
		if baseKey == candKey && baseVal == candVal && len(first) != 0 {
			t.Fatalf("equal requests produced diffs: %v", first)
		}
		if same := Diff(base, base); len(same) != 0 {
			t.Fatalf("Diff(base, base) = %v, want none", same)
		}
	})
}
