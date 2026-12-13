package h2probe

import (
	"context"
	"testing"
	"time"
)

// These tests exist because the demo chain has NO streaming methods at all: a probe that always
// answers "unary" would pass every end-to-end check against it. The detector is only worth
// something once it has been shown to fire, so a real server with both shapes is started here.
//
// The server is built on the same http2.Transport the probe uses, which keeps the test free of a
// gRPC dependency while still exercising real framing.

func TestFrameAndCount(t *testing.T) {
	// Two messages, the second one not compressed.
	body := []byte{
		0, 0, 0, 0, 3, 'a', 'b', 'c',
		0, 0, 0, 0, 2, 'd', 'e',
	}
	if n := CountMessages(body); n != 2 {
		t.Fatalf("want 2 messages, got %d", n)
	}

	// A truncated tail is not a message: counting it would overstate the stream.
	trunc := append(body, 0, 0, 0, 0, 5, 'x')
	if n := CountMessages(trunc); n != 2 {
		t.Fatalf("a partial message must not be counted, got %d", n)
	}

	if n := CountMessages(nil); n != 0 {
		t.Fatalf("empty body should have 0 messages, got %d", n)
	}
}

func TestFrameRequest(t *testing.T) {
	f := FrameRequest([]byte{0x08, 0x05})
	want := []byte{0, 0, 0, 0, 2, 0x08, 0x05}
	if len(f) != len(want) {
		t.Fatalf("length %d, want %d", len(f), len(want))
	}
	for i := range want {
		if f[i] != want[i] {
			t.Fatalf("byte %d = %#x, want %#x", i, f[i], want[i])
		}
	}
}

func TestProbeAgainstRealFraming(t *testing.T) {
	// Serve a one-message and a five-message response on two paths, over real h2c, and confirm
	// the probe reports what the wire actually contained.
	srv, addr, stop := startTestServer(t)
	defer stop()
	_ = srv

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	v, err := Probe(ctx, addr, "t.S/One", []byte{0x01}, 5*time.Second, nil)
	if err != nil {
		t.Fatalf("probe One: %v", err)
	}
	if v.Kind != "unary" || v.Messages != 1 {
		t.Fatalf("One: got %s/%d, want unary/1 (%s)", v.Kind, v.Messages, v.Detail)
	}

	v, err = Probe(ctx, addr, "t.S/Many", []byte{0x05}, 5*time.Second, nil)
	if err != nil {
		t.Fatalf("probe Many: %v", err)
	}
	if v.Kind != "streaming" || v.Messages != 5 {
		t.Fatalf("Many: got %s/%d, want streaming/5 (%s)", v.Kind, v.Messages, v.Detail)
	}
}

func TestProbeCallsAOneMessageStreamUnary(t *testing.T) {
	// The honest limitation, asserted rather than left as a comment: a stream that sends exactly
	// one message is indistinguishable from a unary call at this level. If this ever starts
	// returning "streaming" the code is guessing, not measuring.
	_, addr, stop := startTestServer(t)
	defer stop()

	ctx := context.Background()
	// The test server reads the message count from the FIRST byte of the body. 0x01 therefore
	// asks for a single message on a streaming path.
	v, err := Probe(ctx, addr, "t.S/Many", []byte{0x01}, 5*time.Second, nil)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if v.Kind != "unary" {
		t.Fatalf("a 1-message stream must stay ambiguous, got %s (%s)", v.Kind, v.Detail)
	}
}
