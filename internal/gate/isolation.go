package gate

import (
	"encoding/json"
	"fmt"
	"strings"
)

// checkCaseIsolation verifies that each case's captured signals carry that case's
// own input, not a neighbour's.
//
// This exists because a shared outbound journal can leak one case's records into
// another's window. The symptom is not "the gate crashed": it is a baseline that
// looks healthy until something legitimately differs, at which point the CANDIDATE
// is blamed for a defect that lives in the reference.
//
// The fingerprint is any distinctive value from the case's own request. If a case
// has no distinctive value, it cannot be checked and is skipped rather than failed —
// but the common case (a per-case user id or address) always has one.
func checkCaseIsolation(cases []Request, obs []Observation) []string {
	byID := map[string]Observation{}
	for _, o := range obs {
		byID[o.CaseID] = o
	}

	var problems []string
	for _, c := range cases {
		fp := caseFingerprint(c)
		if fp == "" {
			continue
		}
		o, ok := byID[c.ID]
		if !ok {
			continue
		}

		// Only outbound payloads are expected to echo the request. A case with no
		// downstream_http signals is not evidence of contamination.
		var checked int
		var foreign []string
		for _, s := range o.Signals {
			if s.Surface != "downstream_http" {
				continue
			}
			checked++
			if strings.Contains(s.Value, fp) {
				continue
			}
			// This signal does not mention the case's fingerprint. It may be a
			// legitimate signal that never carries it (a quote call sends only a
			// count), so this is only a problem when the payload DOES carry some
			// OTHER case's fingerprint.
			for _, other := range cases {
				if other.ID == c.ID {
					continue
				}
				ofp := caseFingerprint(other)
				if ofp != "" && strings.Contains(s.Value, ofp) {
					foreign = append(foreign, fmt.Sprintf("[%s] %s carries %q (belongs to %s)",
						s.Surface, s.Key, ofp, other.ID))
				}
			}
		}
		_ = checked
		problems = append(problems, foreign...)
	}
	return problems
}

// caseFingerprint picks the most distinctive literal from a case's request: the
// postal code first (short, unique per case in the fixtures), then the user id.
func caseFingerprint(c Request) string {
	var payload struct {
		UserID  string `json:"userId"`
		Address struct {
			ZipCode string `json:"zipCode"`
		} `json:"address"`
	}
	if err := json.Unmarshal(c.PlaceOrder, &payload); err != nil {
		return ""
	}
	if z := strings.TrimSpace(payload.Address.ZipCode); z != "" {
		return z
	}
	return strings.TrimSpace(payload.UserID)
}
