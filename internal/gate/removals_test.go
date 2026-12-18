package gate

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadExpectedRemovals(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "removals.json")
	body := `{"removed":[{"surface":"downstream_http","key":"quote POST /getquote","reason":"merged","replaced_by":"in-process"}]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := loadExpectedRemovals(path)
	if err != nil {
		t.Fatalf("loadExpectedRemovals: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d removals, want 1", len(got))
	}
	want := ExpectedRemoval{
		Surface:    "downstream_http",
		Key:        "quote POST /getquote",
		Reason:     "merged",
		ReplacedBy: "in-process",
	}
	if got[0] != want {
		t.Fatalf("removal = %+v, want %+v", got[0], want)
	}
}

func TestLoadExpectedRemovalsDefaultsAndErrors(t *testing.T) {
	if got, err := loadExpectedRemovals(""); err != nil || got != nil {
		t.Fatalf("empty path = %v, %v; want nil, nil", got, err)
	}
	missing := filepath.Join(t.TempDir(), "does-not-exist.json")
	if got, err := loadExpectedRemovals(missing); err != nil || got != nil {
		t.Fatalf("missing file = %v, %v; want nil, nil", got, err)
	}

	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadExpectedRemovals(bad); err == nil {
		t.Fatal("invalid JSON succeeded, want error")
	}
}

func TestMatchRemovalIsExactOnSurfaceAndKey(t *testing.T) {
	removals := []ExpectedRemoval{
		{Surface: "downstream_http", Key: "quote POST /getquote", Reason: "merged", ReplacedBy: "in-process"},
		{Surface: "consumer", Key: "cart-group", Reason: "moved", ReplacedBy: "in-process"},
	}
	if r, ok := matchRemoval(removals, "downstream_http", "quote POST /getquote"); !ok || r.Reason != "merged" {
		t.Fatalf("exact match = %+v, %v", r, ok)
	}
	for _, tc := range []struct{ surface, key string }{
		{"consumer", "quote POST /getquote"},
		{"downstream_http", "quote POST /get-quote"},
		{"response", "quote POST /getquote"},
		{"downstream_http", ""},
	} {
		if _, ok := matchRemoval(removals, tc.surface, tc.key); ok {
			t.Fatalf("matchRemoval(%q, %q) unexpectedly matched", tc.surface, tc.key)
		}
	}
	if _, ok := matchRemoval(nil, "downstream_http", "quote POST /getquote"); ok {
		t.Fatal("nil removals matched")
	}
}

func TestPartitionDiffsAcceptsOnlyListedMissingSignals(t *testing.T) {
	removals := []ExpectedRemoval{
		{Surface: "downstream_http", Key: "quote POST /getquote", Reason: "merged", ReplacedBy: "in-process"},
	}
	diffs := []string{
		"[downstream_http] MISSING in candidate: quote POST /getquote",
		"[response] MISSING in candidate: grpc.PlaceOrder",
		"[downstream_http] CHANGED quote POST /getquote\n    base: old\n    cand: new",
		"[downstream_http] EXTRA in candidate: mail POST /send",
	}
	failed, accepted := partitionDiffs(diffs, removals)
	wantAccepted := []string{diffs[0]}
	wantFailed := []string{diffs[1], diffs[2], diffs[3]}
	if !reflect.DeepEqual(accepted, wantAccepted) {
		t.Fatalf("accepted = %v, want %v", accepted, wantAccepted)
	}
	if !reflect.DeepEqual(failed, wantFailed) {
		t.Fatalf("failed = %v, want %v", failed, wantFailed)
	}
}

func TestPartitionDiffsWithoutRemovalsKeepsEverything(t *testing.T) {
	diffs := []string{"[response] MISSING in candidate: x", "[state] CHANGED y"}
	failed, accepted := partitionDiffs(diffs, nil)
	if !reflect.DeepEqual(failed, diffs) {
		t.Fatalf("failed = %v, want all diffs", failed)
	}
	if len(accepted) != 0 {
		t.Fatalf("accepted = %v, want none", accepted)
	}
}

func TestParseMissing(t *testing.T) {
	tests := []struct {
		name    string
		line    string
		surface string
		key     string
		ok      bool
	}{
		{
			name:    "valid",
			line:    "[downstream_http] MISSING in candidate: mail POST /send",
			surface: "downstream_http",
			key:     "mail POST /send",
			ok:      true,
		},
		{
			name: "extra is not missing",
			line: "[downstream_http] EXTRA in candidate: mail POST /send",
		},
		{
			name: "changed is not missing",
			line: "[response] CHANGED grpc.PlaceOrder",
		},
		{
			name: "no surface bracket",
			line: "MISSING in candidate: x",
		},
		{
			name: "empty surface bracket",
			line: "[] MISSING in candidate: x",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			surface, key, ok := parseMissing(tt.line)
			if ok != tt.ok || surface != tt.surface || key != tt.key {
				t.Fatalf("parseMissing(%q) = %q, %q, %v; want %q, %q, %v",
					tt.line, surface, key, ok, tt.surface, tt.key, tt.ok)
			}
		})
	}
}

func TestParseMissingTrimsKeyWhitespaceOnly(t *testing.T) {
	surface, key, ok := parseMissing("[state] MISSING in candidate:   state.cart   ")
	if !ok || surface != "state" || key != "state.cart" {
		t.Fatalf("got %q, %q, %v", surface, key, ok)
	}
	if !strings.HasPrefix(key, "state.") {
		t.Fatalf("key lost prefix: %q", key)
	}
}
