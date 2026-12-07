package gate

import (
	"encoding/json"
	"os"
	"strings"
)

// ExpectedRemoval declares an internal edge that is allowed to disappear because
// the repartition folded it into another process.
//
// This is deliberately narrow. The gate still compares every client-facing
// surface in full; what changes is that one named internal observation is
// permitted to vanish, with a reason. An unlisted disappearance fails exactly as
// before. Blanket suppression would turn the gate into decoration.
type ExpectedRemoval struct {
	Surface    string `json:"surface"`
	Key        string `json:"key"`
	Reason     string `json:"reason"`
	ReplacedBy string `json:"replaced_by"`
}

type removalsFile struct {
	Removed []ExpectedRemoval `json:"removed"`
}

// loadExpectedRemovals reads the declarations. A missing file means "nothing may
// disappear", which is the correct default: a repartition must state its intent.
func loadExpectedRemovals(path string) ([]ExpectedRemoval, error) {
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var f removalsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	return f.Removed, nil
}

// match returns the declaration covering a missing signal, if any.
func matchRemoval(removals []ExpectedRemoval, surface, key string) (ExpectedRemoval, bool) {
	for _, r := range removals {
		if r.Surface == surface && r.Key == key {
			return r, true
		}
	}
	return ExpectedRemoval{}, false
}

// partitionDiffs splits a raw diff set into failures and accepted removals.
// An accepted removal is still REPORTED, never silently dropped: a human reading
// the verdict must see the boundary that moved and why.
func partitionDiffs(diffs []string, removals []ExpectedRemoval) (failed, accepted []string) {
	for _, d := range diffs {
		surface, key, isMissing := parseMissing(d)
		if isMissing {
			if _, ok := matchRemoval(removals, surface, key); ok {
				accepted = append(accepted, d)
				continue
			}
		}
		failed = append(failed, d)
	}
	return failed, accepted
}

// parseMissing recognises the "[surface] MISSING in candidate: key" diff line the
// comparator emits for a signal the baseline had and the candidate did not.
func parseMissing(d string) (surface, key string, ok bool) {
	const missing = "MISSING in candidate: "
	if !strings.HasPrefix(d, "[") {
		return "", "", false
	}
	end := strings.Index(d, "]")
	if end <= 1 {
		return "", "", false
	}
	rest := strings.TrimSpace(d[end+1:])
	if !strings.HasPrefix(rest, missing) {
		return "", "", false
	}
	return d[1:end], strings.TrimSpace(rest[len(missing):]), true
}
