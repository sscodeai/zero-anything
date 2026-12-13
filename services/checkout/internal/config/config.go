package config

import (
	"github.com/zeromicro/go-zero/zrpc"
)

// Config is the declared dependency set of the checkout service. go-zero reads
// it from etc/checkout.yaml, so what the service needs is visible in one file
// instead of scattered across environment variables.
type Config struct {
	zrpc.RpcServerConf

	Downstream DownstreamConf
	Upstreams  UpstreamConf
}

// DownstreamConf names every service checkout talks to. gRPC targets are
// host:port; the two plain-HTTP leaves are full URLs.
type DownstreamConf struct {
	Cart           string
	ProductCatalog string
	Currency       string
	Payment        string
	ShippingURL    string
	EmailURL       string
	KafkaBroker    string
	KafkaTopic     string
}

// UpstreamConf pins the call behaviour the parity gate depends on.
type UpstreamConf struct {
	TimeoutMs  int64
	MaxRetries int
	Breaker    bool
}
