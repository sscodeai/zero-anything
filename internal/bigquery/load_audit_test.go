package bigquery

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadReadsObservationsAndReportsErrors(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "obs.json")
	if err := os.WriteFile(good, []byte(`[
		{"field":"Item.quantity","raw":["2","3"]},
		{"field":"Money.units","raw":["\"101\""]}
	]`), 0o644); err != nil {
		t.Fatal(err)
	}
	obs, err := Load(good)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(obs) != 2 || obs[0].Field != "Item.quantity" || len(obs[0].Raw) != 2 || obs[1].Raw[0] != `"101"` {
		t.Fatalf("observations = %+v", obs)
	}

	if _, err := Load(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("Load missing file succeeded, want error")
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(bad); err == nil || !strings.Contains(err.Error(), "parse observations") {
		t.Fatalf("Load invalid JSON error = %v", err)
	}
}

func TestDecideEmptyAndPriorBranches(t *testing.T) {
	if d, ok := Decide("Payload.n", nil); ok || d.Type != "" {
		t.Fatalf("Decide with no raws = %+v, %v", d, ok)
	}
	d, ok := Decide("Item.quantity", []string{"2"})
	if !ok || d.Type != "int32" || d.Basis != "prior" {
		t.Fatalf("Decide quantity = %+v, %v", d, ok)
	}
	wrapper, ok := Decide("google.protobuf.FloatValue.value", []string{"0.5"})
	if !ok || wrapper.Type != "float" || wrapper.Basis != "prior" {
		t.Fatalf("Decide FloatValue.value = %+v, %v", wrapper, ok)
	}
	plain, ok := Decide("Payload.measure", []string{"0.25"})
	if !ok || plain.Type != "double" || plain.Basis != "prior" {
		t.Fatalf("Decide default fractional = %+v, %v", plain, ok)
	}
}

func TestAuditCountsBasesWrongNaiveAndSorts(t *testing.T) {
	obs := []Observation{
		{Field: "Payload.value", Raw: []string{"7"}},             // undecided; truth int64 -> wrong
		{Field: "Item.quantity", Raw: []string{"2"}},             // prior int32
		{Field: "Money.units", Raw: []string{`"101"`}},           // prior int64
		{Field: "Color.red", Raw: []string{"0.5"}},               // prior float
		{Field: "Payload.n", Raw: []string{"-9007199254740993"}}, // constraint int64
		{Field: "Extra.unlisted", Raw: []string{"1"}},            // ignored for truth counts
	}
	truth := map[string]string{
		"quantity": "int32",
		"units":    "int64",
		"red":      "float",
		"value":    "int64",
		"n":        "int64",
	}
	report := Audit(truth, obs)
	if report.Total != 5 || report.Decided != 1 || report.ByPrior != 3 || report.Undecided != 2 {
		t.Fatalf("report counts = %+v", report)
	}
	if report.Wrong != 1 {
		t.Fatalf("wrong = %d, want 1", report.Wrong)
	}
	if report.Naive != 2 {
		t.Fatalf("naive = %d, want 2", report.Naive)
	}
	if len(report.Details) != len(obs) {
		t.Fatalf("details = %d, want %d", len(report.Details), len(obs))
	}
	for i := 1; i < len(report.Details); i++ {
		if report.Details[i-1].Field > report.Details[i].Field {
			t.Fatalf("details not sorted: %q before %q", report.Details[i-1].Field, report.Details[i].Field)
		}
	}
}
