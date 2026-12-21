package gate

// State observation: the fourth surface.
//
// Why this exists: responses, outbound calls and messages all describe what the system
// SAID. None of them describe what it PERSISTED. A repartition is precisely the change
// that moves state between services, so a merge can leave every response identical and
// still write the wrong row — or write it to the wrong store. That defect was invisible.
//
// The design problem is that a full dump is unusable in a diff: it contains every user's
// data, every timestamp, and grows without bound. Two decisions follow.
//
//  1. SCOPE. A state check is declared per case as a query, not a dump: "the cart for
//     user X", "the orders for user X". Anything not declared is not compared, so the
//     gate stays honest about what it did and did not look at.
//
//  2. NORMALISE, DON'T HASH. A hash is stable but tells a human nothing when it
//     differs — the report would say "state differs" and stop. Instead each declared
//     query yields an ordered list of (key, value) lines with noise masked, so a diff
//     names the field that changed. Hashing is available as a fallback for stores whose
//     output cannot be canonicalised, but it is not the default.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// StateCheck declares one piece of persisted state a case must leave correct.
type StateCheck struct {
	// Name identifies the check in verdicts.
	Name string `json:"name"`
	// Kind selects the probe: "redis" or "postgres".
	Kind string `json:"kind"`
	// Service names an entry in Topology.Services, used to find the container.
	Service string `json:"service,omitempty"`
	// Container is used when the store is not a declared service.
	Container string `json:"container,omitempty"`
	// Command is the probe itself, kind-specific:
	//   redis:    ["HGETALL", "cart:{{user}}"]        ({{user}} is substituted)
	//   postgres: ["-c", "SELECT ... WHERE user='{{user}}'"]
	Command []string `json:"command"`
	// Template says whether {{user}} substitution applies. Default true.
	Template *bool `json:"template,omitempty"`
}

// templateEnabled reports whether {{user}} should be substituted.
func (s StateCheck) templateEnabled() bool {
	return s.Template == nil || *s.Template
}

// container resolves which container to exec into.
func (s StateCheck) container(topo *Topology) (string, error) {
	if s.Container != "" {
		return s.Container, nil
	}
	if s.Service != "" {
		if svc, ok := topo.Services[s.Service]; ok && svc.Container != "" {
			return svc.Container, nil
		}
		return "", fmt.Errorf("state check %q: service %q has no container", s.Name, s.Service)
	}
	return "", fmt.Errorf("state check %q: neither container nor service declared", s.Name)
}

// probe runs one state check and returns canonical lines.
//
// Values are masked with the same noise rules as every other surface, so a generated id
// does not make the state look different on every run.
func (s StateCheck) probe(ctx context.Context, topo *Topology, userID string) ([]string, error) {
	ctr, err := s.container(topo)
	if err != nil {
		return nil, err
	}

	args := make([]string, 0, len(s.Command)+2)
	switch s.Kind {
	case "redis":
		// --no-raw keeps binary payloads as escaped text instead of a raw dump, and
		// dropping the numbered format means the value is the value rather than
		// "1) \"cart\"". Both matter for reading a diff.
		args = append(args, "exec", ctr, "redis-cli")
	case "postgres":
		// -t = tuples only, -A = unaligned, so the output is one line per row and
		// comparable without parsing psql's table decorations.
		pgUser, ok := pgUserOf(ctx, ctr)
		if !ok {
			return nil, fmt.Errorf("state check %q: cannot determine postgres user for %s", s.Name, ctr)
		}
		args = append(args, "exec", ctr, "psql", "-U", pgUser, "-t", "-A", "-F", "|")
	default:
		return nil, fmt.Errorf("state check %q: unknown kind %q", s.Name, s.Kind)
	}

	for _, c := range s.Command {
		if s.templateEnabled() {
			c = strings.ReplaceAll(c, "{{user}}", userID)
		}
		args = append(args, c)
	}

	out, err := runCmd(ctx, "docker", args...)
	if err != nil {
		return nil, fmt.Errorf("state check %q: %w", s.Name, err)
	}

	// The store's answer is the state. Strip the container's own noise (protobuf
	// length prefixes, control bytes) so the lines are diffable text.
	var lines []string
	for _, raw := range strings.Split(out, "\n") {
		line := normaliseStateLine(raw)
		if line == "" {
			continue
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		// Absence is a state too, and a repartition that stops writing entirely must
		// not look like "nothing to compare".
		lines = []string{"<empty>"}
	}
	sort.Strings(lines)
	return lines, nil
}

// normaliseStateLine makes one line of store output comparable.
//
// Non-printable bytes are escaped rather than dropped: a protobuf payload's length
// prefix is a byte, and silently removing it would make two different payloads look
// identical. UUIDs are masked because they are generated per run.
func normaliseStateLine(s string) string {
	s = strings.TrimRight(s, "\r")
	if strings.TrimSpace(s) == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t':
			b.WriteString("<TAB>")
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, "<%02x>", r)
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	out = uuidRe.ReplaceAllString(out, "<UUID>")
	return out
}

// pgUserOf finds the superuser a postgres container was created with, so the probe does
// not have to hard-code it.
func pgUserOf(ctx context.Context, container string) (string, bool) {
	out, err := runCmd(ctx, "docker", "inspect", container, "--format",
		"{{range .Config.Env}}{{println .}}{{end}}")
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "POSTGRES_USER="); ok && v != "" {
			return v, true
		}
	}
	// The demo images default to root.
	return "root", true
}

// stateSignals runs every declared state check for one case and turns the results into
// signals on the "state" surface.
func stateSignals(ctx context.Context, topo *Topology, userID string) []Signal {
	var sigs []Signal
	for _, chk := range topo.State {
		lines, err := chk.probe(ctx, topo, userID)
		key := "state." + chk.Name
		if err != nil {
			sigs = append(sigs, Signal{
				Surface: "state",
				Key:     key,
				Value:   "probe error: " + err.Error(),
			})
			continue
		}
		// JSON-encode so a diff shows one readable line per field rather than a blob.
		b, _ := json.Marshal(lines)
		sigs = append(sigs, Signal{
			Surface: "state",
			Key:     key,
			Value:   string(b),
		})
	}
	return sigs
}
