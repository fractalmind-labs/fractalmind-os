package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/channelhost"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/config"
)

// newChannelHost reads which chat channels the chain gives this Host. It
// returns nil where none are configured.
func newChannelHost(cfg *config.Config, rpc connectionRPC, hostAddress string, keys channelhost.Keys) (*channelhost.Service, error) {
	if cfg.SUI.ChannelDirectoryID == "" {
		return nil, nil
	}
	reader, err := connectionResolver(cfg, rpc)
	if err != nil {
		return nil, err
	}
	original := cfg.SUI.CollaborationOriginalPackageID
	if original == "" {
		original = cfg.SUI.CollaborationPackageID
	}
	if err = reader.WithChannels(original, cfg.SUI.ChannelDirectoryID); err != nil {
		return nil, err
	}
	org, err := canonicalObjectID(strings.TrimSpace(cfg.SUI.OrgID))
	if err != nil {
		return nil, err
	}
	dir := cfg.Channels.StateDir
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(home, ".fractalmind", "envd", "channels")
	}
	return channelhost.New(org, hostAddress, reader, keys, dir)
}

func handleChannelRequest(ctx context.Context, raw string, service *channelhost.Service) map[string]interface{} {
	if service == nil {
		return map[string]interface{}{"reply": channelhost.Reply{Code: "channels_disabled"}}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return map[string]interface{}{"reply": service.Handle(ctx, []byte(raw))}
}

// newChannelGateway runs the channels this Host keeps. It returns nil where no
// gateway is configured.
func newChannelGateway(cfg config.ChannelsConfig, service *channelhost.Service) (*channelhost.Gateway, error) {
	if cfg.GatewayCommand == "" && cfg.GatewayConfig == "" {
		return nil, nil
	}
	return channelhost.NewGateway(service, cfg.GatewayCommand, cfg.GatewayConfig)
}
