package main

import (
	"context"
	"testing"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/channelhost"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/config"
)

func TestAHostWithoutAChannelDirectoryRunsNone(t *testing.T) {
	service, err := newChannelHost(&config.Config{}, nil, "0x1", nil)
	if err != nil || service != nil {
		t.Fatal(service, err)
	}
	if reply := handleChannelRequest(context.Background(), `{"op":"status"}`, nil)["reply"].(channelhost.Reply); reply.Code != "channels_disabled" {
		t.Fatalf("%+v", reply)
	}
}
