package gate

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// Consumer declares a consumer group whose progress is part of the contract.
//
// The gate observed producers from the beginning and consumers never, which is the same shape
// of blind spot as an undeclared edge. A message that is published and never processed trips
// nothing: the entry-point response is identical, every downstream edge fires, the topic holds
// the right bytes — and the order is never booked. Nothing fails, because nothing looks at the
// consumer.
//
// The observable is the group's committed offset. Comparing "did it advance" rather than
// "does the message exist" is the difference between SENT and APPLIED.
type Consumer struct {
	// Name identifies the check in verdicts.
	Name string `json:"name"`
	// Group is the Kafka consumer group id.
	Group string `json:"group"`
	// Topic is the topic the group consumes.
	Topic string `json:"topic"`
	// Container is the broker container that can answer the group query.
	Container string `json:"container"`
	// Command overrides the probe. Default:
	//   ["<kafka-bin>/kafka-consumer-groups.sh", "--bootstrap-server", <bootstrap>,
	//    "--describe", "--group", <group>]
	// The tool lives at an image-specific path (/opt/kafka/bin in the demo's image), so the
	// default is resolved against KafkaBin rather than guessed.
	Command []string `json:"command,omitempty"`
	// KafkaBin is the directory holding the CLI tools in Container. Default /opt/kafka/bin.
	KafkaBin string `json:"kafka_bin,omitempty"`
	// Bootstrap is the broker address as seen from inside Container. Default kafka:9092.
	// It must be the advertised listener: a broker advertising `kafka:9092` refuses
	// `localhost:9092` from inside its own container.
	Bootstrap string `json:"bootstrap,omitempty"`
}

// consumerOffset reads one group's committed offset for one topic partition.
//
// A fresh group reports "-" (no commit yet) rather than 0. That distinction matters: "-" means
// nothing has EVER been applied, which is exactly the state a broken consumer sits in, while 0
// means it committed and the topic is empty. Treating them as the same value would hide the
// failure this surface exists for.
func consumerOffset(ctx context.Context, topo *Topology, c Consumer) (string, error) {
	if c.Container == "" {
		return "", fmt.Errorf("consumer %q names no container", c.Name)
	}
	args := c.Command
	if len(args) == 0 {
		bin := c.KafkaBin
		if bin == "" {
			bin = "/opt/kafka/bin"
		}
		bootstrap := c.Bootstrap
		if bootstrap == "" {
			bootstrap = "kafka:9092"
		}
		args = []string{
			bin + "/kafka-consumer-groups.sh",
			"--bootstrap-server", bootstrap,
			"--describe", "--group", c.Group,
		}
	}
	full := append([]string{"exec", c.Container}, args...)
	out, err := exec.CommandContext(ctx, "docker", full...).CombinedOutput()
	text := string(out)
	if err != nil && !strings.Contains(text, "CURRENT-OFFSET") {
		return "", fmt.Errorf("query group %s: %w: %s", c.Group, err, firstLines(text, 3))
	}

	// The tool prints per-partition rows; take the offset for the declared topic.
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || f[0] != c.Group || f[1] != c.Topic {
			continue
		}
		return f[3], nil
	}
	return "", fmt.Errorf("group %s has no row for topic %s", c.Group, c.Topic)
}

// consumerSignals records whether each declared group advanced for this case.
//
// The signal value is deliberately the LAG, not the absolute offset. An absolute offset is
// monotonic: replay the same case and the baseline can never match again, which would make the
// surface useless for re-runs. What is stable across runs is how far the group moved for THIS
// case's message — 1 means "the order was applied once", 0 means "published and never
// processed".
//
// A boolean would be simpler and worse: it cannot tell "applied this case's message" from
// "drained an earlier backlog and then stalled", which is exactly the state a broken consumer
// sits in.
func consumerSignals(ctx context.Context, topo *Topology, before map[string]string) []Signal {
	if len(topo.Consumers) == 0 {
		return nil
	}
	var out []Signal
	for _, c := range topo.Consumers {
		now, err := consumerOffset(ctx, topo, c)
		if err != nil {
			out = append(out, Signal{
				Surface: "consumer",
				Key:     c.Name,
				Value:   "error: " + err.Error(),
			})
			continue
		}
		was := before[c.Name]
		lag, ok := consumerLag(was, now)
		switch {
		case !ok:
			// "-" (never committed) or an unparseable value. Report it verbatim: a group that
			// has never committed is a real observation, not a missing one.
			out = append(out, Signal{
				Surface: "consumer",
				Key:     c.Name,
				Value:   fmt.Sprintf("advanced=? (%s -> %s)", was, now),
			})
		default:
			out = append(out, Signal{
				Surface: "consumer",
				Key:     c.Name,
				Value:   fmt.Sprintf("advanced %d messages", lag),
			})
		}
	}
	return out
}

// consumerOffsets snapshots every declared group before a case runs.
func consumerOffsets(ctx context.Context, topo *Topology) map[string]string {
	out := map[string]string{}
	for _, c := range topo.Consumers {
		v, err := consumerOffset(ctx, topo, c)
		if err != nil {
			v = "?" + err.Error()
		}
		out[c.Name] = v
	}
	return out
}

// lags reports the numeric difference between before and after for one case, which is what
// turns the raw offsets into the sentence "this case's message was applied" or "it was not".
func consumerLag(before, after string) (int64, bool) {
	b, err1 := strconv.ParseInt(before, 10, 64)
	a, err2 := strconv.ParseInt(after, 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return a - b, true
}

func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, " | ")
}

// ensure json stays referenced if the file evolves; the signal value is a plain string today.
var _ = json.Marshal
