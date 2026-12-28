package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

func demoDescPathForTypebench(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "testdata", "demo.desc"))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunTypebenchSuccess(t *testing.T) {
	desc := demoDescPathForTypebench(t)
	t.Chdir(t.TempDir())
	if err := os.Mkdir("out", 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{desc}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr=%q", code, stderr.String())
	}
	for _, want := range []string{"corpus:", "=== accuracy", "=== misses", "=== undecided"} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("stdout missing %q: %s", want, stdout.String())
		}
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	b, err := os.ReadFile("out/typebench.json")
	if err != nil {
		t.Fatalf("benchmark output missing: %v", err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatalf("benchmark output invalid JSON: %v", err)
	}
	if len(rows) == 0 {
		t.Fatalf("benchmark output has no rows: %s", b)
	}
}

func TestRunTypebenchErrors(t *testing.T) {
	t.Run("missing descriptor", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{filepath.Join(t.TempDir(), "missing.desc")}, &stdout, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "read descriptor") {
			t.Fatalf("code=%d stderr=%q", code, stderr.String())
		}
	})

	t.Run("descriptor without numeric fields", func(t *testing.T) {
		b, err := proto.Marshal(&descriptorpb.FileDescriptorSet{})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "empty.desc")
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{path}, &stdout, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "no numeric fields") {
			t.Fatalf("code=%d stderr=%q", code, stderr.String())
		}
	})

	t.Run("write failure when out directory is absent", func(t *testing.T) {
		desc := demoDescPathForTypebench(t)
		t.Chdir(t.TempDir())
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{desc}, &stdout, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "write out/typebench.json") {
			t.Fatalf("code=%d stderr=%q", code, stderr.String())
		}
	})
}

func TestSampleForReturnsObservations(t *testing.T) {
	for _, kind := range []string{"int32", "int64", "uint32", "uint64", "double", "float", "sint32", "sint64", "fixed32", "fixed64", "other"} {
		if got := sampleFor(kind); len(got) == 0 {
			t.Errorf("sampleFor(%q) returned no observations", kind)
		}
	}
}

func TestSortedKeys(t *testing.T) {
	got := sortedKeys(map[string]int{"b": 2, "a": 1})
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("sortedKeys = %v", got)
	}
}

func TestRunVersionFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--version"}, &stdout, &stderr)
	if code != 0 || !strings.HasPrefix(stdout.String(), "zero-anything ") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}
