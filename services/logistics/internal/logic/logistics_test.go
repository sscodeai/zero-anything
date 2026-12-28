package logic

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/sscodeai/zero-anything/services/logistics/internal/config"
	"github.com/sscodeai/zero-anything/services/logistics/internal/svc"
)

func testConfig() config.Config {
	return config.Config{
		Pricing: config.PricingConf{CostPerItem: 8.99, RoundToCents: true},
		Ship: config.ShipConf{
			IntlShippingSlowdownSecs: 0,
			DomesticCountries:        []string{"US", "USA", "UNITED STATES", "UNITED STATES OF AMERICA"},
		},
	}
}

func testLogistics() *Logistics {
	return NewLogistics(svc.NewServiceContext(testConfig()))
}

func TestQuoteUnitPrice(t *testing.T) {
	l := testLogistics()
	for _, tc := range []struct {
		count int
		want  float64
	}{
		{0, 0},
		{1, 8.99},
		{2, 17.98},
		{3, 26.97},
		{10, 89.90},
	} {
		if got := l.quoteUnitPrice(tc.count); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("quoteUnitPrice(%d) = %v, want %v", tc.count, got, tc.want)
		}
	}

	// Rounding is a named policy: when disabled, the raw product is returned.
	raw := &Logistics{cfg: config.Config{Pricing: config.PricingConf{CostPerItem: 1.234, RoundToCents: false}}}
	if got := raw.quoteUnitPrice(2); math.Abs(got-2.468) > 1e-9 {
		t.Errorf("unrounded quoteUnitPrice = %v, want 2.468", got)
	}
}

func TestSplitCents(t *testing.T) {
	cases := []struct {
		value     float64
		wantUnits uint64
		wantNanos uint32
	}{
		{0, 0, 0},
		{0.01, 0, 10_000_000},
		{8.99, 8, 990_000_000},
		{12.34, 12, 340_000_000},
		{17.98, 17, 980_000_000},
	}
	for _, tc := range cases {
		units, nanos := splitCents(tc.value)
		if units != tc.wantUnits || nanos != tc.wantNanos {
			t.Errorf("splitCents(%v) = (%d, %d), want (%d, %d)", tc.value, units, nanos, tc.wantUnits, tc.wantNanos)
		}
	}
}

func TestCartItemUnmarshalJSON(t *testing.T) {
	tests := []struct {
		name string
		body string
		want CartItem
	}{
		{"snake", `{"product_id":"p1","quantity":2}`, CartItem{ProductID: "p1", Quantity: 2}},
		{"camel", `{"productId":"p2","quantity":3}`, CartItem{ProductID: "p2", Quantity: 3}},
		{"snake wins", `{"product_id":"snake","productId":"camel","quantity":1}`, CartItem{ProductID: "snake", Quantity: 1}},
		{"empty", `{}`, CartItem{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got CartItem
			if err := json.Unmarshal([]byte(tt.body), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got != tt.want {
				t.Fatalf("CartItem = %+v, want %+v", got, tt.want)
			}
		})
	}
	var bad CartItem
	if err := json.Unmarshal([]byte(`{`), &bad); err == nil {
		t.Fatal("invalid CartItem JSON succeeded, want error")
	}
}

func TestAddressUnmarshalJSON(t *testing.T) {
	tests := []struct {
		name string
		body string
		want Address
	}{
		{
			name: "snake",
			body: `{"street_address":"1 Main St","city":"Mountain View","state":"CA","country":"US","zip_code":"94043"}`,
			want: Address{StreetAddress: "1 Main St", City: "Mountain View", State: "CA", Country: "US", ZipCode: "94043"},
		},
		{
			name: "camel",
			body: `{"streetAddress":"2 Side St","city":"Austin","state":"TX","country":"US","zipCode":"78701"}`,
			want: Address{StreetAddress: "2 Side St", City: "Austin", State: "TX", Country: "US", ZipCode: "78701"},
		},
		{
			name: "mixed",
			body: `{"streetAddress":"3 Mix St","street_address":"","city":"Denver","state":"CO","country":"US","zipCode":"80202"}`,
			want: Address{StreetAddress: "3 Mix St", City: "Denver", State: "CO", Country: "US", ZipCode: "80202"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got Address
			if err := json.Unmarshal([]byte(tt.body), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got != tt.want {
				t.Fatalf("Address = %+v, want %+v", got, tt.want)
			}
		})
	}
	var bad Address
	if err := json.Unmarshal([]byte(`{`), &bad); err == nil {
		t.Fatal("invalid Address JSON succeeded, want error")
	}
}

func TestGetQuoteHandler(t *testing.T) {
	l := testLogistics()
	body := `{"items":[{"productId":"p1","quantity":2},{"product_id":"p2","quantity":1}],"address":{"zipCode":"94043"}}`
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/get-quote", strings.NewReader(body))
	rec := httptest.NewRecorder()
	l.GetQuote(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var got GetQuoteResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v (body=%s)", err, rec.Body.String())
	}
	if got.CostUSD == nil || got.CostUSD.CurrencyCode != "USD" {
		t.Fatalf("response = %+v", got)
	}
	if got.CostUSD.Units != 26 || got.CostUSD.Nanos != 970_000_000 {
		t.Fatalf("money = %+v, want 26 units 970000000 nanos", got.CostUSD)
	}
}

func TestGetQuoteHandlerRejectsMalformedBody(t *testing.T) {
	l := testLogistics()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/get-quote", strings.NewReader(`{`))
	rec := httptest.NewRecorder()
	l.GetQuote(rec, req)
	if rec.Code >= 200 && rec.Code < 300 {
		t.Fatalf("malformed body accepted with status %d", rec.Code)
	}
}

func TestQuoteHandler(t *testing.T) {
	l := testLogistics()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/getquote", strings.NewReader(`{"numberOfItems":2}`))
	rec := httptest.NewRecorder()
	l.Quote(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != "17.98" {
		t.Fatalf("body = %q, want 17.98", got)
	}

	req = httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/getquote", strings.NewReader(`{`))
	rec = httptest.NewRecorder()
	l.Quote(rec, req)
	if rec.Code >= 200 && rec.Code < 300 {
		t.Fatalf("malformed body accepted with status %d", rec.Code)
	}
}

func TestIsOutsideUS(t *testing.T) {
	l := testLogistics()
	if l.isOutsideUS(nil) {
		t.Fatal("nil address should not be outside US")
	}
	for _, country := range []string{"US", " us ", "United States", "USA", " united states of america "} {
		if l.isOutsideUS(&Address{Country: country}) {
			t.Errorf("country %q classified as outside US", country)
		}
	}
	for _, country := range []string{"CA", "Germany", "", "United Kingdom"} {
		if !l.isOutsideUS(&Address{Country: country}) {
			t.Errorf("country %q classified as domestic", country)
		}
	}
}

func TestShipOrderHandler(t *testing.T) {
	orig := sleepSeconds
	var slept []int
	sleepSeconds = func(n int) { slept = append(slept, n) }
	defer func() { sleepSeconds = orig }()

	l := testLogistics()
	l.cfg.Ship.IntlShippingSlowdownSecs = 2

	body := `{"address":{"country":"US","zipCode":"94043"},"items":[{"productId":"p1","quantity":1}]}`
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/ship-order", strings.NewReader(body))
	rec := httptest.NewRecorder()
	l.ShipOrder(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var resp ShipOrderResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if _, err := uuid.Parse(resp.TrackingID); err != nil {
		t.Fatalf("tracking id %q is not a UUID: %v", resp.TrackingID, err)
	}
	if len(slept) != 0 {
		t.Fatalf("domestic shipment slept: %v", slept)
	}

	// Non-US addresses take the configured delay path; the injected sleep avoids waiting.
	body = `{"address":{"country":"Germany"},"items":[]}`
	req = httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/ship-order", strings.NewReader(body))
	rec = httptest.NewRecorder()
	l.ShipOrder(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("international status = %d", rec.Code)
	}
	if !reflect.DeepEqual(slept, []int{2}) {
		t.Fatalf("international slept = %v, want [2]", slept)
	}

	// Malformed requests are rejected before sleeping.
	req = httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/ship-order", strings.NewReader(`{`))
	rec = httptest.NewRecorder()
	l.ShipOrder(rec, req)
	if rec.Code >= 200 && rec.Code < 300 {
		t.Fatalf("malformed body accepted with status %d", rec.Code)
	}
}

func TestHealthHandler(t *testing.T) {
	l := testLogistics()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	l.Health(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestReadBody(t *testing.T) {
	if got := readBody(&http.Request{Body: nil}); got != nil {
		t.Fatalf("readBody(nil) = %q, want nil", got)
	}
	if got := readBody(&http.Request{Body: io.NopCloser(failingReader{})}); got != nil {
		t.Fatalf("readBody(error) = %q, want nil", got)
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader("abc"))
	if got := string(readBody(req)); got != "abc" {
		t.Fatalf("readBody = %q, want abc", got)
	}
}

func TestNewLogisticsStoresConfig(t *testing.T) {
	cfg := testConfig()
	l := NewLogistics(svc.NewServiceContext(cfg))
	if l.cfg.Pricing.CostPerItem != 8.99 {
		t.Fatalf("cfg not stored: %+v", l.cfg)
	}
}
