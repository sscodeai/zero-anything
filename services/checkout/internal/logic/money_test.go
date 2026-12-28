package logic

import (
	"errors"
	"testing"

	pb "github.com/sscodeai/zero-anything/services/checkout/gen"
)

func TestSignMatchesAndValidNanos(t *testing.T) {
	for _, tc := range []struct {
		name string
		m    *pb.Money
		want bool
	}{
		{"zero", &pb.Money{}, true},
		{"positive both", &pb.Money{Units: 1, Nanos: 1}, true},
		{"negative both", &pb.Money{Units: -1, Nanos: -1}, true},
		{"zero nanos", &pb.Money{Units: 1, Nanos: 0}, true},
		{"zero units", &pb.Money{Units: 0, Nanos: 5}, true},
		{"opposite signs", &pb.Money{Units: 1, Nanos: -1}, false},
		{"opposite negative", &pb.Money{Units: -1, Nanos: 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := signMatches(tc.m); got != tc.want {
				t.Fatalf("signMatches = %v, want %v", got, tc.want)
			}
			if got := isValid(tc.m); got != tc.want {
				t.Fatalf("isValid = %v, want %v", got, tc.want)
			}
		})
	}
	if !validNanos(nanosMin) || !validNanos(nanosMax) || !validNanos(0) {
		t.Fatal("validNanos rejected an in-range value")
	}
	if validNanos(nanosMin-1) || validNanos(nanosMax+1) {
		t.Fatal("validNanos accepted an out-of-range value")
	}
}

func TestSumNormalisesUnitsAndNanos(t *testing.T) {
	tests := []struct {
		name string
		l, r *pb.Money
		want *pb.Money
	}{
		{
			name: "carry nanos into units",
			l:    &pb.Money{CurrencyCode: "USD", Units: 5, Nanos: 500_000_000},
			r:    &pb.Money{CurrencyCode: "USD", Units: 2, Nanos: 700_000_000},
			want: &pb.Money{CurrencyCode: "USD", Units: 8, Nanos: 200_000_000},
		},
		{
			name: "borrow nanos from positive units",
			l:    &pb.Money{CurrencyCode: "USD", Units: 5, Nanos: 0},
			r:    &pb.Money{CurrencyCode: "USD", Units: -1, Nanos: -500_000_000},
			want: &pb.Money{CurrencyCode: "USD", Units: 3, Nanos: 500_000_000},
		},
		{
			name: "net negative same sign nanos",
			l:    &pb.Money{CurrencyCode: "EUR", Units: -5, Nanos: -500_000_000},
			r:    &pb.Money{CurrencyCode: "EUR", Units: 2, Nanos: 0},
			want: &pb.Money{CurrencyCode: "EUR", Units: -3, Nanos: -500_000_000},
		},
		{
			name: "zero units carry positive nanos",
			l:    &pb.Money{CurrencyCode: "USD", Units: 0, Nanos: 500_000_000},
			r:    &pb.Money{CurrencyCode: "USD", Units: 0, Nanos: 600_000_000},
			want: &pb.Money{CurrencyCode: "USD", Units: 1, Nanos: 100_000_000},
		},
		{
			name: "zero amounts",
			l:    &pb.Money{CurrencyCode: "USD"},
			r:    &pb.Money{CurrencyCode: "USD"},
			want: &pb.Money{CurrencyCode: "USD"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sum(tt.l, tt.r)
			if err != nil {
				t.Fatalf("sum: %v", err)
			}
			if got.GetUnits() != tt.want.GetUnits() || got.GetNanos() != tt.want.GetNanos() || got.GetCurrencyCode() != tt.want.GetCurrencyCode() {
				t.Fatalf("sum = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestSumRejectsInvalidMoney(t *testing.T) {
	usd := &pb.Money{CurrencyCode: "USD", Units: 1}
	if _, err := sum(usd, &pb.Money{CurrencyCode: "USD", Units: 1, Nanos: nanosMax + 1}); !errors.Is(err, errInvalidValue) {
		t.Fatalf("invalid nanos error = %v, want errInvalidValue", err)
	}
	if _, err := sum(usd, &pb.Money{CurrencyCode: "EUR", Units: 1}); !errors.Is(err, errMismatchingCurrency) {
		t.Fatalf("currency error = %v, want errMismatchingCurrency", err)
	}
}

func TestMultiplyIsRepeatedAddition(t *testing.T) {
	price := &pb.Money{CurrencyCode: "USD", Units: 1, Nanos: 250_000_000}
	for _, tc := range []struct {
		qty  uint32
		want *pb.Money
	}{
		{0, &pb.Money{CurrencyCode: "USD", Units: 1, Nanos: 250_000_000}},
		{1, &pb.Money{CurrencyCode: "USD", Units: 1, Nanos: 250_000_000}},
		{2, &pb.Money{CurrencyCode: "USD", Units: 2, Nanos: 500_000_000}},
		{4, &pb.Money{CurrencyCode: "USD", Units: 5, Nanos: 0}},
	} {
		got := multiply(price, tc.qty)
		if got.GetUnits() != tc.want.GetUnits() || got.GetNanos() != tc.want.GetNanos() || got.GetCurrencyCode() != "USD" {
			t.Errorf("multiply(qty=%d) = %+v, want %+v", tc.qty, got, tc.want)
		}
	}
}

func TestMustSumPanicsOnInvalidMoney(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("mustSum did not panic on invalid input")
		}
	}()
	mustSum(&pb.Money{CurrencyCode: "USD", Units: 1}, &pb.Money{CurrencyCode: "USD", Units: 1, Nanos: nanosMax + 1})
}
