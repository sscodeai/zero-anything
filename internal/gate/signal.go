// Command gate runs black-box behavioural parity on the checkout chain.
//
// It sends a recorded request set at a gRPC entry point and captures three
// classes of signal:
//
//  1. the gRPC response at the entry point (canonicalised JSON, known-noise
//     fields masked)
//  2. the outbound HTTP edges the chain makes (shipping quote, confirmation
//     mail)
//  3. the order-events message published to Kafka (protobuf fingerprint)
//
// A run is green only when every captured signal matches the baseline exactly.
// Anything else exits non-zero and names the surface and the edge that diverged.
package gate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Signal is one observed piece of behaviour. Surface+Key identify which edge it
// came from; Value is the canonical payload compared between runs.
type Signal struct {
	Surface string `json:"surface"` // response | downstream_http | kafka
	Key     string `json:"key"`
	Value   string `json:"value"`
}

// Observation is the full record of one gated run.
type Observation struct {
	CaseID  string   `json:"case_id"`
	Signals []Signal `json:"signals"`
}

// noiseFields are the fields whose values legitimately differ between two
// identical requests. Measured empirically: five runs of the unmodified chain
// differed in exactly the order id and the tracking id, and nothing else (see
// TOPOLOGY.md). Both spellings appear because the demo mixes camelCase protobuf
// JSON with snake_case mail payloads.
var noiseFields = []string{
	"orderId", "order_id",
	"shippingTrackingId", "shipping_tracking_id",
	"transactionId", "transaction_id",
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// protoDir holds demo.proto, resolved relative to the repo layout.
const protoDir = "opentelemetry-demo/pb"

// canonicalJSON re-encodes a JSON document with sorted keys and masks every
// known-noise field. Masking replaces the value but keeps the key, so a field
// that disappears still reads as a structural difference rather than a masked
// one.
func canonicalJSON(raw []byte) (string, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return "", fmt.Errorf("decode json: %w", err)
	}
	out, err := json.Marshal(maskNoise(v))
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func maskNoise(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if isNoiseField(k) {
				out[k] = "<UUID>"
				continue
			}
			out[k] = maskNoise(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = maskNoise(val)
		}
		return out
	default:
		return v
	}
}

func isNoiseField(k string) bool {
	for _, f := range noiseFields {
		if k == f {
			return true
		}
	}
	return false
}

// fingerprint is a stable short hash of a payload.
func fingerprint(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

// Diff compares a baseline against a candidate and returns one line per
// divergence, each tagged with the surface responsible.
func Diff(base, cand Observation) []string {
	type bucket struct {
		base map[string]string
		cand map[string]string
	}
	buckets := map[string]*bucket{}
	get := func(surface string) *bucket {
		if b, ok := buckets[surface]; ok {
			return b
		}
		b := &bucket{base: map[string]string{}, cand: map[string]string{}}
		buckets[surface] = b
		return b
	}
	for _, s := range base.Signals {
		get(s.Surface).base[s.Key] = s.Value
	}
	for _, s := range cand.Signals {
		get(s.Surface).cand[s.Key] = s.Value
	}

	surfaces := make([]string, 0, len(buckets))
	for s := range buckets {
		surfaces = append(surfaces, s)
	}
	sort.Strings(surfaces)

	var diffs []string
	for _, surface := range surfaces {
		b := buckets[surface]
		keys := map[string]struct{}{}
		for k := range b.base {
			keys[k] = struct{}{}
		}
		for k := range b.cand {
			keys[k] = struct{}{}
		}
		ordered := make([]string, 0, len(keys))
		for k := range keys {
			ordered = append(ordered, k)
		}
		sort.Strings(ordered)

		for _, k := range ordered {
			bv, inBase := b.base[k]
			cv, inCand := b.cand[k]
			switch {
			case !inCand:
				diffs = append(diffs, fmt.Sprintf("[%s] MISSING in candidate: %s", surface, k))
			case !inBase:
				diffs = append(diffs, fmt.Sprintf("[%s] EXTRA in candidate: %s", surface, k))
			case bv != cv:
				diffs = append(diffs, fmt.Sprintf("[%s] CHANGED %s\n    base: %s\n    cand: %s",
					surface, k, truncate(bv, 300), truncate(cv, 300)))
			}
		}
	}
	return diffs
}

// truncate keeps both ends of a long value. A tail-only cut hides the field
// that actually changed when the divergence sits at the end of the payload,
// which is exactly where the mail body puts the delivery result.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	head := n / 2
	tail := n - head
	return s[:head] + "\n    ...\n    " + s[len(s)-tail:]
}

// Verdict is the machine-readable outcome written to verdict.json.
//
// Diffs holds the failures that decide the verdict. AcceptedRemovals holds
// internal edges the run declared would disappear; they are reported so a human
// can see the boundary that moved, but they do not fail the run.
type Verdict struct {
	CaseID           string            `json:"case_id"`
	Green            bool              `json:"green"`
	Surfaces         []string          `json:"surfaces_diverged"`
	Diffs            []string          `json:"diffs,omitempty"`
	AcceptedRemovals []ExpectedRemoval `json:"accepted_removals,omitempty"`
}

// surfacesOf lists the distinct surfaces named in a diff set.
func surfacesOf(diffs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range diffs {
		if !strings.HasPrefix(d, "[") {
			continue
		}
		end := strings.Index(d, "]")
		if end <= 1 {
			continue
		}
		s := d[1:end]
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// surfaceList renders the distinct surfaces present in one observation, for the
// record-time log line.
func surfaceList(o Observation) string {
	seen := map[string]bool{}
	var out []string
	for _, s := range o.Signals {
		if !seen[s.Surface] {
			seen[s.Surface] = true
			out = append(out, s.Surface)
		}
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// thinSurfaces reports surfaces that did not appear in EVERY case.
//
// The per-case requirement is the point. An earlier version only asked whether a surface
// appeared anywhere in the run, which passed a baseline where two of three cases had no
// kafka signal at all — and that baseline later made the candidate look wrong (its signals
// showed up as EXTRA) for a defect that lived in the recording.
//
// A surface that sometimes appears is worse than one that never does: the run reports
// green at record time and the blame lands on the candidate later.
func thinSurfaces(obs []Observation, want string) []string {
	missing := map[string]bool{}
	for _, o := range obs {
		present := map[string]bool{}
		for _, s := range o.Signals {
			present[s.Surface] = true
		}
		for _, w := range strings.Split(want, ",") {
			w = strings.TrimSpace(w)
			if w == "" {
				continue
			}
			if !present[w] {
				missing[fmt.Sprintf("%s (case %s)", w, o.CaseID)] = true
			}
		}
	}
	out := make([]string, 0, len(missing))
	for m := range missing {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}
