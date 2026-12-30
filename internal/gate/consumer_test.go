package gate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDocker installs a docker executable in a temp PATH that returns configurable
// output and records its arguments. Tests that use it never touch a real daemon.
func fakeDocker(t *testing.T) (dir, logPath, outPath string) {
	t.Helper()
	dir = t.TempDir()
	logPath = filepath.Join(dir, "calls.log")
	outPath = filepath.Join(dir, "output.txt")
	script := filepath.Join(dir, "docker")
	body := `#!/usr/bin/env bash
set -u
if [ -n "${FAKE_DOCKER_LOG:-}" ]; then
  printf '%s\n' "$*" >> "$FAKE_DOCKER_LOG"
fi
if [ -n "${FAKE_DOCKER_OUT:-}" ] && [ -f "$FAKE_DOCKER_OUT" ]; then
  cat "$FAKE_DOCKER_OUT"
fi
exit "${FAKE_DOCKER_EXIT:-0}"
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write fake docker: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_DOCKER_LOG", logPath)
	t.Setenv("FAKE_DOCKER_OUT", outPath)
	t.Setenv("FAKE_DOCKER_EXIT", "0")
	return dir, logPath, outPath
}

func TestConsumerOffsetErrorsAndParsesRows(t *testing.T) {
	_, _, outPath := fakeDocker(t)
	topo := &Topology{}
	if _, err := consumerOffset(context.Background(), topo, Consumer{Name: "c"}); err == nil || !strings.Contains(err.Error(), "names no container") {
		t.Fatalf("missing container error = %v", err)
	}

	header := "GROUP TOPIC PARTITION CURRENT-OFFSET LOG-END-OFFSET LAG\n"
	row := "accounting orders 0 5 5 0 consumer-1 host client\n"
	if err := os.WriteFile(outPath, []byte(header+row), 0o644); err != nil {
		t.Fatal(err)
	}
	c := Consumer{Name: "orders", Group: "accounting", Topic: "orders", Container: "kafka"}
	got, err := consumerOffset(context.Background(), topo, c)
	if err != nil || got != "5" {
		t.Fatalf("offset = %q, %v; want 5", got, err)
	}

	// Non-zero exit is tolerated when the CLI still printed a parseable table.
	t.Setenv("FAKE_DOCKER_EXIT", "1")
	if got, err := consumerOffset(context.Background(), topo, c); err != nil || got != "5" {
		t.Fatalf("offset with nonzero exit and CURRENT-OFFSET = %q, %v", got, err)
	}

	// Error without any table is surfaced with the first lines of output.
	if err := os.WriteFile(outPath, []byte("boom\nsecond line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := consumerOffset(context.Background(), topo, c); err == nil || !strings.Contains(err.Error(), "boom | second line") {
		t.Fatalf("error output = %v", err)
	}

	// A table without the requested topic is an explicit error, not an empty offset.
	t.Setenv("FAKE_DOCKER_EXIT", "0")
	if err := os.WriteFile(outPath, []byte(header), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := consumerOffset(context.Background(), topo, c); err == nil || !strings.Contains(err.Error(), "has no row for topic orders") {
		t.Fatalf("missing row error = %v", err)
	}
}

func TestConsumerOffsetCommandTranslation(t *testing.T) {
	_, logPath, outPath := fakeDocker(t)
	row := "g orders 0 7 7 0 consumer-1 host client\n"
	if err := os.WriteFile(outPath, []byte(row), 0o644); err != nil {
		t.Fatal(err)
	}
	topo := &Topology{}

	c := Consumer{Name: "custom", Group: "g", Topic: "orders", Container: "kafka",
		Command: []string{"custom-cli", "--group", "g"}}
	if _, err := consumerOffset(context.Background(), topo, c); err != nil {
		t.Fatalf("custom command: %v", err)
	}
	c = Consumer{Name: "bin", Group: "g", Topic: "orders", Container: "kafka",
		KafkaBin: "/bin", Bootstrap: "broker:1234"}
	if _, err := consumerOffset(context.Background(), topo, c); err != nil {
		t.Fatalf("bin override: %v", err)
	}
	c = Consumer{Name: "defaults", Group: "g", Topic: "orders", Container: "kafka"}
	if _, err := consumerOffset(context.Background(), topo, c); err != nil {
		t.Fatalf("default command: %v", err)
	}

	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(logged)
	for _, want := range []string{
		"exec kafka custom-cli --group g",
		"exec kafka /bin/kafka-consumer-groups.sh --bootstrap-server broker:1234 --describe --group g",
		"exec kafka /opt/kafka/bin/kafka-consumer-groups.sh --bootstrap-server kafka:9092 --describe --group g",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("docker calls missing %q:\n%s", want, text)
		}
	}
}

func TestConsumerSignalsAndOffsets(t *testing.T) {
	_, _, outPath := fakeDocker(t)
	topo := &Topology{}
	if got := consumerSignals(context.Background(), topo, map[string]string{}); got != nil {
		t.Fatalf("no consumers signals = %v, want nil", got)
	}
	if got := consumerOffsets(context.Background(), topo); len(got) != 0 {
		t.Fatalf("no consumers offsets = %v", got)
	}

	topo.Consumers = []Consumer{{Name: "orders", Group: "accounting", Topic: "orders", Container: "kafka"}}
	if err := os.WriteFile(outPath, []byte("accounting orders 0 6 6 0 c h cl\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := consumerOffsets(context.Background(), topo); got["orders"] != "6" {
		t.Fatalf("offsets = %v, want orders=6", got)
	}
	signals := consumerSignals(context.Background(), topo, map[string]string{"orders": "5"})
	if len(signals) != 1 || signals[0].Surface != "consumer" || signals[0].Key != "orders" ||
		signals[0].Value != "advanced 1 messages" {
		t.Fatalf("advance signals = %+v", signals)
	}
	signals = consumerSignals(context.Background(), topo, map[string]string{"orders": "-"})
	if len(signals) != 1 || signals[0].Value != "advanced=? (- -> 6)" {
		t.Fatalf("never-committed signals = %+v", signals)
	}

	if err := os.WriteFile(outPath, []byte("boom\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_DOCKER_EXIT", "1")
	signals = consumerSignals(context.Background(), topo, map[string]string{"orders": "5"})
	if len(signals) != 1 || !strings.HasPrefix(signals[0].Value, "error: query group accounting") {
		t.Fatalf("error signals = %+v", signals)
	}
	if got := consumerOffsets(context.Background(), topo); !strings.HasPrefix(got["orders"], "?query group accounting") {
		t.Fatalf("error offsets = %v", got)
	}
}
