package double

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func decodeJournalRecords(t *testing.T, path string) []Journal {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open journal: %v", err)
	}
	defer func() { _ = f.Close() }()
	dec := json.NewDecoder(f)
	var out []Journal
	for {
		var j Journal
		err := dec.Decode(&j)
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("decode journal: %v", err)
		}
		out = append(out, j)
	}
}

func newTestDouble(t *testing.T, mutation Mutation) (*double, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	return &double{
		kind:     "quote",
		mutation: mutation,
		rec:      &recorder{path: path},
	}, path
}

func TestRound2MatchesUpstreamRounding(t *testing.T) {
	for _, tc := range []struct {
		in   float64
		want float64
	}{
		{8.99, 8.99},
		{17.98, 17.98},
		{0, 0},
		{8.994, 8.99},
		{8.996, 9.00},
	} {
		if got := round2(tc.in); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("round2(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestHandleQuoteCases(t *testing.T) {
	tests := []struct {
		name     string
		mutation Mutation
		body     string
		want     string
	}{
		{name: "faithful two items", mutation: MutationNone, body: `{"numberOfItems":2}`, want: "17.98"},
		{name: "faithful one item", mutation: MutationNone, body: `{"numberOfItems":1}`, want: "8.99"},
		{name: "off by one cent", mutation: MutationQuoteOffByOne, body: `{"numberOfItems":2}`, want: "17.99"},
		{name: "drop response", mutation: MutationQuoteDropResponse, body: `{"numberOfItems":3}`, want: "{}"},
		{name: "empty body means zero items", mutation: MutationNone, body: `{}`, want: "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, journalPath := newTestDouble(t, tt.mutation)
			req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/getquote", strings.NewReader(tt.body))
			rec := httptest.NewRecorder()
			d.handleQuote(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.want {
				t.Fatalf("reply = %q, want %q", got, tt.want)
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Fatalf("content-type = %q", ct)
			}
			records := decodeJournalRecords(t, journalPath)
			if len(records) != 1 {
				t.Fatalf("journal records = %d, want 1", len(records))
			}
			j := records[0]
			if j.Seq != 1 || j.Service != "quote" || j.Method != http.MethodPost || j.Path != "/getquote" {
				t.Fatalf("journal record = %+v", j)
			}
			if string(j.Body) != tt.body {
				t.Fatalf("journal body = %s, want %s", j.Body, tt.body)
			}
			if strings.TrimSpace(string(j.Reply)) != tt.want {
				t.Fatalf("journal reply = %s, want %s", j.Reply, tt.want)
			}
			if j.At == "" {
				t.Fatal("journal record has no timestamp")
			}
		})
	}
}

func TestHandleMailCases(t *testing.T) {
	for _, tt := range []struct {
		name          string
		mutation      Mutation
		wantDelivered int
		wantReply     string
	}{
		{name: "faithful delivery", mutation: MutationNone, wantDelivered: 1, wantReply: `{"delivered":true}`},
		{name: "mail drop", mutation: MutationMailDrop, wantDelivered: 0, wantReply: `{"delivered":false}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, journalPath := newTestDouble(t, tt.mutation)
			body := `{"email":"user@example.test","order":{"orderId":"o-1"}}`
			req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/send_order_confirmation", strings.NewReader(body))
			rec := httptest.NewRecorder()
			d.handleMail(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if d.delivered != tt.wantDelivered {
				t.Fatalf("delivered = %d, want %d", d.delivered, tt.wantDelivered)
			}
			records := decodeJournalRecords(t, journalPath)
			if len(records) != 1 {
				t.Fatalf("journal records = %d, want 1", len(records))
			}
			if records[0].Path != "/send_order_confirmation" || string(records[0].Body) != body {
				t.Fatalf("journal record = %+v", records[0])
			}
			if string(records[0].Reply) != tt.wantReply {
				t.Fatalf("journal reply = %s, want %s", records[0].Reply, tt.wantReply)
			}
		})
	}
}

func TestHandleMailConcurrentDeliveryCount(t *testing.T) {
	d, journalPath := newTestDouble(t, MutationNone)
	const workers = 8
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/send_order_confirmation", bytes.NewBufferString(`{"email":"u@example.test"}`))
			rec := httptest.NewRecorder()
			d.handleMail(rec, req)
		}()
	}
	wg.Wait()
	if d.delivered != workers {
		t.Fatalf("delivered = %d, want %d", d.delivered, workers)
	}
	if got := len(decodeJournalRecords(t, journalPath)); got != workers {
		t.Fatalf("journal records = %d, want %d", got, workers)
	}
}

func TestAppendJournalIgnoresEmptyPath(t *testing.T) {
	appendJournal("", Journal{Service: "quote"})
}
