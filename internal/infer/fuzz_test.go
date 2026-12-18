package infer

import (
	"encoding/json"
	"reflect"
	"testing"
)

func FuzzGroupDecisions(f *testing.F) {
	f.Add("orderId", "order_id")
	f.Add("Name", "name")
	f.Add("", "")
	f.Add(`{"nested":[1,2]}`, `"x"`)

	f.Fuzz(func(t *testing.T, a, b string) {
		decisions := []Decision{
			{Kind: KindSpellingConflict, Owner: "T", Field: "F1", Evidence: []string{a, b}, Proposal: a},
			{Kind: KindTypeConflict, Owner: "T", Field: "F2", Evidence: []string{a, b}, Proposal: "interface{}"},
		}
		first := groupDecisions(decisions)
		second := groupDecisions(decisions)
		if !reflect.DeepEqual(first, second) {
			t.Fatalf("groupDecisions is not deterministic: %+v vs %+v", first, second)
		}
		if len(first) != 2 {
			t.Fatalf("groups = %d, want 2", len(first))
		}
		for _, g := range first {
			if len(g.Occurrences) != 1 {
				t.Fatalf("unexpected occurrences: %+v", g)
			}
		}
	})
}

func FuzzInferIsDeterministic(f *testing.F) {
	for _, seed := range []string{
		`{"a":1,"b":"x"}`,
		`{"z":{"b":2,"a":1},"a":{"y":true,"x":null}}`,
		`[1,2,3]`,
		`"text"`,
		`{}`,
		`{`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		samples := []Sample{{Name: "S", Request: json.RawMessage(raw)}}
		first, err := Infer(samples)
		if err != nil {
			return
		}
		second, err := Infer(samples)
		if err != nil {
			t.Fatalf("second Infer failed while first succeeded: %v", err)
		}
		if a, b := emitAPI(first), emitAPI(second); a != b {
			t.Fatalf("inference is not deterministic for %q:\n--- first ---\n%s\n--- second ---\n%s", raw, a, b)
		}
	})
}
