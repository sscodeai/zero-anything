package double

// gRPC doubles.
//
// Why this exists: the HTTP doubles made two edges observable, but the gRPC edges
// (checkout → cart, checkout → currency) were invisible — only their effect on the
// final response could be seen. That is the largest gap for a service migration,
// because changing a gRPC argument while the response stays identical is the most
// common defect a repartition produces, and it passed the gate silently.
//
// A gRPC double serves the real interface, forwards to the real service, journals every
// call as (service, method, args, reply) into the SAME journal the HTTP doubles write,
// and can apply a named mutation. Sharing the journal schema means the gate's per-case
// windowing and diffing work unchanged across transports.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	pb "github.com/sscodeai/zero-anything/services/checkout/gen"
)

// grpcRecorder writes journal records for gRPC calls, using the same schema the HTTP
// doubles use so the gate needs no special case.
type grpcRecorder struct {
	mu   sync.Mutex
	path string
}

func (r *grpcRecorder) record(service, method string, req, reply proto.Message) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// protojson with populated defaults matches what the HTTP doubles journal, so a
	// reader sees one consistent vocabulary across transports.
	mar := protojson.MarshalOptions{EmitUnpopulated: true}

	body := json.RawMessage("{}")
	if !nilMessage(req) {
		if b, err := mar.Marshal(req); err == nil {
			body = b
		}
	}
	replyJSON := json.RawMessage("{}")
	if !nilMessage(reply) {
		if b, err := mar.Marshal(reply); err == nil {
			replyJSON = b
		}
	}

	appendJournal(r.path, Journal{
		Service: service,
		Method:  "GRPC",
		Path:    method,
		Body:    body,
		Reply:   replyJSON,
	})
}

// nilMessage reports whether m is nil, including a typed nil pointer held in the
// proto.Message interface (the common shape when a forwarding call returns nil, err).
func nilMessage(m proto.Message) bool {
	if m == nil {
		return true
	}
	return !m.ProtoReflect().IsValid()
}

// --- cart ---

// CartDouble forwards to the real cart service, journaling every call.
type CartDouble struct {
	pb.UnimplementedCartServiceServer
	inner  pb.CartServiceClient
	rec    *grpcRecorder
	mutate Mutation
}

// AddItem forwards an AddItem call and journals its argument and reply.
func (d *CartDouble) AddItem(ctx context.Context, req *pb.AddItemRequest) (*pb.Empty, error) {
	resp, err := d.inner.AddItem(ctx, req)
	d.rec.record("cart", "oteldemo.CartService/AddItem", req, resp)
	return resp, err
}

// GetCart forwards a GetCart call and journals it. The MutationCartWrongArgs path is
// the defect class the HTTP doubles cannot express: the call happens, the caller sees
// a perfectly normal result, and only the ARGUMENT differs.
//
// Concretely: the double rewrites the outgoing userId on a GetCart call, so the
// upstream answers for a different user, while the double returns the response it got.
// If the upstream happened to have identical carts this would be invisible in the
// response — which is exactly the defect class a response-only gate misses.
func (d *CartDouble) GetCart(ctx context.Context, req *pb.GetCartRequest) (*pb.Cart, error) {
	if d.mutate == MutationCartWrongArgs {
		mutated := proto.Clone(req).(*pb.GetCartRequest)
		mutated.UserId = req.GetUserId() + "-mutated"
		// Journal the ORIGINAL request: the record must show what the caller asked
		// for, so a diff against the baseline names the argument that moved.
		resp, err := d.inner.GetCart(ctx, mutated)
		d.rec.record("cart", "oteldemo.CartService/GetCart", req, resp)
		return resp, err
	}
	resp, err := d.inner.GetCart(ctx, req)
	d.rec.record("cart", "oteldemo.CartService/GetCart", req, resp)
	return resp, err
}

// EmptyCart forwards an EmptyCart call and journals it. MutationCartKeepItemsAfterOrder
// records the call without clearing the upstream cart so the state surface can see it.
func (d *CartDouble) EmptyCart(ctx context.Context, req *pb.EmptyCartRequest) (*pb.Empty, error) {
	if d.mutate == MutationCartKeepItemsAfterOrder {
		// The defect this surface exists for: the order completes, the response is
		// correct, the mail and the Kafka event are correct — and the cart is never
		// cleared. Only persisted state reveals it.
		d.rec.record("cart", "oteldemo.CartService/EmptyCart", req, &pb.Empty{})
		return &pb.Empty{}, nil
	}
	resp, err := d.inner.EmptyCart(ctx, req)
	d.rec.record("cart", "oteldemo.CartService/EmptyCart", req, resp)
	return resp, err
}

// --- currency ---

// CurrencyDouble journals every conversion and can return a wrong amount.
type CurrencyDouble struct {
	pb.UnimplementedCurrencyServiceServer
	inner  pb.CurrencyServiceClient
	rec    *grpcRecorder
	mutate Mutation
}

// GetSupportedCurrencies forwards the supported-currency query and journals it.
func (d *CurrencyDouble) GetSupportedCurrencies(ctx context.Context, req *pb.Empty) (*pb.GetSupportedCurrenciesResponse, error) {
	resp, err := d.inner.GetSupportedCurrencies(ctx, req)
	d.rec.record("currency", "oteldemo.CurrencyService/GetSupportedCurrencies", req, resp)
	return resp, err
}

// Convert forwards a conversion and journals it. MutationCurrencyOffByOne returns an
// amount one cent short after a successful conversion.
func (d *CurrencyDouble) Convert(ctx context.Context, req *pb.CurrencyConversionRequest) (*pb.Money, error) {
	resp, err := d.inner.Convert(ctx, req)
	if err == nil && resp != nil {
		d.rec.record("currency", "oteldemo.CurrencyService/Convert", req, resp)
		if d.mutate == MutationCurrencyOffByOne {
			// The defect: the conversion happened, but the amount is one cent short.
			mutated := proto.Clone(resp).(*pb.Money)
			mutated.Nanos -= 10_000_000
			return mutated, nil
		}
		return resp, nil
	}
	d.rec.record("currency", "oteldemo.CurrencyService/Convert", req, resp)
	return resp, err
}

// --- payment ---

// PaymentDouble journals every charge, which is where the ORDER TOTAL is observable.
//
// Why it matters: the checkout response carries items and the shipping cost but NOT the
// total, so a wrong total is invisible in the response, the mail body and the Kafka event
// (all three carry per-item costs, not the sum). The only place the total appears is the
// charge request. Without this double, "forgot to multiply by quantity" passes the gate —
// measured, not hypothesised.
type PaymentDouble struct {
	pb.UnimplementedPaymentServiceServer
	inner  pb.PaymentServiceClient
	rec    *grpcRecorder
	mutate Mutation
}

// Charge forwards a card charge and journals its argument and reply.
func (d *PaymentDouble) Charge(ctx context.Context, req *pb.ChargeRequest) (*pb.ChargeResponse, error) {
	resp, err := d.inner.Charge(ctx, req)
	d.rec.record("payment", "oteldemo.PaymentService/Charge", req, resp)
	return resp, err
}

// --- server ---

// ServeGRPC starts a gRPC server exposing one double. upstream is the address of the
// real service it forwards to.
func ServeGRPC(ctx context.Context, listen, kind, upstream, journalPath string, mutate Mutation) error {
	var lc net.ListenConfig
	lis, err := lc.Listen(ctx, "tcp", listen)
	if err != nil {
		return err
	}
	srv := grpc.NewServer()
	rec := &grpcRecorder{path: journalPath}

	conn, err := grpc.NewClient(upstream, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		_ = lis.Close()
		return fmt.Errorf("dial upstream %s: %w", upstream, err)
	}

	switch kind {
	case "cart":
		pb.RegisterCartServiceServer(srv, &CartDouble{
			inner: pb.NewCartServiceClient(conn), rec: rec, mutate: mutate,
		})
	case "currency":
		pb.RegisterCurrencyServiceServer(srv, &CurrencyDouble{
			inner: pb.NewCurrencyServiceClient(conn), rec: rec, mutate: mutate,
		})
	case "payment":
		pb.RegisterPaymentServiceServer(srv, &PaymentDouble{
			inner: pb.NewPaymentServiceClient(conn), rec: rec, mutate: mutate,
		})
	default:
		_ = conn.Close()
		_ = lis.Close()
		return fmt.Errorf("unknown grpc double kind %q (want cart, currency or payment)", kind)
	}
	return srv.Serve(lis)
}
