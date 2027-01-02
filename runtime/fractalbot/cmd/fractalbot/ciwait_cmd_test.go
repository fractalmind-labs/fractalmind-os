package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"strings"
	"testing"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
)

func TestCIWaitCommand(t *testing.T) {
	goal := "0x" + strings.Repeat("a", 64)
	var path string
	var sent map[string]any
	old := ciWaitCall
	defer func() { ciWaitCall = old }()
	ciWaitCall = func(_ context.Context, _ *configv2.Config, _, p string, body any) ([]byte, error) {
		path, sent = p, nil
		data, _ := json.Marshal(body)
		_ = json.Unmarshal(data, &sent)
		return []byte(`{"status":"ok","preview":{"says":["Waits for run 7."],"goal":{"allowed":false,"reason":"paused"}}}`), nil
	}
	run := func(args ...string) (int, string) {
		var out bytes.Buffer
		code := runCIWaitCommand(context.Background(), &configv2.Config{}, args, &out, log.New(&out, "", 0))
		return code, out.String()
	}
	add := []string{"--agent", "dev", "--run", "https://github.com/acme/app/actions/runs/7/job/9", "--goal", goal, "--agreement", "2", "--prompt", "look"}
	if code, out := run(append([]string{"add"}, add...)...); code != 0 || path != "" || sent["repository"] != "acme/app" || sent["run_id"] != float64(7) || sent["agreement_version"] != "2" || sent["wakes"] != float64(1) {
		t.Fatalf("add: %d %s %v", code, out, sent)
	}
	if code, out := run(append([]string{"preview"}, add...)...); code != 0 || path != "preview" || !strings.Contains(out, "Waits for run 7.") || !strings.Contains(out, "takes no new work (paused)") {
		t.Fatalf("preview: %d %s", code, out)
	}
	if code, _ := run("report", "--wake", "w", "--result", "acted"); code != 0 {
		t.Fatal("report")
	}
	if _, known := sent["input_tokens"]; known {
		t.Fatal("unknown use was reported as a number")
	}
	for _, args := range [][]string{{}, {"nope"}, {"event"}, {"add", "--run", "https://evil.example/acme/app/actions/runs/7"}, {"add", "--agent", "dev"}, {"list", "extra"}} {
		path = "unused"
		if code, _ := run(args...); code == 0 || path != "unused" {
			t.Fatalf("%v accepted", args)
		}
	}
}
