package gate

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeStateDocker writes a docker shim that answers `inspect` and `exec` from env.
func fakeStateDocker(t *testing.T) (logPath string) {
	t.Helper()
	dir := t.TempDir()
	logPath = filepath.Join(dir, "calls.log")
	script := filepath.Join(dir, "docker")
	body := `#!/usr/bin/env bash
set -u
if [ -n "${FAKE_STATE_LOG:-}" ]; then
  printf '%s\n' "$*" >> "$FAKE_STATE_LOG"
fi
if [ "${1:-}" = "inspect" ]; then
  printf '%s' "${FAKE_INSPECT_OUT:-}"
  exit "${FAKE_INSPECT_EXIT:-0}"
fi
printf '%s' "${FAKE_EXEC_OUT:-}"
exit "${FAKE_EXEC_EXIT:-0}"
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write fake docker: %v", err)
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available for docker shim")
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_STATE_LOG", logPath)
	t.Setenv("FAKE_INSPECT_OUT", "POSTGRES_USER=astronomy\n")
	t.Setenv("FAKE_INSPECT_EXIT", "0")
	t.Setenv("FAKE_EXEC_OUT", "")
	t.Setenv("FAKE_EXEC_EXIT", "0")
	return logPath
}

func TestPgUserOf(t *testing.T) {
	fakeStateDocker(t)
	if got, ok := pgUserOf(context.Background(), "postgres"); !ok || got != "astronomy" {
		t.Fatalf("pgUserOf = %q, %v", got, ok)
	}
	t.Setenv("FAKE_INSPECT_OUT", "OTHER=1\n")
	if got, ok := pgUserOf(context.Background(), "postgres"); !ok || got != "root" {
		t.Fatalf("pgUserOf default = %q, %v", got, ok)
	}
	t.Setenv("FAKE_INSPECT_EXIT", "1")
	if _, ok := pgUserOf(context.Background(), "postgres"); ok {
		t.Fatal("pgUserOf succeeded with failing inspect")
	}
}

func TestStateCheckProbeRedisAndPostgres(t *testing.T) {
	logPath := fakeStateDocker(t)
	topo := &Topology{Services: map[string]Service{"cart": {Container: "valkey-cart"}}}

	redis := StateCheck{Name: "cart", Kind: "redis", Service: "cart",
		Command: []string{"HGETALL", "cart:{{user}}"}}
	t.Setenv("FAKE_EXEC_OUT", "b\n"+"550e8400-e29b-41d4-a716-446655440000\n"+"a\tb\n\n")
	lines, err := redis.probe(context.Background(), topo, "u1")
	if err != nil {
		t.Fatalf("redis probe: %v", err)
	}
	want := []string{"<UUID>", "a<TAB>b", "b"}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Fatalf("redis lines = %v, want %v", lines, want)
	}
	logged, _ := os.ReadFile(logPath)
	if !strings.Contains(string(logged), "exec valkey-cart redis-cli HGETALL cart:u1") {
		t.Fatalf("redis docker args = %s", logged)
	}

	off := false
	pg := StateCheck{Name: "orders", Kind: "postgres", Container: "postgres",
		Command: []string{"-c", "SELECT 1 WHERE '{{user}}'='u2'"}, Template: &off}
	t.Setenv("FAKE_EXEC_OUT", "\n")
	lines, err = pg.probe(context.Background(), topo, "ignored")
	if err != nil || len(lines) != 1 || lines[0] != "<empty>" {
		t.Fatalf("postgres empty probe = %v, %v", lines, err)
	}
	logged, _ = os.ReadFile(logPath)
	if !strings.Contains(string(logged), "exec postgres psql -U astronomy -t -A -F | -c SELECT 1 WHERE '{{user}}'='u2'") {
		t.Fatalf("postgres docker args = %s", logged)
	}
}

func TestStateCheckProbeErrors(t *testing.T) {
	fakeStateDocker(t)
	topo := &Topology{Services: map[string]Service{"cart": {Container: "valkey-cart"}}}

	if _, err := (StateCheck{Name: "bad", Kind: "mysql", Container: "db"}).probe(context.Background(), topo, "u"); err == nil ||
		!strings.Contains(err.Error(), "unknown kind") {
		t.Fatalf("unknown kind error = %v", err)
	}
	if _, err := (StateCheck{Name: "bad", Kind: "redis"}).probe(context.Background(), topo, "u"); err == nil ||
		!strings.Contains(err.Error(), "neither container nor service") {
		t.Fatalf("missing container error = %v", err)
	}
	t.Setenv("FAKE_INSPECT_OUT", "OTHER=1\n")
	t.Setenv("FAKE_INSPECT_EXIT", "1")
	if _, err := (StateCheck{Name: "pg", Kind: "postgres", Container: "postgres"}).probe(context.Background(), topo, "u"); err == nil ||
		!strings.Contains(err.Error(), "cannot determine postgres user") {
		t.Fatalf("pg inspect error = %v", err)
	}

	t.Setenv("FAKE_INSPECT_EXIT", "0")
	t.Setenv("FAKE_INSPECT_OUT", "POSTGRES_USER=pg\n")
	t.Setenv("FAKE_EXEC_EXIT", "1")
	if _, err := (StateCheck{Name: "r", Kind: "redis", Container: "valkey"}).probe(context.Background(), topo, "u"); err == nil ||
		!strings.Contains(err.Error(), `state check "r"`) {
		t.Fatalf("exec error = %v", err)
	}
}

func TestStateSignalsEncodesLinesAndErrors(t *testing.T) {
	fakeStateDocker(t)
	t.Setenv("FAKE_EXEC_OUT", "line1\nline2\n")
	topo := &Topology{
		State: []StateCheck{
			{Name: "good", Kind: "redis", Container: "valkey", Command: []string{"HGETALL", "{{user}}"}},
			{Name: "bad", Kind: "unknown", Container: "db"},
		},
	}
	sigs := stateSignals(context.Background(), topo, "u1")
	if len(sigs) != 2 {
		t.Fatalf("signals = %+v", sigs)
	}
	if sigs[0].Surface != "state" || sigs[0].Key != "state.good" {
		t.Fatalf("good signal = %+v", sigs[0])
	}
	var got []string
	if err := json.Unmarshal([]byte(sigs[0].Value), &got); err != nil || len(got) != 2 || got[0] != "line1" || got[1] != "line2" {
		t.Fatalf("good signal value = %q (%v)", sigs[0].Value, err)
	}
	if !strings.HasPrefix(sigs[1].Value, "probe error: ") {
		t.Fatalf("bad signal = %+v", sigs[1])
	}
}
