package logic

// SKELETON — money arithmetic removed on purpose.
//
// The carry rules are the part most easily got wrong: a protobuf Money carries whole units
// and nanoseconds (one unit is 1e9 nanos), the two fields can have opposite signs, and a
// sum must normalise the pair. Implement what the flow needs; the original's rules are in
// opentelemetry-demo/src/checkout/money/money.go.

import pb "github.com/sscodeai/zero-anything/services/checkout/gen"

// sum adds two Money values.
func sum(l, r *pb.Money) (*pb.Money, error) {
	return nil, errNotImplemented
}

// mustSum is sum with the error dropped.
func mustSum(l, r *pb.Money) *pb.Money {
	return nil
}

// multiply scales a Money by a quantity.
func multiply(m *pb.Money, qty uint32) *pb.Money {
	return nil
}
