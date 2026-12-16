package logic

// Checkout is the go-zero rewrite of the Astronomy Shop checkout service.
//
// The behaviour is a reconstruction of opentelemetry-demo/src/checkout/main.go.
// The quirks are load-bearing and must not be "fixed":
//   - a failed confirmation email is logged and ignored; the order still succeeds
//   - the cart is emptied after shipping and the error from doing so is ignored
//   - a line total is repeated addition (MultiplySlow), not units*quantity
//   - the shipping quote is requested in USD and converted to the user currency
//     afterwards, never the other way round

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	pb "github.com/sscodeai/zero-anything/services/checkout/gen"
	"github.com/sscodeai/zero-anything/services/checkout/internal/svc"
)

// emailRequestTimeout bounds the confirmation mail, as the original does with
// context.WithTimeout(ctx, time.Second).
const emailRequestTimeout = time.Second

// Checkout implements pb.CheckoutServiceServer.
type Checkout struct {
	pb.UnimplementedCheckoutServiceServer
	svc *svc.ServiceContext
}

// NewCheckout keeps the wiring contract main.go depends on.
func NewCheckout(s *svc.ServiceContext) *Checkout {
	return &Checkout{svc: s}
}

// PlaceOrder is the entry point.
//
// The original runs eight steps in this order:
//
//	cart -> shipping quote -> currency conversion -> charge -> ship -> empty cart
//	-> confirmation mail -> kafka
func (c *Checkout) PlaceOrder(ctx context.Context, req *pb.PlaceOrderRequest) (*pb.PlaceOrderResponse, error) {
	logx.WithContext(ctx).Infof("placing order: user_id=%s user_currency=%s", req.GetUserId(), req.GetUserCurrency())

	orderID, err := uuid.NewUUID()
	if err != nil {
		logx.WithContext(ctx).Errorf("failed to generate order uuid: %v", err)
		return nil, status.Errorf(codes.Internal, "failed to generate order uuid")
	}

	prep, err := c.prepare(ctx, req)
	if err != nil {
		logx.WithContext(ctx).Errorf("failed to prepare order items and shipping quote: %v", err)
		return nil, status.Error(codes.Internal, err.Error())
	}

	total := &pb.Money{
		CurrencyCode: req.GetUserCurrency(),
		Units:        0,
		Nanos:        0,
	}
	total = mustSum(total, prep.shippingCost)
	for _, it := range prep.orderItems {
		multPrice := multiply(it.GetCost(), uint32(it.GetItem().GetQuantity())) //nolint:gosec // preserve the original service quantity conversion
		total = mustSum(total, multPrice)
	}

	txID, err := c.chargeCard(ctx, total, req.GetCreditCard())
	if err != nil {
		logx.WithContext(ctx).Errorf("failed to charge card: %v", err)
		return nil, status.Errorf(codes.Internal, "failed to charge card: %+v", err)
	}

	shippingTrackingID, err := c.shipOrder(ctx, req.GetAddress(), prep.cartItems)
	if err != nil {
		logx.WithContext(ctx).Errorf("failed to ship order: %v", err)
		return nil, status.Errorf(codes.Unavailable, "shipping error: %+v", err)
	}

	// The cart is cleared as a side effect of a successful order and the error
	// from doing so is discarded, as in the original.
	_ = c.emptyCart(ctx, req.GetUserId())

	orderResult := &pb.OrderResult{
		OrderId:            orderID.String(),
		ShippingTrackingId: shippingTrackingID,
		ShippingCost:       prep.shippingCost,
		ShippingAddress:    req.GetAddress(),
		Items:              prep.orderItems,
	}

	logx.WithContext(ctx).Infof("order placed: %s, %d distinct items, tx %s", orderID.String(), len(prep.orderItems), txID)

	// A failed confirmation mail is logged and ignored: the order still succeeds.
	if err := c.sendConfirmation(ctx, req.GetEmail(), orderResult); err != nil {
		logx.WithContext(ctx).Errorf("failed to send order confirmation: %v", err)
	}

	c.publish(orderResult)

	return &pb.PlaceOrderResponse{Order: orderResult}, nil
}

// orderPrep is the intermediate the original builds before charging.
type orderPrep struct {
	orderItems   []*pb.OrderItem
	cartItems    []*pb.CartItem
	shippingCost *pb.Money
}

func (c *Checkout) prepare(ctx context.Context, req *pb.PlaceOrderRequest) (orderPrep, error) {
	var out orderPrep

	cartItems, err := c.getCart(ctx, req.GetUserId())
	if err != nil {
		return out, fmt.Errorf("cart failure: %w", err)
	}
	orderItems, err := c.priceItems(ctx, cartItems, req.GetUserCurrency())
	if err != nil {
		return out, fmt.Errorf("failed to prepare order: %w", err)
	}
	// The quote is asked for in USD and converted afterwards.
	shippingUSD, err := c.quoteShipping(ctx, req.GetAddress(), cartItems)
	if err != nil {
		return out, fmt.Errorf("shipping quote failure: %w", err)
	}
	shippingPrice, err := c.convert(ctx, shippingUSD, req.GetUserCurrency())
	if err != nil {
		return out, fmt.Errorf("failed to convert shipping cost to currency: %w", err)
	}

	out.shippingCost = shippingPrice
	out.cartItems = cartItems
	out.orderItems = orderItems
	return out, nil
}

func (c *Checkout) getCart(ctx context.Context, userID string) ([]*pb.CartItem, error) {
	cart, err := c.svc.Cart.GetCart(ctx, &pb.GetCartRequest{UserId: userID})
	if err != nil {
		return nil, fmt.Errorf("failed to get user cart during checkout: %w", err)
	}
	return cart.GetItems(), nil
}

func (c *Checkout) emptyCart(ctx context.Context, userID string) error {
	if _, err := c.svc.Cart.EmptyCart(ctx, &pb.EmptyCartRequest{UserId: userID}); err != nil {
		return fmt.Errorf("failed to empty user cart during checkout: %w", err)
	}
	return nil
}

func (c *Checkout) priceItems(ctx context.Context, items []*pb.CartItem, toCurrency string) ([]*pb.OrderItem, error) {
	out := make([]*pb.OrderItem, len(items))

	for i, item := range items {
		product, err := c.svc.ProductCatalog.GetProduct(ctx, &pb.GetProductRequest{Id: item.GetProductId()})
		if err != nil {
			return nil, fmt.Errorf("failed to get product #%q", item.GetProductId())
		}
		price, err := c.convert(ctx, product.GetPriceUsd(), toCurrency)
		if err != nil {
			return nil, fmt.Errorf("failed to convert price of %q to %s", item.GetProductId(), toCurrency)
		}
		out[i] = &pb.OrderItem{
			Item: item,
			Cost: price,
		}
	}
	return out, nil
}

func (c *Checkout) convert(ctx context.Context, from *pb.Money, toCurrency string) (*pb.Money, error) {
	result, err := c.svc.Currency.Convert(ctx, &pb.CurrencyConversionRequest{
		From:   from,
		ToCode: toCurrency,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to convert currency: %w", err)
	}
	return result, err
}

func (c *Checkout) quoteShipping(ctx context.Context, address *pb.Address, items []*pb.CartItem) (*pb.Money, error) {
	quotePayload, err := json.Marshal(map[string]interface{}{
		"address": address,
		"items":   items,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal ship order request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.svc.ShippingURL+"/get-quote", bytes.NewBuffer(quotePayload))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.svc.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed POST to shipping service: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed POST to shipping service: expected 200, got %d", resp.StatusCode)
	}

	shippingQuoteBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read shipping quote response: %w", err)
	}

	var quoteResp struct {
		CostUsd *pb.Money `json:"cost_usd"`
	}
	if err := json.Unmarshal(shippingQuoteBytes, &quoteResp); err != nil {
		return nil, fmt.Errorf("failed to unmarshal shipping quote: %w", err)
	}
	if quoteResp.CostUsd == nil {
		return nil, fmt.Errorf("shipping quote missing cost_usd field")
	}

	return quoteResp.CostUsd, nil
}

func (c *Checkout) shipOrder(ctx context.Context, address *pb.Address, items []*pb.CartItem) (string, error) {
	shipPayload, err := json.Marshal(map[string]interface{}{
		"address": address,
		"items":   items,
	})
	if err != nil {
		return "", fmt.Errorf("failed to marshal ship order request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.svc.ShippingURL+"/ship-order", bytes.NewBuffer(shipPayload))
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.svc.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed POST to shipping service: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("failed POST to shipping service: expected 200, got %d", resp.StatusCode)
	}

	trackingRespBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read ship order response: %w", err)
	}

	var shipResp struct {
		TrackingID string `json:"tracking_id"`
	}
	if err := json.Unmarshal(trackingRespBytes, &shipResp); err != nil {
		return "", fmt.Errorf("failed to unmarshal ship order response: %w", err)
	}
	if shipResp.TrackingID == "" {
		return "", fmt.Errorf("ship order response missing tracking_id field")
	}

	return shipResp.TrackingID, nil
}

func (c *Checkout) chargeCard(ctx context.Context, amount *pb.Money, card *pb.CreditCardInfo) (string, error) {
	paymentResp, err := c.svc.Payment.Charge(ctx, &pb.ChargeRequest{
		Amount:     amount,
		CreditCard: card,
	})
	if err != nil {
		return "", fmt.Errorf("could not charge the card: %w", err)
	}
	return paymentResp.GetTransactionId(), nil
}

func (c *Checkout) sendConfirmation(ctx context.Context, email string, order *pb.OrderResult) error {
	emailPayload, err := json.Marshal(map[string]interface{}{
		"email": email,
		"order": order,
	})
	if err != nil {
		return fmt.Errorf("failed to marshal order to JSON: %w", err)
	}

	emailCtx, cancel := context.WithTimeout(ctx, emailRequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(emailCtx, "POST", c.svc.EmailURL+"/send_order_confirmation", bytes.NewBuffer(emailPayload))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.svc.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("failed POST to email service: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed POST to email service: expected 200, got %d", resp.StatusCode)
	}

	return nil
}

// publish sends the order event to Kafka. The edge is disabled when no broker
// is configured, which in the original is an empty KAFKA_ADDR.
func (c *Checkout) publish(order *pb.OrderResult) {
	if c.svc.Kafka == nil {
		return
	}

	message, err := proto.Marshal(order)
	if err != nil {
		logx.Errorf("failed to marshal order message to protobuf: %v", err)
		return
	}

	timeout := time.Duration(c.svc.Config.Upstreams.TimeoutMs) * time.Millisecond
	if err := c.svc.Kafka.Send(message, timeout); err != nil {
		logx.Errorf("failed to publish order %s to kafka: %v", order.GetOrderId(), err)
	}
}
