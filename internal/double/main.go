// Command double is a logging, mutation-capable stand-in for the two plain-HTTP
// leaves of the checkout chain: the PHP quote service and the Ruby mail service.
//
// It serves the real contract, records every request it receives to a JSONL
// journal (so the gate can compare outbound edge payloads), and can apply a
// mutation to prove the gate detects it.
package double

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	buildversion "github.com/sscodeai/zero-anything/internal/version"
)

// Journal is a single recorded inbound request.
type Journal struct {
	Seq     int             `json:"seq"`
	Service string          `json:"service"`
	Method  string          `json:"method"`
	Path    string          `json:"path"`
	Body    json.RawMessage `json:"body"`
	Reply   json.RawMessage `json:"reply"`
	At      string          `json:"at"`
}

type recorder struct {
	mu   sync.Mutex
	seq  int
	path string
}

// appendJournal writes one record with O_APPEND, re-opening each time so a reader that
// truncates or rotates the file cannot leave a writer appending at a stale offset.
// Shared by the HTTP and gRPC doubles so both produce the same journal vocabulary.
func appendJournal(path string, j Journal) {
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Printf("journal mkdir: %v", err)
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		log.Printf("journal open: %v", err)
		return
	}
	j.At = time.Now().UTC().Format(time.RFC3339Nano)
	if err := json.NewEncoder(f).Encode(j); err != nil {
		log.Printf("journal write: %v", err)
	}
	if err := f.Close(); err != nil {
		log.Printf("journal close: %v", err)
	}
}

func (r *recorder) append(j Journal) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	j.Seq = r.seq
	j.At = time.Now().UTC().Format(time.RFC3339Nano)
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		log.Printf("journal mkdir: %v", err)
		return
	}
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		log.Printf("journal open: %v", err)
		return
	}
	enc := json.NewEncoder(f)
	if err := enc.Encode(j); err != nil {
		log.Printf("journal write: %v", err)
	}
	if err := f.Close(); err != nil {
		log.Printf("journal close: %v", err)
	}
}

// Mutation names a deliberate behavioural defect. The gate must catch each of
// these; if it does not, the gate is worthless.
type Mutation string

const (
	// MutationNone applies no mutation and is the faithful forwarding mode.
	MutationNone Mutation = ""
	// MutationQuoteOffByOne undercharges shipping by one cent in the quoted total.
	MutationQuoteOffByOne Mutation = "quote-off-by-one"
	// MutationQuoteDropResponse returns a body missing the cost field entirely.
	MutationQuoteDropResponse Mutation = "quote-drop-response"
	// MutationMailDrop accepts the mail request but never records it as delivered.
	MutationMailDrop Mutation = "mail-drop"
	// MutationCartWrongArgs rewrites the outgoing userId on GetCart. The caller sees a
	// normal result; only the journaled argument reveals the defect. This is the class
	// a response-only gate cannot catch.
	MutationCartWrongArgs Mutation = "cart-wrong-args"
	// MutationCartKeepItemsAfterOrder accepts EmptyCart and does nothing, leaving the
	// cart populated after a successful order. The response, the mail and the Kafka
	// event are all correct; only persisted state reveals it. This is the defect a
	// repartition creates when state ownership moves.
	MutationCartKeepItemsAfterOrder Mutation = "cart-keep-items"
	// MutationCurrencyOffByOne converts correctly but returns one cent less.
	MutationCurrencyOffByOne Mutation = "currency-off-by-one"
)

type double struct {
	kind     string
	mutation Mutation
	rec      *recorder
	// delivered counts mails the double actually accepted, which is the side
	// effect a parity gate cares about.
	mu        sync.Mutex
	delivered int
}

// costPerItem mirrors the upstream PHP quote service: 8.99 per item, rounded to
// two decimals.
const costPerItem = 8.99

func (d *double) handleQuote(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		NumberOfItems int `json:"numberOfItems"`
	}
	_ = json.Unmarshal(raw, &req)

	quote := float64(req.NumberOfItems) * costPerItem
	// Match PHP's round(x, 2) behaviour on the value the upstream returns.
	quote = round2(quote)

	switch d.mutation {
	case MutationQuoteOffByOne:
		quote = round2(quote + 0.01)
	case MutationQuoteDropResponse:
		reply := json.RawMessage(`{}`)
		d.rec.append(Journal{Service: d.kind, Method: r.Method, Path: r.URL.Path, Body: raw, Reply: reply})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(reply)
		return
	}

	reply, _ := json.Marshal(quote)
	d.rec.append(Journal{Service: d.kind, Method: r.Method, Path: r.URL.Path, Body: raw, Reply: reply})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(reply)
}

func (d *double) handleMail(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Email string `json:"email"`
	}
	_ = json.Unmarshal(raw, &req)

	if d.mutation != MutationMailDrop {
		d.mu.Lock()
		d.delivered++
		d.mu.Unlock()
	}
	d.rec.append(Journal{
		Service: d.kind, Method: r.Method, Path: r.URL.Path,
		Body: raw, Reply: json.RawMessage(fmt.Sprintf(`{"delivered":%t}`, d.mutation != MutationMailDrop)),
	})
	w.WriteHeader(http.StatusOK)
}

func round2(f float64) float64 {
	return float64(int64(f*100+0.5)) / 100
}

// Run starts the configured HTTP or gRPC double and returns the process exit code.
// It parses flags from args and writes logs to stderr instead of terminating the
// process from inside the package.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("za-double", flag.ContinueOnError)
	fs.SetOutput(stderr)

	listen := fs.String("listen", ":8091", "address to listen on")
	kind := fs.String("kind", "quote", "service identity: quote, email, cart, currency")
	journal := fs.String("journal", "", "JSONL journal path")
	mutation := fs.String("mutation", "", "mutation to apply")
	upstream := fs.String("upstream", "", "upstream address for a gRPC double to forward to")
	showVersion := fs.Bool("version", false, "print build version and exit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if *showVersion {
		_, _ = fmt.Fprintln(stdout, buildversion.String())
		return 0
	}

	logger := log.New(stderr, "", log.LstdFlags)

	if *journal == "" {
		logger.Print("--journal is required")
		return 1
	}

	// gRPC kinds forward to the real service and journal every call, so an unmutated
	// run is indistinguishable from the original while still being observable.
	switch *kind {
	case "cart", "currency", "payment":
		if *upstream == "" {
			logger.Printf("--upstream is required for the %s gRPC double", *kind)
			return 1
		}
		logger.Printf("grpc double %s listening on %s mutation=%q upstream=%s journal=%s",
			*kind, *listen, *mutation, *upstream, *journal)
		if err := ServeGRPC(ctx, *listen, *kind, *upstream, *journal, Mutation(*mutation)); err != nil {
			logger.Print(err)
			return 1
		}
		return 0
	}

	d := &double{kind: *kind, mutation: Mutation(*mutation), rec: &recorder{path: *journal}}

	mux := http.NewServeMux()
	mux.HandleFunc("/getquote", d.handleQuote)
	mux.HandleFunc("/send_order_confirmation", d.handleMail)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	logger.Printf("double %s listening on %s mutation=%q journal=%s", *kind, *listen, *mutation, *journal)
	srv := &http.Server{
		Addr:              *listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		logger.Print(err)
		return 1
	}
	return 0
}
