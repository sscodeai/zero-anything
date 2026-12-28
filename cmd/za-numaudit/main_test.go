package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sscodeai/zero-anything/internal/descread"
)

func demoDescPath(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "testdata", "demo.desc"))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func writeObservations(t *testing.T, field string, raw []string) string {
	t.Helper()
	type observation struct {
		Field string   `json:"field"`
		Raw   []string `json:"raw"`
	}
	b, err := json.Marshal([]observation{{Field: field, Raw: raw}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "numvalues.json")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunSuccessWritesReport(t *testing.T) {
	desc := demoDescPath(t)
	values := writeObservations(t, "units", []string{`"101"`})
	t.Chdir(t.TempDir())
	if err := os.Mkdir("out", 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{desc, values}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "numeric fields compared:") || !strings.Contains(stdout.String(), "wrote out/numaudit.json") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	b, err := os.ReadFile("out/numaudit.json")
	if err != nil {
		t.Fatalf("report not written: %v", err)
	}
	var report struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(b, &report); err != nil {
		t.Fatalf("report is not JSON: %v", err)
	}
	if report.Total == 0 {
		t.Fatalf("report has no compared fields: %s", b)
	}
}

func TestRunErrorPaths(t *testing.T) {
	desc := demoDescPath(t)
	values := writeObservations(t, "units", []string{`"101"`})

	t.Run("missing descriptor", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{filepath.Join(t.TempDir(), "missing.desc"), values}, &stdout, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "read descriptor") {
			t.Fatalf("code=%d stderr=%q", code, stderr.String())
		}
	})

	t.Run("missing observations", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{desc, filepath.Join(t.TempDir(), "missing.json")}, &stdout, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "read observations") {
			t.Fatalf("code=%d stderr=%q", code, stderr.String())
		}
	})

	t.Run("invalid observations json", func(t *testing.T) {
		bad := filepath.Join(t.TempDir(), "bad.json")
		if err := os.WriteFile(bad, []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{desc, bad}, &stdout, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "read observations") {
			t.Fatalf("code=%d stderr=%q", code, stderr.String())
		}
	})

	t.Run("no observations", func(t *testing.T) {
		empty := filepath.Join(t.TempDir(), "empty.json")
		if err := os.WriteFile(empty, []byte("[]"), 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{desc, empty}, &stdout, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "no observations") {
			t.Fatalf("code=%d stderr=%q", code, stderr.String())
		}
	})

	t.Run("write failure when out directory is absent", func(t *testing.T) {
		t.Chdir(t.TempDir())
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{desc, values}, &stdout, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "write:") {
			t.Fatalf("code=%d stderr=%q", code, stderr.String())
		}
	})
}

func TestDemoDescriptorHasFieldsForTest(t *testing.T) {
	truth, err := descread.NumericFields(demoDescPath(t))
	if err != nil {
		t.Fatalf("NumericFields: %v", err)
	}
	if truth["units"] == "" {
		t.Fatalf("demo descriptor missing units field: %v", truth)
	}
}

func TestRunVersionFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--version"}, &stdout, &stderr)
	if code != 0 || !strings.HasPrefix(stdout.String(), "zero-anything ") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}
