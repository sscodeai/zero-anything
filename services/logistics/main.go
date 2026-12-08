// Command logistics is the merged service: the Rust shipping service and the PHP
// quote service, rewritten as one go-zero REST service.
//
// What the merge changes: the quote lookup is no longer an HTTP call across a
// process boundary, and there is one deployment instead of two.
//
// What the merge must NOT change: the two endpoints checkout calls, their
// request and response shapes, the pricing arithmetic, and the tracking id
// format. The parity gate watches all of those from outside, so anything that
// slipped would be reported rather than reasoned about.
package main

import (
	"flag"
	"log"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"

	"github.com/sscodeai/zero-anything/services/logistics/internal/config"
	"github.com/sscodeai/zero-anything/services/logistics/internal/logic"
	"github.com/sscodeai/zero-anything/services/logistics/internal/svc"
)

var configFile = flag.String("f", "etc/logistics.yaml", "config file")

func main() {
	flag.Parse()

	var c config.Config
	conf.MustLoad(*configFile, &c)

	ctx := svc.NewServiceContext(c)
	l := logic.NewLogistics(ctx)

	server := rest.MustNewServer(c.RestConf)
	defer server.Stop()

	// Both endpoints are kept, with the paths the original services served. The
	// /getquote path is the former PHP endpoint; it stays because the parity
	// gate watches that edge and removing it would be an observable change.
	server.AddRoute(rest.Route{Method: "POST", Path: "/getquote", Handler: l.Quote})
	server.AddRoute(rest.Route{Method: "POST", Path: "/get-quote", Handler: l.GetQuote})
	server.AddRoute(rest.Route{Method: "POST", Path: "/ship-order", Handler: l.ShipOrder})
	server.AddRoute(rest.Route{Method: "GET", Path: "/health", Handler: l.Health})

	log.Printf("logistics listening on %s:%d", c.Host, c.Port)
	server.Start()
}
