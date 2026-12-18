// Command za-probestream decides unary vs server-streaming for one method from the wire.
//
// The proto draft asks a human about every rpc because a single captured request/response pair
// cannot tell the two apart. The FRAMES can: a unary response carries one gRPC message, a
// server-streaming response carries one per message.
//
// This is the measurement tool for that claim, kept separate from the draft so the draft only
// relies on a verdict that was produced against a live server.
package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"time"

	"github.com/sscodeai/zero-anything/internal/h2probe"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	addr := flag.String("addr", "", "host:port of the gRPC server")
	method := flag.String("method", "", "fully-qualified method, pkg.Service/Method")
	reqMsg := flag.String("request-msg", "", "fully-qualified request message type, e.g. oteldemo.ConvertCurrencyRequest")
	body := flag.String("d", "{}", "JSON request body")
	protoDir := flag.String("import-path", "", "proto import path")
	protoFile := flag.String("proto", "", "proto file name, relative to import-path")
	timeout := flag.Duration("timeout", 8*time.Second, "probe timeout")
	rawHex := flag.String("raw-hex", "", "pre-encoded request message as hex (skips protoc)")
	flag.Parse()

	if *addr == "" || *method == "" {
		fmt.Fprintln(os.Stderr,
			"usage: za-probestream -addr host:port -method pkg.Svc/Method \\\n"+
				"         (-request-msg pkg.Msg -import-path dir -proto file [-d json] | -raw-hex HEX)")
		os.Exit(2)
	}

	var msg []byte
	var err error
	switch {
	case *rawHex != "":
		// Pre-encoded by the caller. Needed when the probe runs where protoc does not, e.g. a
		// slim container attached to the compose network.
		msg, err = hex.DecodeString(strings.TrimSpace(*rawHex))
		if err != nil {
			fmt.Fprintf(os.Stderr, "decode -raw-hex: %v\n", err)
			os.Exit(2)
		}
	case *reqMsg == "" || *protoDir == "" || *protoFile == "":
		fmt.Fprintln(os.Stderr, "-request-msg, -import-path and -proto are required unless -raw-hex is given")
		os.Exit(2)
	default:
		msg, err = encode(ctx, *protoDir, *protoFile, *reqMsg, *body)
		if err != nil {
			fmt.Fprintf(os.Stderr, "encode request: %v\n", err)
			os.Exit(2)
		}
	}

	v, err := h2probe.Probe(ctx, *addr, *method, msg, *timeout, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "probe: %v\n", err)
		os.Exit(2)
	}
	fmt.Printf("%-46s %-10s %2d message(s)  %s\n", *method, v.Kind, v.Messages, v.Detail)
}

// encode turns a JSON body into protobuf wire bytes using `protoc --encode`.
//
// protoc is used rather than a hand-rolled JSON→proto encoder because a wrong encoding would make
// the probe measure the encoding error rather than the server's framing, and that failure would
// look like a streaming verdict. The message type must be stated: `protoc --encode` needs it, and
// guessing it from the method name is exactly the sort of inference that produces confident
// nonsense.
func encode(ctx context.Context, protoDir, protoFile, reqMsg, body string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "protoc", "--proto_path="+protoDir, "--encode="+reqMsg, protoFile)
	cmd.Stdin = strings.NewReader(body)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(errb.String()))
	}
	if out.Len() == 0 {
		return nil, fmt.Errorf("protoc produced no bytes for %q", body)
	}
	return out.Bytes(), nil
}
