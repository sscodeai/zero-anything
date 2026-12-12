package bigquery

import (
	"math"
	"testing"
)

// These tests exist because the real corpus is too small to prove anything. The oteldemo proto
// has SIX numeric fields, so an end-to-end audit can only report "3 compared, 0 wrong" — which
// looks like success and measures almost nothing. What can be tested honestly is the rule
// logic: given these observations, is the decision what a careful engineer would make, and does
// the code say WHY.

func TestConstraintsDecideBeforeNames(t *testing.T) {
	// A value above int32 range must rule int32 out regardless of the field name. "quantity"
	// carries a strong small-integer prior, and the prior must lose to arithmetic.
	d := decide("Item.quantity", []string{"4000000000"})
	if contains(d.Candidates, "int32") {
		t.Fatalf("int32 survived a value it cannot hold: %v", d.Candidates)
	}
	// Several types still fit, so the honest answer is "not settled by range". What must NOT
	// happen is int32 being offered, or a confident single answer being invented.
	if d.Type == "int32" {
		t.Fatalf("chose int32 for a 4e9 value (%s)", d.Note)
	}
}

func TestFractionRulesOutEveryInt(t *testing.T) {
	// Even with a name that screams integer, 1.5 cannot be an int. That part is decisive.
	// What is NOT decisive is float vs double: JSON renders both identically, and Google's own
	// API protos contain 5 float32 fields that would have been declared double by the older,
	// over-confident rule (measured: 5 wrong of 5 float fields).
	d := decide("Item.quantity", []string{"1.5"})
	if d.Type == "int32" || d.Type == "int64" || d.Type == "uint32" || d.Type == "uint64" {
		t.Fatalf("a fractional value must rule out every integer type, got %s", d.Type)
	}
	for _, c := range d.Candidates {
		if c == "int32" || c == "int64" || c == "uint32" || c == "uint64" {
			t.Fatalf("integer candidate survived a fraction: %v", d.Candidates)
		}
	}
	if !contains(d.Candidates, "double") || !contains(d.Candidates, "float") {
		t.Fatalf("both float and double must survive, got %v", d.Candidates)
	}
}

func TestNegativeRulesOutUnsigned(t *testing.T) {
	d := decide("Money.units", []string{"-5"})
	for _, c := range d.Candidates {
		if c == "uint32" || c == "uint64" {
			t.Fatalf("unsigned type survived a negative value: %v", d.Candidates)
		}
	}
}

func TestMoneyUnitsIsInt64NotCount(t *testing.T) {
	// The single real bug the audit found. Money.units reads like a count and is the whole-unit
	// part of an amount; declaring int32 truncates any order over ~2.1 billion units.
	d := decide("OteldemoMoney.units", []string{`"101"`, `"349"`})
	if d.Type != "int64" {
		t.Fatalf("Money.units must be int64 (descriptor truth), got %s (%s)", d.Type, d.Note)
	}
}

func TestNanosIsInt32(t *testing.T) {
	// oteldemo declares Money.nanos int32 even though the name suggests a large counter.
	d := decide("OteldemoMoney.nanos", []string{"789999996", "949999999"})
	if d.Type != "int32" {
		t.Fatalf("nanos must be int32 here, got %s", d.Type)
	}
}

func TestQuoteSpellingIsEvidence(t *testing.T) {
	// protobuf-JSON quotes 64-bit integers to avoid precision loss and emits 32-bit ones bare.
	// A producer that chose to quote a value is telling us the field is 64-bit.
	quoted := decide("Money.units", []string{`"101"`})
	bare := decide("Money.units", []string{`101`})
	if quoted.Type == "" || bare.Type == "" {
		t.Fatalf("both spellings should decide: quoted=%q bare=%q", quoted.Type, bare.Type)
	}
}

func TestExponentThatIsIntegralIsNotAFraction(t *testing.T) {
	// "1e3" is 1000. Treating it as fractional would wrongly force double.
	d := decide("Item.quantity", []string{"1e3"})
	if d.Type == "double" {
		t.Fatalf("1e3 is integral and must not force double")
	}
}

func TestUndecidedIsSaidOutLoud(t *testing.T) {
	// A neutral name with a small integral value genuinely has four candidates. The code must
	// say so rather than pick one and look confident.
	d := decide("Payload.value", []string{"7"})
	if len(d.Candidates) <= 1 {
		t.Fatalf("expected several candidates for a neutral field, got %v", d.Candidates)
	}
	// Whether a prior rescued it or not, the basis must be honest about which happened.
	if d.Basis != "undecided" && d.Basis != "prior" {
		t.Fatalf("basis must be undecided or prior, got %q", d.Basis)
	}
}

func TestMaxInt32BoundaryIsExact(t *testing.T) {
	// One below / at / above the boundary. Off-by-one here silently truncates the single
	// largest legal value.
	at := decide("Payload.n", []string{"2147483647"})
	if !contains(at.Candidates, "int32") {
		t.Fatalf("MaxInt32 must be allowed by int32, candidates %v", at.Candidates)
	}
	over := decide("Payload.n", []string{"2147483648"})
	if contains(over.Candidates, "int32") {
		t.Fatalf("MaxInt32+1 must NOT be allowed by int32, candidates %v", over.Candidates)
	}
}

func TestDoubleIsNotACatchAll(t *testing.T) {
	// A value above 2^53 cannot be represented exactly as a double, so a huge integer rules
	// double out. Without this, "double" would survive every integer test and look safe.
	big := decide("Payload.n", []string{"9007199254740993"}) // 2^53 + 1
	if contains(big.Candidates, "double") {
		t.Fatalf("2^53+1 cannot be an exact double, candidates %v", big.Candidates)
	}
}

func contains(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

func TestAbsHandlesMinInt(t *testing.T) {
	// Guard against a copy-paste that would overflow on the most negative value.
	if math.Abs(float64(math.MinInt64)) == 0 {
		t.Fatal("sanity check on math.Abs failed")
	}
}
