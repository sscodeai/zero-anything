package double

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestRecorderConcurrentAppendsSerialiseRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	rec := &recorder{path: path}

	const workers = 8
	const perWorker = 25
	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for i := 0; i < perWorker; i++ {
				rec.append(Journal{
					Service: "quote",
					Method:  "POST",
					Path:    "/getquote",
					Body:    json.RawMessage(fmt.Sprintf(`{"worker":%d,"item":%d}`, worker, i)),
					Reply:   json.RawMessage(`{"ok":true}`),
				})
			}
		}(w)
	}
	close(start)
	wg.Wait()

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	seen := map[int]bool{}
	count := 0
	for {
		var j Journal
		err := dec.Decode(&j)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("decode record %d: %v", count, err)
		}
		count++
		if j.Seq <= 0 || j.Seq > workers*perWorker {
			t.Fatalf("seq out of range: %d", j.Seq)
		}
		if seen[j.Seq] {
			t.Fatalf("duplicate seq %d", j.Seq)
		}
		seen[j.Seq] = true
		if j.At == "" {
			t.Fatalf("record %d has no timestamp", j.Seq)
		}
		if !json.Valid(j.Body) || !json.Valid(j.Reply) {
			t.Fatalf("record %d has invalid body/reply: %s %s", j.Seq, j.Body, j.Reply)
		}
	}
	if count != workers*perWorker {
		t.Fatalf("decoded %d records, want %d", count, workers*perWorker)
	}
	if len(seen) != workers*perWorker {
		t.Fatalf("unique seq = %d, want %d", len(seen), workers*perWorker)
	}
}

func TestAppendJournalConcurrentOAppendKeepsWholeLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.jsonl")
	const workers = 6
	const perWorker = 20
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				appendJournal(path, Journal{
					Service: "mail",
					Method:  "POST",
					Path:    "/send_order_confirmation",
					Body:    json.RawMessage(fmt.Sprintf(`{"worker":%d,"item":%d}`, worker, i)),
					Reply:   json.RawMessage(`{"delivered":true}`),
				})
			}
		}(w)
	}
	wg.Wait()

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open journal: %v", err)
	}
	defer func() { _ = f.Close() }()
	dec := json.NewDecoder(f)
	count := 0
	for {
		var j Journal
		err := dec.Decode(&j)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("decode record %d: %v", count, err)
		}
		count++
	}
	if count != workers*perWorker {
		t.Fatalf("decoded %d records, want %d", count, workers*perWorker)
	}
}
