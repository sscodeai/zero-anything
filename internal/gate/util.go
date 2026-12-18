package gate

import (
	"context"
	"os/exec"
	"strings"
)

// runCmd runs a command and returns trimmed stdout.
func runCmd(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out)), err
}

// lastPort pulls the host port out of a `docker port` line such as
// "0.0.0.0:32790" or "0.0.0.0:32790\n[::]:32790". IPv6 lines are skipped
// because the harness talks to IPv4 loopback.
func lastPort(out string) string {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}
		i := strings.LastIndex(line, ":")
		if i < 0 || i == len(line)-1 {
			continue
		}
		return "127.0.0.1:" + line[i+1:]
	}
	return ""
}
