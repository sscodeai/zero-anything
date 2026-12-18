package gate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type testJournalRecord struct {
	Service string          `json:"service"`
	Method  string          `json:"method"`
	Path    string          `json:"path"`
	Body    json.RawMessage `json:"body"`
	Reply   json.RawMessage `json:"reply"`
}

func appendTestRecordErr(path string, rec testJournalRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func TestWriteCaseMarkerAndReadLatestWindow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")

	mustMarker := func(caseID string) {
		t.Helper()
		if err := writeCaseMarker(path, caseID); err != nil {
			t.Fatalf("writeCaseMarker(%q): %v", caseID, err)
		}
	}
	record := func(service, method, routePath, body, reply string) {
		t.Helper()
		err := appendTestRecordErr(path, testJournalRecord{
			Service: service,
			Method:  method,
			Path:    routePath,
			Body:    json.RawMessage(body),
			Reply:   json.RawMessage(reply),
		})
		if err != nil {
			t.Fatalf("append record: %v", err)
		}
	}

	mustMarker("case-a")
	record("quote", "POST", "/getquote", `{"numberOfItems":1}`, `{"price":8.99}`)
	record("mail", "POST", "/send_order_confirmation", `{"email":"a@example.test"}`, `{"delivered":true}`)

	mustMarker("case-b")
	record("quote", "POST", "/getquote", `{"numberOfItems":2}`, `{"price":17.98}`)

	mustMarker("case-a")
	record("quote", "POST", "/getquote", `{"numberOfItems":3}`, `{"orderId":"550e8400-e29b-41d4-a716-446655440000","price":26.97}`)
	record("mail", "POST", "/send_order_confirmation", `{"email":"b@example.test"}`, `{"delivered":true}`)

	if err := writeCaseMarker(path, "case-c"); err != nil {
		t.Fatal(err)
	}
	record("quote", "POST", "/getquote", `{"numberOfItems":4}`, `{"price":35.96}`)

	aSigs := readCaseSignals(path, "case-a")
	if len(aSigs) != 2 {
		t.Fatalf("case-a signals = %d, want 2: %+v", len(aSigs), aSigs)
	}
	if aSigs[0].Surface != "downstream_http" || aSigs[0].Key != "quote POST /getquote" {
		t.Fatalf("case-a first signal = %+v", aSigs[0])
	}
	wantValue := `req={"numberOfItems":3} resp={"orderId":"\u003cUUID\u003e","price":26.97}`
	if aSigs[0].Value != wantValue {
		t.Fatalf("case-a first value = %q, want %q", aSigs[0].Value, wantValue)
	}
	if aSigs[1].Key != "mail POST /send_order_confirmation" {
		t.Fatalf("case-a second signal = %+v", aSigs[1])
	}

	bSigs := readCaseSignals(path, "case-b")
	if len(bSigs) != 1 || bSigs[0].Key != "quote POST /getquote" {
		t.Fatalf("case-b signals = %+v, want one quote signal", bSigs)
	}
	if bSigs[0].Value != `req={"numberOfItems":2} resp={"price":17.98}` {
		t.Fatalf("case-b value = %q", bSigs[0].Value)
	}

	cSigs := readCaseSignals(path, "case-c")
	if len(cSigs) != 1 || cSigs[0].Value != `req={"numberOfItems":4} resp={"price":35.96}` {
		t.Fatalf("case-c signals = %+v", cSigs)
	}

	if got := readCaseSignals(path, "unknown"); got != nil {
		t.Fatalf("unknown case signals = %v, want nil", got)
	}
	if got := readCaseSignals("", "case-a"); got != nil {
		t.Fatalf("empty path signals = %v, want nil", got)
	}
	if got := readCaseSignals(filepath.Join(t.TempDir(), "missing.jsonl"), "case-a"); got != nil {
		t.Fatalf("missing file signals = %v, want nil", got)
	}
}

func TestWriteCaseMarkerErrors(t *testing.T) {
	if err := writeCaseMarker("", "c1"); err != nil {
		t.Fatalf("empty path: %v", err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeCaseMarker(filepath.Join(file, "journal.jsonl"), "c1"); err == nil {
		t.Fatal("marker under a regular file succeeded, want error")
	}
}

func TestConcurrentJournalWritersUnderOneMarker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	if err := writeCaseMarker(path, "race-case"); err != nil {
		t.Fatal(err)
	}

	const workers = 8
	const perWorker = 12
	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for i := 0; i < perWorker; i++ {
				rec := testJournalRecord{
					Service: "quote",
					Method:  "POST",
					Path:    "/getquote",
					Body:    json.RawMessage(fmt.Sprintf(`{"worker":%d,"item":%d}`, worker, i)),
					Reply:   json.RawMessage(fmt.Sprintf(`{"price":%d.99}`, worker)),
				}
				if err := appendTestRecordErr(path, rec); err != nil {
					t.Errorf("append record: %v", err)
					return
				}
			}
		}(w)
	}
	close(start)
	wg.Wait()

	sigs := readCaseSignals(path, "race-case")
	if len(sigs) != workers*perWorker {
		t.Fatalf("signals = %d, want %d", len(sigs), workers*perWorker)
	}
	seen := map[string]bool{}
	for _, s := range sigs {
		if s.Surface != "downstream_http" || s.Key != "quote POST /getquote" {
			t.Fatalf("unexpected signal: %+v", s)
		}
		if !bytes.HasPrefix([]byte(s.Value), []byte("req={")) {
			t.Fatalf("corrupted value: %q", s.Value)
		}
		seen[s.Value] = true
	}
	if len(seen) != workers*perWorker {
		t.Fatalf("distinct signals = %d, want %d", len(seen), workers*perWorker)
	}
}
