package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func TestRunProbestreamValidationErrors(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantSub string
	}{
		{name: "missing addr and method", args: nil, wantSub: "usage: za-probestream"},
		{name: "unknown flag", args: []string{"--bogus"}, wantSub: "bogus"},
		{name: "missing encode inputs", args: []string{"-addr", "127.0.0.1:1", "-method", "svc/M"}, wantSub: "-request-msg, -import-path and -proto are required"},
		{name: "invalid raw hex", args: []string{"-addr", "127.0.0.1:1", "-method", "svc/M", "-raw-hex", "zz"}, wantSub: "decode -raw-hex"},
		{name: "encode failure", args: []string{"-addr", "127.0.0.1:1", "-method", "svc/M", "-request-msg", "svc.M", "-import-path", "/nonexistent", "-proto", "missing.proto"}, wantSub: "encode request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run(context.Background(), tt.args, &stdout, &stderr)
			if code != 2 {
				t.Fatalf("exit code = %d, want 2; stderr=%q", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tt.wantSub) {
				t.Fatalf("stderr = %q, want substring %q", stderr.String(), tt.wantSub)
			}
		})
	}
}

func TestRunProbestreamHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--help"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("help exit code = %d, want 0", code)
	}
	if !strings.Contains(stderr.String(), "-addr") {
		t.Fatalf("help output = %q", stderr.String())
	}
}

func TestRunProbestreamProbeFailure(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{
		"-addr", "127.0.0.1:1",
		"-method", "svc.S/M",
		"-raw-hex", "00",
		"-timeout", "200ms",
	}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2; stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "probe:") {
		t.Fatalf("stderr = %q, want probe error", stderr.String())
	}
}

func TestRunProbestreamLargerTimeoutStillFailsFastOnClosedPort(t *testing.T) {
	// A closed loopback port refuses immediately; ensure the timeout flag is accepted and
	// does not turn a connection error into a hang.
	start := time.Now()
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{
		"-addr", "127.0.0.1:1",
		"-method", "svc.S/M",
		"-raw-hex", "00",
		"-timeout", "1s",
	}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("probe took %v for a closed port", elapsed)
	}
}

func TestRunVersionFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--version"}, &stdout, &stderr)
	if code != 0 || !strings.HasPrefix(stdout.String(), "zero-anything ") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}
