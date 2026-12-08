package config

import "github.com/zeromicro/go-zero/rest"

// Config declares the merged boundary. Before the repartition, the pricing
// rule lived behind an HTTP call to a separate PHP service; now it is a value in
// this file, which is what makes the merge visible in configuration rather than
// only in the call graph.
type Config struct {
	rest.RestConf

	Pricing PricingConf
	Ship    ShipConf
}

// PricingConf is the quote rule the PHP service used to own.
type PricingConf struct {
	CostPerItem  float64
	RoundToCents bool
}

// ShipConf folds in the shipping behaviour the Rust service owned, including the
// feature-flag knob it read from flagd.
type ShipConf struct {
	IntlShippingSlowdownSecs int
	DomesticCountries        []string
}
