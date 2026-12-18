package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// callGRPC invokes one RPC on a service and returns the response body.
//
// It is generic over service and method so a case can drive any declared entry point,
// not only the one this project started with. The proto location comes from the
// topology declaration rather than a constant.
func callGRPC(ctx context.Context, svc Service, addr, method string, body []byte) ([]byte, error) {
	protoDir := svc.Proto
	protoFile := svc.ImportPath
	if protoDir == "" || protoFile == "" {
		return nil, fmt.Errorf("service declares no proto/import_path, cannot call %s", method)
	}
	return grpcurl(ctx, "-plaintext",
		"-import-path", protoDir,
		"-proto", protoFile,
		"-d", string(body),
		addr, method)
}

// callHTTP invokes an HTTP entry point. Method is "VERB /path".
func callHTTP(ctx context.Context, addr, method string, body []byte) ([]byte, error) {
	parts := strings.SplitN(strings.TrimSpace(method), " ", 2)
	if len(parts) != 2 {
		return nil, fmt.Errorf("http method must be \"VERB /path\", got %q", method)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, strings.ToUpper(parts[0]),
		"http://"+addr+parts[1], bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	out, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// payloadUserID extracts a user id from an entry-point payload, so a state check can be
// scoped to the data the call should have written without the case declaring it twice.
func payloadUserID(payload []byte) string {
	if len(payload) == 0 {
		return ""
	}
	var probe struct {
		UserID  string `json:"userId"`
		UserID2 string `json:"user_id"`
	}
	if err := json.Unmarshal(payload, &probe); err != nil {
		return ""
	}
	if probe.UserID != "" {
		return probe.UserID
	}
	return probe.UserID2
}

// runSetup applies one declared state change before a case runs.
func runSetup(ctx context.Context, topo *Topology, st SetupStep) error {
	svc, ok := topo.Services[st.Service]
	if !ok {
		return fmt.Errorf("unknown service %q", st.Service)
	}
	addr, err := svc.ResolveAddr(ctx)
	if err != nil {
		return err
	}
	switch st.Kind {
	case "", "grpc":
		_, err := callGRPC(ctx, svc, addr, st.Method, st.Body)
		return err
	case "http":
		_, err := callHTTP(ctx, addr, st.Method, st.Body)
		return err
	default:
		return fmt.Errorf("unknown setup kind %q", st.Kind)
	}
}
