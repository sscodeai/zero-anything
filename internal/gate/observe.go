package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Chain resolves the live endpoints of the running demo.
type Chain struct {
	Checkout    string // host:port, gRPC entry point
	Cart        string // host:port, gRPC
	JournalPath string // JSONL journal written by the HTTP doubles
	KafkaCtr    string
	KafkaTopic  string
}

// Request is one recorded input.
//
// The generic fields describe WHAT to drive; Payload is the body. The legacy
// CartItems/PlaceOrder fields are kept because the existing fixtures use them, but a
// new case should use EntryPoint + Payload so a case file can describe any system.
type Request struct {
	ID string `json:"id"`

	// EntryPoint names a declared entry point. Empty means the topology's default,
	// which is what every existing case relies on.
	EntryPoint string `json:"entry_point,omitempty"`

	// Payload is the request body sent to the entry point.
	Payload json.RawMessage `json:"payload,omitempty"`

	// Steps drives SEVERAL entry points inside one case window. A real scenario is
	// rarely one call: place an order, then read the order back. Judging those as two
	// independent cases misses the property that matters — that the second call sees
	// what the first one wrote — because each case resets state and records its own
	// baseline.
	//
	// When Steps is non-empty, EntryPoint and Payload are ignored. Every step runs in
	// order, each response becomes its own signal keyed by the step name, and the edge /
	// Kafka / state signals are collected once for the whole window.
	Steps []Step `json:"steps,omitempty"`

	// Setup describes state to establish before the call (a cart pre-state here).
	Setup []SetupStep `json:"setup,omitempty"`

	// Note is for humans.
	Note string `json:"note,omitempty"`

	// --- legacy shape, kept so existing fixtures keep working ---

	UserID     string          `json:"user_id,omitempty"`
	CartItems  []CartItem      `json:"cart_items,omitempty"`
	PlaceOrder json.RawMessage `json:"place_order,omitempty"`
}

// Step is one entry-point call inside a multi-entry-point case.
type Step struct {
	// Name identifies the step in signal keys, so a divergence reads
	// "grpc.step.read-order" rather than an index.
	Name string `json:"name"`
	// EntryPoint names a declared entry point (empty = topology default).
	EntryPoint string `json:"entry_point,omitempty"`
	// Payload is the request body.
	Payload json.RawMessage `json:"payload,omitempty"`
	// Setup runs before this step only, which is how a scenario expresses
	// "call A, then set up state, then call B".
	Setup []SetupStep `json:"setup,omitempty"`
}

// SetupStep is one state change applied before the gated call.
type SetupStep struct {
	// Kind is "grpc" today; the shape is left open for other setup transports.
	Kind string `json:"kind"`
	// Service and Method name the RPC to call, e.g. cart / oteldemo.CartService/AddItem.
	Service string `json:"service"`
	Method  string `json:"method"`
	// Body is the request payload.
	Body json.RawMessage `json:"body"`
}

// CartItem is one legacy request item carrying a product id and quantity.
type CartItem struct {
	ProductID string `json:"product_id"`
	Quantity  int    `json:"quantity"`
}

// Observe runs one request against the live system and collects every signal we can
// attribute to it. Failures here are harness failures, not parity failures.
//
// The journal is delimited per case by a marker the READER writes, because a shared
// append-only file plus truncation lets the previous case's in-flight call land inside
// this one's window (see journal.go).
func Observe(ctx context.Context, topo *Topology, ch Chain, req Request) (Observation, error) {
	obs := Observation{CaseID: req.ID}

	// Establish the pre-condition. The generic path uses declared setup steps; the
	// legacy path resets and fills the cart, because the existing fixtures predate
	// the generic shape.
	if len(req.Setup) > 0 {
		for _, st := range req.Setup {
			if err := runSetup(ctx, topo, st); err != nil {
				return obs, fmt.Errorf("setup %s %s: %w", st.Service, st.Method, err)
			}
		}
	} else if req.UserID != "" || len(req.CartItems) > 0 {
		if err := resetCart(ctx, ch, req.UserID); err != nil {
			return obs, fmt.Errorf("reset cart: %w", err)
		}
		for _, it := range req.CartItems {
			if err := addItem(ctx, ch, req.UserID, it); err != nil {
				return obs, fmt.Errorf("add item %s: %w", it.ProductID, err)
			}
		}
	}

	// Anything the chain publishes to Kafka is only attributable to this case if we
	// know where the topic stood before the call.
	kafkaBefore := kafkaOffset(ctx, ch)

	// Consumer progress is snapshotted too: a message that was published and never applied is
	// invisible to every other surface.
	consumerBefore := consumerOffsets(ctx, topo)

	// Delimit this case's outbound records.
	if err := writeCaseMarker(ch.JournalPath, req.ID); err != nil {
		return obs, fmt.Errorf("write case marker: %w", err)
	}

	// Drive the entry points. One call is the common shape; Steps is the scenario
	// shape, and both go through the same call path so a response signal looks
	// identical either way.
	calls := req.calls()
	for _, c := range calls {
		if len(c.setup) > 0 {
			for _, st := range c.setup {
				if err := runSetup(ctx, topo, st); err != nil {
					return obs, fmt.Errorf("step %s setup %s %s: %w", c.name, st.Service, st.Method, err)
				}
			}
		}
		ep, epSvc, epAddr, err := resolveEntry(ctx, topo, c.entryPoint)
		if err != nil {
			return obs, err
		}
		respKey := "grpc." + c.key(ep.Name)
		var resp []byte
		var callErr error
		switch ep.Transport {
		case "", "grpc":
			resp, callErr = callGRPC(ctx, epSvc, epAddr, ep.Method, c.body)
		case "http":
			resp, callErr = callHTTP(ctx, epAddr, ep.Method, c.body)
		default:
			return obs, fmt.Errorf("entry point %q has unknown transport %q", ep.Name, ep.Transport)
		}

		if callErr != nil {
			obs.Signals = append(obs.Signals, Signal{
				Surface: "response",
				Key:     respKey,
				Value:   canonicalErr(callErr),
			})
			continue
		}
		canon, cerr := canonicalJSON(resp)
		if cerr != nil {
			return obs, fmt.Errorf("canonicalise response: %w", cerr)
		}
		obs.Signals = append(obs.Signals, Signal{
			Surface: "response",
			Key:     respKey,
			Value:   canon,
		})
	}

	// Signal 2: every outbound edge recorded inside this case's window.
	obs.Signals = append(obs.Signals, readCaseSignals(ch.JournalPath, req.ID)...)

	// Signal 3: messages on the declared topics.
	if s, ok := kafkaAfter(ctx, ch, kafkaBefore); ok {
		obs.Signals = append(obs.Signals, s)
	}

	// Signal 5: whether the declared consumer groups APPLIED what was published. This is the
	// only surface that separates "sent" from "processed".
	obs.Signals = append(obs.Signals, consumerSignals(ctx, topo, consumerBefore)...)

	// Signal 4: what the call PERSISTED. Responses and messages describe what the
	// system said; only this describes what it wrote. A repartition is exactly the
	// change that can move state and leave every response identical.
	userForState := req.UserID
	if userForState == "" {
		userForState = payloadUserID(req.lastBody())
	}
	if len(topo.State) > 0 {
		obs.Signals = append(obs.Signals, stateSignals(ctx, topo, userForState)...)
	}

	sort.Slice(obs.Signals, func(i, j int) bool {
		if obs.Signals[i].Surface != obs.Signals[j].Surface {
			return obs.Signals[i].Surface < obs.Signals[j].Surface
		}
		return obs.Signals[i].Key < obs.Signals[j].Key
	})
	return obs, nil
}

// oneCall is a single entry-point invocation, whether the case declared one or many.
type oneCall struct {
	name       string
	entryPoint string
	body       json.RawMessage
	setup      []SetupStep
}

// calls normalises a single-call case and a multi-step case into the same list, so the
// observation path has no second branch to keep in sync.
func (r Request) calls() []oneCall {
	if len(r.Steps) == 0 {
		body := r.Payload
		if len(body) == 0 {
			body = r.PlaceOrder
		}
		return []oneCall{{entryPoint: r.EntryPoint, body: body}}
	}
	out := make([]oneCall, 0, len(r.Steps))
	for i, s := range r.Steps {
		name := s.Name
		if name == "" {
			name = fmt.Sprintf("step%d", i+1)
		}
		out = append(out, oneCall{name: name, entryPoint: s.EntryPoint, body: s.Payload, setup: s.Setup})
	}
	return out
}

// key names the response signal. A single-call case keeps the historical key so existing
// baselines stay valid; a step gets its own name in the key.
func (c oneCall) key(epName string) string {
	if c.name == "" {
		return epName
	}
	return c.name + "." + epName
}

// lastBody is the body of the final call — the state check looks up the user of the last
// request, which is the one whose writes the scenario is about.
func (r Request) lastBody() json.RawMessage {
	if len(r.Steps) == 0 {
		if len(r.Payload) > 0 {
			return r.Payload
		}
		return r.PlaceOrder
	}
	return r.Steps[len(r.Steps)-1].Payload
}

// resolveEntry turns an entry-point name into everything needed to call it.
func resolveEntry(ctx context.Context, topo *Topology, name string) (EntryPoint, Service, string, error) {
	ep, err := topo.EntryPointByName(name)
	if err != nil {
		return EntryPoint{}, Service{}, "", err
	}
	epSvc, ok := topo.Services[ep.Service]
	if !ok {
		return EntryPoint{}, Service{}, "", fmt.Errorf("entry point %q names unknown service %q", ep.Name, ep.Service)
	}
	epAddr, err := epSvc.ResolveAddr(ctx)
	if err != nil {
		return EntryPoint{}, Service{}, "", fmt.Errorf("resolve entry point %s: %w", ep.Name, err)
	}
	return ep, epSvc, epAddr, nil
}

// canonicalErr keeps only the gRPC status code and message. Framing and
// whitespace are not part of the behavioural contract.
func canonicalErr(err error) string {
	var keep []string
	for _, l := range strings.Split(err.Error(), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "Code:") || strings.HasPrefix(l, "Message:") {
			keep = append(keep, l)
		}
	}
	if len(keep) == 0 {
		return strings.TrimSpace(err.Error())
	}
	return strings.Join(keep, " | ")
}

func grpcurl(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "grpcurl", args...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		combined := strings.TrimSpace(errb.String() + "\n" + out.String())
		if combined == "" {
			combined = err.Error()
		}
		return nil, fmt.Errorf("%s", combined)
	}
	return out.Bytes(), nil
}

func resetCart(ctx context.Context, ch Chain, userID string) error {
	_, err := grpcurl(ctx, "-plaintext", "-import-path", protoDir, "-proto", "demo.proto",
		"-d", fmt.Sprintf(`{"userId":%q}`, userID),
		ch.Cart, "oteldemo.CartService/EmptyCart")
	return err
}

func addItem(ctx context.Context, ch Chain, userID string, it CartItem) error {
	payload := fmt.Sprintf(`{"userId":%q,"item":{"productId":%q,"quantity":%d}}`,
		userID, it.ProductID, it.Quantity)
	_, err := grpcurl(ctx, "-plaintext", "-import-path", protoDir, "-proto", "demo.proto",
		"-d", payload, ch.Cart, "oteldemo.CartService/AddItem")
	return err
}

// kafkaOffset reads the current end offset of the order-events topic.
func kafkaOffset(ctx context.Context, ch Chain) int64 {
	out, err := runCmd(ctx, "docker", "exec", ch.KafkaCtr,
		"/opt/kafka/bin/kafka-get-offsets.sh",
		"--bootstrap-server", "kafka:9092",
		"--topic", ch.KafkaTopic)
	if err != nil {
		return -1
	}
	var total int64
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Split(strings.TrimSpace(line), ":")
		if len(fields) < 3 {
			continue
		}
		var v int64
		if _, err := fmt.Sscanf(fields[2], "%d", &v); err == nil {
			total += v
		}
	}
	return total
}

// kafkaAfter consumes exactly one message if the topic advanced past before.
func kafkaAfter(ctx context.Context, ch Chain, before int64) (Signal, bool) {
	if before < 0 {
		return Signal{}, false
	}

	// The producer buffers, so the message can arrive a moment after the call returns.
	// Poll the end offset instead of reading it once: a single read races the flush and
	// reports "no message" for a case that did write one, which then looks like the
	// topology is inconsistent rather than the broker being behind.
	var after int64
	for attempt := 0; attempt < 10; attempt++ {
		after = kafkaOffset(ctx, ch)
		if after > before {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if after <= before {
		return Signal{}, false
	}

	// Read the message this case wrote. `before` is the topic's end offset at the start
	// of the case, so the message this case produced is AT `before` — reading `after-1`
	// would work only if the case wrote exactly one message, and would silently return a
	// different message if a case ever wrote two.
	for attempt := 0; attempt < 3; attempt++ {
		if s, ok := readKafkaAt(ctx, ch, before); ok {
			return s, true
		}
		time.Sleep(2 * time.Second)
	}
	return Signal{}, false
}

// readKafkaAt reads exactly one message at the given offset.
func readKafkaAt(ctx context.Context, ch Chain, offset int64) (Signal, bool) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "exec", ch.KafkaCtr,
		"/opt/kafka/bin/kafka-console-consumer.sh",
		"--bootstrap-server", "kafka:9092",
		"--topic", ch.KafkaTopic,
		"--offset", fmt.Sprintf("%d", offset),
		"--partition", "0",
		"--max-messages", "1",
		"--timeout-ms", "15000")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return Signal{}, false
	}
	raw := out.Bytes()
	if len(raw) == 0 {
		return Signal{}, false
	}
	// The message is a protobuf-encoded OrderResult whose orderId and
	// shippingTrackingId are fresh UUIDs on every order. Gate on the masked
	// printable fields so two identical orders compare equal.
	masked := uuidRe.ReplaceAllString(string(raw), "<UUID>")
	fields := extractStrings([]byte(masked), uuidRe)
	return Signal{
		Surface: "kafka",
		Key:     fmt.Sprintf("topic:%s", ch.KafkaTopic),
		Value:   fmt.Sprintf("fields=%s", fields),
	}, true
}

// extractStrings pulls ASCII runs out of a payload so the verdict is readable
// without linking the generated decoder. Any run that is a UUID (optionally
// preceded by the single byte protobuf used as its length prefix) collapses to
// a placeholder, because ids differ legitimately between two identical orders.
func extractStrings(b []byte, uuid *regexp.Regexp) string {
	var runs []string
	var cur []byte
	flush := func() {
		if len(cur) >= 4 {
			run := string(cur)
			if uuid.MatchString(run) {
				run = "<UUID>"
			} else if len(run) > 1 && uuid.MatchString(run[1:]) {
				// Leading stray byte from the protobuf length prefix.
				run = "<UUID>"
			}
			runs = append(runs, run)
		}
		cur = cur[:0]
	}
	for _, c := range b {
		if c >= 0x20 && c < 0x7f {
			cur = append(cur, c)
			continue
		}
		flush()
	}
	flush()
	return strings.Join(runs, ",")
}
