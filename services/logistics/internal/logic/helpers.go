package logic

import (
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// jsonUnmarshal is the one decode path this package uses. Keeping it in one
// place means the permissive-spelling handling stays consistent across all
// endpoints.
func jsonUnmarshal(b []byte, v any) error {
	return json.Unmarshal(b, v)
}

// readBody consumes the request body. The original services accepted a JSON
// document of unknown length; nothing here needs streaming.
func readBody(r *http.Request) []byte {
	if r.Body == nil {
		return nil
	}
	b, err := io.ReadAll(r.Body)
	if err != nil {
		return nil
	}
	return b
}

// sleepSeconds is separated so a test can observe that the delay path was taken
// without paying the wall-clock cost.
var sleepSeconds = func(n int) {
	time.Sleep(time.Duration(n) * time.Second)
}
