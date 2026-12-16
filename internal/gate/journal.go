package gate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// journal handling for a run.
//
// The doubles append to one journal while a case runs, and the gate reads it
// afterwards. An earlier design truncated that shared file between cases and read
// everything in it; that produced cross-contamination, because the previous case's
// outbound call can still be in flight when the next case truncates, landing its
// record in the new case's window.
//
// Instead each case gets its own file. The doubles are told the path for the case
// being observed, so there is no window to race in.
//
// A per-case file means the doubles must be reconfigured between cases, which is
// expensive. So the split is: ONE journal file per RUN, with a per-case marker
// record written by the gate itself. The gate reads only the records between its
// own markers, which is race-free because the marker is written by the reader, not
// the writers.

// caseMarker is written into the journal by the gate to delimit a case.
type caseMarker struct {
	Service string `json:"service"` // always markerService
	Path    string `json:"path"`    // the case id
	Seq     int    `json:"seq"`
}

const markerService = "__gate_marker__"

// writeCaseMarker appends a delimiter the reader can find. It is written with
// O_APPEND like the doubles' records, so ordering follows the file.
func writeCaseMarker(path, caseID string) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	rec := caseMarker{Service: markerService, Path: caseID}
	if err := json.NewEncoder(f).Encode(rec); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// readCaseSignals returns the downstream_http signals recorded for one case: the
// records after the LAST marker for that case and before the next marker.
//
// "Last marker for that case" matters because the gate may re-run a case in the
// same file; the newest window is the one this observation produced.
func readCaseSignals(path, caseID string) []Signal {
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	type raw struct {
		Service string          `json:"service"`
		Method  string          `json:"method"`
		Path    string          `json:"path"`
		Body    json.RawMessage `json:"body"`
		Reply   json.RawMessage `json:"reply"`
	}

	var all []raw
	dec := json.NewDecoder(f)
	for {
		var r raw
		if err := dec.Decode(&r); err != nil {
			break
		}
		all = append(all, r)
	}

	// Find the last marker for this case.
	start := -1
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Service == markerService && all[i].Path == caseID {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}

	var sigs []Signal
	for i := start + 1; i < len(all); i++ {
		r := all[i]
		if r.Service == markerService {
			break
		}
		bodyCanon, cerr := canonicalJSON(r.Body)
		if cerr != nil {
			bodyCanon = string(r.Body)
		}
		replyCanon, rerr := canonicalJSON(r.Reply)
		if rerr != nil {
			replyCanon = string(r.Reply)
		}
		bodyCanon = uuidRe.ReplaceAllString(bodyCanon, "<UUID>")
		replyCanon = uuidRe.ReplaceAllString(replyCanon, "<UUID>")
		sigs = append(sigs, Signal{
			Surface: "downstream_http",
			Key:     fmt.Sprintf("%s %s %s", r.Service, r.Method, r.Path),
			Value:   "req=" + bodyCanon + " resp=" + replyCanon,
		})
	}
	return sigs
}

// trimJournal drops journal records older than the newest N case windows, so a
// long-lived file does not grow without bound across many runs.
func trimJournal(path string, keepWindows int) {
	if path == "" || keepWindows <= 0 {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")

	// Walk backwards counting marker records.
	markers := 0
	cut := len(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], `"`+markerService+`"`) {
			markers++
			if markers > keepWindows {
				cut = i
				break
			}
		}
	}
	if cut == len(lines) {
		return
	}
	out := strings.Join(lines[cut:], "\n") + "\n"
	_ = os.WriteFile(path, []byte(out), 0o644)
}
