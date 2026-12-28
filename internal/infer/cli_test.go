package infer

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunOnEmptyRootWritesDraftArtifacts(t *testing.T) {
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{root}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "loaded 0 sample(s)") {
		t.Fatalf("stdout missing sample count: %q", stdout.String())
	}
	for _, name := range []string{"inferred.api", "inferred.proto", "review.json"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("missing output %s: %v", name, err)
		}
	}
}

func TestRunApplyReviewErrors(t *testing.T) {
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{root, "--apply"}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "read review sheet") {
		t.Fatalf("missing review: code=%d stderr=%q", code, stderr.String())
	}

	if err := os.WriteFile(filepath.Join(root, "review.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{root, "--apply"}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "parse review sheet") {
		t.Fatalf("invalid review: code=%d stderr=%q", code, stderr.String())
	}
}

func TestRunApplyReviewSuccess(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "review.json"), []byte(`{"answers":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{root, "--apply"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "applied review: 0 field(s) changed") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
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
}
