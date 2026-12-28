package double

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRunValidationErrorsReturnCodes(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), nil, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "--journal is required") {
		t.Fatalf("missing journal: code=%d stderr=%q", code, stderr.String())
	}

	stderr.Reset()
	code = Run(context.Background(), []string{"--kind", "cart", "--journal", "journal.jsonl"}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "--upstream is required for the cart gRPC double") {
		t.Fatalf("missing upstream: code=%d stderr=%q", code, stderr.String())
	}

	stderr.Reset()
	code = Run(context.Background(), []string{"--kind", "email", "--journal", "journal.jsonl", "--listen", "bad-address"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("bad listen address: code=%d stderr=%q", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
}

func TestRunFlagErrorsAndHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run(context.Background(), []string{"--nope"}, &stdout, &stderr); code != 2 {
		t.Fatalf("unknown flag code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "nope") {
		t.Fatalf("stderr = %q", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("help code = %d, want 0", code)
	}
	if !strings.Contains(stderr.String(), "journal") {
		t.Fatalf("help output = %q", stderr.String())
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
