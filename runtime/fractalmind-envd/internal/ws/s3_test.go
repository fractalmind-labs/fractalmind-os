package ws

import (
	"encoding/json"
	"testing"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/s3app"
)

func TestS3EnvelopeLimit(t *testing.T) {
	for _, size := range []int{39, 40, s3app.MaxFrame, s3app.MaxFrame + 1} {
		raw, _ := json.Marshal(make([]byte, size))
		if (DecodeS3(raw) != nil) != (size >= 40 && size <= s3app.MaxFrame) {
			t.Fatal(size)
		}
	}
	if DecodeS3(json.RawMessage("[1,2,3]")) != nil {
		t.Fatal("unexpected array")
	}
}
