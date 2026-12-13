package svc

import (
	"net/http"
	"time"

	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"

	pb "github.com/sscodeai/zero-anything/services/checkout/gen"
	"github.com/sscodeai/zero-anything/services/checkout/internal/config"
)

// ServiceContext holds the declared downstream clients. In the original these
// were built ad hoc in main() from environment variables; here they are one
// struct wired from configuration, which is what makes the dependency set
// inspectable and a downstream replaceable in one place.
type ServiceContext struct {
	Config config.Config

	Cart           pb.CartServiceClient
	ProductCatalog pb.ProductCatalogServiceClient
	Currency       pb.CurrencyServiceClient
	Payment        pb.PaymentServiceClient

	ShippingURL string
	EmailURL    string
	HTTP        *http.Client

	Kafka *KafkaProducer
}

// NewServiceContext dials every downstream once at startup, as the original
// does. zrpc clients are non-blocking, so a downstream being down at boot is
// not fatal; the first call to it fails, matching the original's behaviour.
func NewServiceContext(c config.Config) *ServiceContext {
	timeout := time.Duration(c.Upstreams.TimeoutMs) * time.Millisecond

	dial := func(target string) *grpc.ClientConn {
		client, err := zrpc.NewClient(zrpc.RpcClientConf{
			Endpoints: []string{target},
			NonBlock:  true,
			Timeout:   c.Upstreams.TimeoutMs,
		})
		if err != nil {
			panic("cannot dial " + target + ": " + err.Error())
		}
		return client.Conn()
	}

	ctx := &ServiceContext{
		Config:         c,
		Cart:           pb.NewCartServiceClient(dial(c.Downstream.Cart)),
		ProductCatalog: pb.NewProductCatalogServiceClient(dial(c.Downstream.ProductCatalog)),
		Currency:       pb.NewCurrencyServiceClient(dial(c.Downstream.Currency)),
		Payment:        pb.NewPaymentServiceClient(dial(c.Downstream.Payment)),
		ShippingURL:    c.Downstream.ShippingURL,
		EmailURL:       c.Downstream.EmailURL,
		HTTP:           &http.Client{Timeout: timeout},
	}
	if c.Downstream.KafkaBroker != "" {
		ctx.Kafka = NewKafkaProducer(c.Downstream.KafkaBroker, c.Downstream.KafkaTopic)
	}
	return ctx
}
