package logic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc"

	pb "github.com/sscodeai/zero-anything/services/checkout/gen"
	"github.com/sscodeai/zero-anything/services/checkout/internal/svc"
)

type fakeCartClient struct {
	pb.CartServiceClient
	items    []*pb.CartItem
	getErr   error
	emptyErr error
	emptied  []string
}

func (f *fakeCartClient) GetCart(_ context.Context, _ *pb.GetCartRequest, _ ...grpc.CallOption) (*pb.Cart, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return &pb.Cart{Items: f.items}, nil
}

func (f *fakeCartClient) EmptyCart(_ context.Context, req *pb.EmptyCartRequest, _ ...grpc.CallOption) (*pb.Empty, error) {
	f.emptied = append(f.emptied, req.GetUserId())
	if f.emptyErr != nil {
		return nil, f.emptyErr
	}
	return &pb.Empty{}, nil
}

type fakeProductClient struct {
	pb.ProductCatalogServiceClient
	price *pb.Money
	err   error
}

func (f *fakeProductClient) GetProduct(_ context.Context, _ *pb.GetProductRequest, _ ...grpc.CallOption) (*pb.Product, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &pb.Product{PriceUsd: f.price}, nil
}

type fakeCurrencyClient struct {
	pb.CurrencyServiceClient
	mu      sync.Mutex
	convert func(req *pb.CurrencyConversionRequest) (*pb.Money, error)
	calls   []*pb.CurrencyConversionRequest
}

func (f *fakeCurrencyClient) Convert(_ context.Context, req *pb.CurrencyConversionRequest, _ ...grpc.CallOption) (*pb.Money, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	f.mu.Unlock()
	if f.convert != nil {
		return f.convert(req)
	}
	return &pb.Money{CurrencyCode: req.GetToCode(), Units: req.GetFrom().GetUnits(), Nanos: req.GetFrom().GetNanos()}, nil
}

type fakePaymentClient struct {
	pb.PaymentServiceClient
	err error
}

func (f *fakePaymentClient) Charge(_ context.Context, _ *pb.ChargeRequest, _ ...grpc.CallOption) (*pb.ChargeResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &pb.ChargeResponse{TransactionId: "tx-1"}, nil
}

func newCheckoutWithFakes(shippingURL, emailURL string) (*Checkout, *fakeCartClient, *fakeCurrencyClient) {
	cart := &fakeCartClient{items: []*pb.CartItem{{ProductId: "p1", Quantity: 2}}}
	cur := &fakeCurrencyClient{}
	c := &Checkout{svc: &svc.ServiceContext{
		Cart:           cart,
		ProductCatalog: &fakeProductClient{price: &pb.Money{CurrencyCode: "USD", Units: 10}},
		Currency:       cur,
		Payment:        &fakePaymentClient{},
		ShippingURL:    shippingURL,
		EmailURL:       emailURL,
		HTTP:           &http.Client{},
	}}
	return c, cart, cur
}

func TestPrepareUsesFakesAndShippingQuote(t *testing.T) {
	var quoteCalls int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/get-quote" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "p1") {
			t.Errorf("quote request missing cart item: %s", body)
		}
		mu.Lock()
		quoteCalls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"cost_usd":{"currency_code":"USD","units":8,"nanos":990000000}}`))
	}))
	defer srv.Close()

	c, _, cur := newCheckoutWithFakes(srv.URL, srv.URL)
	req := &pb.PlaceOrderRequest{
		UserId:       "u1",
		UserCurrency: "USD",
		Address:      &pb.Address{Country: "US"},
		CreditCard:   &pb.CreditCardInfo{},
	}
	prep, err := c.prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if quoteCalls != 1 {
		t.Fatalf("quote calls = %d, want 1", quoteCalls)
	}
	if len(prep.cartItems) != 1 || len(prep.orderItems) != 1 {
		t.Fatalf("prep = %+v", prep)
	}
	if prep.shippingCost.GetUnits() != 8 || prep.shippingCost.GetNanos() != 990_000_000 {
		t.Fatalf("shippingCost = %+v", prep.shippingCost)
	}
	cur.mu.Lock()
	calls := len(cur.calls)
	cur.mu.Unlock()
	if calls != 2 {
		t.Fatalf("currency convert calls = %d, want 2 (product and shipping)", calls)
	}
	if got := prep.orderItems[0].GetCost().GetUnits(); got != 10 {
		t.Fatalf("item cost units = %d, want 10", got)
	}
}

func TestPrepareErrorsAreWrappedWithStage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/get-quote" {
			_, _ = w.Write([]byte(`{"cost_usd":{"currency_code":"USD","units":8,"nanos":990000000}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failSrv.Close()

	tests := []struct {
		name    string
		setup   func(c *Checkout, cart *fakeCartClient, cur *fakeCurrencyClient)
		wantSub string
	}{
		{
			name: "cart failure",
			setup: func(_ *Checkout, cart *fakeCartClient, _ *fakeCurrencyClient) {
				cart.getErr = errors.New("cart down")
			},
			wantSub: "cart failure",
		},
		{
			name: "product failure",
			setup: func(c *Checkout, _ *fakeCartClient, _ *fakeCurrencyClient) {
				c.svc.ProductCatalog = &fakeProductClient{err: errors.New("catalog down")}
			},
			wantSub: "failed to prepare order",
		},
		{
			name: "shipping quote failure",
			setup: func(c *Checkout, _ *fakeCartClient, _ *fakeCurrencyClient) {
				c.svc.ShippingURL = failSrv.URL
			},
			wantSub: "shipping quote failure",
		},
		{
			name: "shipping convert failure",
			setup: func(c *Checkout, _ *fakeCartClient, cur *fakeCurrencyClient) {
				c.svc.ShippingURL = srv.URL
				var calls int
				cur.convert = func(req *pb.CurrencyConversionRequest) (*pb.Money, error) {
					calls++
					if calls == 2 {
						return nil, errors.New("currency down")
					}
					return &pb.Money{CurrencyCode: req.GetToCode(), Units: req.GetFrom().GetUnits()}, nil
				}
			},
			wantSub: "failed to convert shipping cost",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, cart, cur := newCheckoutWithFakes(srv.URL, srv.URL)
			tt.setup(c, cart, cur)
			_, err := c.prepare(context.Background(), &pb.PlaceOrderRequest{UserId: "u1", UserCurrency: "USD", Address: &pb.Address{}})
			if err == nil || !strings.Contains(err.Error(), tt.wantSub) {
				t.Fatalf("prepare error = %v, want substring %q", err, tt.wantSub)
			}
		})
	}
}

func TestGetCartEmptyCartAndConvert(t *testing.T) {
	c, cart, cur := newCheckoutWithFakes("http://127.0.0.1:1", "http://127.0.0.1:1")
	items, err := c.getCart(context.Background(), "u1")
	if err != nil || len(items) != 1 {
		t.Fatalf("getCart = %v, %v", items, err)
	}
	if err := c.emptyCart(context.Background(), "u1"); err != nil {
		t.Fatalf("emptyCart: %v", err)
	}
	if len(cart.emptied) != 1 || cart.emptied[0] != "u1" {
		t.Fatalf("emptied = %v", cart.emptied)
	}
	cart.emptyErr = errors.New("empty failed")
	if err := c.emptyCart(context.Background(), "u1"); err == nil {
		t.Fatal("emptyCart error not propagated")
	}

	cur.convert = func(req *pb.CurrencyConversionRequest) (*pb.Money, error) {
		return &pb.Money{CurrencyCode: req.GetToCode(), Units: 7}, nil
	}
	got, err := c.convert(context.Background(), &pb.Money{CurrencyCode: "USD", Units: 1}, "EUR")
	if err != nil || got.GetUnits() != 7 || got.GetCurrencyCode() != "EUR" {
		t.Fatalf("convert = %+v, %v", got, err)
	}
	cur.convert = func(*pb.CurrencyConversionRequest) (*pb.Money, error) { return nil, errors.New("no fx") }
	if _, err := c.convert(context.Background(), &pb.Money{}, "EUR"); err == nil {
		t.Fatal("convert error not propagated")
	}
}

func TestQuoteShippingErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		url     string
		wantSub string
	}{
		{
			name:    "non-200",
			handler: func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) },
			wantSub: "expected 200",
		},
		{
			name: "malformed json",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{`))
			},
			wantSub: "unmarshal shipping quote",
		},
		{
			name: "missing cost_usd",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{}`))
			},
			wantSub: "missing cost_usd",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			c, _, _ := newCheckoutWithFakes(srv.URL, srv.URL)
			_, err := c.quoteShipping(context.Background(), &pb.Address{}, nil)
			if err == nil || !strings.Contains(err.Error(), tt.wantSub) {
				t.Fatalf("quoteShipping error = %v, want %q", err, tt.wantSub)
			}
		})
	}
	// A closed server exercises the transport error path.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	c, _, _ := newCheckoutWithFakes(url, url)
	if _, err := c.quoteShipping(context.Background(), &pb.Address{}, nil); err == nil || !strings.Contains(err.Error(), "failed POST to shipping service") {
		t.Fatalf("quoteShipping transport error = %v", err)
	}
}

func TestShipOrderAndSendConfirmation(t *testing.T) {
	var gotPath string
	var gotBody []byte
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotPath = r.URL.Path
		gotBody = b
		mu.Unlock()
		switch r.URL.Path {
		case "/ship-order":
			_, _ = w.Write([]byte(`{"tracking_id":"track-1"}`))
		case "/send_order_confirmation":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c, _, _ := newCheckoutWithFakes(srv.URL, srv.URL)
	tracking, err := c.shipOrder(context.Background(), &pb.Address{Country: "US"}, []*pb.CartItem{{ProductId: "p1", Quantity: 1}})
	if err != nil || tracking != "track-1" {
		t.Fatalf("shipOrder = %q, %v", tracking, err)
	}
	mu.Lock()
	if gotPath != "/ship-order" || !strings.Contains(string(gotBody), "US") {
		t.Fatalf("ship request path=%q body=%s", gotPath, gotBody)
	}
	mu.Unlock()

	if err := c.sendConfirmation(context.Background(), "user@example.test", &pb.OrderResult{OrderId: "o1"}); err != nil {
		t.Fatalf("sendConfirmation: %v", err)
	}
	mu.Lock()
	if gotPath != "/send_order_confirmation" {
		t.Fatalf("confirmation path = %q", gotPath)
	}
	var payload map[string]any
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("confirmation body is not JSON: %v", err)
	}
	if payload["email"] != "user@example.test" {
		t.Fatalf("confirmation payload = %v", payload)
	}
	mu.Unlock()

	// Error path: non-200 from the ship endpoint.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer bad.Close()
	cBad, _, _ := newCheckoutWithFakes(bad.URL, bad.URL)
	if _, err := cBad.shipOrder(context.Background(), &pb.Address{}, nil); err == nil || !strings.Contains(err.Error(), "expected 200") {
		t.Fatalf("ship non-200 error = %v", err)
	}
	if err := cBad.sendConfirmation(context.Background(), "u@example.test", &pb.OrderResult{}); err == nil || !strings.Contains(err.Error(), "expected 200") {
		t.Fatalf("mail non-200 error = %v", err)
	}
}

func TestShipOrderMalformedResponses(t *testing.T) {
	responses := map[string]string{
		"malformed": `{`,
		"empty":     `{}`,
	}
	for name, body := range responses {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()
			c, _, _ := newCheckoutWithFakes(srv.URL, srv.URL)
			if _, err := c.shipOrder(context.Background(), &pb.Address{}, nil); err == nil {
				t.Fatalf("shipOrder accepted %s response", name)
			}
		})
	}
	// Failing request creation (invalid URL) is returned before any network call.
	c, _, _ := newCheckoutWithFakes("://bad-url", "://bad-url")
	if _, err := c.quoteShipping(context.Background(), &pb.Address{}, nil); err == nil {
		t.Fatal("quoteShipping succeeded with invalid URL")
	}
	if _, err := c.shipOrder(context.Background(), &pb.Address{}, nil); err == nil {
		t.Fatal("shipOrder succeeded with invalid URL")
	}
	if err := c.sendConfirmation(context.Background(), "u@example.test", &pb.OrderResult{}); err == nil {
		t.Fatal("sendConfirmation succeeded with invalid URL")
	}
}

func TestChargeCardAndPublishNoOp(t *testing.T) {
	c, _, _ := newCheckoutWithFakes("http://127.0.0.1:1", "http://127.0.0.1:1")
	tx, err := c.chargeCard(context.Background(), &pb.Money{CurrencyCode: "USD", Units: 1}, &pb.CreditCardInfo{})
	if err != nil || tx != "tx-1" {
		t.Fatalf("chargeCard = %q, %v", tx, err)
	}
	c.svc.Payment = &fakePaymentClient{err: errors.New("declined")}
	if _, err := c.chargeCard(context.Background(), &pb.Money{}, &pb.CreditCardInfo{}); err == nil {
		t.Fatal("chargeCard error not propagated")
	}
	// A nil Kafka client disables publishing, matching an empty broker config.
	c.publish(&pb.OrderResult{OrderId: "o1"})
}
