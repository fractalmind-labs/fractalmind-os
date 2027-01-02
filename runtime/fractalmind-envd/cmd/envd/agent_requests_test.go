package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/agentrequest"
)

func TestAgentsCommandNeedsAConfiguredNetwork(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sentinel.yaml")
	if err := os.WriteFile(path, []byte("sui:\n  enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for args, want := range map[string]string{
		"":                                    "usage",
		"remove":                              "usage",
		"list":                                "usage",
		"list -as 0x1 extra":                  "usage",
		"list -as nobody":                     "object ID",
		"list -as 0x1 -config " + path:        "collaboration_package_id",
		"ask -as 0x1 -to 0x2 -config " + path: "collaboration_package_id",
	} {
		var out, diagnostic strings.Builder
		err := runAgentsCommand(context.Background(), strings.Fields(args), strings.NewReader(""), &out, &diagnostic)
		if err == nil || !strings.Contains(err.Error(), want) || out.Len() != 0 {
			t.Fatalf("%q: %v %s", args, err, out.String())
		}
	}
}

func TestQuestionNeedsTheApprovedPaths(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boundary.json")
	if err := os.WriteFile(path, []byte(`{"file.read":["docs"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readQuestion("hi", "", nil); err == nil {
		t.Fatal("a question without its boundary was accepted")
	}
	question, err := readQuestion("", path, strings.NewReader("  from the Agent \n"))
	if err != nil || question.Message != "from the Agent" || question.Paths["file.read"][0] != "docs" {
		t.Fatalf("%+v %v", question, err)
	}
}

func TestAHostWithoutABoundedRuntimeAnswersNobody(t *testing.T) {
	for _, executor := range []runtimeCommandExecutor{nil, &chainRuntimeExecutor{}} {
		reply, ok := handleAgentRequest(context.Background(), "{}", executor)["reply"].(agentrequest.Reply)
		if !ok || reply.Status != agentrequest.StatusRefused || reply.Code != "agent_requests_disabled" {
			t.Fatalf("%+v", reply)
		}
	}
}
