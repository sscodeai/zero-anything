package logic

// Money arithmetic, reconstructed from
// opentelemetry-demo/src/checkout/money/money.go.
//
// A protobuf Money carries whole units and nanoseconds (one unit is 1e9 nanos).
// The two fields may have opposite signs, so a sum has to carry between them to
// stay normalised, and validity requires that signs agree unless one side is
// zero.

import (
	"errors"

	pb "github.com/sscodeai/zero-anything/services/checkout/gen"
)

const (
	nanosMin = -999999999
	nanosMax = +999999999
	nanosMod = 1000000000
)

var (
	errInvalidValue        = errors.New("one of the specified money values is invalid")
	errMismatchingCurrency = errors.New("mismatching currency codes")
)

func signMatches(m *pb.Money) bool {
	return m.GetNanos() == 0 || m.GetUnits() == 0 || (m.GetNanos() < 0) == (m.GetUnits() < 0)
}

func validNanos(nanos int32) bool { return nanosMin <= nanos && nanos <= nanosMax }

// isValid reports whether the value has valid units/nanos signs and ranges.
func isValid(m *pb.Money) bool {
	return signMatches(m) && validNanos(m.GetNanos())
}

// sum adds two Money values, normalising the units/nanos pair.
func sum(l, r *pb.Money) (*pb.Money, error) {
	if !isValid(l) || !isValid(r) {
		return &pb.Money{}, errInvalidValue
	} else if l.GetCurrencyCode() != r.GetCurrencyCode() {
		return &pb.Money{}, errMismatchingCurrency
	}
	units := l.GetUnits() + r.GetUnits()
	nanos := l.GetNanos() + r.GetNanos()

	if (units == 0 && nanos == 0) || (units > 0 && nanos >= 0) || (units < 0 && nanos <= 0) {
		// same sign <units, nanos>
		units += int64(nanos / nanosMod)
		nanos = nanos % nanosMod
	} else {
		// different sign. nanos guaranteed to not to go over the limit
		if units > 0 {
			units--
			nanos += nanosMod
		} else {
			units++
			nanos -= nanosMod
		}
	}

	return &pb.Money{
		Units:        units,
		Nanos:        nanos,
		CurrencyCode: l.GetCurrencyCode()}, nil
}

// mustSum is sum with the error dropped: it panics on an invalid value, exactly
// as money.Must(money.Sum(...)) does in the original.
func mustSum(l, r *pb.Money) *pb.Money {
	v, err := sum(l, r)
	if err != nil {
		panic(err)
	}
	return v
}

// multiply scales a Money by a quantity through repeated addition, not
// units*qty. This is the original's MultiplySlow and the quirk is deliberate:
// it yields the same amount but the arithmetic must go through sum.
func multiply(m *pb.Money, qty uint32) *pb.Money {
	out := m
	for qty > 1 {
		out = mustSum(out, m)
		qty--
	}
	return out
}
