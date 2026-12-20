package logic

import (
	"math"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/rest/httpx"

	"github.com/sscodeai/zero-anything/services/logistics/internal/config"
	"github.com/sscodeai/zero-anything/services/logistics/internal/svc"
)

// CartItem and Address mirror the JSON the Rust and PHP services accepted.
// The field tags are load-bearing: the caller (checkout) sends protobuf-style
// camelCase via encoding/json, and the original services accepted both spellings
// through serde aliases. Reproducing the aliases is part of the contract.
type CartItem struct {
	ProductID string `json:"product_id"`
	Quantity  uint32 `json:"quantity"`
}

// UnmarshalJSON accepts both product_id and productId, as serde's alias did.
func (c *CartItem) UnmarshalJSON(b []byte) error {
	type plain struct {
		ProductIDSnake string `json:"product_id"`
		ProductIDCamel string `json:"productId"`
		Quantity       uint32 `json:"quantity"`
	}
	var p plain
	if err := jsonUnmarshal(b, &p); err != nil {
		return err
	}
	if p.ProductIDSnake != "" {
		c.ProductID = p.ProductIDSnake
	} else {
		c.ProductID = p.ProductIDCamel
	}
	c.Quantity = p.Quantity
	return nil
}

// Address is the shipping address accepted by the original services.
type Address struct {
	StreetAddress string `json:"street_address"`
	City          string `json:"city"`
	State         string `json:"state"`
	Country       string `json:"country"`
	ZipCode       string `json:"zip_code"`
}

// UnmarshalJSON accepts both snake_case and camelCase spellings of the address keys.
func (a *Address) UnmarshalJSON(b []byte) error {
	type plain struct {
		StreetSnake string `json:"street_address"`
		StreetCamel string `json:"streetAddress"`
		City        string `json:"city"`
		State       string `json:"state"`
		Country     string `json:"country"`
		ZipSnake    string `json:"zip_code"`
		ZipCamel    string `json:"zipCode"`
	}
	var p plain
	if err := jsonUnmarshal(b, &p); err != nil {
		return err
	}
	a.StreetAddress = firstNonEmpty(p.StreetSnake, p.StreetCamel)
	a.City = p.City
	a.State = p.State
	a.Country = p.Country
	a.ZipCode = firstNonEmpty(p.ZipSnake, p.ZipCamel)
	return nil
}

// GetQuoteRequest is the request body of the legacy quote endpoint.
type GetQuoteRequest struct {
	Items   []CartItem `json:"items"`
	Address *Address   `json:"address"`
}

// Money is the JSON money representation shared with the PHP and Rust services.
type Money struct {
	CurrencyCode string `json:"currency_code"`
	Units        uint64 `json:"units"`
	Nanos        uint32 `json:"nanos"`
}

// GetQuoteResponse is the quote response carrying the cost in USD.
type GetQuoteResponse struct {
	CostUSD *Money `json:"cost_usd"`
}

// ShipOrderRequest is the request body of the legacy ship-order endpoint.
type ShipOrderRequest struct {
	Address *Address   `json:"address"`
	Items   []CartItem `json:"items"`
}

// ShipOrderResponse is the ship-order response carrying the tracking id.
type ShipOrderResponse struct {
	TrackingID string `json:"tracking_id"`
}

// Logistics is the merged service. Before the repartition, GetQuote made an HTTP
// call to the PHP quote service; that call is now quoteUnitPrice, a function in
// this same process. The boundary change is invisible to callers.
type Logistics struct {
	cfg config.Config
}

// NewLogistics constructs the merged service from the configured service context.
func NewLogistics(svc *svc.ServiceContext) *Logistics {
	return &Logistics{cfg: svc.Config}
}

// Quote serves POST /getquote, the endpoint the PHP service used to own.
//
// It is kept because a caller other than shipping may use it, and because the
// parity gate watches this edge: dropping it would be a removal of behaviour the
// gate can see, which the gate would correctly report.
func (l *Logistics) Quote(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NumberOfItems int `json:"numberOfItems"`
	}
	if err := jsonUnmarshal(readBody(r), &req); err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}
	httpx.OkJsonCtx(r.Context(), w, l.quoteUnitPrice(req.NumberOfItems))
}

// quoteUnitPrice is the pricing rule that used to live in the PHP service:
// costPerItem * count, rounded to two decimals.
//
// This is the call that crossed a process boundary before the merge.
func (l *Logistics) quoteUnitPrice(count int) float64 {
	total := l.cfg.Pricing.CostPerItem * float64(count)
	if l.cfg.Pricing.RoundToCents {
		total = math.Round(total*100) / 100
	}
	return total
}

// GetQuote serves POST /get-quote, the endpoint checkout calls.
func (l *Logistics) GetQuote(w http.ResponseWriter, r *http.Request) {
	var req GetQuoteRequest
	if err := jsonUnmarshal(readBody(r), &req); err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	var count uint32
	for _, it := range req.Items {
		count += it.Quantity
	}

	// Before the repartition this was an HTTP POST to the quote service. It is
	// now a local call, which is the entire point of merging the two services.
	value := l.quoteUnitPrice(int(count))
	dollars, nanos := splitCents(value)

	httpx.OkJsonCtx(r.Context(), w, GetQuoteResponse{
		CostUSD: &Money{
			CurrencyCode: "USD",
			Units:        dollars,
			Nanos:        nanos,
		},
	})
}

// ShipOrder serves POST /ship-order, the endpoint checkout calls after charging.
func (l *Logistics) ShipOrder(w http.ResponseWriter, r *http.Request) {
	var req ShipOrderRequest
	if err := jsonUnmarshal(readBody(r), &req); err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	// The Rust service delayed international shipments by a flag-controlled
	// number of seconds. The flag defaulted off, and this migration pins the
	// value in config rather than reading flagd, so the behaviour is identical
	// at the default and visible when it changes.
	if l.isOutsideUS(req.Address) && l.cfg.Ship.IntlShippingSlowdownSecs > 0 {
		sleepSeconds(l.cfg.Ship.IntlShippingSlowdownSecs)
	}

	httpx.OkJsonCtx(r.Context(), w, ShipOrderResponse{TrackingID: uuid.New().String()})
}

// isOutsideUS reproduces the Rust comparison: upper-case, trim, then match the
// configured domestic names.
func (l *Logistics) isOutsideUS(addr *Address) bool {
	if addr == nil {
		return false
	}
	country := strings.ToUpper(strings.TrimSpace(addr.Country))
	for _, domestic := range l.cfg.Ship.DomesticCountries {
		if country == domestic {
			return false
		}
	}
	return true
}

// Health serves GET /health, which the Rust service exposed.
func (l *Logistics) Health(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// splitCents converts a float amount into whole units and nanoseconds, matching
// the Rust service: (value*100).round() into integer cents, then cents split
// into whole units and a remainder scaled to nanos.
//
// The returned nanos is ALREADY a nanos value, not a cent count. Multiplying it
// by 1e7 again overflows uint32 and silently produces a plausible-looking wrong
// number (8.99 became nanos=1598472192 instead of 990000000), which is exactly
// the class of defect a parity gate exists to catch.
func splitCents(value float64) (units uint64, nanos uint32) {
	totalCents := uint64(math.Round(value * 100))
	return totalCents / 100, uint32(totalCents%100) * 10_000_000
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
