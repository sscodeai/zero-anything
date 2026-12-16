// Package h2probe decides whether a gRPC method is unary or server-streaming from the WIRE.
//
// Why this is the right evidence: a unary response is one HEADERS frame, one DATA frame, then
// trailers; a server-streaming response sends one DATA frame per message. A single sample
// captured through a JSON transcoder loses that distinction — which is exactly why the proto
// draft had to ask a human.
//
// The limitation, stated up front: "one message" does not PROVE unary. A one-message
// server-stream also produces one message, and a multi-message unary is impossible. So the probe
// can prove STREAMING (2+ messages) and can only make unary LIKELY. That asymmetry is reported
// rather than smoothed over: wrongly declaring a stream as unary gives a client that silently
// drops messages, so the verdict distinguishes "proven streaming", "consistent with unary" and
// "no evidence".
package h2probe

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Verdict is what the wire showed.
type Verdict struct {
	// Kind is "streaming", "unary" or "unknown".
	Kind string
	// Messages is how many gRPC messages the server sent for one request.
	Messages int
	// Detail explains the observation for the review sheet.
	Detail string
}

// FrameRequest wraps a protobuf message in the 5-byte gRPC message prefix.
func FrameRequest(msg []byte) []byte {
	out := make([]byte, 5+len(msg))
	out[0] = 0                    // not compressed
	out[1] = byte(len(msg) >> 24) //nolint:gosec // gRPC frame header splits the length into four bytes
	out[2] = byte(len(msg) >> 16) //nolint:gosec // gRPC frame header splits the length into four bytes
	out[3] = byte(len(msg) >> 8)  //nolint:gosec // gRPC frame header splits the length into four bytes
	out[4] = byte(len(msg))       //nolint:gosec // gRPC frame header splits the length into four bytes
	copy(out[5:], msg)
	return out
}

// CountMessages splits a gRPC body into its 5-byte-prefixed messages.
func CountMessages(body []byte) int {
	n := 0
	for len(body) >= 5 {
		ln := int(body[1])<<24 | int(body[2])<<16 | int(body[3])<<8 | int(body[4])
		if len(body) < 5+ln {
			break // partial message: the stream was cut short
		}
		n++
		body = body[5+ln:]
	}
	return n
}

// Probe sends one request and counts the response messages.
//
// h2c (plaintext HTTP/2) is used because the floating-point demo speaks plaintext gRPC. TLS is
// handled by the same transport when the address requires it, but the caller decides by passing
// a tls.Config.
func Probe(ctx context.Context, addr, method string, msg []byte, timeout time.Duration, tlsCfg *tls.Config) (Verdict, error) {
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	tr := &http.Transport{}
	scheme := "http"
	if tlsCfg != nil {
		tr.TLSClientConfig = tlsCfg
		scheme = "https"
		var protocols http.Protocols
		protocols.SetHTTP1(true)
		protocols.SetHTTP2(true)
		tr.Protocols = &protocols
	} else {
		// UnencryptedHTTP2 lets the transport speak h2c with prior knowledge.
		var protocols http.Protocols
		protocols.SetUnencryptedHTTP2(true)
		tr.Protocols = &protocols
	}

	framed := FrameRequest(msg)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, scheme+"://"+addr+"/"+method, bytes.NewReader(framed))
	if err != nil {
		return Verdict{}, err
	}
	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("TE", "trailers")
	req.ContentLength = int64(len(framed))

	resp, err := tr.RoundTrip(req)
	if err != nil {
		return Verdict{}, fmt.Errorf("round trip to %s/%s: %w", addr, method, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, readErr := io.ReadAll(resp.Body)
	// A stream that never closes will hit the context deadline; what arrived is still evidence,
	// so a timeout is reported as "the stream is still open", which is itself proof of streaming.
	if readErr != nil && len(body) == 0 {
		return Verdict{}, fmt.Errorf("read response: %w", readErr)
	}

	n := CountMessages(body)
	v := Verdict{Messages: n}

	// A still-open stream that already produced a message is streaming, whatever its count.
	if readErr != nil && n >= 1 {
		v.Kind = "streaming"
		v.Detail = fmt.Sprintf("stream stayed open past the deadline after %d message(s): only a stream does that", n)
		return v, nil
	}

	switch {
	case n > 1:
		v.Kind = "streaming"
		v.Detail = fmt.Sprintf("%d messages in one response: only a streaming method does that", n)
	case n == 1:
		v.Kind = "unary"
		v.Detail = "one message in the response; consistent with unary (a 1-message stream looks identical)"
	default:
		v.Kind = "unknown"
		v.Detail = "no message arrived"
	}
	return v, nil
}
