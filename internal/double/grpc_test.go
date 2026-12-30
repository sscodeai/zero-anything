package double

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"google.golang.org/grpc"

	pb "github.com/sscodeai/zero-anything/services/checkout/gen"
)

type fakeCartClient struct {
	pb.CartServiceClient
	addItemUser  string
	getCartUser  string
	emptyUser    string
	cart         *pb.Cart
	addErr       error
	getErr       error
	emptyErr     error
	emptyCalls   int
	getCartCalls int
}

func (f *fakeCartClient) AddItem(_ context.Context, in *pb.AddItemRequest, _ ...grpc.CallOption) (*pb.Empty, error) {
	f.addItemUser = in.GetUserId()
	return &pb.Empty{}, f.addErr
}

func (f *fakeCartClient) GetCart(_ context.Context, in *pb.GetCartRequest, _ ...grpc.CallOption) (*pb.Cart, error) {
	f.getCartCalls++
	f.getCartUser = in.GetUserId()
	if f.cart == nil {
		f.cart = &pb.Cart{UserId: in.GetUserId(), Items: []*pb.CartItem{{ProductId: "p1", Quantity: 2}}}
	}
	return f.cart, f.getErr
}

func (f *fakeCartClient) EmptyCart(_ context.Context, in *pb.EmptyCartRequest, _ ...grpc.CallOption) (*pb.Empty, error) {
	f.emptyCalls++
	f.emptyUser = in.GetUserId()
	return &pb.Empty{}, f.emptyErr
}

type fakeCurrencyClient struct {
	pb.CurrencyServiceClient
	money   *pb.Money
	convErr error
	convs   int
}

func (f *fakeCurrencyClient) GetSupportedCurrencies(_ context.Context, _ *pb.Empty, _ ...grpc.CallOption) (*pb.GetSupportedCurrenciesResponse, error) {
	return &pb.GetSupportedCurrenciesResponse{CurrencyCodes: []string{"USD", "EUR"}}, nil
}

func (f *fakeCurrencyClient) Convert(_ context.Context, _ *pb.CurrencyConversionRequest, _ ...grpc.CallOption) (*pb.Money, error) {
	f.convs++
	if f.convErr != nil {
		return nil, f.convErr
	}
	if f.money != nil {
		return f.money, nil
	}
	return &pb.Money{CurrencyCode: "USD", Units: 12, Nanos: 340_000_000}, nil
}

type fakePaymentClient struct {
	pb.PaymentServiceClient
	chargeErr error
}

func (f *fakePaymentClient) Charge(_ context.Context, in *pb.ChargeRequest, _ ...grpc.CallOption) (*pb.ChargeResponse, error) {
	return &pb.ChargeResponse{TransactionId: "tx-" + in.GetAmount().GetCurrencyCode()}, f.chargeErr
}

func newGRPCBouble(t *testing.T) (*grpcRecorder, string) {
	t.Helper()
	path := t.TempDir() + "/journal.jsonl"
	return &grpcRecorder{path: path}, path
}

func TestGRPCRecorderRecordsNilMessagesAsEmptyObjects(t *testing.T) {
	rec, path := newGRPCBouble(t)
	rec.record("cart", "oteldemo.CartService/GetCart", nil, nil)
	records := decodeJournalRecords(t, path)
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	got := records[0]
	if got.Service != "cart" || got.Method != "GRPC" || got.Path != "oteldemo.CartService/GetCart" {
		t.Fatalf("record identity = %+v", got)
	}
	if string(got.Body) != "{}" || string(got.Reply) != "{}" {
		t.Fatalf("nil body/reply = %s / %s, want {}", got.Body, got.Reply)
	}
}

func TestCartDoubleForwardsAndJournals(t *testing.T) {
	inner := &fakeCartClient{}
	rec, path := newGRPCBouble(t)
	d := &CartDouble{inner: inner, rec: rec, mutate: MutationNone}

	if _, err := d.AddItem(context.Background(), &pb.AddItemRequest{
		UserId: "u1",
		Item:   &pb.CartItem{ProductId: "p1", Quantity: 2},
	}); err != nil {
		t.Fatalf("AddItem: %v", err)
	}
	if inner.addItemUser != "u1" {
		t.Fatalf("upstream userId = %q, want u1", inner.addItemUser)
	}

	cart, err := d.GetCart(context.Background(), &pb.GetCartRequest{UserId: "u1"})
	if err != nil {
		t.Fatalf("GetCart: %v", err)
	}
	if inner.getCartUser != "u1" || len(cart.GetItems()) != 1 {
		t.Fatalf("GetCart forwarded user=%q items=%d", inner.getCartUser, len(cart.GetItems()))
	}

	if _, err := d.EmptyCart(context.Background(), &pb.EmptyCartRequest{UserId: "u1"}); err != nil {
		t.Fatalf("EmptyCart: %v", err)
	}
	if inner.emptyCalls != 1 || inner.emptyUser != "u1" {
		t.Fatalf("EmptyCart upstream calls=%d user=%q", inner.emptyCalls, inner.emptyUser)
	}

	records := decodeJournalRecords(t, path)
	if len(records) != 3 {
		t.Fatalf("records = %d, want 3", len(records))
	}
	paths := []string{
		"oteldemo.CartService/AddItem",
		"oteldemo.CartService/GetCart",
		"oteldemo.CartService/EmptyCart",
	}
	for i, want := range paths {
		if records[i].Service != "cart" || records[i].Method != "GRPC" || records[i].Path != want {
			t.Fatalf("record[%d] = %+v, want path %s", i, records[i], want)
		}
		if !json.Valid(records[i].Body) || !json.Valid(records[i].Reply) {
			t.Fatalf("record[%d] has invalid JSON body=%s reply=%s", i, records[i].Body, records[i].Reply)
		}
	}
	if !strings.Contains(string(records[0].Body), `"productId":"p1"`) {
		t.Fatalf("AddItem body = %s", records[0].Body)
	}
	if !strings.Contains(string(records[1].Reply), `"quantity":2`) {
		t.Fatalf("GetCart reply = %s", records[1].Reply)
	}
}

func TestCartDoubleWrongArgsMutatesUpstreamButJournalsOriginal(t *testing.T) {
	inner := &fakeCartClient{}
	rec, path := newGRPCBouble(t)
	d := &CartDouble{inner: inner, rec: rec, mutate: MutationCartWrongArgs}

	if _, err := d.GetCart(context.Background(), &pb.GetCartRequest{UserId: "u1"}); err != nil {
		t.Fatalf("GetCart: %v", err)
	}
	if inner.getCartUser != "u1-mutated" {
		t.Fatalf("upstream saw userId %q, want u1-mutated", inner.getCartUser)
	}
	records := decodeJournalRecords(t, path)
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	if !strings.Contains(string(records[0].Body), `"userId":"u1"`) {
		t.Fatalf("journal must keep the original userId, got %s", records[0].Body)
	}
}

func TestCartDoubleKeepItemsSkipsUpstreamEmptyCart(t *testing.T) {
	inner := &fakeCartClient{}
	rec, path := newGRPCBouble(t)
	d := &CartDouble{inner: inner, rec: rec, mutate: MutationCartKeepItemsAfterOrder}

	if _, err := d.EmptyCart(context.Background(), &pb.EmptyCartRequest{UserId: "u1"}); err != nil {
		t.Fatalf("EmptyCart: %v", err)
	}
	if inner.emptyCalls != 0 {
		t.Fatalf("mutated EmptyCart called upstream %d times, want 0", inner.emptyCalls)
	}
	records := decodeJournalRecords(t, path)
	if len(records) != 1 || records[0].Path != "oteldemo.CartService/EmptyCart" {
		t.Fatalf("records = %+v", records)
	}
	wantUpstreamErr := errors.New("upstream down")
	inner.emptyErr = wantUpstreamErr
	d.mutate = MutationNone
	if _, err := d.EmptyCart(context.Background(), &pb.EmptyCartRequest{UserId: "u1"}); !errors.Is(err, wantUpstreamErr) {
		t.Fatalf("EmptyCart error = %v, want %v", err, wantUpstreamErr)
	}
	if inner.emptyCalls != 1 {
		t.Fatalf("unmutated EmptyCart upstream calls = %d, want 1", inner.emptyCalls)
	}
}

func TestCartDoublePropagatesAddItemErrorAndJournalsNilReply(t *testing.T) {
	wantErr := errors.New("boom")
	inner := &fakeCartClient{addErr: wantErr}
	rec, path := newGRPCBouble(t)
	d := &CartDouble{inner: inner, rec: rec}
	if _, err := d.AddItem(context.Background(), &pb.AddItemRequest{UserId: "u1"}); !errors.Is(err, wantErr) {
		t.Fatalf("AddItem error = %v, want %v", err, wantErr)
	}
	records := decodeJournalRecords(t, path)
	if len(records) != 1 || string(records[0].Reply) != "{}" {
		t.Fatalf("records = %+v", records)
	}
}

func TestCurrencyDoubleForwardsMutatesAndJournals(t *testing.T) {
	inner := &fakeCurrencyClient{}
	rec, path := newGRPCBouble(t)
	d := &CurrencyDouble{inner: inner, rec: rec, mutate: MutationNone}

	resp, err := d.GetSupportedCurrencies(context.Background(), &pb.Empty{})
	if err != nil || len(resp.GetCurrencyCodes()) != 2 {
		t.Fatalf("GetSupportedCurrencies = %v, %v", resp, err)
	}
	req := &pb.CurrencyConversionRequest{From: &pb.Money{CurrencyCode: "EUR", Units: 1}, ToCode: "USD"}
	money, err := d.Convert(context.Background(), req)
	if err != nil || money.GetUnits() != 12 || money.GetNanos() != 340_000_000 {
		t.Fatalf("Convert = %v, %v", money, err)
	}

	d.mutate = MutationCurrencyOffByOne
	mutated, err := d.Convert(context.Background(), req)
	if err != nil || mutated.GetNanos() != 330_000_000 {
		t.Fatalf("mutated Convert = %v, %v", mutated, err)
	}
	if inner.money != nil && inner.money.GetNanos() != 340_000_000 {
		t.Fatalf("upstream money was mutated: %v", inner.money)
	}

	wantErr := errors.New("currency down")
	inner.money = nil
	inner.convErr = wantErr
	d.mutate = MutationNone
	if _, err := d.Convert(context.Background(), req); !errors.Is(err, wantErr) {
		t.Fatalf("Convert error = %v, want %v", err, wantErr)
	}

	records := decodeJournalRecords(t, path)
	if len(records) != 4 {
		t.Fatalf("records = %d, want 4", len(records))
	}
	if records[0].Service != "currency" || records[0].Path != "oteldemo.CurrencyService/GetSupportedCurrencies" {
		t.Fatalf("record[0] = %+v", records[0])
	}
	if records[1].Path != "oteldemo.CurrencyService/Convert" || !strings.Contains(string(records[1].Body), `"toCode":"USD"`) {
		t.Fatalf("record[1] = %+v", records[1])
	}
	if string(records[3].Reply) != "{}" {
		t.Fatalf("error record reply = %s, want {}", records[3].Reply)
	}
}

func TestPaymentDoubleForwardsAndJournals(t *testing.T) {
	inner := &fakePaymentClient{}
	rec, path := newGRPCBouble(t)
	d := &PaymentDouble{inner: inner, rec: rec}

	resp, err := d.Charge(context.Background(), &pb.ChargeRequest{
		Amount: &pb.Money{CurrencyCode: "USD", Units: 42},
	})
	if err != nil || resp.GetTransactionId() != "tx-USD" {
		t.Fatalf("Charge = %v, %v", resp, err)
	}
	records := decodeJournalRecords(t, path)
	if len(records) != 1 || records[0].Service != "payment" || records[0].Path != "oteldemo.PaymentService/Charge" {
		t.Fatalf("records = %+v", records)
	}
	if !strings.Contains(string(records[0].Body), `"units":"42"`) {
		t.Fatalf("Charge body = %s", records[0].Body)
	}

	wantErr := errors.New("card declined")
	inner.chargeErr = wantErr
	if _, err := d.Charge(context.Background(), &pb.ChargeRequest{}); !errors.Is(err, wantErr) {
		t.Fatalf("Charge error = %v, want %v", err, wantErr)
	}
}

func TestServeGRPCRejectsBadListenAndUnknownKind(t *testing.T) {
	rec, _ := newGRPCBouble(t)
	if err := ServeGRPC(context.Background(), "bad-address", "cart", "127.0.0.1:1", rec.path, MutationNone); err == nil {
		t.Fatal("ServeGRPC with bad listen succeeded, want error")
	}
	if err := ServeGRPC(context.Background(), "127.0.0.1:0", "quote", "127.0.0.1:1", rec.path, MutationNone); err == nil {
		t.Fatal("ServeGRPC with unknown kind succeeded, want error")
	} else if !strings.Contains(err.Error(), `unknown grpc double kind "quote"`) {
		t.Fatalf("unknown kind error = %v", err)
	}
}
