package h2probe

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// startTestServer runs a real h2c server whose response framing is controlled per path:
//
//	t.S/One  -> exactly one gRPC message
//	t.S/Many -> n messages, where n is the request's first byte (default 5)
//
// The point is to exercise real HTTP/2 framing without a gRPC dependency: what the probe counts
// is the 5-byte-prefixed messages in the DATA frames, so a hand-rolled handler that writes the
// same bytes proves the same thing a gRPC server would.
func startTestServer(t *testing.T) (*http.Server, string, func()) {
	t.Helper()

	var lc net.ListenConfig
	lis, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("Trailer", "Grpc-Status")
		w.WriteHeader(http.StatusOK)

		body, _ := io.ReadAll(r.Body)
		// body arrives gRPC-framed: 1 flag byte + 4 length bytes + message. The message count the
		// client wants is the message's first byte, at offset 5.
		n := 5
		if len(body) >= 6 && body[5] > 0 {
			n = int(body[5])
		}
		for i := 0; i < n; i++ {
			msg := []byte{0x08, byte(i)}
			frame := make([]byte, 5+len(msg))
			binary.BigEndian.PutUint32(frame[1:5], uint32(len(msg))) //nolint:gosec // test payload fits in four bytes
			copy(frame[5:], msg)
			if _, err := w.Write(frame); err != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		w.Header().Set("Grpc-Status", "0")
	})

	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{
		Handler:           h,
		Protocols:         protocols,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() { _ = srv.Serve(lis) }()

	return srv, lis.Addr().String(), func() { _ = srv.Close() }
}
