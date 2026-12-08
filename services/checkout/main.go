// Command checkout is the go-zero rewrite of the Astronomy Shop checkout
// service. It serves the same oteldemo.CheckoutService over gRPC and speaks to
// the same seven downstreams, so the parity gate can compare it against the
// original without knowing which one it is talking to.
package main

import (
	"flag"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"

	pb "github.com/sscodeai/zero-anything/services/checkout/gen"
	"github.com/sscodeai/zero-anything/services/checkout/internal/config"
	"github.com/sscodeai/zero-anything/services/checkout/internal/logic"
	"github.com/sscodeai/zero-anything/services/checkout/internal/svc"
)

var configFile = flag.String("f", "etc/checkout.yaml", "config file")

func main() {
	flag.Parse()

	var c config.Config
	conf.MustLoad(*configFile, &c)

	ctx := svc.NewServiceContext(c)
	checkout := logic.NewCheckout(ctx)

	server := zrpc.MustNewServer(c.RpcServerConf, func(s *grpc.Server) {
		pb.RegisterCheckoutServiceServer(s, checkout)

		// go-zero already registers grpc.health.v1.Health for its own readiness
		// probe, so registering it again panics the server at boot with
		// "duplicate service registration". Its health service reports SERVING
		// once the server has started, which is what the container healthcheck
		// and the original's readiness behaviour both need.
		//
		// Reflection is added so grpcurl can call the service by name without
		// the proto file, which is what the gate harness uses.
		reflection.Register(s)
	})
	defer server.Stop()

	server.Start()
}
