package main

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/hosted"
)

// runHosted runs the gateway for envd. Standard input and output belong to
// envd from the first byte, so everything else that prints goes to standard
// error.
func runHosted(ctx context.Context, cfg *configv2.Config, p configv2.Platform, out io.Writer, logger *log.Logger) int {
	conversation := os.Stdout
	os.Stdout = os.Stderr
	defer func() { os.Stdout = conversation }()
	if out == io.Writer(conversation) {
		out = os.Stderr
		logger.SetOutput(out)
	}
	session, err := hosted.Open(v2Stdin, conversation)
	if err != nil {
		logger.Printf("%v", err)
		return 1
	}
	live, values, skipped, err := cfg.WithHosted(session.Channels, p)
	if err != nil {
		logger.Printf("failed to set up the hosted channels: %v", err)
		return 1
	}
	session.Skipped(skipped)
	for _, name := range skipped {
		logger.Printf("channel %s is not running: this gateway already runs one of its kind", name)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-session.Done():
			logger.Printf("envd is gone; stopping")
			cancel()
		case <-ctx.Done():
		}
	}()
	return runGateway(ctx, live, out, logger, session, values)
}

// gatewayTransport reaches the local gateway: its TCP port, or the socket of a
// hosted one.
func gatewayTransport(cfg *configv2.Config) *http.Transport {
	transport := &http.Transport{Proxy: nil}
	if cfg != nil && cfg.Hosted != nil {
		path := cfg.Paths().HostedSocket()
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", path)
		}
	}
	return transport
}

// forGateway keeps a client as it is unless the gateway is hosted.
func forGateway(cfg *configv2.Config, client *http.Client) *http.Client {
	if cfg == nil || cfg.Hosted == nil {
		return client
	}
	return &http.Client{Transport: gatewayTransport(cfg), Timeout: client.Timeout}
}
