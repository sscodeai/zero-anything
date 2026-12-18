package gate

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

// Topology declares the system under gate: which services exist, which ports they
// expose, and which edges carry behaviour worth observing.
//
// Before this existed, the chain was five named fields in a Go struct, so gating a
// different system meant editing code. A fleet needs the shape to be DATA: the gate
// derives what to watch from the declaration, and a failure can name the edge.
//
// The declaration is deliberately explicit rather than discovered. Discovery is a
// separate problem (and the inference module's job); the gate must know exactly what
// it is asserting, because an edge nobody declared is an edge nobody is checking.
type Topology struct {
	// Name identifies the system, for report headings.
	Name string `json:"name"`
	// Services maps a logical name to how to reach it.
	Services map[string]Service `json:"services"`
	// EntryPoints are the RPCs a case may drive. The first declared is the default.
	EntryPoints []EntryPoint `json:"entry_points"`
	// Edges are the internal calls worth observing. An edge that is declared here
	// but never fires during a run is reported, because a declared-and-silent edge
	// is usually a broken double rather than an idle dependency.
	Edges []Edge `json:"edges"`
	// Journal is the shared file the HTTP doubles append to.
	Journal string `json:"journal"`
	// Kafka declares the topics whose messages are part of the contract.
	Kafka []Topic `json:"kafka,omitempty"`
	// Consumers declare consumer groups whose progress is part of the contract.
	//
	// Producers were observed from the start and consumers were not, which is the same shape
	// of blind spot as an unobserved edge: a message that is published and never processed
	// trips nothing. Every response is identical, every edge fires, the topic has the right
	// bytes — and the order is never booked. Only the group's committed offset says whether
	// the message was APPLIED rather than merely SENT.
	Consumers []Consumer `json:"consumers,omitempty"`
	// State declares persisted state that is part of the contract. A store that is not
	// declared is not compared, so the gate stays honest about what it looked at.
	State []StateCheck `json:"state,omitempty"`
}

// Service is how to reach one service.
type Service struct {
	// Container is the Docker container name, used to resolve ephemeral ports.
	Container string `json:"container,omitempty"`
	// Port is the container-internal port to resolve, e.g. "5050/tcp".
	Port string `json:"port,omitempty"`
	// Addr is a literal host:port, used when the service is outside Docker.
	Addr string `json:"addr,omitempty"`
	// Proto and ImportPath describe the protobuf needed to call it over gRPC.
	Proto      string `json:"proto,omitempty"`
	ImportPath string `json:"import_path,omitempty"`
}

// EntryPoint is an RPC the gate can drive.
type EntryPoint struct {
	// Name identifies it in cases and verdicts.
	Name string `json:"name"`
	// Service names an entry in Topology.Services.
	Service string `json:"service"`
	// Method is the fully-qualified RPC, e.g. oteldemo.CheckoutService/PlaceOrder.
	Method string `json:"method"`
	// Transport is "grpc" (default) or "http".
	Transport string `json:"transport,omitempty"`
}

// Edge is an internal call the gate observes.
type Edge struct {
	// From and To are service names, for reporting.
	From string `json:"from"`
	To   string `json:"to"`
	// Transport is "http" or "grpc".
	Transport string `json:"transport"`
	// Surface names the observation surface this edge feeds, e.g. "downstream_http".
	Surface string `json:"surface"`
	// Key is how a captured signal from this edge is identified in the verdict,
	// e.g. "cart oteldemo.CartService/AddItem".
	Key string `json:"key"`
}

// Topic is a message stream that is part of the contract.
type Topic struct {
	Name      string `json:"name"`
	Container string `json:"container"`
	Topic     string `json:"topic"`
}

// LoadTopology reads and validates a topology file.
func LoadTopology(path string) (*Topology, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t Topology
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, fmt.Errorf("parse topology %s: %w", path, err)
	}
	if err := t.validate(); err != nil {
		return nil, fmt.Errorf("topology %s: %w", path, err)
	}
	return &t, nil
}

func (t *Topology) validate() error {
	if len(t.Services) == 0 {
		return fmt.Errorf("no services declared")
	}
	if len(t.EntryPoints) == 0 {
		return fmt.Errorf("no entry points declared")
	}
	for _, ep := range t.EntryPoints {
		if ep.Name == "" || ep.Method == "" {
			return fmt.Errorf("entry point missing name or method: %+v", ep)
		}
		if _, ok := t.Services[ep.Service]; !ok {
			return fmt.Errorf("entry point %q names unknown service %q", ep.Name, ep.Service)
		}
	}
	for _, e := range t.Edges {
		if _, ok := t.Services[e.From]; !ok {
			return fmt.Errorf("edge from unknown service %q", e.From)
		}
		if _, ok := t.Services[e.To]; !ok {
			return fmt.Errorf("edge to unknown service %q", e.To)
		}
		switch e.Transport {
		case "http", "grpc":
		default:
			return fmt.Errorf("edge %s->%s has unknown transport %q", e.From, e.To, e.Transport)
		}
	}
	return nil
}

// Surfaces lists the distinct observation surfaces this topology expects. Recording a
// baseline requires every one to appear at least once, so a topology that declares an
// edge nobody exercises fails loudly instead of passing on a thin recording.
func (t *Topology) Surfaces() []string {
	seen := map[string]bool{"response": true}
	for _, e := range t.Edges {
		if e.Surface != "" {
			seen[e.Surface] = true
		}
	}
	if len(t.Kafka) > 0 {
		seen["kafka"] = true
	}
	if len(t.State) > 0 {
		seen["state"] = true
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// EdgeByKey finds the declaration for a captured signal key. This is what lets the
// gate explain WHERE a difference came from instead of only that one exists.
func (t *Topology) EdgeByKey(surface, key string) (Edge, bool) {
	for _, e := range t.Edges {
		if e.Surface == surface && e.Key == key {
			return e, true
		}
	}
	return Edge{}, false
}

// EntryPointByName resolves a case's entry point, defaulting to the first declared.
func (t *Topology) EntryPointByName(name string) (EntryPoint, error) {
	if name == "" {
		return t.EntryPoints[0], nil
	}
	for _, ep := range t.EntryPoints {
		if ep.Name == name {
			return ep, nil
		}
	}
	return EntryPoint{}, fmt.Errorf("unknown entry point %q", name)
}

// ResolveAddr turns a service declaration into a dialable host:port, resolving an
// ephemeral Docker port when the service is declared by container.
func (s Service) ResolveAddr(ctx context.Context) (string, error) {
	if s.Addr != "" {
		return s.Addr, nil
	}
	if s.Container == "" || s.Port == "" {
		return "", fmt.Errorf("service declares neither addr nor container+port")
	}
	out, err := runCmd(ctx, "docker", "port", s.Container, s.Port)
	if err != nil || out == "" {
		return "", fmt.Errorf("cannot resolve %s %s: is it running?", s.Container, s.Port)
	}
	hp := lastPort(out)
	if hp == "" {
		return "", fmt.Errorf("cannot parse docker port output for %s", s.Container)
	}
	return hp, nil
}
