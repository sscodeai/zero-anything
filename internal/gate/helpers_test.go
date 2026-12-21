package gate

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDiffLocationParsesDiffLines(t *testing.T) {
	tests := []struct {
		name    string
		line    string
		surface string
		key     string
		ok      bool
	}{
		{
			name:    "missing",
			line:    "[downstream_http] MISSING in candidate: quote POST /getquote",
			surface: "downstream_http",
			key:     "quote POST /getquote",
			ok:      true,
		},
		{
			name:    "extra",
			line:    "[kafka] EXTRA in candidate: topic:orders",
			surface: "kafka",
			key:     "topic:orders",
			ok:      true,
		},
		{
			name:    "changed",
			line:    "[response] CHANGED grpc.PlaceOrder\n    base: a\n    cand: b",
			surface: "response",
			key:     "grpc.PlaceOrder",
			ok:      true,
		},
		{
			name: "not a diff",
			line: "PASS case",
		},
		{
			name:    "unknown marker",
			line:    "[response] SOMETHING else",
			surface: "response",
			key:     "",
			ok:      false,
		},
		{
			name: "empty brackets",
			line: "[] MISSING in candidate: x",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			surface, key, ok := diffLocation(tt.line)
			if surface != tt.surface || key != tt.key || ok != tt.ok {
				t.Fatalf("diffLocation(%q) = %q, %q, %v; want %q, %q, %v",
					tt.line, surface, key, ok, tt.surface, tt.key, tt.ok)
			}
		})
	}
}

func TestCanonicalErrKeepsStatusFields(t *testing.T) {
	got := canonicalErr(errors.New("rpc error\nCode: Unavailable\nMessage: down\n  "))
	if got != "Code: Unavailable | Message: down" {
		t.Fatalf("canonicalErr = %q", got)
	}
	if got := canonicalErr(errors.New("  plain error  ")); got != "plain error" {
		t.Fatalf("canonicalErr plain = %q", got)
	}
}

func TestExtractStringsMasksUUIDsAndDropsShortRuns(t *testing.T) {
	uuid := "550e8400-e29b-41d4-a716-446655440000"
	raw := []byte("abc\x00" + uuid + "\x01tail\x00" + "x" + uuid)
	got := extractStrings(raw, uuidRe)
	if got != "<UUID>,tail,<UUID>" {
		t.Fatalf("extractStrings = %q", got)
	}
	if got := extractStrings([]byte{0, 1, 2}, uuidRe); got != "" {
		t.Fatalf("short/noise input = %q, want empty", got)
	}
}

func TestConsumerLag(t *testing.T) {
	if lag, ok := consumerLag("100", "105"); !ok || lag != 5 {
		t.Fatalf("consumerLag advanced = %d, %v", lag, ok)
	}
	if lag, ok := consumerLag("-", "1"); ok || lag != 0 {
		t.Fatalf("consumerLag never-committed = %d, %v", lag, ok)
	}
	if _, ok := consumerLag("not-a-number", "1"); ok {
		t.Fatal("consumerLag accepted an unparseable offset")
	}
}

func TestFirstLines(t *testing.T) {
	got := firstLines("a\nb\nc\nd\n", 2)
	if got != "a | b" {
		t.Fatalf("firstLines = %q", got)
	}
	if got := firstLines("a\nb", 10); got != "a | b" {
		t.Fatalf("firstLines with n larger than lines = %q", got)
	}
}

func TestCaseFingerprintPrefersZipThenUserID(t *testing.T) {
	if got := caseFingerprint(Request{PlaceOrder: json.RawMessage(`{"userId":"u1","address":{"zipCode":" 10001 "}}`)}); got != "10001" {
		t.Fatalf("zip fingerprint = %q", got)
	}
	if got := caseFingerprint(Request{PlaceOrder: json.RawMessage(`{"userId":" u1 ","address":{"zipCode":""}}`)}); got != "u1" {
		t.Fatalf("user fingerprint = %q", got)
	}
	if got := caseFingerprint(Request{PlaceOrder: json.RawMessage(`{`)}); got != "" {
		t.Fatalf("invalid JSON fingerprint = %q", got)
	}
	if got := caseFingerprint(Request{}); got != "" {
		t.Fatalf("empty fingerprint = %q", got)
	}
}

func TestCheckCaseIsolationDetectsForeignFingerprint(t *testing.T) {
	cases := []Request{
		{ID: "c1", PlaceOrder: json.RawMessage(`{"userId":"u1","address":{"zipCode":"10001"}}`)},
		{ID: "c2", PlaceOrder: json.RawMessage(`{"userId":"u2","address":{"zipCode":"20002"}}`)},
	}
	obs := []Observation{
		{CaseID: "c1", Signals: []Signal{
			{Surface: "downstream_http", Key: "mail", Value: "zip=10001"},
			{Surface: "downstream_http", Key: "quote", Value: "no ids here"},
			{Surface: "kafka", Key: "topic:orders", Value: "foreign 20002 ignored on another surface"},
		}},
		{CaseID: "c2", Signals: []Signal{
			{Surface: "downstream_http", Key: "mail", Value: "zip=10001"},
		}},
	}
	problems := checkCaseIsolation(cases, obs)
	if len(problems) != 1 {
		t.Fatalf("problems = %v, want one", problems)
	}
	if !strings.Contains(problems[0], `carries "10001" (belongs to c1)`) {
		t.Fatalf("problem does not name foreign case: %q", problems[0])
	}
}

func TestCheckCaseIsolationSkipsCasesWithoutFingerprint(t *testing.T) {
	cases := []Request{{ID: "c1"}}
	obs := []Observation{{CaseID: "c1", Signals: []Signal{
		{Surface: "downstream_http", Key: "mail", Value: "anything"},
	}}}
	if problems := checkCaseIsolation(cases, obs); len(problems) != 0 {
		t.Fatalf("problems = %v, want none", problems)
	}
}

func TestNormaliseStateLine(t *testing.T) {
	if got := normaliseStateLine("  "); got != "" {
		t.Fatalf("blank line = %q, want empty", got)
	}
	raw := "a\tb\x01c\r"
	want := "a<TAB>b<01>c"
	if got := normaliseStateLine(raw); got != want {
		t.Fatalf("normaliseStateLine = %q, want %q", got, want)
	}
	uuid := "550e8400-e29b-41d4-a716-446655440000"
	if got := normaliseStateLine(uuid); got != "<UUID>" {
		t.Fatalf("normaliseStateLine uuid = %q", got)
	}
}

func TestStateCheckTemplateAndContainer(t *testing.T) {
	if !(StateCheck{}).templateEnabled() {
		t.Fatal("nil Template should default to enabled")
	}
	f := false
	if (StateCheck{Template: &f}).templateEnabled() {
		t.Fatal("Template=false should disable substitution")
	}

	topo := &Topology{Services: map[string]Service{
		"cart": {Container: "valkey-cart"},
		"none": {},
	}}
	if ctr, err := (StateCheck{Name: "s", Container: "explicit"}).container(topo); err != nil || ctr != "explicit" {
		t.Fatalf("explicit container = %q, %v", ctr, err)
	}
	if ctr, err := (StateCheck{Name: "s", Service: "cart"}).container(topo); err != nil || ctr != "valkey-cart" {
		t.Fatalf("service container = %q, %v", ctr, err)
	}
	if _, err := (StateCheck{Name: "s", Service: "none"}).container(topo); err == nil {
		t.Fatal("service without container succeeded, want error")
	}
	if _, err := (StateCheck{Name: "s"}).container(topo); err == nil {
		t.Fatal("state check with no source succeeded, want error")
	}
}

func TestRequestCallsAndLastBody(t *testing.T) {
	single := Request{Payload: json.RawMessage(`{"a":1}`)}
	calls := single.calls()
	if len(calls) != 1 || string(calls[0].body) != `{"a":1}` || calls[0].key("ep") != "ep" {
		t.Fatalf("single calls = %+v, key = %q", calls, calls[0].key("ep"))
	}
	legacy := Request{PlaceOrder: json.RawMessage(`{"legacy":true}`)}
	if calls := legacy.calls(); len(calls) != 1 || string(calls[0].body) != `{"legacy":true}` {
		t.Fatalf("legacy calls = %+v", calls)
	}
	if body := legacy.lastBody(); string(body) != `{"legacy":true}` {
		t.Fatalf("legacy lastBody = %s", body)
	}

	steps := Request{Steps: []Step{
		{Name: "first", Payload: json.RawMessage(`{"n":1}`)},
		{Payload: json.RawMessage(`{"n":2}`)},
	}}
	calls = steps.calls()
	if len(calls) != 2 || calls[0].key("ep") != "first.ep" || calls[1].key("ep") != "step2.ep" {
		t.Fatalf("step calls = %+v", calls)
	}
	if body := steps.lastBody(); string(body) != `{"n":2}` {
		t.Fatalf("steps lastBody = %s", body)
	}
}

func TestResolveEntryAndRunSetupErrors(t *testing.T) {
	topo := &Topology{
		Services:    map[string]Service{"a": {Addr: "127.0.0.1:1000"}},
		EntryPoints: []EntryPoint{{Name: "main", Service: "a", Method: "svc/M"}},
	}
	ep, svc, addr, err := resolveEntry(context.Background(), topo, "")
	if err != nil || ep.Name != "main" || svc.Addr != "127.0.0.1:1000" || addr != "127.0.0.1:1000" {
		t.Fatalf("resolveEntry = %+v, %+v, %q, %v", ep, svc, addr, err)
	}
	if _, _, _, err := resolveEntry(context.Background(), topo, "missing"); err == nil {
		t.Fatal("resolveEntry unknown succeeded, want error")
	}
	if err := runSetup(context.Background(), topo, SetupStep{Service: "missing", Method: "m", Body: []byte(`{}`)}); err == nil {
		t.Fatal("runSetup unknown service succeeded, want error")
	}
	if err := runSetup(context.Background(), topo, SetupStep{Service: "a", Kind: "tcp", Method: "m", Body: []byte(`{}`)}); err == nil {
		t.Fatal("runSetup unknown kind succeeded, want error")
	}
	if _, err := callHTTP(context.Background(), "127.0.0.1:1", "GET", []byte(`{}`)); err == nil {
		t.Fatal("callHTTP with malformed method succeeded, want error")
	}
}

func TestPayloadUserID(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"camel", `{"userId":"u-camel"}`, "u-camel"},
		{"snake", `{"user_id":"u-snake"}`, "u-snake"},
		{"camel wins", `{"userId":"u-camel","user_id":"u-snake"}`, "u-camel"},
		{"absent", `{"other":1}`, ""},
		{"invalid", `{`, ""},
		{"empty", ``, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := payloadUserID([]byte(tt.raw)); got != tt.want {
				t.Fatalf("payloadUserID = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLastPort(t *testing.T) {
	in := "0.0.0.0:32790\n[::]:32790\n"
	if got := lastPort(in); got != "127.0.0.1:32790" {
		t.Fatalf("lastPort = %q", got)
	}
	if got := lastPort("0.0.0.0:32790\n"); got != "127.0.0.1:32790" {
		t.Fatalf("lastPort single line = %q", got)
	}
	if got := lastPort("garbage\n[::]:1\n"); got != "" {
		t.Fatalf("lastPort garbage = %q, want empty", got)
	}
	if got := lastPort("0.0.0.0:"); got != "" {
		t.Fatalf("lastPort empty port = %q, want empty", got)
	}
}

func TestObservationSortingHelperBindings(t *testing.T) {
	// surfacesOf and diffLocation must agree on the exact surface names they extract.
	if got := surfacesOf([]string{
		"[state] MISSING in candidate: x",
		"[downstream_http] CHANGED y",
	}); !reflect.DeepEqual(got, []string{"downstream_http", "state"}) {
		t.Fatalf("surfacesOf = %v", got)
	}
}

func TestCallHTTPHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	_, err := callHTTP(ctx, "127.0.0.1:1", "GET /x", []byte(`{}`))
	if err == nil {
		t.Fatal("callHTTP succeeded with a canceled context")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("callHTTP ignored cancellation for %v", elapsed)
	}
}
