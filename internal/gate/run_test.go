package gate

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRejectsMissingMode(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), nil, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "usage: za-gate --record | --check") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
}

func TestRunFlagParsingErrorsAndHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run(context.Background(), []string{"--does-not-exist"}, &stdout, &stderr); code != 2 {
		t.Fatalf("unknown flag exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "does-not-exist") {
		t.Fatalf("stderr = %q", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("help exit code = %d, want 0", code)
	}
	if !strings.Contains(stderr.String(), "-record") {
		t.Fatalf("help output = %q", stderr.String())
	}
}

func TestRunRejectsMissingTopologyAndCases(t *testing.T) {
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer

	code := Run(context.Background(), []string{"--record", "--topology", filepath.Join(dir, "missing.json")}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "load topology") {
		t.Fatalf("missing topology: code=%d stderr=%q", code, stderr.String())
	}

	stderr.Reset()
	topoPath := filepath.Join(dir, "topology.json")
	topo := `{
		"name": "run-test",
		"services": {"entry": {"addr": "127.0.0.1:1"}},
		"entry_points": [{"name": "main", "service": "entry", "method": "svc/M"}]
	}`
	if err := os.WriteFile(topoPath, []byte(topo), 0o644); err != nil {
		t.Fatal(err)
	}
	code = Run(context.Background(), []string{"--record", "--topology", topoPath, "--cases", filepath.Join(dir, "missing-cases.json")}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "read cases") {
		t.Fatalf("missing cases: code=%d stderr=%q", code, stderr.String())
	}

	stderr.Reset()
	casesPath := filepath.Join(dir, "cases.json")
	if err := os.WriteFile(casesPath, []byte(`[]`), 0o644); err != nil {
		t.Fatal(err)
	}
	code = Run(context.Background(), []string{"--record", "--topology", topoPath, "--cases", casesPath}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "no cases to run") {
		t.Fatalf("empty cases: code=%d stderr=%q", code, stderr.String())
	}

	stderr.Reset()
	badTopo := `{
		"name": "bad-service",
		"services": {"entry": {}},
		"entry_points": [{"name": "main", "service": "entry", "method": "svc/M"}]
	}`
	badTopoPath := filepath.Join(dir, "bad-topology.json")
	if err := os.WriteFile(badTopoPath, []byte(badTopo), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(casesPath, []byte(`[{"id":"c1"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	code = Run(context.Background(), []string{"--record", "--topology", badTopoPath, "--cases", casesPath}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "resolve topology") {
		t.Fatalf("bad service: code=%d stderr=%q", code, stderr.String())
	}
}

func TestPrintVerdictsWritesToProvidedStream(t *testing.T) {
	topo := &Topology{Edges: []Edge{
		{From: "checkout", To: "cart", Transport: "grpc", Surface: "downstream_http", Key: "cart svc.Cart/GetCart"},
	}}
	vs := []Verdict{
		{
			CaseID:   "c1",
			Surfaces: []string{"downstream_http"},
			Diffs:    []string{"[downstream_http] MISSING in candidate: cart svc.Cart/GetCart"},
		},
		{
			CaseID: "c2",
			Green:  true,
			AcceptedRemovals: []ExpectedRemoval{{
				Surface: "downstream_http", Key: "quote POST /getquote",
				Reason: " merged ", ReplacedBy: "in-process",
			}},
		},
	}
	var out bytes.Buffer
	printVerdicts(topo, vs, &out)
	got := out.String()
	for _, want := range []string{
		"FAIL c1  surfaces=[downstream_http]",
		"(edge checkout -> cart over grpc)",
		"PASS c2",
		"~ accepted removal: [downstream_http] quote POST /getquote",
		"reason: merged",
		"replaced by: in-process",
		"1/2 cases green",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("verdict output missing %q:\n%s", want, got)
		}
	}
}

func TestRunVersionFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--version"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("version exit code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if !strings.HasPrefix(stdout.String(), "zero-anything ") {
		t.Fatalf("version output = %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}
