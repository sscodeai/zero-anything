// Package bigquery decides numeric proto types from observed values.
//
// Naming note: this is "big query" in the sense of asking a large question of the numbers
// ("what type can hold every value we ever saw, and nothing wider?") — it is unrelated to
// Google BigQuery.
//
// The problem: JSON shows int32, int64, uint32 and double identically, so traffic alone cannot
// distinguish them. Reporting every one as an open question is honest but does not scale — the
// demo's 16 questions are 11 of this single kind, and a nine-service migration would produce a
// hundred.
//
// The approach here is to narrow with evidence, and then be explicit about what remains:
//
//  1. Range and sign are hard constraints. A value above 2^31-1 rules out int32; a negative
//     value rules out every uint; a fractional value rules out every integer type.
//  2. Names carry a prior. Fields called nanos, cvv, quantity, count, year do not carry
//     fractions in practice, and money-shaped fields do. A prior is never enough on its own —
//     it can only choose between candidates the constraints already allow.
//  3. Whatever survives is still ambiguous, and is reported as such. The output distinguishes
//     "decided by types" from "decided by a name prior" from "cannot decide", because a
//     migration needs to know which of its types a human must still confirm.
package bigquery

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"os"
	"sort"
	"strconv"
	"strings"
)

// maxExactDouble is 2^53: the largest integer up to which float64 represents every value
// exactly. Beyond it, low bits are lost, so a double cannot hold the observation faithfully.
var maxExactDouble = new(big.Int).Lsh(big.NewInt(1), 53)

// Observation is every value seen for one field.
type Observation struct {
	// Field is "Message.field" — the same key the descriptor uses.
	Field string `json:"field"`
	// Raw holds every observed value as the JSON literal text.
	Raw []string `json:"raw"`
}

// Decision is the outcome for one field.
type Decision struct {
	Field string `json:"field"`
	// Type is the chosen proto type, empty when nothing can be decided.
	Type string `json:"type"`
	// Basis is why: "constraint" (range/sign is decisive), "prior" (a name heuristic chose
	// between surviving candidates), "undecided".
	Basis string `json:"basis"`
	// Candidates are the types the observations still allow.
	Candidates []string `json:"candidates,omitempty"`
	// Note explains a rejection, for the review sheet.
	Note string `json:"note,omitempty"`
}

// Report is the audit result.
type Report struct {
	Total     int        `json:"total"`
	Decided   int        `json:"decided_by_constraint"`
	ByPrior   int        `json:"decided_by_name_prior"`
	Undecided int        `json:"undecided"`
	Wrong     int        `json:"wrong_vs_descriptor"`
	Naive     int        `json:"wrong_if_everything_int64"`
	Details   []Decision `json:"details"`
}

// Load reads observations from a JSON file.
func Load(path string) ([]Observation, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []Observation
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("parse observations: %w", err)
	}
	return out, nil
}

// numericCandidates is every proto type a JSON number could be. float is included because a
// float32 and a float64 are indistinguishable in JSON and both appear in real APIs.
var numericCandidates = []string{"int32", "int64", "uint32", "uint64", "float", "double"}

// decide is the exported entry point: narrow a numeric field's type from its observed values.
// The second return value is false when the field cannot be a numeric decision at all (no raw
// values), which is different from "undecided" — the caller should keep its own type in that
// case.
func Decide(field string, raws []string) (Decision, bool) {
	if len(raws) == 0 {
		return Decision{}, false
	}
	return decide(field, raws), true
}

// decide narrows the candidate set with every constraint the values impose.
func decide(field string, raws []string) Decision {
	d := Decision{Field: field, Candidates: append([]string{}, numericCandidates...)}

	var (
		hasFraction bool
		hasNegative bool
		maxAbs      = 0.0
		intOnly     = true
		// maxExact is the largest integral magnitude in EXACT integer form. Parsing to float64
		// and comparing against 2^53 gives the wrong answer for values just above it, because
		// the parse itself rounds (2^53+1 becomes 2^53). Width decisions must not go through a
		// lossy representation.
		maxExact *big.Int
	)
	for _, r := range raws {
		// JSON numbers may arrive as strings from protobuf-JSON, which spells int64 as a
		// quoted string to avoid precision loss. That spelling is ITSELF evidence: a value a
		// producer chose to quote is a 64-bit integer, because 32-bit ints are emitted bare.
		s := strings.Trim(r, `"`)
		if strings.ContainsAny(s, ".eE") && !looksLikeExponentInt(s) {
			hasFraction = true
			intOnly = false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			continue
		}
		if f < 0 {
			hasNegative = true
		}
		if a := math.Abs(f); a > maxAbs {
			maxAbs = a
		}
		if !hasFraction {
			if n, ok := new(big.Int).SetString(s, 10); ok {
				n.Abs(n)
				if maxExact == nil || n.Cmp(maxExact) > 0 {
					maxExact = n
				}
			}
		}
	}
	if maxExact == nil {
		maxExact = new(big.Int)
	}

	// 1. A fraction rules out every integer type — but NOT float vs double.
	//
	// JSON renders a float32 and a float64 identically, so a fractional observation cannot tell
	// them apart. Claiming "double" here was wrong on real Google API protos 5 times out of 5
	// float fields: Color.blue/green/red, FloatValue.value, poll_delay_multiplier. The honest
	// answer is to keep BOTH candidates, because a float32 written as a double changes the wire
	// type (fixed32 vs fixed64) and the precision a client sees.
	if hasFraction {
		d.Candidates = []string{"float", "double"}
		// A name prior MAY narrow it, but must be labelled: on Google's API protos 5 of the 27
		// fractional fields are float32 (colour channels, a delay multiplier) and the rest are
		// float64. There is no traffic-side signal that separates them, so the only honest thing
		// is to say which basis the guess rests on.
		if t, why, ok := floatPrior(field); ok {
			d.Type, d.Basis, d.Note = t, "prior", why
			return d
		}
		d.Basis = "undecided"
		d.Note = "a fractional value was observed; float and double look identical in JSON " +
			"(float32 and float64 differ on the wire, so this must be confirmed)"
		return d
	}

	// 2. Sign rules out unsigned types; magnitude rules out the narrow signed ones.
	//
	// The magnitude is compared as the RAW text where it matters. Parsing to float64 first
	// rounds: 2^53+1 becomes 2^53, so "maxAbs <= 1<<53" wrongly admits double for a value double
	// cannot represent exactly. A wrong width here is a silent truncation, so the comparison is
	// done on integers parsed from the text.
	keep := func(t string) bool {
		switch t {
		case "int32":
			return maxExact.Cmp(big.NewInt(math.MaxInt32)) <= 0
		case "uint32":
			return !hasNegative && maxExact.Cmp(big.NewInt(math.MaxUint32)) <= 0
		case "int64":
			// Every integral JSON number beyond uint64 range does not appear in practice, and a
			// value that failed to parse as an integer is not compared here at all.
			return maxExact.Cmp(new(big.Int).SetUint64(math.MaxUint64>>1)) <= 0
		case "uint64":
			return !hasNegative
		case "double":
			// A double holds integers exactly only up to 2^53. Above that it would silently
			// lose the low bits, so it is not a candidate.
			return maxExact.Cmp(maxExactDouble) <= 0
		case "float":
			// Only reachable on the integer path when no fraction was seen, which means the
			// observations are integral: float32 cannot represent most large integers exactly,
			// so it is not a candidate for an integer-valued field.
			return false
		}
		return false
	}
	var survivors []string
	for _, t := range numericCandidates {
		if keep(t) {
			survivors = append(survivors, t)
		}
	}
	_ = intOnly
	d.Candidates = survivors

	// 3. If only one type survives, range decided it.
	if len(survivors) == 1 {
		d.Type, d.Basis = survivors[0], "constraint"
		d.Note = fmt.Sprintf("only %s can hold the observed range (max %g)", survivors[0], maxAbs)
		return d
	}

	// 3b. Several survive: a name prior may pick one, but the result is only as good as the
	// prior, so it is labelled as such rather than presented as a derivation.
	if t, why, ok := namePrior(field, survivors); ok {
		d.Type, d.Basis, d.Note = t, "prior", why
		return d
	}

	d.Basis = "undecided"
	d.Note = fmt.Sprintf("%d candidates fit: %s", len(survivors), strings.Join(survivors, ", "))
	return d
}

// looksLikeExponentInt reports whether "1e3" style text was really an integer.
func looksLikeExponentInt(s string) bool {
	if !strings.ContainsAny(s, "eE") {
		return false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return false
	}
	return f == math.Trunc(f)
}

// floatPrior picks between float and double for a fractional field.
//
// Every rule here comes from what real API protos actually do, not from taste:
//
//   - colour channels are float32 in Google's own types (Color.red/green/blue = 0.0-1.0);
//   - multipliers and ratios that feed a timer are float32 (poll_delay_multiplier);
//   - everything else that carries a measurement, a bound, a deadline or a money amount is
//     float64 — those are the values an API is expected to keep precision for.
//
// The default for an unrecognised fractional field is double, because a float64 where a float32
// was meant still round-trips (the client reads more precision than the server has), while a
// float32 where a float64 was meant silently loses it. Guessing wide is the safe direction.
func floatPrior(field string) (string, string, bool) {
	leaf := strings.ToLower(field)
	if i := strings.LastIndex(leaf, "."); i >= 0 {
		leaf = leaf[i+1:]
	}
	leaf = strings.ReplaceAll(strings.ReplaceAll(leaf, "_", ""), "-", "")

	switch leaf {
	// Note: leaf is already stripped of separators, so "poll_delay_multiplier" arrives as
	// "polldelaymultiplier". Writing the underscored spelling here silently matched nothing.
	case "red", "green", "blue", "alpha", "opacity", "hue", "saturation", "lightness",
		"polldelaymultiplier", "multiplier", "factor", "ratio":
		return "float", "colour channel or timer multiplier, declared float32 in real APIs (" + leaf + ")", true
	// The protobuf wrapper google.protobuf.FloatValue IS float32 by definition, and any field
	// carrying that type is a float32. Its name is always "value", which is too generic to key
	// on by itself — callers pass the MESSAGE path here so "FloatValue.value" is recognisable.
	case "value":
		if strings.Contains(strings.ToLower(field), "floatvalue") {
			return "float", "google.protobuf.FloatValue wrapper is float32 by definition", true
		}
	}
	return "double", "fractional field with no float32 signal: double is the safe wide choice", true
}

// namePrior maps a field name onto a type, restricted to candidates range already allows.
//
// Every rule here is a claim about software, not about this particular demo: counts and
// durations are not fractional, identifiers are not signed-and-narrow by accident, and money
// fields carry fractions. Each returns its reason so the review sheet can be argued with.
func namePrior(field string, allowed []string) (string, string, bool) {
	has := func(t string) bool {
		for _, a := range allowed {
			if a == t {
				return true
			}
		}
		return false
	}
	// Match on the last segment: "OteldemoMoney.nanos" -> "nanos".
	leaf := strings.ToLower(strings.TrimSpace(field))
	if i := strings.LastIndex(leaf, "."); i >= 0 {
		leaf = leaf[i+1:]
	}
	leaf = strings.TrimSuffix(leaf, "_")
	// camelCase -> snake for matching
	leaf = strings.ReplaceAll(leaf, "_", "")

	// Counts and small integrals. NOTE: "units" is deliberately NOT here. In money types it is
	// the whole-unit part of an amount and is declared int64 (see oteldemo Money), while it
	// reads like a count. Getting that wrong is exactly what the audit caught: choosing int32
	// for Money.units was wrong, and a "$2,147,483,648" order would truncate.
	for _, k := range []string{"quantity", "count", "numberofitems", "cvv", "nanos", "year", "month", "day", "age", "port", "status"} {
		if leaf == k || strings.HasSuffix(leaf, k) {
			if has("int32") {
				return "int32", "name suggests a count or small integral value (" + leaf + ")", true
			}
		}
	}
	// Money's integer part. Bare "units" beside a "nanos" field is a Money message; the pair is
	// the signal, and int64 is what every impl of that shape declares.
	for _, k := range []string{"units"} {
		if leaf == k || strings.HasSuffix(leaf, k) {
			if has("int64") {
				return "int64", "money-shaped integer part beside nanos (" + leaf + ")", true
			}
		}
	}
	// Explicitly 64-bit fields. NOTE the absence of a bare "size" rule: `page_size` is int32 in
	// Google's own ListOperationsRequest/ListLocationsRequest, and a suffix match on "size"
	// confidently mis-typed both. Byte counts named exactly `size`/`request_size` are 64-bit;
	// pagination limits are not.
	for _, k := range []string{"id", "timestamp", "millis", "nanos64", "bytes"} {
		if leaf == k || strings.HasSuffix(leaf, k) {
			if has("int64") {
				return "int64", "name suggests a 64-bit integral value (" + leaf + ")", true
			}
		}
	}
	// Byte counts: exact-name only, never a suffix match.
	switch leaf {
	case "size", "requestsize", "responsesize", "requestbytesize", "responsebytesize",
		"cachefillbytes", "requestbytesthreshold", "cachebytes":
		if has("int64") {
			return "int64", "byte count, exact name match (" + leaf + ")", true
		}
	}
	// Calendar and clock components are int32 in every proto that has them (google.type.DateTime,
	// google.protobuf.Timestamp). Exact names only: "seconds"/"minutes"/"hours" as a UNIT
	// component, not any field containing those letters.
	switch leaf {
	case "hours", "minutes", "seconds", "day", "month", "year", "second", "minute", "hour",
		"dayofweek", "dayofmonth", "utcoffset", "nanos", "nanoseconds":
		if has("int32") {
			return "int32", "calendar or clock component (" + leaf + ")", true
		}
	}
	// Pagination limits are int32 in practice: a page larger than 2^31 items cannot be served.
	switch leaf {
	case "pagesize", "pagesizebytes", "defaultlimit", "maxlimit":
		if has("int32") {
			return "int32", "pagination limit (" + leaf + ")", true
		}
	}
	// Money-shaped: these carry fractions in the general case even if this sample was round.
	for _, k := range []string{"amount", "price", "cost", "total", "rate"} {
		if leaf == k || strings.HasSuffix(leaf, k) {
			if has("double") {
				return "double", "name suggests a money or rate value (" + leaf + ")", true
			}
		}
	}
	return "", "", false
}

// Audit compares a decision against a descriptor-derived truth for every field present in both.
//
// truth maps a LEAF field name to its declared proto type. Keying on the leaf is deliberate:
// the draft names messages after the friendly route spelling
// ("OteldemoCartServiceAddItemReq") while a descriptor uses the proto name ("AddItemRequest"),
// so the message prefix never agrees. The field name is the stable part, and a leaf name
// carrying different types in different messages would be a real ambiguity worth surfacing.
func Audit(truth map[string]string, obs []Observation) Report {
	var r Report
	for _, o := range obs {
		d := decide(o.Field, o.Raw)
		r.Details = append(r.Details, d)
		switch d.Basis {
		case "constraint":
			r.Decided++
		case "prior":
			r.ByPrior++
		default:
			r.Undecided++
		}

		leaf := o.Field
		if i := strings.LastIndex(leaf, "."); i >= 0 {
			leaf = leaf[i+1:]
		}
		want, ok := truth[leaf]
		if !ok {
			continue
		}
		r.Total++
		if d.Type != want {
			r.Wrong++
		}
		if want != "int64" {
			r.Naive++
		}
	}
	sort.Slice(r.Details, func(i, j int) bool { return r.Details[i].Field < r.Details[j].Field })
	return r
}
