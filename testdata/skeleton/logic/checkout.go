package logic

// SKELETON — business logic removed on purpose.
//
// The migration pipeline fills this in. Everything here compiles and the service starts,
// but every method fails, so the behavioural gate reports red on all surfaces. That is the
// correct starting state: "the skeleton exists, the behaviour does not".
//
// Do not change what is preserved: the type name, NewCheckout, the method signatures, and
// the embedded pb.UnimplementedCheckoutServiceServer. Those are the wiring contract with
// main.go and the generated server interface.

import (
	"context"
	"errors"

	pb "github.com/sscodeai/zero-anything/services/checkout/gen"
	"github.com/sscodeai/zero-anything/services/checkout/internal/svc"
)

// Checkout implements pb.CheckoutServiceServer.
type Checkout struct {
	pb.UnimplementedCheckoutServiceServer
	svc *svc.ServiceContext
}

// NewCheckout keeps the wiring contract main.go depends on.
func NewCheckout(s *svc.ServiceContext) *Checkout {
	return &Checkout{svc: s}
}

var errNotImplemented = errors.New("not implemented: reconstruct from the original service")

// PlaceOrder is the entry point.
//
// The original runs eight steps in this order:
//   cart -> shipping quote -> currency conversion -> charge -> ship -> empty cart
//   -> confirmation mail -> kafka
func (c *Checkout) PlaceOrder(ctx context.Context, req *pb.PlaceOrderRequest) (*pb.PlaceOrderResponse, error) {
	return nil, errNotImplemented
}

// orderPrep is the intermediate the original builds before charging.
type orderPrep struct {
	orderItems   []*pb.OrderItem
	cartItems    []*pb.CartItem
	shippingCost *pb.Money
}

func (c *Checkout) prepare(ctx context.Context, req *pb.PlaceOrderRequest) (orderPrep, error) {
	return orderPrep{}, errNotImplemented
}

func (c *Checkout) getCart(ctx context.Context, userID string) ([]*pb.CartItem, error) {
	return nil, errNotImplemented
}

func (c *Checkout) emptyCart(ctx context.Context, userID string) error {
	return errNotImplemented
}

func (c *Checkout) priceItems(ctx context.Context, items []*pb.CartItem, toCurrency string) ([]*pb.OrderItem, error) {
	return nil, errNotImplemented
}

func (c *Checkout) convert(ctx context.Context, from *pb.Money, toCurrency string) (*pb.Money, error) {
	return nil, errNotImplemented
}

func (c *Checkout) quoteShipping(ctx context.Context, address *pb.Address, items []*pb.CartItem) (*pb.Money, error) {
	return nil, errNotImplemented
}

func (c *Checkout) shipOrder(ctx context.Context, address *pb.Address, items []*pb.CartItem) (string, error) {
	return "", errNotImplemented
}

func (c *Checkout) chargeCard(ctx context.Context, amount *pb.Money, card *pb.CreditCardInfo) (string, error) {
	return "", errNotImplemented
}

func (c *Checkout) sendConfirmation(ctx context.Context, email string, order *pb.OrderResult) error {
	return errNotImplemented
}

func (c *Checkout) publish(order *pb.OrderResult) {}
