package ws

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestControlEncodingSize(t *testing.T) {
	for _, large := range []bool{false, true} {
		limit := ControlLimit
		if large {
			limit = ResultLimit
		}
		makeMessage := func(s string) Message {
			p, e := json.Marshal(map[string]any{"request_id": "r", "result": map[string]string{"output": s}})
			if e != nil {
				t.Fatal(e)
			}
			return Message{Type: "command_result", Payload: p}
		}
		lead := "中文\n<\"\\"
		header, _ := EncodeControl(makeMessage(lead), large)
		for _, delta := range []int{-1, 0, 1} {
			msg := makeMessage(lead + strings.Repeat("x", limit-len(header)+delta))
			data, e := EncodeControl(msg, large)
			if delta <= 0 && (e != nil || len(data) != limit+delta || data[len(data)-1] != '\n') {
				t.Fatal(limit, delta, e)
			}
			if delta > 0 {
				if e == nil {
					t.Fatal("oversized result")
				}
				data, e = encodeResult(msg, large)
				if e != nil || len(data) > 256 || !strings.Contains(string(data), "unknown") || strings.Contains(string(data), "output") {
					t.Fatal("oversize disposition")
				}
			}
			if large {
				msg.Type = "command"
				if _, e := EncodeControl(msg, true); e == nil {
					t.Fatal("request limit increased")
				}
			}
		}
	}
}
